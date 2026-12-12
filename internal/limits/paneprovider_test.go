/**
 * Tests for pane profile attribution and profile-specific token reads in
 * TokensForPaneDefault / TotalTokensForProviderDefault.
 */
package limits

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	providercontract "github.com/senna-lang/herdr-agent-usage/internal/provider"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/claude"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/codex"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/grok"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/opencode"
)

func writeTranscript(t *testing.T, root, projectDir, sessionID, body string) {
	t.Helper()
	dir := filepath.Join(root, projectDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, sessionID+".jsonl"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBuildHarnessPaneProviderResolver_NoConfiguredProfiles(t *testing.T) {
	resolve := BuildHarnessPaneProviderResolver(nil, nil, nil, nil)
	for _, tc := range []struct {
		agent string
		id    string
		match providercontract.PaneProfileMatch
	}{
		{"claude", "", providercontract.PaneProfileMissing},
		{"codex", "codex", providercontract.PaneProfileResolved},
		{"grok", "grok", providercontract.PaneProfileResolved},
		{"opencode", "opencode", providercontract.PaneProfileResolved},
		{"cursor", "cursor", providercontract.PaneProfileResolved},
		{"unregistered-agent", "", providercontract.PaneProfileMissing},
	} {
		if id, match := resolve.Resolve(OpenPaneSnapshot{Agent: tc.agent}); id != tc.id || match != tc.match {
			t.Errorf("%s: got (%q, %v), want (%q, %v)", tc.agent, id, match, tc.id, tc.match)
		}
	}
}

func TestBuildHarnessPaneProviderResolver_ClaudeSingleProfileShortCircuits(t *testing.T) {
	profiles := []claude.ClaudeProfile{{ID: "claude", ProjectsRoot: t.TempDir()}}
	resolve := BuildHarnessPaneProviderResolver(profiles, nil, nil, nil)
	id, ok := resolve.ProviderID(OpenPaneSnapshot{Agent: "claude"})
	if !ok || id != "claude" {
		t.Fatalf("ok=%v id=%q", ok, id)
	}
	// Other agents keep their own attribution defaults.
	id, ok = resolve.ProviderID(OpenPaneSnapshot{Agent: "codex"})
	if !ok || id != "codex" {
		t.Fatalf("codex: ok=%v id=%q", ok, id)
	}
}

func TestBuildHarnessPaneProviderResolver_ClaudeSingleCustomIDProfile(t *testing.T) {
	// A single explicitly configured profile need not be id "claude" —
	// the resolver must still attribute the pane to that profile's id.
	profiles := []claude.ClaudeProfile{{ID: "work", ProjectsRoot: t.TempDir()}}
	resolve := BuildHarnessPaneProviderResolver(profiles, nil, nil, nil)
	id, ok := resolve.ProviderID(OpenPaneSnapshot{Agent: "claude"})
	if !ok || id != "work" {
		t.Fatalf("ok=%v id=%q, want work", ok, id)
	}
	bound := "unknown-session"
	if resolve.MultipleProfiles("claude") || resolve.CanDetectAmbiguity(OpenPaneSnapshot{Agent: "claude", SessionID: &bound}) {
		t.Fatal("a single profile cannot prove ambiguity")
	}
}

func TestBuildHarnessPaneProviderResolver_ClaudeProfileAttribution(t *testing.T) {
	rootA := t.TempDir()
	rootB := t.TempDir()
	writeTranscript(t, rootA, "-home-a", "", "line\n")
	writeTranscript(t, rootA, "-home-a", "shared", "line\n")
	writeTranscript(t, rootB, "-home-b", "shared", "line\n")
	writeTranscript(t, rootB, "-home-b", "sess-b", "line\n")

	resolve := BuildHarnessPaneProviderResolver([]claude.ClaudeProfile{
		{ID: "claude", ProjectsRoot: rootA},
		{ID: "claude-secondary", ProjectsRoot: rootB},
	}, nil, nil, nil)
	for _, tc := range []struct {
		name      string
		sessionID string
		provider  string
		match     providercontract.PaneProfileMatch
	}{
		{name: "unique", sessionID: "sess-b", provider: "claude-secondary", match: providercontract.PaneProfileResolved},
		{name: "missing", sessionID: "unknown-session", match: providercontract.PaneProfileMissing},
		{name: "empty session ID", match: providercontract.PaneProfileMissing},
		{name: "ambiguous", sessionID: "shared", match: providercontract.PaneProfileAmbiguous},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pane := OpenPaneSnapshot{Agent: "claude", SessionID: &tc.sessionID}
			if got, want := resolve.CanDetectAmbiguity(pane), tc.sessionID != ""; got != want {
				t.Fatalf("CanDetectAmbiguity = %v, want %v", got, want)
			}
			got, match := resolve.Resolve(pane)
			if got != tc.provider || match != tc.match {
				t.Fatalf("got (%q, %v), want (%q, %v)", got, match, tc.provider, tc.match)
			}
		})
	}
}

