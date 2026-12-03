//go:build unix

/**
 * Platform-specific pieces of the interactive limits pane and the idle
 * watcher, Unix flavour: SIGWINCH-driven resize repaints, and a detached
 * (setsid) idle-watch child so it survives the pane that started it.
 */

package main

import (
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

// notifyResize delivers terminal-resize notifications into c. On Unix the
// kernel sends SIGWINCH.
func notifyResize(c chan<- os.Signal) {
	signal.Notify(c, syscall.SIGWINCH)
}

// stopResize ends resize notifications started by notifyResize.
func stopResize(c chan<- os.Signal) {
	signal.Stop(c)
}

// detachChild makes the idle-watch child independent of the pane that
// starts it: its own session, so a closed pane never ends the watcher.
func detachChild(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
