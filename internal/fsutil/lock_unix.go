//go:build !windows

package fsutil

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// LockExclusive takes an exclusive advisory lock on f. With block=false it
// returns ErrLockBusy when another holder has it.
func LockExclusive(f *os.File, block bool) error {
	how := unix.LOCK_EX
	if !block {
		how |= unix.LOCK_NB
	}
	err := unix.Flock(int(f.Fd()), how)
	if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EINTR) {
		return ErrLockBusy
	}
	return err
}

// Unlock releases a lock taken with LockExclusive.
func Unlock(f *os.File) error {
	return unix.Flock(int(f.Fd()), unix.LOCK_UN)
}

// TouchFile sets the access and modification time of the open file f.
func TouchFile(f *os.File, t time.Time) error {
	tv := unix.NsecToTimeval(t.UnixNano())
	return unix.Futimes(int(f.Fd()), []unix.Timeval{tv, tv})
}

// OpenPrivateExclusive creates path with PrivateFileMode, failing with an
// error wrapping os.ErrExist when it already exists. It is the primitive
// behind O_EXCL lock files, so every lock shares the same mode.
func OpenPrivateExclusive(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, PrivateFileMode)
}

// OpenPrivateLock opens a persistent lock file, creating it owner-only when
// it is missing. An existing file is never truncated or replaced, and a
// symbolic link in the final path component is not followed.
func OpenPrivateLock(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW, PrivateFileMode)
}
