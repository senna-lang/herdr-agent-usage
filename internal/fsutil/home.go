/**
 * Home-directory resolution for every path the plugin reads or writes.
 *
 * Go's os.UserHomeDir reads USERPROFILE on Windows and HOME on Unix. The
 * plugin's documented home is $HOME everywhere (herdr sets it for mods,
 * tests set it, Git Bash on Windows sets it), so HOME wins when present and
 * os.UserHomeDir is the fallback for hosts without it.
 */
package fsutil

import (
	"os"
)

// UserHomeDir returns the user's home directory: $HOME when set, otherwise
// whatever os.UserHomeDir resolves. An empty result is an error, matching
// os.UserHomeDir's contract.
func UserHomeDir() (string, error) {
	if v := os.Getenv("HOME"); v != "" {
		return v, nil
	}
	return os.UserHomeDir()
}