func TestBuildHarnessPaneProviderResolver_ClaudeMultiProfileNonClaudeUnaffected(t *testing.T) {
	profiles := []claude.ClaudeProfile{
		{ID: "claude", ProjectsRoot: t.TempDir()},
		{ID: "claude-secondary", ProjectsRoot: t.TempDir()},
	}
	resolve := BuildHarnessPaneProviderResolver(profiles, nil, nil, nil)
	id, ok := resolve.ProviderID(OpenPaneSnapshot{Agent: "grok"})
	if !ok || id != "grok" {
		t.Fatalf("ok=%v id=%q", ok, id)
	}
}

func TestBuildHarnessPaneProviderResolver_CodexSingleProfileShortCircuits(t *testing.T) {
	profiles := []codex.CodexProfile{{ID: "codex", Home: t.TempDir()}}
	resolve := BuildHarnessPaneProviderResolver(nil, profiles, nil, nil)
	id, ok := resolve.ProviderID(OpenPaneSnapshot{Agent: "codex"})
	if !ok || id != "codex" {
		t.Fatalf("ok=%v id=%q", ok, id)
	}
}

func TestBuildHarnessPaneProviderResolver_CodexSingleCustomIDProfile(t *testing.T) {
	profiles := []codex.CodexProfile{{ID: "dev", Home: t.TempDir()}}
	resolve := BuildHarnessPaneProviderResolver(nil, profiles, nil, nil)
	id, ok := resolve.ProviderID(OpenPaneSnapshot{Agent: "codex"})
	if !ok || id != "dev" {
		t.Fatalf("ok=%v id=%q, want dev", ok, id)
	}
}

func TestBuildHarnessPaneProviderResolver_CodexMultiProfileMatchesBySession(t *testing.T) {
	homeA := t.TempDir()
	homeB := t.TempDir()
	writeCodexRollout(t, homeB, "sess-b")

	profiles := []codex.CodexProfile{
		{ID: "codex", Home: homeA},
		{ID: "dev", Home: homeB},
	}
	resolve := BuildHarnessPaneProviderResolver(nil, profiles, nil, nil)
	sid := "sess-b"
	id, ok := resolve.ProviderID(OpenPaneSnapshot{Agent: "codex", SessionID: &sid})
	if !ok || id != "dev" {
		t.Fatalf("ok=%v id=%q", ok, id)
	}
}

func TestBuildHarnessPaneProviderResolver_CodexMultiProfileUnknownSessionRefuses(t *testing.T) {
	profiles := []codex.CodexProfile{
		{ID: "codex", Home: t.TempDir()},
		{ID: "dev", Home: t.TempDir()},
	}
	resolve := BuildHarnessPaneProviderResolver(nil, profiles, nil, nil)
	sid := "unknown-session"
	_, ok := resolve.ProviderID(OpenPaneSnapshot{Agent: "codex", SessionID: &sid})
	if ok {
		t.Fatal("unresolved codex session must not attribute to any profile")
	}
}

