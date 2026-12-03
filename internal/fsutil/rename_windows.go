// Windows rename for atomic file replacement.
//
// POSIX renames a file onto an open destination regardless of who holds a
// handle. Win32 cannot: a rename fails while any handle has the destination
// open without FILE_SHARE_DELETE, and the plain MoveFileEx underneath
// os.Rename replaces via delete-then-rename, a window in which concurrent
// readers fail to open the name at all.
//
// NtSetInformationFile(FileRenameInformation) with POSIX semantics performs
// the swap atomically: no window for readers, and handles that already hold
// the old inode keep reading it. When the destination is held open without
// delete sharing the swap is refused cleanly (no namespace change), so a
// bounded retry rides out the transient readers this plugin's own poll loops
// produce (read-then-close). Win10 RS1+ required, matching
// RemoveUnlinksNameNow in filelock_windows.go; older Windows falls back to
// os.Rename and accepts its limits.
package fsutil

import (
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// renameRetryDelay spaces out refused-swap retries; the total wait is
// capped by renameRetryBudget.
const (
	renameRetryDelay  = 500 * time.Microsecond
	renameRetryBudget = 2 * time.Second
)

// statusAccessDenied is STATUS_ACCESS_DENIED, what a POSIX swap is refused
// with while another handle holds the destination without delete sharing.
const statusAccessDenied = windows.STATUS_ACCESS_DENIED

// fileRenameInformation is FILE_RENAME_INFORMATION. Its first ULONG is a
// union: the legacy BOOLEAN ReplaceIfExists overlaid with the Win10
// FILE_RENAME_* flags. The flags go there; the name bytes follow the struct
// in the same buffer, no NUL terminator, length in bytes.
type fileRenameInformation struct {
	Flags          uint32
	RootDirectory  windows.Handle
	FileNameLength uint32
	FileName       [1]uint16
}

// replaceRenaming renames oldpath onto newpath, atomically where the kernel
// supports it. newpath must live in the same directory as oldpath (the
// callers rename a temp file onto its destination).
func replaceRenaming(oldpath, newpath string) error {
	dir16, err := windows.UTF16PtrFromString(filepath.Dir(oldpath))
	if err != nil {
		return err
	}
	root, err := windows.CreateFile(dir16, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(root)

	name, err := windows.UTF16FromString(filepath.Base(newpath))
	if err != nil {
		return err
	}
	nameLen := uint32((len(name) - 1) * 2) // without the NUL terminator
	buf := make([]byte, unsafe.Sizeof(fileRenameInformation{})+uintptr(nameLen)-2)
	info := (*fileRenameInformation)(unsafe.Pointer(&buf[0]))
	info.Flags = windows.FILE_RENAME_REPLACE_IF_EXISTS | windows.FILE_RENAME_POSIX_SEMANTICS
	info.RootDirectory = root
	info.FileNameLength = nameLen
	copy((*[1 << 16]uint16)(unsafe.Pointer(&info.FileName))[:nameLen/2:nameLen/2], name[:nameLen/2])

	deadline := time.Now().Add(renameRetryBudget)
	for {
		err := renameViaNT(oldpath, &buf[0], uint32(len(buf)))
		if err == nil {
			return nil
		}
		// Retry only a refused swap (destination momentarily held by a
		// transient reader): the refusal leaves the namespace untouched.
		if err != statusAccessDenied || time.Now().After(deadline) {
			// Kernel without POSIX-rename support, or a persistent holder:
			// fall back to the plain rename and let its error speak.
			return os.Rename(oldpath, newpath)
		}
		time.Sleep(renameRetryDelay)
	}
}

// renameViaNT opens path with delete access and performs the POSIX-style
// rename encoded in buf via NtSetInformationFile.
func renameViaNT(path string, buf *byte, size uint32) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.DELETE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	var iosb windows.IO_STATUS_BLOCK
	return windows.NtSetInformationFile(h, &iosb, buf, size, windows.FileRenameInformation)
}
