//go:build windows

package fsutil

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// LockExclusive takes an exclusive lock on the first byte of f. With
// block=false it returns ErrLockBusy when another holder has it.
func LockExclusive(f *os.File, block bool) error {
	flags := uint32(windows.LOCKFILE_EXCLUSIVE_LOCK)
	if !block {
		flags |= windows.LOCKFILE_FAIL_IMMEDIATELY
	}
	ol := new(windows.Overlapped)
	err := windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, 1, 0, ol)
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING) {
		return ErrLockBusy
	}
	return err
}

// Unlock releases a lock taken with LockExclusive.
func Unlock(f *os.File) error {
	ol := new(windows.Overlapped)
	return windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, ol)
}

// TouchFile sets the access and modification time of the open file f.
func TouchFile(f *os.File, t time.Time) error {
	ft := windows.NsecToFiletime(t.UnixNano())
	return windows.SetFileTime(windows.Handle(f.Fd()), nil, &ft, &ft)
}

// OpenPrivateExclusive creates path, failing with an error wrapping
// os.ErrExist when it already exists. It is the primitive behind O_EXCL lock
// files. Unlike os.OpenFile it shares delete access, so the lock's path can be
// removed or reclaimed while a holder still has it open, as on Unix.
func OpenPrivateExclusive(path string) (*os.File, error) {
	// FILE_FLAG_OPEN_REPARSE_POINT keeps the final component from being followed,
	// matching O_EXCL. The descriptor is required; a nil attribute is not used.
	sa, err := protectedOwnerSecurityAttributes()
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return openPrivateWindowsFile(path, sa,
		windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		windows.CREATE_NEW,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT)
}

// OpenPrivateLock opens a persistent lock file. OPEN_ALWAYS applies the
// protected DACL only when the file is created; an existing file keeps its
// ACL and is not replaced. The handle is synchronous and does not share delete.
// A final-component reparse point, including a symbolic link, is rejected
// without following it.
func OpenPrivateLock(path string) (*os.File, error) {
	sa, err := protectedOwnerSecurityAttributes()
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	f, err := openPrivateWindowsFile(path, sa,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		windows.OPEN_ALWAYS,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT)
	if err != nil {
		return nil, err
	}
	var info windows.ByHandleFileInformation
	err = windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info)
	if err == nil && info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		err = os.ErrInvalid
	}
	if err != nil {
		_ = f.Close()
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return f, nil
}
