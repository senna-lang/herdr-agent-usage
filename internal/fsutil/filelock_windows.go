//go:build windows

/**
 * Cross-platform file locking for plugin-owned state, one API with
 * per-platform primitives:
 *
 *   flock(2) on Unix (Linux and macOS), LockFileEx on Windows.
 *
 * Windows has no flock(2). LockFileEx locks a byte range on the handle
 * directly with the same owner semantics as flock across processes: the
 * lock lives on the HANDLE, one handle holds it once no matter how often it
 * is requested, the OS drops it when the handle closes (always at process
 * exit), and a second process's request fails or blocks while it is held.
 * The range covers the whole possible file, so like flock the lock belongs
 * to the open file, not to any byte of content. Lock files are empty and
 * never written, so no read or write is ever blocked in practice.
 */

package fsutil

import (
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	// wholeFileLow/High span the entire possible file, matching flock's
	// whole-file scope. LockFileEx rejects a zero-length range.
	wholeFileLow  uint32 = 0xFFFFFFFF
	wholeFileHigh uint32 = 0x7FFFFFFF
)

func lockFileEx(f *os.File, flags uint32) error {
	ol := new(windows.Overlapped)
	return windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, wholeFileLow, wholeFileHigh, ol)
}

// TryLockExclusive takes a non-blocking exclusive lock on the open file f.
// It reports whether the lock was taken. On any error the lock is not held.
func TryLockExclusive(f *os.File) bool {
	const flags = windows.LOCKFILE_EXCLUSIVE_LOCK | windows.LOCKFILE_FAIL_IMMEDIATELY
	return lockFileEx(f, flags) == nil
}

// LockExclusive blocks until it holds an exclusive lock on f, or fails.
func LockExclusive(f *os.File) error {
	return lockFileEx(f, windows.LOCKFILE_EXCLUSIVE_LOCK)
}

// UnlockExclusive releases a lock taken by TryLockExclusive or LockExclusive.
func UnlockExclusive(f *os.File) {
	ol := new(windows.Overlapped)
	_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, wholeFileLow, wholeFileHigh, ol)
}

// TouchMtime sets f's modification time to t through the open handle, so
// the update lands on the acquired inode even when its path was reclaimed.
func TouchMtime(f *os.File, t time.Time) {
	ft := windows.NsecToFiletime(t.UnixNano())
	_ = windows.SetFileTime(windows.Handle(f.Fd()), nil, nil, &ft)
}

// RemoveUnlinksNameNow removes path with POSIX semantics: the name goes at
// once even while other handles still hold the file open, matching what
// os.Remove does on Unix. Open handles keep reading the removed inode until
// they close. A plain os.Remove would fail on Windows while any handle (the
// lock holder's) is open.
func RemoveUnlinksNameNow(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.DELETE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	// FILE_DISPOSITION_INFO_EX flags: FILE_DISPOSITION_DELETE (0x1) plus
	// FILE_DISPOSITION_POSIX_SEMANTICS (0x2), so the name goes as soon as
	// this handle closes while other open handles keep reading the removed
	// inode (Win10 RS4+). The fallback keeps older Windows working when no
	// handle holds the file.
	var posix uint32 = 0x03
	if err := windows.SetFileInformationByHandle(h, windows.FileDispositionInfoEx, (*byte)(unsafe.Pointer(&posix)), uint32(unsafe.Sizeof(posix))); err != nil {
		return os.Remove(path)
	}
	return nil
}

// OpenPrivateExclusive creates path with PrivateFileMode, failing when it
// already exists. The handle shares delete, the flock-world rule a lock
// holder relies on: the lock path can be unlinked (POSIX semantics) while
// this handle stays open, and this handle keeps reading the removed inode.
func OpenPrivateExclusive(path string) (*os.File, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}
