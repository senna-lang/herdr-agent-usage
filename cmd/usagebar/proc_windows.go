//go:build windows

/**
 * Platform-specific pieces of the interactive limits pane and the idle
 * watcher, Windows flavour. The pane is run by herdr-app, never a Windows
 * console hoster, so there is no SIGWINCH: the pane polls its size each
 * render instead. The idle watcher detaches by CREATE_NEW_PROCESS_GROUP,
 * which also detaches from the starting console's Ctrl+C group.
 */

package main

import (
	"os"
	"os/exec"
	"syscall"
)

// notifyResize is a no-op on Windows: there is no resize signal to forward,
// and the pane repaints on its refresh loop anyway.
func notifyResize(c chan<- os.Signal) {
	_ = c
}

// stopResize ends resize notifications started by notifyResize.
func stopResize(c chan<- os.Signal) {
	_ = c
}

// detachChild makes the idle-watch child independent of the pane that
// starts it: a new process group, so closing the pane's console group does
// not deliver Ctrl+C to the watcher.
func detachChild(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}
