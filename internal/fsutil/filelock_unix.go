//go:build unix

/**
 * Cross-platform file locking for plugin-owned state, one API with
 * per-platform primitives:
 *
 *   flock(2) on Unix (Linux and macOS), LockFileEx on Windows.
 *
 * Callers pass the *os.File so the lock follows a single open file
 * description (Unix) or a single handle (Windows); releasing is closing or
 * unlocking the same handle, so the kernel or OS drops the lock when the
 * holder exits — no staleness or reclaim logic anywhere.
 */

package fsutil

import (
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// TryLockExclusive takes a non-blocking exclusive lock on the open file f.
// It reports whether the lock was taken. On any error the lock is not held.
func TryLockExclusive(f *os.File) bool {
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return true
		}
		// A signal can interrupt flock; retry once it is not EWOULDBLOCK.
		if err != unix.EINTR {
			return false
		}
	}
}

// LockExclusive blocks until it holds an exclusive lock on f, or fails.
func LockExclusive(f *os.File) error {
	return unix.Flock(int(f.Fd()), unix.LOCK_EX)
}

// UnlockExclusive releases a lock taken by TryLockExclusive or LockExclusive.
func UnlockExclusive(f *os.File) {
	_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
}

// TouchMtime sets f's modification time to t through the open file, so the
// update lands on the acquired inode even when its path was reclaimed.
func TouchMtime(f *os.File, t time.Time) {
	tv := unix.NsecToTimeval(t.UnixNano())
	_ = unix.Futimes(int(f.Fd()), []unix.Timeval{tv, tv})
}

// RemoveUnlinksNameNow removes path. On Unix os.Remove already unlinks the
// name while other processes hold the file open; they keep reading the
// removed inode until they close.
func RemoveUnlinksNameNow(path string) error {
	return os.Remove(path)
}
