//go:build windows

/**
 * Executable stand-in for the herdr CLI, Windows flavour: a batch file
 * running the POSIX script through sh, because CreateProcess cannot run a
 * shebang script.
 */
package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeExecutableScript(t *testing.T, bin, script string) error {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skipf("no sh on PATH; fake herdr needs a POSIX shell: %v", err)
	}
	if err := os.WriteFile(bin+".sh", []byte(script), 0o755); err != nil {
		return err
	}
	body := "@echo off\r\n\"" + sh + "\" \"" + filepath.ToSlash(bin) + ".sh\" %*\r\n"
	if !strings.HasSuffix(bin, ".cmd") {
		bin += ".cmd"
	}
	return os.WriteFile(bin, []byte(body), 0o755)
}
