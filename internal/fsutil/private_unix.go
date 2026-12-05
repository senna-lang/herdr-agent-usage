//go:build !windows

// Unix owner-only constructors. Modes are applied by the process umask path
// that os.MkdirAll and os.CreateTemp already implement; this file does not
// add a second permission policy.
package fsutil

import "os"

func mkdirAllPrivate(dir string) error {
	return os.MkdirAll(dir, PrivateDirMode)
}

func createPrivateTemp(dir, pattern string) (*os.File, error) {
	return os.CreateTemp(dir, pattern)
}
