package updatecheck

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"
)

const (
	quintUpdateChildRun     = "-test.run=^TestQuintUpdateCheckReplayChild$"
	quintUpdateChildTimeout = 5 * time.Second
	quintUpdateFetchStarted = 'F'
	quintUpdateSucceed      = 'S'
	quintUpdateFailFetch    = 'E'
	// A result byte combines the Checked and error bits after Run returns.
	quintUpdateResultBase = '0'
	quintUpdateChecked    = 1
	quintUpdateErrored    = 2
)

type quintUpdateResult struct {
	returned, checked, errored bool
}

type quintUpdateChild struct {
	cmd    *exec.Cmd
	ctx    context.Context
	cancel context.CancelFunc
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr bytes.Buffer
}

func startQuintUpdateChild(ctx context.Context, binary, dir string, now time.Time) (*quintUpdateChild, error) {
	ctx, cancel := context.WithTimeout(ctx, quintUpdateChildTimeout)
	cmd := exec.CommandContext(ctx, binary, quintUpdateChildRun, "--", dir, strconv.FormatInt(now.Unix(), 10))
	// Disable the race runtime's default sleep on normal process exit.
	cmd.Env = append(cmd.Environ(), "GORACE="+os.Getenv("GORACE")+" atexit_sleep_ms=0")
	child := &quintUpdateChild{cmd: cmd, ctx: ctx, cancel: cancel}
	cmd.Stderr = &child.stderr
	var err error
	child.stdin, err = cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("open child stdin: %w", err)
	}
	child.stdout, err = cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("open child stdout: %w", errors.Join(err, child.stdin.Close()))
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("start child: %w", err)
	}
	return child, nil
}

func (c *quintUpdateChild) receive(allowFetchStart bool) (quintUpdateResult, error) {
	b, err := readQuintUpdateByte(c.stdout)
	if err != nil {
		return quintUpdateResult{}, c.protocolError("read child signal: %v", err)
	}
	if allowFetchStart && b == quintUpdateFetchStarted {
		return quintUpdateResult{}, nil
	}
	if b < quintUpdateResultBase || b > quintUpdateResultBase+quintUpdateChecked+quintUpdateErrored {
		return quintUpdateResult{}, c.protocolError("unexpected child signal %q", b)
	}
	if extra, err := readQuintUpdateByte(c.stdout); !errors.Is(err, io.EOF) {
		return quintUpdateResult{}, c.protocolError("after result, read byte %q (error %v), want EOF", extra, err)
	}
	if err := c.wait(); err != nil {
		return quintUpdateResult{}, fmt.Errorf("child did not exit cleanly: %w; stderr: %s", err, &c.stderr)
	}
	bits := b - quintUpdateResultBase
	return quintUpdateResult{returned: true, checked: bits&quintUpdateChecked != 0, errored: bits&quintUpdateErrored != 0}, nil
}

func (c *quintUpdateChild) finish(instruction byte) (quintUpdateResult, error) {
	if _, err := c.stdin.Write([]byte{instruction}); err != nil {
		return quintUpdateResult{}, c.protocolError("send child instruction: %v", err)
	}
	return c.receive(false)
}

func (c *quintUpdateChild) kill() error {
	killErr := c.cmd.Process.Kill()
	timeoutErr := c.ctx.Err()
	b, readErr := readQuintUpdateByte(c.stdout)
	waitErr := c.wait()
	var exit *exec.ExitError
	if killErr != nil || timeoutErr != nil || !errors.Is(readErr, io.EOF) || !errors.As(waitErr, &exit) {
		return fmt.Errorf("kill child: kill=%v, context=%v, signal=%q, read=%v, exit=%v; stderr: %s", killErr, timeoutErr, b, readErr, waitErr, &c.stderr)
	}
	return nil
}

func (c *quintUpdateChild) protocolError(format string, args ...any) error {
	c.cancel()
	return fmt.Errorf("%s; child exit: %v; stderr: %s", fmt.Sprintf(format, args...), c.wait(), &c.stderr)
}

func (c *quintUpdateChild) wait() error {
	// Wait closes the protocol pipes and joins exec's stderr copier.
	defer c.cancel()
	return c.cmd.Wait()
}

func readQuintUpdateByte(r io.Reader) (byte, error) {
	var b [1]byte
	_, err := io.ReadFull(r, b[:])
	return b[0], err
}

func TestQuintUpdateCheckReplayChild(t *testing.T) {
	args := os.Args
	if len(args) != 5 || args[1] != quintUpdateChildRun || args[2] != "--" || args[3] == "" {
		t.Skip("child test needs an explicit replay state directory and logical time")
	}
	dir := args[3]
	seconds, err := strconv.ParseInt(args[4], 10, 64)
	if err != nil {
		failQuintUpdateChild("parse logical time: %v", err)
	}
	now := time.Unix(seconds, 0).UTC()
	result := Run(Options{
		CurrentVersion: "v0.1.1",
		StateDir:       dir,
		Now:            now,
		FetchLatest: func(context.Context) (Release, error) {
			// Match filesystem time to this Run's clock before the parent advances.
			if err := os.Chtimes(lockPath(dir), now, now); err != nil && !errors.Is(err, os.ErrNotExist) {
				failQuintUpdateChild("set logical lock mtime: %v", err)
			}
			writeQuintUpdateChildByte(quintUpdateFetchStarted)
			instruction, err := readQuintUpdateByte(os.Stdin)
			if err != nil {
				failQuintUpdateChild("read fetch instruction: %v", err)
			}
			if instruction == quintUpdateSucceed {
				return Release{TagName: "v0.2.0"}, nil
			}
			if instruction != quintUpdateFailFetch {
				failQuintUpdateChild("unexpected fetch instruction %q", instruction)
			}
			return Release{}, errors.New("synthetic update fetch failure")
		},
	})
	b := byte(quintUpdateResultBase)
	if result.Checked {
		b |= quintUpdateChecked
	}
	if result.Err != nil {
		b |= quintUpdateErrored
	}
	writeQuintUpdateChildByte(b)
	// The parent expects only protocol bytes on stdout, not Go test output.
	os.Exit(0)
}

func writeQuintUpdateChildByte(b byte) {
	if _, err := os.Stdout.Write([]byte{b}); err != nil {
		failQuintUpdateChild("write child signal %q: %v", b, err)
	}
}

func failQuintUpdateChild(format string, args ...any) {
	_, _ = fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
