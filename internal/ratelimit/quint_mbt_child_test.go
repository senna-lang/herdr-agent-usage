package ratelimit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"
)

const (
	quintReplayChildRun     = "-test.run=^TestQuintSaveFirstReplayChild$"
	quintReplayChildTimeout = 5 * time.Second
	quintReplayCrashExit    = 42

	quintReplayReady    byte = 'R'
	quintReplayShow     byte = 'S'
	quintReplayRequest  byte = 'N'
	quintReplayCrash    byte = 'C'
	quintReplayReturned byte = 'I'
	quintReplayFinish   byte = 'F'
)

type quintReplayChild struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr bytes.Buffer
}

func startQuintReplayChild(ctx context.Context, dir string) (*quintReplayChild, error) {
	binary, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("locate replay test binary: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, quintReplayChildTimeout)
	cmd := exec.CommandContext(ctx, binary, quintReplayChildRun, "--", dir)
	// The race runtime's default per-process exit sleep would dominate replay.
	cmd.Env = append(cmd.Environ(), "GORACE="+os.Getenv("GORACE")+" atexit_sleep_ms=0")
	child := &quintReplayChild{cmd: cmd, cancel: cancel}
	cmd.Stderr = &child.stderr
	child.stdin, err = cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("open replay child stdin: %w", err)
	}
	child.stdout, err = cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("open replay child stdout: %w", errors.Join(err, child.stdin.Close()))
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("start replay child: %w", err)
	}
	return child, nil
}

func (c *quintReplayChild) awaitCallback() (bool, error) {
	b, err := readQuintReplayByte(c.stdout)
	switch {
	case errors.Is(err, io.EOF):
		return false, c.expectExit(0)
	case err != nil:
		return false, c.protocolError("read replay callback readiness: %v", err)
	case b != quintReplayReady:
		return false, c.protocolError("replay child sent %q, want readiness %q", b, quintReplayReady)
	default:
		return true, nil
	}
}

func (c *quintReplayChild) show() (int64, error) {
	if err := writeQuintReplayByte(c.stdin, quintReplayShow); err != nil {
		return 0, c.protocolError("unblock replay callback: %v", err)
	}
	var count int64
	for {
		b, err := readQuintReplayByte(c.stdout)
		switch {
		case err == nil && b == quintReplayReturned:
			return count, nil
		case err != nil:
			return count, c.protocolError("read replay request or invocation return: %v", err)
		case b != quintReplayRequest:
			return count, c.protocolError("replay child sent %q, want request %q or invocation return %q", b, quintReplayRequest, quintReplayReturned)
		default:
			count++
		}
	}
}

func (c *quintReplayChild) finish() error {
	if err := writeQuintReplayByte(c.stdin, quintReplayFinish); err != nil {
		return c.protocolError("instruct replay child to finish: %v", err)
	}
	b, err := readQuintReplayByte(c.stdout)
	if !errors.Is(err, io.EOF) {
		return c.protocolError("replay finish yielded byte %q (read error %v), want EOF", b, err)
	}
	return c.expectExit(0)
}

func (c *quintReplayChild) crash() error {
	if err := writeQuintReplayByte(c.stdin, quintReplayCrash); err != nil {
		return c.protocolError("instruct replay child to crash: %v", err)
	}
	b, err := readQuintReplayByte(c.stdout)
	if !errors.Is(err, io.EOF) {
		return c.protocolError("replay crash yielded byte %q (read error %v), want EOF before any request", b, err)
	}
	return c.expectExit(quintReplayCrashExit)
}

func (c *quintReplayChild) expectExit(want int) error {
	err := c.wait()
	var exit *exec.ExitError
	if (err == nil && want == 0) || (errors.As(err, &exit) && exit.ExitCode() == want) {
		return nil
	}
	return fmt.Errorf("replay child exit = %v, want code %d; stderr: %s", err, want, &c.stderr)
}

func (c *quintReplayChild) protocolError(format string, args ...any) error {
	c.stop()
	return fmt.Errorf("%s; child stderr: %s", fmt.Sprintf(format, args...), &c.stderr)
}

func (c *quintReplayChild) wait() error {
	// Wait closes the protocol pipes and joins exec's stderr copier.
	err := c.cmd.Wait()
	c.cmd = nil
	c.cancel()
	return err
}

func (c *quintReplayChild) stop() {
	if c.cmd != nil {
		c.cancel()
		_ = c.wait()
	}
}

func readQuintReplayByte(r io.Reader) (byte, error) {
	var b [1]byte
	_, err := io.ReadFull(r, b[:])
	return b[0], err
}

func writeQuintReplayByte(w io.Writer, b byte) error {
	_, err := w.Write([]byte{b})
	return err
}

func TestQuintSaveFirstReplayChild(t *testing.T) {
	args := os.Args
	if len(args) != 4 || args[1] != quintReplayChildRun || args[2] != "--" || args[3] == "" {
		t.Skip("child test needs an explicit replay state directory")
	}
	first := true
	runQuintReplay(args[3], func(_, _ string) bool {
		if first {
			first = false
			writeQuintChildSignal(quintReplayReady)
			instruction, err := readQuintReplayByte(os.Stdin)
			if err != nil {
				failQuintReplayChild("read callback instruction: %v", err)
			}
			switch instruction {
			case quintReplayCrash:
				os.Exit(quintReplayCrashExit)
			case quintReplayShow:
				// Continue to the actual request below.
			default:
				failQuintReplayChild("invalid callback instruction %q", instruction)
			}
		}
		writeQuintChildSignal(quintReplayRequest)
		return true
	})
	if !first {
		// Only show returns from the callback. Keep the process alive so the
		// parent can probe the lock before process exit releases any leak.
		writeQuintChildSignal(quintReplayReturned)
		instruction, err := readQuintReplayByte(os.Stdin)
		if err != nil {
			failQuintReplayChild("read finish instruction: %v", err)
		}
		if instruction != quintReplayFinish {
			failQuintReplayChild("invalid finish instruction %q", instruction)
		}
	}
	// The parent expects only protocol bytes on stdout, not Go test output.
	os.Exit(0)
}

func writeQuintChildSignal(b byte) {
	if err := writeQuintReplayByte(os.Stdout, b); err != nil {
		failQuintReplayChild("write replay signal %q: %v", b, err)
	}
}

func failQuintReplayChild(format string, args ...any) {
	_, _ = fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
