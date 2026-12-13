//go:build windows

package setup

import (
	"os/exec"
	"path/filepath"
	"syscall"
)

// setWindowsCmdLine builds the CreateProcess command line for the known
// System32 cmd.exe. /s strips one surrounding pair of quotes and leaves the
// statusLine quotes, including the CP65001 prefix, unchanged.
func setWindowsCmdLine(cmd *exec.Cmd, body string) {
	exe := filepath.Join(system32Dir(), "cmd.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine: `"` + exe + `" /d /s /c "` + body + `"`,
	}
}
