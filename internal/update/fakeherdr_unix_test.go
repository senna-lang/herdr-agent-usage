//go:build unix

/**
 * Executable stand-in for the herdr CLI, Unix flavour: the shebang script is
 * the executable itself.
 */
package update

import "os"

func writeExecutableScript(t *testing.T, bin, script string) error {
	_ = t
	return os.WriteFile(bin, []byte(script), 0o755)
}
