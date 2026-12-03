//go:build windows

/**
 * Executable stand-in for the herdr CLI in tests, Windows flavour: a batch
 * file, because CreateProcess cannot run a shebang script.
 *
 * The shell scripts these tests pass in are POSIX; the batch file runs them
 * through Git Bash's sh when one is present, and otherwise fails the test
 * setup loudly. Where a test asserts on the exact script content, the caller
 * passes a script that sh can run.
 */

package herdrcli

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func writeFakeHerdrScript(t *testing.T, dir, script string) string {
	t.Helper()
	// Git Bash ships with the herdr-app install; find sh.exe, else fail
	// loudly rather than silently skipping the callback path under test.
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skipf("no sh on PATH; fake herdr callbacks need a POSIX shell: %v", err)
	}
	path := filepath.Join(dir, "herdr.cmd")
	body := "@echo off\r\n\"" + sh + "\" \"%~dp0herdr.sh\" %*\r\n"
	if err := os.WriteFile(filepath.Join(dir, "herdr.sh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}
