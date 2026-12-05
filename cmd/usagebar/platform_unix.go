//go:build !windows

package main

import (
	"os"
	"os/signal"
	"syscall"
)

// notifyResize delivers terminal resize signals (SIGWINCH) on c.
func notifyResize(c chan os.Signal) { signal.Notify(c, syscall.SIGWINCH) }

// detachedProcAttr starts a child in its own session so it outlives us.
func detachedProcAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setsid: true} }
