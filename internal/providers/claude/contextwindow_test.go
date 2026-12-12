package claude

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
)

const secondContextWindowSessionID = "22222222-3333-4444-8555-666666666666"

func contextWindowTestObservation(t *testing.T, sessionID string, window int) ContextWindowObservation {
	t.Helper()
	data := fmt.Appendf(nil, `{"session_id":%q,"context_window":{"context_window_size":%d}}`, sessionID, window)
	observation, ok := ParseContextWindowObservation(data)
	if !ok {
		t.Fatalf("parse observation for valid session %s and window %d", sessionID, window)
	}
	return observation
}

func recordTestContextWindow(t *testing.T, profile ClaudeProfile, configDir, sessionID string, window int, atMs int64) {
	t.Helper()
	if err := profile.WriteContextWindowObservation(configDir, contextWindowTestObservation(t, sessionID, window), atMs); err != nil {
		t.Fatal(err)
	}
}

func writeContextWindowTranscript(t *testing.T, root, sessionID string) string {
	t.Helper()
	path := writeSessionFile(t, root, "-home-user-proj", sessionID)
	if err := os.WriteFile(path, []byte(assistantLine(false, "claude-sonnet-5", nil)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func assertContextWindow(t *testing.T, usage *core.ContextUsage, want int) {
	t.Helper()
	if usage == nil || usage.WindowTokens == nil {
		t.Fatalf("context window missing, want %d", want)
	}
	if got := *usage.WindowTokens; got != want {
		t.Fatalf("context window = %d, want %d", got, want)
	}
}

func TestParseContextWindowObservationRejectsInvalidInput(t *testing.T) {
	for _, field := range []string{
		`"context_window":{}`,
		`"context_window":{"context_window_size":null}`,
		`"context_window":{"context_window_size":0}`,
		`"context_window":{"context_window_size":-1}`,
		`"context_window":{"context_window_size":200000.5}`,
		`"context_window":{"context_window_size":"200000"}`,
		`"context_window":{"context_window_size":`,
	} {
		data := fmt.Appendf(nil, `{"session_id":%q,%s}`, providerTestSessionID, field)
		if _, ok := ParseContextWindowObservation(data); ok {
			t.Errorf("accepted unusable payload: %s", data)
		}
	}
	if _, ok := ParseContextWindowObservation([]byte(`{"session_id":"not-a-uuid","context_window":{"context_window_size":200000}}`)); ok {
		t.Error("accepted a non-UUID session")
	}
}

func TestContextWindowFallbackAndPruning(t *testing.T) {
	const fallback = 1_000_000
	const observed = 200_000
	const dayMs = int64(24 * time.Hour / time.Millisecond)
	root := filepath.Join(t.TempDir(), "projects")
	path := writeContextWindowTranscript(t, root, providerTestSessionID)
	profile := ClaudeProfile{ProjectsRoot: root}
	resolve := func() *core.ContextUsage {
		return toContextUsage(ResolveUsageForSessionIn(root, providerTestSessionID))
	}

	assertContextWindow(t, resolve(), fallback)
	cutoff := time.Now().Add(-time.Hour).UnixMilli()
	recordTestContextWindow(t, profile, "", providerTestSessionID, observed, cutoff-dayMs)
	if got := contextWindowForTranscript(path, cutoff-1); got != observed {
		t.Fatalf("one millisecond before expiry: window = %d, want %d", got, observed)
	}
	if got := contextWindowForTranscript(path, cutoff); got != 0 {
		t.Fatalf("at expiry: observed window = %d, want no observation", got)
	}
	assertContextWindow(t, resolve(), fallback)

	recordTestContextWindow(t, profile, "", secondContextWindowSessionID, observed, cutoff)
	if got := contextWindowForTranscript(path, cutoff-1); got != 0 {
		t.Fatalf("expired entry was not pruned by a write for another session: %d", got)
	}

	// Even a decodable first entry must not be used from partially corrupt state.
	cache := filepath.Join(filepath.Dir(root), "herdr-usagebar", "claude-context-windows-projects.json")
	corrupt := fmt.Appendf(nil, `{
		%q:{"window_tokens":200000,"observed_at_ms":%d},
		%q:{"window_tokens":"bad","observed_at_ms":%d}
	}`, providerTestSessionID, cutoff, secondContextWindowSessionID, cutoff)
	if err := os.WriteFile(cache, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	assertContextWindow(t, resolve(), fallback)
	recordTestContextWindow(t, profile, "", providerTestSessionID, observed, cutoff)
	assertContextWindow(t, resolve(), observed)
}

func TestContextWindowSymlinkedProjectsRoot(t *testing.T) {
	const observed = 200_000
	const normalWindow = 500_000
	sessionID := providerTestSessionID
	observedAt := time.Now().Add(-time.Hour).UnixMilli()

	linkDir := func(t *testing.T, target, link string) {
		t.Helper()
		if err := os.Symlink(target, link); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("directory symlink unavailable: %v", err)
			}
			t.Fatal(err)
		}
	}
	check := func(t *testing.T, name, root string, want int) {
		t.Run(name, func(t *testing.T) {
			assertContextWindow(t, toContextUsage(ResolveUsageForSessionIn(root, sessionID)), want)
		})
	}

	t.Run("linked_projects_root", func(t *testing.T) {
		config := t.TempDir()
		normalRoot := filepath.Join(config, "projects")
		configuredRoot := filepath.Join(config, "linked-projects")
		physicalRoot := filepath.Join(t.TempDir(), "projects")
		writeContextWindowTranscript(t, normalRoot, sessionID)
		writeContextWindowTranscript(t, physicalRoot, sessionID)
		linkDir(t, physicalRoot, configuredRoot)

		recordTestContextWindow(t, ClaudeProfile{ProjectsRoot: normalRoot}, "", sessionID, normalWindow, observedAt)
		recordTestContextWindow(t, ClaudeProfile{ProjectsRoot: configuredRoot}, "", sessionID, observed, observedAt)

		check(t, "configured", configuredRoot, observed)
		check(t, "physical", physicalRoot, observed)
		check(t, "normal", normalRoot, normalWindow)
	})

	t.Run("missing_projects_under_linked_config", func(t *testing.T) {
		physicalConfig := t.TempDir()
		configuredDir := filepath.Join(t.TempDir(), "linked-config")
		linkDir(t, physicalConfig, configuredDir)
		configuredRoot := filepath.Join(configuredDir, "projects")
		physicalRoot := filepath.Join(physicalConfig, "projects")

		// The status line can supply an observation before the first transcript exists.
		recordTestContextWindow(t, ClaudeProfile{ProjectsRoot: configuredRoot}, "", sessionID, observed, observedAt)
		writeContextWindowTranscript(t, physicalRoot, sessionID)

		check(t, "configured", configuredRoot, observed)
		check(t, "physical", physicalRoot, observed)
	})

	t.Run("missing_projects_and_parent", func(t *testing.T) {
		physicalAncestor := t.TempDir()
		configuredAncestor := filepath.Join(t.TempDir(), "linked-config")
		linkDir(t, physicalAncestor, configuredAncestor)
		relativeRoot := filepath.Join("profiles", "work", "projects")
		configuredRoot := filepath.Join(configuredAncestor, relativeRoot)
		physicalRoot := filepath.Join(physicalAncestor, relativeRoot)

		recordTestContextWindow(t, ClaudeProfile{ProjectsRoot: configuredRoot}, "", sessionID, observed, observedAt)
		if _, err := os.Lstat(physicalRoot); !os.IsNotExist(err) {
			t.Fatalf("projects directory after early observation: stat error = %v, want not exist", err)
		}
		transcript := writeContextWindowTranscript(t, physicalRoot, sessionID)

		check(t, "session_id", configuredRoot, observed)
		t.Run("physical_open_transcript", func(t *testing.T) {
			assertContextWindow(t, Provider.ResolveOpenTranscriptUsage([]string{transcript}), observed)
		})
	})

	t.Run("dangling_projects_link", func(t *testing.T) {
		const fallback = 1_000_000
		configuredRoot := filepath.Join(t.TempDir(), "projects")
		physicalRoot := filepath.Join(t.TempDir(), "projects")
		if err := os.Mkdir(physicalRoot, 0o700); err != nil {
			t.Fatal(err)
		}
		linkDir(t, physicalRoot, configuredRoot)
		if err := os.Remove(physicalRoot); err != nil {
			t.Fatal(err)
		}

		recordTestContextWindow(t, ClaudeProfile{ProjectsRoot: configuredRoot}, "", sessionID, observed, observedAt)
		writeContextWindowTranscript(t, physicalRoot, sessionID)
		check(t, "restored_target", configuredRoot, fallback)

		if err := os.Remove(configuredRoot); err != nil {
			t.Fatal(err)
		}
		writeContextWindowTranscript(t, configuredRoot, sessionID)
		check(t, "replaced_link", configuredRoot, fallback)
	})
}

func TestContextWindowChangesWithinSession(t *testing.T) {
	root := filepath.Join(t.TempDir(), "projects")
	path := writeContextWindowTranscript(t, root, providerTestSessionID)
	profile := ClaudeProfile{ProjectsRoot: root}
	resolve := func() *core.ContextUsage { return Provider.ResolveOpenTranscriptUsage([]string{path}) }
	older := time.Now().Add(-time.Hour).UnixMilli()
	newer := older + 1

	recordTestContextWindow(t, profile, "", providerTestSessionID, 500_000, older)
	assertContextWindow(t, resolve(), 500_000)
	recordTestContextWindow(t, profile, "", strings.ToUpper(providerTestSessionID), 200_000, newer)
	assertContextWindow(t, resolve(), 200_000)
	if got := contextWindowForTranscript(path, older); got != 0 {
		t.Fatalf("future observation was used: %d", got)
	}

	// A delayed writer can run after a newer capture; neither a write for a
	// different session nor a stale update of the same UUID may overwrite it.
	recordTestContextWindow(t, profile, "", secondContextWindowSessionID, 400_000, older)
	recordTestContextWindow(t, profile, "", providerTestSessionID, 500_000, older)
	assertContextWindow(t, resolve(), 200_000)
}

func TestContextWindowsKeepConcurrentSessions(t *testing.T) {
	const count = 8
	root := filepath.Join(t.TempDir(), "projects")
	profile := ClaudeProfile{ProjectsRoot: root}
	nowMs := time.Now().Add(-time.Hour).UnixMilli()
	var ids [count]string
	var observations [count]ContextWindowObservation
	for i := range count {
		ids[i] = fmt.Sprintf("77777777-2222-4333-8444-%012x", i)
		writeContextWindowTranscript(t, root, ids[i])
		observations[i] = contextWindowTestObservation(t, ids[i], 200_000+i)
	}

	start := make(chan struct{})
	errs := make(chan error, count)
	for _, observation := range &observations {
		go func() {
			<-start
			errs <- profile.WriteContextWindowObservation("", observation, nowMs)
		}()
	}
	close(start)
	for range count {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	for i, id := range ids {
		t.Run(id, func(t *testing.T) {
			assertContextWindow(t, toContextUsage(ResolveUsageForSessionIn(root, id)), 200_000+i)
		})
	}
}

func TestContextWindowRelocatedImplicitAccountIsolation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	defaultConfig := filepath.Join(home, ".claude")
	defaultRoot := filepath.Join(defaultConfig, "projects")
	override := filepath.Join(defaultConfig, "other-projects")
	relocated := filepath.Join(home, ".claude-work")
	relocatedRoot := filepath.Join(relocated, "projects")
	profile := ResolveProfiles(nil, map[string]string{"CLAUDE_PROJECTS_ROOT": override}, home)[0]
	for _, root := range []string{defaultRoot, override, relocatedRoot} {
		writeContextWindowTranscript(t, root, providerTestSessionID)
	}
	nowMs := time.Now().Add(-time.Hour).UnixMilli()
	check := func(root string, want int) {
		t.Helper()
		assertContextWindow(t, toContextUsage(ResolveUsageForSessionIn(root, providerTestSessionID)), want)
	}

	recordTestContextWindow(t, profile, relocated+string(filepath.Separator), providerTestSessionID, 200_000, nowMs)
	check(relocatedRoot, 200_000)
	check(defaultRoot, 1_000_000)
	check(override, 1_000_000)

	recordTestContextWindow(t, profile, "~/.claude", providerTestSessionID, 500_000, nowMs+1)
	check(override, 500_000)
	check(defaultRoot, 1_000_000)
	check(relocatedRoot, 200_000)

	recordTestContextWindow(t, profile, "relative/config", providerTestSessionID, 300_000, nowMs+2)
	recordTestContextWindow(t, profile, relocated+"\x00", providerTestSessionID, 300_000, nowMs+3)
	check(override, 500_000)
	check(defaultRoot, 1_000_000)
	check(relocatedRoot, 200_000)
}
