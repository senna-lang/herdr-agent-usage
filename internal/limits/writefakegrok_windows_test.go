//go:build windows

/**
 * Executable stand-in for the grok CLI in tests, Windows flavour: a batch
 * file, because CreateProcess cannot run a shebang script. The batch file
 * runs the POSIX script through Git Bash's sh when one is present, and
 * otherwise skips the test loudly (same pattern as herdrcli's fake herdr).
 */
package limits

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func writeFakeGrokBin(t *testing.T, dir, script string) string {
	t.Helper()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skipf("no sh on PATH; fake grok callbacks need a POSIX shell: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "grok.sh"), []byte(script), 0o755); err != nil {
		t.Fatalf("write fake grok script: %v", err)
	}
	bin := filepath.Join(dir, "grok.cmd")
	body := "@echo off\r\n\"" + sh + "\" \"%~dp0grok.sh\" %*\r\n"
	if err := os.WriteFile(bin, []byte(body), 0o755); err != nil {
		t.Fatalf("write fake grok: %v", err)
	}
	return bin
}
