/**
 * Historical session lookup in findsession.go: group selection across encoded
 * cwd spellings, newest-copy selection for a shared session ID, and exact-over-
 * weak precedence. Synthetic fixtures live in a temporary GROK_HOME with fixed
 * mtimes.
 */
package grok

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

const histCwd = "/Users/example/project"
const histCwdTrailing = "/Users/example/project/"
const histCwdDotted = "/Users/example/./project"
const histCwdDotEnd = "/Users/example/project/."
const histCwdDoubleSlash = "/Users/example//project"
const histCwdOtherParent = "/Users/other/project"
const histCwdVolumes = "/Volumes/work/project"

func histAt(hour int) time.Time {
	return time.Date(2026, 7, 10, hour, 0, 0, 0, time.UTC)
}

// histWriteSession writes sessions/<group>/<sessionID>/signals.json with a
// fixed mtime. group is already url-encoded so malformed names can be written.
func histWriteSession(t *testing.T, home, group, sessionID string, mtime time.Time) string {
	t.Helper()
	dir := filepath.Join(home, "sessions", group, sessionID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "signals.json")
	if err := os.WriteFile(path, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	return path
}

func histExpect(t *testing.T, cwd, wantID, wantPath string) {
	t.Helper()
	if got := FindLatestSessionIDUnderCwd(&cwd); got != wantID {
		t.Errorf("FindLatestSessionIDUnderCwd(%q) = %q, want %q", cwd, got, wantID)
	}
	if got := ResolveSignalsPath(nil, &cwd); got != wantPath {
		t.Errorf("ResolveSignalsPath(nil, %q) = %q, want %q", cwd, got, wantPath)
	}
}

func TestHistoryResolution_DirectNewestBeatsOlderAndWeak(t *testing.T) {
	t.Run("newest direct id is lexically first", func(t *testing.T) {
		home := withTempGrokHome(t)
		direct := encodeCwd(histCwd)
		path := histWriteSession(t, home, direct, "a", histAt(3))
		histWriteSession(t, home, direct, "z", histAt(1))
		histWriteSession(t, home, encodeCwd(histCwdVolumes), "w", histAt(5))
		histExpect(t, histCwd, "a", path)
	})
	t.Run("newest direct id is lexically last", func(t *testing.T) {
		home := withTempGrokHome(t)
		direct := encodeCwd(histCwd)
		histWriteSession(t, home, direct, "a", histAt(1))
		path := histWriteSession(t, home, direct, "z", histAt(3))
		histWriteSession(t, home, encodeCwd(histCwdVolumes), "w", histAt(5))
		histExpect(t, histCwd, "z", path)
	})
}

func TestHistoryResolution_NoDirectGroupNewestAcrossAlternateSpellings(t *testing.T) {
	home := withTempGrokHome(t)
	path := histWriteSession(t, home, encodeCwd(histCwdDotted), "d-new", histAt(6))
	histWriteSession(t, home, encodeCwd(histCwdTrailing), "t-old", histAt(2))
	histWriteSession(t, home, encodeCwd(histCwdTrailing), "t-mid", histAt(4))
	histWriteSession(t, home, encodeCwd(histCwdDotEnd), "e-mid", histAt(3))
	histExpect(t, histCwd, "d-new", path)
	histExpect(t, histCwdDoubleSlash, "d-new", path)
}

func TestHistoryResolution_EmptyAndMalformedGroupsDoNotBlankLookup(t *testing.T) {
	home := withTempGrokHome(t)
	if err := os.MkdirAll(filepath.Join(home, "sessions", encodeCwd(histCwdDotEnd)), 0o755); err != nil {
		t.Fatal(err)
	}
	histWriteSession(t, home, "%zz", "bad", histAt(9))
	path := histWriteSession(t, home, encodeCwd(histCwdTrailing), "ok", histAt(2))
	histWriteSession(t, home, encodeCwd(histCwdVolumes), "weak", histAt(8))
	histExpect(t, histCwd, "ok", path)
}

func TestHistoryResolution_ExactGroupBeatsNewerWeakGroup(t *testing.T) {
	home := withTempGrokHome(t)
	path := histWriteSession(t, home, encodeCwd(histCwdTrailing), "e", histAt(2))
	histWriteSession(t, home, encodeCwd(histCwdVolumes), "w", histAt(9))
	histExpect(t, histCwd, "e", path)
}

func TestHistoryResolution_SharedIDAcrossExactGroupsSelectsNewestCopy(t *testing.T) {
	t.Run("newest copy in lexically later group", func(t *testing.T) {
		home := withTempGrokHome(t)
		histWriteSession(t, home, encodeCwd(histCwdDotted), "shared", histAt(2))
		path := histWriteSession(t, home, encodeCwd(histCwdTrailing), "shared", histAt(5))
		histExpect(t, histCwd, "shared", path)
	})
	t.Run("newest copy in lexically earlier group", func(t *testing.T) {
		home := withTempGrokHome(t)
		path := histWriteSession(t, home, encodeCwd(histCwdDotted), "shared", histAt(5))
		histWriteSession(t, home, encodeCwd(histCwdTrailing), "shared", histAt(2))
		histExpect(t, histCwd, "shared", path)
	})
}

func TestResolveSignalsPath_BoundIDPrefersCopyInPaneDirectory(t *testing.T) {
	home := withTempGrokHome(t)
	id, cwd := "shared", histCwd
	histWriteSession(t, home, encodeCwd(histCwdDotted), id, histAt(5))
	want := histWriteSession(t, home, encodeCwd(cwd), id, histAt(2))
	if got := ResolveSignalsPath(&id, &cwd); got != want {
		t.Fatalf("bound signals path = %q, want pane's own copy %q", got, want)
	}
}

func TestHistoryResolution_SharedIDAcrossWeakGroupsSelectsNewestCopy(t *testing.T) {
	t.Run("newest copy in lexically later group", func(t *testing.T) {
		home := withTempGrokHome(t)
		histWriteSession(t, home, encodeCwd(histCwdOtherParent), "shared", histAt(2))
		path := histWriteSession(t, home, encodeCwd(histCwdVolumes), "shared", histAt(5))
		histExpect(t, histCwd, "shared", path)
	})
	t.Run("newest copy in lexically earlier group", func(t *testing.T) {
		home := withTempGrokHome(t)
		path := histWriteSession(t, home, encodeCwd(histCwdOtherParent), "shared", histAt(5))
		histWriteSession(t, home, encodeCwd(histCwdVolumes), "shared", histAt(2))
		histExpect(t, histCwd, "shared", path)
	})
}

func TestHistoryResolution_WeakOnlyNewestSameBasenameWins(t *testing.T) {
	home := withTempGrokHome(t)
	path := histWriteSession(t, home, encodeCwd(histCwdOtherParent), "w-new", histAt(6))
	histWriteSession(t, home, encodeCwd(histCwdVolumes), "w-old", histAt(4))
	histExpect(t, histCwd, "w-new", path)
}

func TestHistoryResolution_ExactCopyBeatsNewerWeakCopyOfSameID(t *testing.T) {
	home := withTempGrokHome(t)
	path := histWriteSession(t, home, encodeCwd(histCwdTrailing), "shared", histAt(2))
	histWriteSession(t, home, encodeCwd(histCwdVolumes), "shared", histAt(9))
	histExpect(t, histCwd, "shared", path)
}

func TestHistoryResolution_SymlinkSpellingResolvesToRealGroup(t *testing.T) {
	home := withTempGrokHome(t)
	base := t.TempDir()
	realCwd := filepath.Join(base, "real", "project")
	if err := os.MkdirAll(realCwd, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "real"), filepath.Join(base, "link")); err != nil {
		// Creating symlinks on Windows needs a developer-mode privilege
		// the test runner may not hold; the resolution itself is covered
		// wherever symlinks exist.
		if runtime.GOOS == "windows" {
			t.Skipf("cannot create symlink: %v", err)
		}
		t.Fatal(err)
	}
	linkCwd := filepath.Join(base, "link", "project")
	path := histWriteSession(t, home, encodeCwd(realCwd), "real-s", histAt(2))
	histWriteSession(t, home, encodeCwd(histCwdVolumes), "weak-s", histAt(9))
	histExpect(t, linkCwd, "real-s", path)
}

func TestHistoryResolution_NoStoreOrUnknownCwdIsEmpty(t *testing.T) {
	t.Run("no sessions directory", func(t *testing.T) {
		withTempGrokHome(t)
		histExpect(t, histCwd, "", "")
	})
	t.Run("unrelated project only", func(t *testing.T) {
		home := withTempGrokHome(t)
		histWriteSession(t, home, encodeCwd("/Users/other/app"), "app-1", histAt(5))
		histExpect(t, "/Users/example/ghost", "", "")
	})
}
