/**
 * Executable stand-in for the herdr CLI in usagebar tests. The shebang
 * script is the whole fake; on Windows it is wrapped in a batch file that
 * runs it through a POSIX shell, because CreateProcess cannot run scripts.
 */
package main

import (
	"path/filepath"
	"testing"
)

// writeFakeHerdr writes script as an executable named name in dir and
// returns its path. On Windows the script runs through sh via a .cmd
// wrapper; the test skips when no POSIX shell is around.
func writeFakeHerdr(t *testing.T, dir, name, script string) string {
	t.Helper()
	bin := filepath.Join(dir, name)
	if err := writeExecutableScript(t, bin, script); err != nil {
		t.Fatalf("write fake herdr %s: %v", name, err)
	}
	return bin
}
