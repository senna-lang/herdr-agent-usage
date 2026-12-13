//go:build !windows

package setup

import "os/exec"

func setWindowsCmdLine(cmd *exec.Cmd, body string) {
	panic("setWindowsCmdLine is Windows-only")
}
