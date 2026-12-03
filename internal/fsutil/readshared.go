/**
 * Shared-read helpers: reads of files that a concurrent writer replaces by
 * rename. On POSIX the rename is invisible to readers. On Windows even the
 * POSIX-style swap (see rename_windows.go) races a concurrent open of the
 * name with a momentary sharing violation; a polling reader must treat that
 * as transient and retry briefly rather than surface it as a failure.
 */
package fsutil

import (
	"errors"
	"os"
	"syscall"
	"time"
)

const (
	readRetryDelay  = 500 * time.Microsecond
	readRetryBudget = 2 * time.Second
)

// ReadFileShared reads path, retrying while the open collides with a
// concurrent rename replacing the name. Every other error is returned
// unchanged.
func ReadFileShared(path string) ([]byte, error) {
	deadline := time.Now().Add(readRetryBudget)
	for {
		data, err := os.ReadFile(path)
		if err == nil {
			return data, nil
		}
		if !isSharingViolation(err) || time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(readRetryDelay)
	}
}

// isSharingViolation reports whether err is (or wraps) the sharing violation
// Windows returns when an open races a rename of the same name.
func isSharingViolation(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	return errno == syscall.Errno(32) || errno == syscall.Errno(5)
}
