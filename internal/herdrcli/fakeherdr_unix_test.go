//go:build unix

/**
 * Executable stand-in for the herdr CLI in tests, Unix flavour: a shell
 * script with the execute bit set.
 */

package herdrcli

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFakeHerdrScript(t *testing.T, dir, script string) string {
	t.Helper()
	path := filepath.Join(dir, "herdr")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}