func TestBuildHarnessPaneProviderResolver_CodexDuplicateKeepsFirstMatch(t *testing.T) {
	homeA, homeB := t.TempDir(), t.TempDir()
	sessionID := "shared"
	writeCodexRollout(t, homeA, sessionID)
	writeCodexRollout(t, homeB, sessionID)
	resolve := BuildHarnessPaneProviderResolver(nil, []codex.CodexProfile{
		{ID: "codex", Home: homeA},
		{ID: "dev", Home: homeB},
	}, nil, nil)
	pane := OpenPaneSnapshot{Agent: "codex", SessionID: &sessionID}
	if !resolve.MultipleProfiles(pane.Agent) || resolve.CanDetectAmbiguity(pane) {
		t.Fatal("Codex has multiple profiles but must not be eligible for ambiguity probes")
	}
	if id, match := resolve.Resolve(pane); match != providercontract.PaneProfileResolved || (id != "codex" && id != "dev") {
		t.Fatalf("duplicate Codex rollout = (%q, %v), want a resolved profile", id, match)
	}
}

func writeCodexRollout(t *testing.T, home, sessionID string) {
	t.Helper()
	dir := filepath.Join(home, "sessions", "2026", "07", "12")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "rollout-2026-07-12T11-12-23-"+sessionID+".jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"session_meta"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func claudeUsageLine() string {
	return `{"type":"assistant","isSidechain":false,"timestamp":"2026-01-01T00:00:00.000Z","message":{"model":"claude-sonnet-5","usage":{"input_tokens":100,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"output_tokens":10}}}` + "\n"
}

