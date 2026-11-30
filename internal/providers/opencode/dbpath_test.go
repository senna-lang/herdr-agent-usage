/**
 * Tests for ResolveOpenCodeDBPath override precedence.
 */
package opencode

import (
	"os"
	"path/filepath"
	"testing"
)

func writeDBFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestResolveOpenCodeDBPath_Precedence(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	xdg := filepath.Join(root, "xdg")
	dataDir := filepath.Join(root, "explicit")
	explicitDB := filepath.Join(root, "explicit-file.db")
	homeDB := filepath.Join(home, ".local", "share", "opencode", "opencode.db")
	xdgDB := filepath.Join(xdg, "opencode", "opencode.db")
	dataDB := filepath.Join(dataDir, "opencode.db")
	writeDBFile(t, homeDB, "home")
	writeDBFile(t, xdgDB, "xdg")
	writeDBFile(t, dataDB, "data")
	writeDBFile(t, explicitDB, "explicit")

	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", xdg)
	t.Setenv("OPENCODE_DATA_DIR", dataDir)
	t.Setenv("OPENCODE_DB", "")

	if got := ResolveOpenCodeDBPath(); got != dataDB {
		t.Fatalf("OPENCODE_DATA_DIR over XDG: got %q want %q", got, dataDB)
	}

	t.Setenv("OPENCODE_DB", explicitDB)
	if got := ResolveOpenCodeDBPath(); got != explicitDB {
		t.Fatalf("OPENCODE_DB over OPENCODE_DATA_DIR: got %q want %q", got, explicitDB)
	}
	t.Setenv("OPENCODE_DB", "")

	t.Setenv("OPENCODE_DATA_DIR", "")
	if got := ResolveOpenCodeDBPath(); got != xdgDB {
		t.Fatalf("XDG over HOME: got %q want %q", got, xdgDB)
	}

	t.Setenv("XDG_DATA_HOME", "")
	if got := ResolveOpenCodeDBPath(); got != homeDB {
		t.Fatalf("HOME fallback: got %q want %q", got, homeDB)
	}
}

func TestResolveOpenCodeDBPath_DirectoryInDataDirDoesNotFallThrough(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	xdg := filepath.Join(root, "xdg")
	dataDir := filepath.Join(root, "explicit")
	writeDBFile(t, filepath.Join(xdg, "opencode", "opencode.db"), "xdg")
	if err := os.MkdirAll(filepath.Join(dataDir, "opencode.db"), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", xdg)
	t.Setenv("OPENCODE_DATA_DIR", dataDir)
	t.Setenv("OPENCODE_DB", "")

	if got := ResolveOpenCodeDBPath(); got != "" {
		t.Fatalf("directory in explicit data dir fell through to %q", got)
	}
}
