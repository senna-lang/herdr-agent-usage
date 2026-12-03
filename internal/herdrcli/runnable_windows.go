//go:build windows

/**
 * Executable-bit test for the HERDR_BIN_PATH fallback, Windows flavour:
 * there is no execute bit, so a regular file with a program extension
 * (PATHEXT order) is runnable.
 */

package herdrcli

import (
	"os"
	"path/filepath"
	"strings"
)

// isRunnableFile reports whether path names an existing regular file whose
// extension Windows can execute.
func isRunnableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".exe", ".cmd", ".bat", ".com":
		return true
	}
	return false
}
