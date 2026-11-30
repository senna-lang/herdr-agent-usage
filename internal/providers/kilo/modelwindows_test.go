/**
 * Tests for Kilo's model catalog cache and context-window lookup.
 *
 * The catalog is cached per (path, mtime). Both halves of that key matter: a
 * different file at the same mtime must not reuse the previous parse, and a
 * rewritten file at the same path must be reparsed once its mtime moves. A
 * model with no positive context limit is unknown, never a zero-token window.
 */
package kilo

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const (
	catalogProviderID = "synthetic-provider"
	catalogModelID    = "synthetic-model"
)

func writeCatalogFixture(t *testing.T, path, providerName string, contextLimit int, mtime time.Time) {
	t.Helper()
	body := fmt.Sprintf(`{%q: {"name": %q, "models": {%q: {"limit": {"context": %d}}}}}`,
		catalogProviderID, providerName, catalogModelID, contextLimit)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func expectCatalog(t *testing.T, wantName string, wantContext int) {
	t.Helper()
	if got := ProviderDisplayName(catalogProviderID); got != wantName {
		t.Fatalf("ProviderDisplayName = %q, want %q", got, wantName)
	}
	got := ContextWindowFor(catalogProviderID, catalogModelID)
	if got == nil {
		t.Fatalf("ContextWindowFor = nil, want %d", wantContext)
	}
	if *got != wantContext {
		t.Fatalf("ContextWindowFor = %d, want %d", *got, wantContext)
	}
}

func TestModelsCatalogCache_KeyedByPathAndMtime(t *testing.T) {
	ClearModelsCatalogCache()
	t.Cleanup(ClearModelsCatalogCache)

	dir := t.TempDir()
	first := filepath.Join(dir, "first-models.json")
	second := filepath.Join(dir, "second-models.json")
	sameMtime := time.Unix(1_800_000_000, 0)

	writeCatalogFixture(t, first, "First", 1000, sameMtime)
	writeCatalogFixture(t, second, "Second", 2000, sameMtime)

	t.Setenv("KILO_MODELS_PATH", first)
	expectCatalog(t, "First", 1000)

	// Same mtime, different path: the warm entry for First must not be reused.
	t.Setenv("KILO_MODELS_PATH", second)
	expectCatalog(t, "Second", 2000)

	// Same path, new mtime and contents: the catalog must be reparsed.
	writeCatalogFixture(t, second, "Third", 3000, sameMtime.Add(time.Hour))
	expectCatalog(t, "Third", 3000)
}

func TestContextWindowFor_ZeroContextIsUnknown(t *testing.T) {
	ClearModelsCatalogCache()
	t.Cleanup(ClearModelsCatalogCache)

	path := filepath.Join(t.TempDir(), "models.json")
	body := fmt.Sprintf(
		`{%q: {"name": "Zero Fixture", "models": {"zero-window": {"limit": {"context": 0}}, "sized-window": {"limit": {"context": %d}}}}}`,
		catalogProviderID, 4096)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KILO_MODELS_PATH", path)

	if got := ContextWindowFor(catalogProviderID, "zero-window"); got != nil {
		t.Fatalf("zero context limit resolved to %d, want nil (unknown)", *got)
	}
	got := ContextWindowFor(catalogProviderID, "sized-window")
	if got == nil {
		t.Fatal("positive context limit resolved to nil, want 4096")
	}
	if *got != 4096 {
		t.Fatalf("ContextWindowFor = %d, want 4096", *got)
	}
}
