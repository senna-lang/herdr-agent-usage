//go:build windows

package main

import (
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

// notifyResize does nothing on Windows: there is no SIGWINCH, so the pane
// picks up a new size on its next periodic refresh.
func notifyResize(c chan os.Signal) {}

// detachedProcAttr starts a child with no console in its own process group
// so it outlives us and opens no window.
func detachedProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS,
		HideWindow:    true,
	}
}
