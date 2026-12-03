//go:build unix

/**
 * Executable stand-in for the grok CLI in tests, Unix flavour: the shebang
 * script itself is the executable.
 */
package limits

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFakeGrokBin(t *testing.T, dir, script string) string {
	t.Helper()
	bin := filepath.Join(dir, "grok")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake grok: %v", err)
	}
	return bin
}
