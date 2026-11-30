/**
 * Tests for ContextWindowFor / models.json resolution.
 */
package opencode

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestContextWindowFor(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	if err := os.WriteFile(path, []byte(`{
		"opencode-go": {
			"models": {
				"minimax-m3": { "limit": { "context": 1000000, "output": 131072 } }
			}
		}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENCODE_MODELS_PATH", path)
	ClearModelsCatalogCache()
	t.Cleanup(ClearModelsCatalogCache)

	p, m := "opencode-go", "minimax-m3"
	got := ContextWindowFor(&p, &m)
	if got == nil || *got != 1_000_000 {
		t.Fatalf("got %#v", got)
	}
	nope := "nope"
	if ContextWindowFor(&p, &nope) != nil {
		t.Fatal("expected nil for unknown model")
	}
	if ContextWindowFor(nil, &m) != nil {
		t.Fatal("expected nil for nil provider")
	}
	if ResolveModelsJSONPath() != path {
		t.Fatalf("path = %q", ResolveModelsJSONPath())
	}
}

func writeModelsCatalog(t *testing.T, path, name string, context int, mtime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"opencode-go": {"name": %q, "models": {"minimax-m3": {"limit": {"context": %d}}, "zero": {"limit": {"context": 0}}}}}`, name, context)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func TestModelsCatalogRefreshAcrossCachePaths(t *testing.T) {
	home := t.TempDir()
	xdg := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", xdg)
	t.Setenv("OPENCODE_MODELS_PATH", "")
	ClearModelsCatalogCache()
	t.Cleanup(ClearModelsCatalogCache)

	homePath := filepath.Join(home, ".cache", "opencode", "models.json")
	xdgPath := filepath.Join(xdg, "opencode", "models.json")
	mtime := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	writeModelsCatalog(t, homePath, "HOME Name", 200_000, mtime)
	writeModelsCatalog(t, xdgPath, "XDG Name", 300_000, mtime)

	p, m, zero := "opencode-go", "minimax-m3", "zero"
	check := func(wantName string, wantWindow int) {
		t.Helper()
		if got := ProviderDisplayName(p); got != wantName {
			t.Fatalf("name = %q, want %q", got, wantName)
		}
		got := ContextWindowFor(&p, &m)
		if got == nil || *got != wantWindow {
			t.Fatalf("window = %#v, want %d", got, wantWindow)
		}
		if ContextWindowFor(&p, &zero) != nil {
			t.Fatal("expected nil for zero context")
		}
		if got := ProviderDisplayName("missing"); got != "" {
			t.Fatalf("absent provider name = %q", got)
		}
	}

	check("XDG Name", 300_000)

	// Emptying XDG_CACHE_HOME falls back to HOME; the identical mtime must not reuse the XDG entry.
	t.Setenv("XDG_CACHE_HOME", "")
	check("HOME Name", 200_000)

	writeModelsCatalog(t, homePath, "Refreshed Name", 400_000, mtime.Add(time.Hour))
	check("Refreshed Name", 400_000)
}
