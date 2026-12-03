//go:build unix

/**
 * O_EXCL lock file creation, Unix flavour: os.OpenFile with O_CREATE|O_EXCL
 * is an atomic create-or-fail on every filesystem that matters here.
 */

package fsutil

import (
	"os"
)

// OpenPrivateExclusive creates path with PrivateFileMode, failing with an
// error wrapping os.ErrExist when it already exists. It is the primitive
// behind O_EXCL lock files, so every lock shares the same mode.
func OpenPrivateExclusive(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, PrivateFileMode)
}