func TestTokensForPaneDefault_DispatchesToResolvedProfileRoot(t *testing.T) {
	pluginConfigDir := t.TempDir()
	t.Setenv("HERDR_PLUGIN_CONFIG_DIR", pluginConfigDir)
	configDirA := t.TempDir()
	configDirB := t.TempDir()

	cfg := "[[claude.profiles]]\n" +
		"id = \"claude\"\n" +
		"config_dir = \"" + configDirA + "\"\n\n" +
		"[[claude.profiles]]\n" +
		"id = \"claude-secondary\"\n" +
		"config_dir = \"" + configDirB + "\"\n"
	if err := os.WriteFile(filepath.Join(pluginConfigDir, "config.toml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	// claude-secondary's ProjectsRoot is <configDirB>/projects (see profile.go).
	writeTranscript(t, filepath.Join(configDirB, "projects"), "-home-b", "sess-real", claudeUsageLine())

	sid := "sess-real"
	pane := OpenPaneSnapshot{Agent: "claude", SessionID: &sid}
	tokens := TokensForPaneDefault("claude-secondary", pane, 0, 1<<62)
	if tokens != 110 {
		t.Fatalf("tokens=%v want 110", tokens)
	}
	// The default "claude" profile must not see claude-secondary's session.
	if got := TokensForPaneDefault("claude", pane, 0, 1<<62); got != 0 {
		t.Fatalf("default profile should not see claude-secondary's session, got %v", got)
	}
}

func writeGrokSignals(t *testing.T, home, cwd, sessionID string) {
	t.Helper()
	encodedCwd := strings.ReplaceAll(url.QueryEscape(cwd), "+", "%20")
	dir := filepath.Join(home, "sessions", encodedCwd, sessionID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "signals.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBuildHarnessPaneProviderResolver_GrokMultiProfileUsesOwnSessionStore(t *testing.T) {
	homeA := t.TempDir()
	homeB := t.TempDir()
	cwd := "/work/project"
	writeGrokSignals(t, homeB, cwd, "session-b")

	resolve := BuildHarnessPaneProviderResolver(nil, nil, []grok.GrokProfile{
		{ID: "grok-personal", Home: homeA},
		{ID: "grok-work", Home: homeB},
	}, nil)
	sessionID := "session-b"
	got, ok := resolve.ProviderID(OpenPaneSnapshot{Agent: "grok", SessionID: &sessionID})
	if !ok || got != "grok-work" {
		t.Fatalf("ok=%v provider=%q", ok, got)
	}
}

func TestBuildHarnessPaneProviderResolver_GrokProfileAttribution(t *testing.T) {
	homeA := t.TempDir()
	homeB := t.TempDir()
	cwd := "/work/project"
	writeGrokSignals(t, homeA, cwd, "shared")
	writeGrokSignals(t, homeB, cwd, "shared")
	writeGrokSignals(t, homeB, cwd, "session-b")
	fallbackCwd := "/work/fallback-only"
	writeGrokSignals(t, homeB, fallbackCwd, "historical")

	resolve := BuildHarnessPaneProviderResolver(nil, nil, []grok.GrokProfile{
		{ID: "grok-personal", Home: homeA},
		{ID: "grok-work", Home: homeB},
	}, nil)
	sessionID := "session-b"
	if got, match := resolve.Resolve(OpenPaneSnapshot{Agent: "grok", SessionID: &sessionID}); got != "grok-work" || match != providercontract.PaneProfileResolved {
		t.Fatalf("unique session: got (%q, %v), want (%q, %v)", got, match, "grok-work", providercontract.PaneProfileResolved)
	}
	shared := "shared"
	if got, match := resolve.Resolve(OpenPaneSnapshot{Agent: "grok", SessionID: &shared}); got != "" || match != providercontract.PaneProfileAmbiguous {
		t.Fatalf("shared session: got (%q, %v), want empty ID and %v", got, match, providercontract.PaneProfileAmbiguous)
	}
	unknown := "unknown"
	if got, match := resolve.Resolve(OpenPaneSnapshot{Agent: "grok", SessionID: &unknown}); got != "" || match != providercontract.PaneProfileMissing {
		t.Fatalf("unknown session: got (%q, %v), want empty ID and %v", got, match, providercontract.PaneProfileMissing)
	}
	t.Run("single cwd fallback resolves", func(t *testing.T) {
		if got, match := resolve.Resolve(OpenPaneSnapshot{Agent: "grok", Cwd: &fallbackCwd}); got != "grok-work" || match != providercontract.PaneProfileResolved {
			t.Fatalf("got (%q, %v), want (%q, %v)", got, match, "grok-work", providercontract.PaneProfileResolved)
		}
	})
	t.Run("cwd fallback is not a duplicate of the bound session", func(t *testing.T) {
		if got, match := resolve.Resolve(OpenPaneSnapshot{Agent: "grok", SessionID: &sessionID, Cwd: &cwd}); got != "" || match != providercontract.PaneProfileMissing {
			t.Fatalf("got (%q, %v), want empty ID and %v", got, match, providercontract.PaneProfileMissing)
		}
	})
	t.Run("live replacement does not hide duplicate bound session", func(t *testing.T) {
		active := fmt.Sprintf(`[{"session_id":%q,"cwd":%q,"opened_at":"2026-07-15T00:00:00Z"}]`, sessionID, cwd)
		if err := os.WriteFile(filepath.Join(homeB, "active_sessions.json"), []byte(active), 0o644); err != nil {
			t.Fatal(err)
		}
		if selected := grok.ResolveSignalsPathIn(homeB, &shared, &cwd); filepath.Base(filepath.Dir(selected)) != sessionID {
			t.Fatalf("usage selector chose %q, want session %q", selected, sessionID)
		}
		if got, match := resolve.Resolve(OpenPaneSnapshot{Agent: "grok", SessionID: &shared, Cwd: &cwd}); got != "" || match != providercontract.PaneProfileAmbiguous {
			t.Fatalf("got (%q, %v), want empty ID and %v", got, match, providercontract.PaneProfileAmbiguous)
		}
	})
}

func TestBuildHarnessPaneProviderResolver_GrokExactDuplicateAfterCwdFallback(t *testing.T) {
	fallbackHome := t.TempDir()
	homeA := t.TempDir()
	homeB := t.TempDir()
	cwd := "/work/project"
	boundID := "bound-session"
	writeGrokSignals(t, fallbackHome, cwd, "historical")
	writeGrokSignals(t, homeA, cwd, boundID)
	writeGrokSignals(t, homeB, cwd, boundID)

	resolve := BuildHarnessPaneProviderResolver(nil, nil, []grok.GrokProfile{
		{ID: "grok-fallback", Home: fallbackHome},
		{ID: "grok-personal", Home: homeA},
		{ID: "grok-work", Home: homeB},
	}, nil)
	pane := OpenPaneSnapshot{Agent: "grok", SessionID: &boundID, Cwd: &cwd}
	if !resolve.CanDetectAmbiguity(pane) {
		t.Fatal("Grok should be eligible to probe a duplicate bound ID")
	}
	if got, match := resolve.Resolve(pane); got != "" || match != providercontract.PaneProfileAmbiguous {
		t.Fatalf("got (%q, %v), want empty ID and %v", got, match, providercontract.PaneProfileAmbiguous)
	}
}

func writeOpenCodeSession(t *testing.T, dataDir, sessionID, cwd string) {
	t.Helper()
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dataDir, "opencode.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE session (id TEXT PRIMARY KEY, directory TEXT, time_archived INTEGER, time_updated INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO session (id, directory, time_archived, time_updated) VALUES (?, ?, NULL, 1)`, sessionID, cwd); err != nil {
		t.Fatal(err)
	}
}

func writeOpenCodeUsage(t *testing.T, dataDir, sessionID string, tokens int) {
	t.Helper()
	dbPath := filepath.Join(dataDir, "opencode.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE message (id TEXT PRIMARY KEY, session_id TEXT, data TEXT, time_created INTEGER)`); err != nil {
		t.Fatal(err)
	}
	data := fmt.Sprintf(`{"role":"assistant","providerID":"opencode-go","tokens":{"input":%d},"time":{"created":100}}`, tokens)
	if _, err := db.Exec(`INSERT INTO message (id, session_id, data, time_created) VALUES (?, ?, ?, 100)`, "message-"+sessionID, sessionID, data); err != nil {
		t.Fatal(err)
	}
}

func TestBuildHarnessPaneProviderResolver_OpenCodeUsesOwnSessionStore(t *testing.T) {
	dataDirA := t.TempDir()
	dataDirB := t.TempDir()
	cwd := "/work/project"
	writeOpenCodeSession(t, dataDirB, "session-b", cwd)

	resolve := BuildHarnessPaneProviderResolver(nil, nil, nil, []opencode.OpenCodeProfile{
		{ID: "opencode-personal", DataDir: dataDirA},
		{ID: "opencode-work", DataDir: dataDirB},
	})
	sessionID := "session-b"
	got, match := resolve.Resolve(OpenPaneSnapshot{Agent: "opencode", SessionID: &sessionID})
	if got != "opencode-work" || match != providercontract.PaneProfileResolved {
		t.Fatalf("got (%q, %v), want (%q, %v)", got, match, "opencode-work", providercontract.PaneProfileResolved)
	}
	if got, match := resolve.Resolve(OpenPaneSnapshot{Agent: "opencode", Cwd: &cwd}); got != "opencode-work" || match != providercontract.PaneProfileResolved {
		t.Fatalf("single cwd fallback: got (%q, %v), want (%q, %v)", got, match, "opencode-work", providercontract.PaneProfileResolved)
	}
}

func TestBuildHarnessPaneProviderResolver_OpenCodeDistinguishesAmbiguousAndMissing(t *testing.T) {
	dataDirA := t.TempDir()
	dataDirB := t.TempDir()
	writeOpenCodeSession(t, dataDirA, "shared", "/work/project")
	writeOpenCodeSession(t, dataDirB, "shared", "/work/project")

	resolve := BuildHarnessPaneProviderResolver(nil, nil, nil, []opencode.OpenCodeProfile{
		{ID: "opencode-personal", DataDir: dataDirA},
		{ID: "opencode-work", DataDir: dataDirB},
	})
	shared := "shared"
	pane := OpenPaneSnapshot{Agent: "opencode", SessionID: &shared}
	if !resolve.CanDetectAmbiguity(pane) {
		t.Fatal("OpenCode should be eligible to probe a duplicate bound ID")
	}
	if got, match := resolve.Resolve(pane); got != "" || match != providercontract.PaneProfileAmbiguous {
		t.Fatalf("shared session: got (%q, %v), want empty ID and %v", got, match, providercontract.PaneProfileAmbiguous)
	}
	unknown := "unknown"
	if got, match := resolve.Resolve(OpenPaneSnapshot{Agent: "opencode", SessionID: &unknown}); got != "" || match != providercontract.PaneProfileMissing {
		t.Fatalf("unknown session: got (%q, %v), want empty ID and %v", got, match, providercontract.PaneProfileMissing)
	}
}

func TestBuildHarnessPaneProviderResolver_OpenCodeConflictingCwdFallbacks(t *testing.T) {
	dataDirA := t.TempDir()
	dataDirB := t.TempDir()
	cwd := "/work/project"
	writeOpenCodeSession(t, dataDirA, "session-a", cwd)
	writeOpenCodeSession(t, dataDirB, "session-b", cwd)

	resolve := BuildHarnessPaneProviderResolver(nil, nil, nil, []opencode.OpenCodeProfile{
		{ID: "opencode-personal", DataDir: dataDirA},
		{ID: "opencode-work", DataDir: dataDirB},
	})
	pane := OpenPaneSnapshot{Agent: "opencode", Cwd: &cwd}
	if resolve.CanDetectAmbiguity(pane) {
		t.Fatal("OpenCode cwd evidence cannot prove a duplicate bound ID")
	}
	if got, match := resolve.Resolve(pane); got != "" || match != providercontract.PaneProfileMissing {
		t.Fatalf("different sessions in the same cwd: got (%q, %v), want empty ID and %v", got, match, providercontract.PaneProfileMissing)
	}
}

func TestBuildHarnessPaneProviderResolver_OpenCodeMultiProfileRejectsUnknownSession(t *testing.T) {
	dataDirA := t.TempDir()
	dataDirB := t.TempDir()
	writeOpenCodeSession(t, dataDirA, "known", "/work/project")

	resolve := BuildHarnessPaneProviderResolver(nil, nil, nil, []opencode.OpenCodeProfile{
		{ID: "opencode-personal", DataDir: dataDirA},
		{ID: "opencode-work", DataDir: dataDirB},
	})
	unknown := "unknown"
	if _, ok := resolve.ProviderID(OpenPaneSnapshot{Agent: "opencode", SessionID: &unknown}); ok {
		t.Fatal("an unknown session must not be attributed to the only database with sessions")
	}
}

func TestBuildHarnessPaneProviderResolver_OpenCodeCwdRequiresUnarchivedExactMatch(t *testing.T) {
	archivedDir, nestedDir := t.TempDir(), t.TempDir()
	cwd, sessionID := "/work/project", "archived"
	writeOpenCodeSession(t, archivedDir, sessionID, cwd)
	writeOpenCodeSession(t, nestedDir, "nested", cwd+"/child")
	db, err := sql.Open("sqlite", filepath.Join(archivedDir, "opencode.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE session SET time_archived = 2 WHERE id = ?`, sessionID); err != nil {
		t.Fatal(err)
	}

	resolve := BuildHarnessPaneProviderResolver(nil, nil, nil, []opencode.OpenCodeProfile{
		{ID: "archive", DataDir: archivedDir},
		{ID: "nested", DataDir: nestedDir},
	})
	pane := OpenPaneSnapshot{Agent: "opencode", Cwd: &cwd}
	if got, match := resolve.Resolve(pane); got != "" || match != providercontract.PaneProfileMissing {
		t.Fatalf("cwd-only pane resolved to (%q, %v), want missing", got, match)
	}
	pane.SessionID = &sessionID
	if got, match := resolve.Resolve(pane); got != "archive" || match != providercontract.PaneProfileResolved {
		t.Fatalf("bound archived session resolved to (%q, %v), want archive", got, match)
	}
}

func TestBuildPaneActivityProviderResolver_OpenCodeProfilesIgnoreAmbientRoute(t *testing.T) {
	personalDir := t.TempDir()
	workDir := t.TempDir()
	ambientDir := t.TempDir()
	const sessionID = "session-work"
	const cwd = "/work/project"

	writeOpenCodeSession(t, workDir, sessionID, cwd)
	writeOpenCodeSession(t, ambientDir, sessionID, cwd)
	writeOpenCodeUsage(t, ambientDir, sessionID, 10)
	t.Setenv("OPENCODE_DB", filepath.Join(ambientDir, "opencode.db"))

	resolve := BuildPaneActivityProviderResolver(
		nil,
		nil,
		nil,
		[]opencode.OpenCodeProfile{
			{ID: "opencode-personal", DataDir: personalDir},
			{ID: "opencode-work", DataDir: workDir},
		},
	)
	got, ok := resolve(OpenPaneSnapshot{Agent: "opencode", SessionID: strPtr(sessionID)})
	if !ok || got != "opencode-work" {
		t.Fatalf("ok=%v provider=%q, want opencode-work", ok, got)
	}
}

func TestTokensForPaneDefault_OpenCodeProfileReadsOnlyItsDatabase(t *testing.T) {
	pluginConfigDir := t.TempDir()
	t.Setenv("HERDR_PLUGIN_CONFIG_DIR", pluginConfigDir)
	dataDirA := t.TempDir()
	dataDirB := t.TempDir()
	writeOpenCodeSession(t, dataDirA, "shared", "/work/project")
	writeOpenCodeSession(t, dataDirB, "shared", "/work/project")
	writeOpenCodeUsage(t, dataDirA, "shared", 10)
	writeOpenCodeUsage(t, dataDirB, "shared", 30)

	config := "[[opencode.profiles]]\n" +
		"id = \"opencode-personal\"\n" +
		"data_dir = \"" + dataDirA + "\"\n\n" +
		"[[opencode.profiles]]\n" +
		"id = \"opencode-work\"\n" +
		"data_dir = \"" + dataDirB + "\"\n"
	if err := os.WriteFile(filepath.Join(pluginConfigDir, "config.toml"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}

	sessionID := "shared"
	pane := OpenPaneSnapshot{Agent: "opencode", SessionID: &sessionID}
	if got := TokensForPaneDefault("opencode-personal", pane, 0, 1_000); got != 10 {
		t.Fatalf("personal tokens = %v, want 10", got)
	}
	if got := TokensForPaneDefault("opencode-work", pane, 0, 1_000); got != 30 {
		t.Fatalf("work tokens = %v, want 30", got)
	}
}

func TestTokensForPaneDefault_GrokProfileReadsOnlyItsHome(t *testing.T) {
	pluginConfigDir := t.TempDir()
	t.Setenv("HERDR_PLUGIN_CONFIG_DIR", pluginConfigDir)
	homeA := t.TempDir()
	homeB := t.TempDir()
	cwd := "/work/project"
	writeGrokSignals(t, homeA, cwd, "shared")
	writeGrokSignals(t, homeB, cwd, "shared")
	encodedCwd := strings.ReplaceAll(url.QueryEscape(cwd), "+", "%20")
	writeUpdates := func(home string, tokens int) {
		path := filepath.Join(home, "sessions", encodedCwd, "shared", "updates.jsonl")
		line := fmt.Sprintf(`{"timestamp":0.1,"params":{"update":{"sessionUpdate":"turn_completed","usage":{"totalTokens":%d}}}}`, tokens)
		if err := os.WriteFile(path, []byte(line+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeUpdates(homeA, 10)
	writeUpdates(homeB, 30)

	config := "[[grok.profiles]]\n" +
		"id = \"grok-personal\"\n" +
		"grok_home = \"" + homeA + "\"\n\n" +
		"[[grok.profiles]]\n" +
		"id = \"grok-work\"\n" +
		"grok_home = \"" + homeB + "\"\n"
	if err := os.WriteFile(filepath.Join(pluginConfigDir, "config.toml"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}

	sessionID := "shared"
	pane := OpenPaneSnapshot{Agent: "grok", SessionID: &sessionID}
	if got := TokensForPaneDefault("grok-personal", pane, 0, 1_000); got != 10 {
		t.Fatalf("personal tokens = %v, want 10", got)
	}
	if got := TokensForPaneDefault("grok-work", pane, 0, 1_000); got != 30 {
		t.Fatalf("work tokens = %v, want 30", got)
	}
}
