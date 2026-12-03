//go:build !windows

// Rename dispatch for atomic file replacement; on POSIX, os.Rename already
// replaces an open destination, so no retry is needed.
package fsutil

import "os"

func replaceRenaming(oldpath, newpath string) error {
	return os.Rename(oldpath, newpath)
}
