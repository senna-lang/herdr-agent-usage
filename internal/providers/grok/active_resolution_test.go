/**
 * Tests for Grok active-session resolution through the package entry points:
 * weak cwd matches, live binds whose signals are not written yet, bound IDs
 * queried from another cwd, the default GROK_HOME lookup, and explicit-store
 * usage that must never fall back to the ambient store.
 */
package grok

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
)

// arFixedMtime keeps historical ordering deterministic across runs.
var arFixedMtime = time.Date(2026, 7, 15, 0, 0, 0, 0, time.UTC)

// arElsewhereCwd is a cwd whose basename shares nothing with testCwd.
const arElsewhereCwd = "/Users/example/elsewhere"

// arWriteRawSignals writes body verbatim as sessionID's signals.json under the
// cwd group, so a test can plant malformed or unrelated snapshots.
func arWriteRawSignals(t *testing.T, home, cwd, sessionID, body string) {
	t.Helper()
	dir := filepath.Join(home, "sessions", encodeCwd(cwd), sessionID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "signals.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// arSetAmbientGrokHome points GROK_HOME at a store holding sessionID with usage
// that differs from every explicit-store fixture, so a fallback to the ambient
// profile would surface as a foreign count.
func arSetAmbientGrokHome(t *testing.T, sessionID string) {
	t.Helper()
	ambient := t.TempDir()
	t.Setenv("GROK_HOME", ambient)
	writeSession(t, ambient, sessionID, signals(111), arFixedMtime)
}

// arRequireUsage fails unless got is non-nil with the exact token count and window.
func arRequireUsage(t *testing.T, got *core.ContextUsage, wantTokens, wantWindow int) {
	t.Helper()
	if got == nil {
		t.Fatalf("usage nil, want %d tokens", wantTokens)
	}
	if got.ContextTokens != wantTokens {
		t.Fatalf("ContextTokens = %d, want %d", got.ContextTokens, wantTokens)
	}
	if got.WindowTokens == nil {
		t.Fatalf("WindowTokens nil, want %d", wantWindow)
	}
	if *got.WindowTokens != wantWindow {
		t.Fatalf("WindowTokens = %d, want %d", *got.WindowTokens, wantWindow)
	}
}

// With no exact cwd match, an active entry under another parent that shares
// the basename is the only live candidate, so its unique ID is returned.
func TestActiveResolution_FindActiveSessionIDWeakBasenameMatch(t *testing.T) {
	home := withTempGrokHome(t)
	writeActiveSessions(t, home, []map[string]any{
		{"session_id": "weak-id", "cwd": "/Users/example/workspace/project", "opened_at": "2026-07-15T10:00:00Z"},
		{"session_id": "unrelated-id", "cwd": "/Users/example/other", "opened_at": "2026-07-15T11:00:00Z"},
	})
	cwd := testCwd
	if got := FindActiveSessionID(&cwd); got != "weak-id" {
		t.Fatalf("got %q, want weak basename match %q", got, "weak-id")
	}
}

// A live bind whose signals.json is not written yet has nothing to read, so
// resolution uses the newest valid historical snapshot under the requested cwd.
func TestActiveResolution_LiveBindWithoutSignalsUsesHistorical(t *testing.T) {
	home := withTempGrokHome(t)
	historical := writeSession(t, home, "hist-id", signals(4200), arFixedMtime)
	// The live session's directory exists, but its signals.json is not written yet.
	pending := filepath.Join(home, "sessions", encodeCwd(testCwd), "live-pending")
	if err := os.MkdirAll(pending, 0o755); err != nil {
		t.Fatal(err)
	}
	writeActiveSessions(t, home, []map[string]any{
		{"session_id": "live-pending", "cwd": testCwd, "opened_at": "2026-07-15T10:00:00Z"},
	})
	cwd := testCwd
	bound := "live-pending"
	if got := ResolveSignalsPath(&bound, &cwd); got != historical {
		t.Fatalf("got %q want historical %q", got, historical)
	}
}

// A bound ID whose pane reports a different cwd still resolves to the snapshot
// recorded under the group where that session was written.
func TestActiveResolution_BoundIDFoundAcrossCwd(t *testing.T) {
	home := withTempGrokHome(t)
	recorded := writeSession(t, home, "bound-id", signals(9100), arFixedMtime)
	bound := "bound-id"
	cwd := arElsewhereCwd
	if got := ResolveSignalsPath(&bound, &cwd); got != recorded {
		t.Fatalf("got %q want %q", got, recorded)
	}
}

// With GROK_HOME unset, the store is $HOME/.grok. The public usage entry point
// must read it and return the snapshot's exact count and window.
func TestActiveResolution_DefaultHomeUsageWithoutGrokHome(t *testing.T) {
	userHome := t.TempDir()
	t.Setenv("HOME", userHome)
	t.Setenv("GROK_HOME", "")
	sessionID := "home-id"
	writeSession(t, filepath.Join(userHome, ".grok"), sessionID, signals(12345), arFixedMtime)
	cwd := testCwd
	arRequireUsage(t, ResolveUsageForGrok(&sessionID, &cwd), 12345, 500_000)
}

// ResolveUsageForGrokIn reads only its configured store: the explicit copy's
// count and window win over the ambient GROK_HOME copy of the same session.
func TestActiveResolution_UsageInReadsOnlyExplicitStore(t *testing.T) {
	sessionID := "shared-id"
	arSetAmbientGrokHome(t, sessionID)
	explicit := t.TempDir()
	writeSession(t, explicit, sessionID, map[string]any{"contextTokensUsed": 4321, "contextWindowTokens": 200_000}, arFixedMtime)
	cwd := testCwd
	arRequireUsage(t, ResolveUsageForGrokIn(explicit, &sessionID, &cwd), 4321, 200_000)
}

// A session absent from the explicit store must not be filled from the ambient
// store, even though GROK_HOME holds it under the same cwd.
func TestActiveResolution_UsageInMissingSessionNoAmbientFallback(t *testing.T) {
	sessionID := "shared-id"
	arSetAmbientGrokHome(t, sessionID)
	explicit := t.TempDir()
	// The explicit store only has a session for an unrelated project.
	arWriteRawSignals(t, explicit, "/Users/example/other-app", "unrelated-id", `{"contextTokensUsed":77,"contextWindowTokens":100}`)
	cwd := testCwd
	if got := ResolveUsageForGrokIn(explicit, &sessionID, &cwd); got != nil {
		t.Fatalf("got %+v, want nil without ambient fallback", got)
	}
}

// An explicit store with no sessions yields nil rather than the ambient copy.
func TestActiveResolution_UsageInEmptyStoreNoAmbientFallback(t *testing.T) {
	sessionID := "shared-id"
	arSetAmbientGrokHome(t, sessionID)
	explicit := t.TempDir()
	cwd := testCwd
	if got := ResolveUsageForGrokIn(explicit, &sessionID, &cwd); got != nil {
		t.Fatalf("got %+v, want nil for empty explicit store", got)
	}
}

// Malformed signals in the explicit store yield nil and do not fall back to the
// ambient store's valid copy of the same session.
func TestActiveResolution_UsageInMalformedSignalsNoAmbientFallback(t *testing.T) {
	sessionID := "shared-id"
	arSetAmbientGrokHome(t, sessionID)
	explicit := t.TempDir()
	arWriteRawSignals(t, explicit, testCwd, sessionID, `{"contextTokensUsed":`)
	cwd := testCwd
	if got := ResolveUsageForGrokIn(explicit, &sessionID, &cwd); got != nil {
		t.Fatalf("got %+v, want nil for malformed explicit signals", got)
	}
}
