/**
 * Integration checks for the OMP / Pi adapter. Each test points HOME and every
 * session, model and agent-db override at temp fixtures, then asserts through
 * the provider and exported helper entry points: session discovery, newest
 * transcript selection, explicit path resolution, credential kind lookup,
 * model catalog precedence, and burn-activity windows.
 */
package omp

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/provider"
	_ "modernc.org/sqlite"
)

var fixtureBase = time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)

// isolateHome points HOME at a fresh temp dir and clears every override the
// adapter reads, so host environment variables cannot change fixture resolution.
func isolateHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, name := range []string{
		"OMP_SESSIONS_ROOT", "PI_SESSIONS_ROOT", "PI_CODING_AGENT_DIR",
		"OMP_MODELS_DB", "PI_MODELS_DB", "USAGEBAR_OMP_AGENT_DB",
	} {
		t.Setenv(name, "")
	}
	return home
}

func writeFixtureFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeTranscript writes a one-turn session whose assistant reports
// contextTokens. The mtime is pinned so newest-file selection never depends on
// the wall clock.
func writeTranscript(t *testing.T, path string, contextTokens int, mtime time.Time) {
	t.Helper()
	line := fmt.Sprintf(`{"type":"message","message":{"role":"assistant","provider":"anthropic","model":"claude-x","contextSnapshot":{"promptTokens":%d},"usage":{"totalTokens":%d}}}`, contextTokens, contextTokens)
	writeFixtureFile(t, path, line+"\n")
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func writeRawSession(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	writeFixtureFile(t, path, strings.Join(lines, "\n")+"\n")
	return path
}

func assertOnlyFile(t *testing.T, got []string, want string) {
	t.Helper()
	if len(got) != 1 || got[0] != want {
		t.Fatalf("listed %v, want only %s", got, want)
	}
}

// Session discovery: only <root>/<project>/<name>.jsonl files count.

func TestSessionListingKeepsOnlyJSONLOneProjectDeep(t *testing.T) {
	root := t.TempDir()
	want := filepath.Join(root, "proj", "session.jsonl")
	writeFixtureFile(t, want, "{}\n")
	writeFixtureFile(t, filepath.Join(root, "flat.jsonl"), "{}\n")
	writeFixtureFile(t, filepath.Join(root, "proj", "notes.txt"), "{}\n")
	writeFixtureFile(t, filepath.Join(root, "proj", "deeper", "too-deep.jsonl"), "{}\n")
	if err := os.MkdirAll(filepath.Join(root, "proj", "dir.jsonl"), 0o755); err != nil {
		t.Fatal(err)
	}

	assertOnlyFile(t, ListSessionJSONLUnder(root), want)
	if got := ListSessionJSONLUnder(filepath.Join(root, "absent")); len(got) != 0 {
		t.Fatalf("absent root listed %v", got)
	}
}

func TestSessionRootsDefaultToHomeAndHonourOverrides(t *testing.T) {
	home := isolateHome(t)
	ompDefault := filepath.Join(home, ".omp", "agent", "sessions", "proj", "default.jsonl")
	piDefault := filepath.Join(home, ".pi", "agent", "sessions", "proj", "default.jsonl")
	writeFixtureFile(t, ompDefault, "{}\n")
	writeFixtureFile(t, piDefault, "{}\n")
	assertOnlyFile(t, ListAllOMPSessionFiles(), ompDefault)
	assertOnlyFile(t, ListAllPiSessionFiles(), piDefault)

	ompRoot, piRoot := t.TempDir(), t.TempDir()
	ompOverride := filepath.Join(ompRoot, "proj", "override.jsonl")
	piOverride := filepath.Join(piRoot, "proj", "override.jsonl")
	writeFixtureFile(t, ompOverride, "{}\n")
	writeFixtureFile(t, piOverride, "{}\n")
	t.Setenv("OMP_SESSIONS_ROOT", ompRoot)
	t.Setenv("PI_SESSIONS_ROOT", piRoot)
	assertOnlyFile(t, ListAllOMPSessionFiles(), ompOverride)
	assertOnlyFile(t, ListAllPiSessionFiles(), piOverride)
}

// Newest selection: mtime decides, not lexical order.

func TestFindLatestSessionInDirUsesMtimeNotName(t *testing.T) {
	dir := t.TempDir()
	writeTranscript(t, filepath.Join(dir, "z-oldest.jsonl"), 100, fixtureBase.Add(1*time.Minute))
	writeTranscript(t, filepath.Join(dir, "m-middle.jsonl"), 200, fixtureBase.Add(2*time.Minute))
	newest := filepath.Join(dir, "a-newest.jsonl")
	writeTranscript(t, newest, 300, fixtureBase.Add(3*time.Minute))

	// Entries that sort last and look newest are not transcripts and must be skipped.
	if err := os.Mkdir(filepath.Join(dir, "zz-dir.jsonl"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFixtureFile(t, filepath.Join(dir, "zzz-notes.txt"), "x")
	for _, name := range []string{"zz-dir.jsonl", "zzz-notes.txt"} {
		if err := os.Chtimes(filepath.Join(dir, name), fixtureBase.Add(10*time.Minute), fixtureBase.Add(10*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}

	if got := FindLatestSessionInDir(dir); got != newest {
		t.Fatalf("FindLatestSessionInDir = %q, want %q", got, newest)
	}
	if got := FindLatestSessionInDir(filepath.Join(dir, "absent")); got != "" {
		t.Fatalf("absent dir returned %q", got)
	}
}

func TestOMPProviderCwdFallbackUsesNewestTranscript(t *testing.T) {
	home := isolateHome(t)
	cwd := filepath.Join(home, "Work", "proj") // home-relative encoding: -Work-proj
	dir := filepath.Join(home, ".omp", "agent", "sessions", "-Work-proj")
	writeTranscript(t, filepath.Join(dir, "z-older.jsonl"), 1000, fixtureBase.Add(time.Minute))
	writeTranscript(t, filepath.Join(dir, "a-newer.jsonl"), 2000, fixtureBase.Add(2*time.Minute))

	if got := Provider.ResolveUsage(provider.UsageResolveInput{Cwd: &cwd}); got == nil || got.ContextTokens != 2000 {
		t.Fatalf("usage = %+v, want newest transcript (2000 tokens)", got)
	}
	absent := filepath.Join(home, "Work", "absent")
	if got := Provider.ResolveUsage(provider.UsageResolveInput{Cwd: &absent}); got != nil {
		t.Fatalf("absent cwd usage = %+v, want nil", got)
	}
}

func TestOMPProviderExplicitPathNeverFallsBackToNewest(t *testing.T) {
	home := isolateHome(t)
	cwd := filepath.Join(home, "Work", "proj")
	writeTranscript(t, filepath.Join(home, ".omp", "agent", "sessions", "-Work-proj", "other.jsonl"), 2000, fixtureBase.Add(2*time.Minute))
	writeTranscript(t, filepath.Join(home, ".omp", "agent", "sessions", "archive", "s.jsonl"), 5000, fixtureBase.Add(time.Minute))

	explicit := provider.UsageResolveInput{
		Session: &provider.AgentSession{Kind: "path", Value: "~/.omp/agent/sessions/archive/s.jsonl"},
		Cwd:     &cwd,
	}
	if got := Provider.ResolveUsage(explicit); got == nil || got.ContextTokens != 5000 {
		t.Fatalf("explicit ~ path usage = %+v, want 5000 tokens", got)
	}

	// A missing explicit transcript must not be replaced by the cwd's newest file.
	missing := provider.UsageResolveInput{
		Session: &provider.AgentSession{Kind: "path", Value: "~/.omp/agent/sessions/archive/gone.jsonl"},
		Cwd:     &cwd,
	}
	if got := Provider.ResolveUsage(missing); got != nil {
		t.Fatalf("missing explicit path usage = %+v, want nil", got)
	}
}

func TestPiProviderCwdFallbackUsesNewestTranscript(t *testing.T) {
	isolateHome(t)
	piRoot := t.TempDir()
	t.Setenv("PI_SESSIONS_ROOT", piRoot)
	cwd := "/work/example/proj"
	dir := filepath.Join(piRoot, "--work-example-proj--")
	writeTranscript(t, filepath.Join(dir, "z-older.jsonl"), 1000, fixtureBase.Add(time.Minute))
	writeTranscript(t, filepath.Join(dir, "a-newer.jsonl"), 2000, fixtureBase.Add(2*time.Minute))

	if got := PiProvider.ResolveUsage(provider.UsageResolveInput{Cwd: &cwd}); got == nil || got.ContextTokens != 2000 {
		t.Fatalf("usage = %+v, want newest transcript (2000 tokens)", got)
	}
	absent := "/work/example/absent"
	if got := PiProvider.ResolveUsage(provider.UsageResolveInput{Cwd: &absent}); got != nil {
		t.Fatalf("absent cwd usage = %+v, want nil", got)
	}
	if got := PiProvider.ResolveUsage(provider.UsageResolveInput{}); got != nil {
		t.Fatalf("no session and no cwd usage = %+v, want nil", got)
	}
}

func TestPiProviderExplicitPathResolution(t *testing.T) {
	home := isolateHome(t)
	agentDir := filepath.Join(home, ".pi", "agent")
	writeFixtureFile(t, filepath.Join(agentDir, "models-store.json"),
		`{"anthropic":{"models":[{"id":"claude-x","contextWindow":200000}]}}`)
	sessionDir := filepath.Join(agentDir, "sessions", "--repo--")
	session := filepath.Join(sessionDir, "s.jsonl")
	writeTranscript(t, session, 50000, fixtureBase.Add(time.Minute))
	// Newest transcript for the cwd; an explicit path must not be replaced by it.
	writeTranscript(t, filepath.Join(sessionDir, "zz-newer.jsonl"), 999999, fixtureBase.Add(2*time.Minute))
	cwd := "/repo"

	cases := []struct {
		name  string
		value string
	}{
		{"absolute path", session},
		{"tilde path", "~/.pi/agent/sessions/--repo--/s.jsonl"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := PiProvider.ResolveUsage(provider.UsageResolveInput{
				Session: &provider.AgentSession{Kind: "path", Value: tc.value},
				Cwd:     &cwd,
			})
			if got == nil || got.ContextTokens != 50000 || got.WindowTokens == nil || *got.WindowTokens != 200000 {
				t.Fatalf("usage = %+v, want 50000 tokens in a 200000 window", got)
			}
		})
	}

	missing := provider.UsageResolveInput{
		Session: &provider.AgentSession{Kind: "path", Value: filepath.Join(sessionDir, "absent.jsonl")},
		Cwd:     &cwd,
	}
	if got := PiProvider.ResolveUsage(missing); got != nil {
		t.Fatalf("missing explicit path usage = %+v, want nil", got)
	}
}

// Credentials: kind only, never secret material.

type authFixture struct {
	provider       string
	credentialType string
	disabledCause  any
	updatedAt      int64
}

// writeAuthCredentialsDB builds the auth_credentials columns CredentialType reads.
func writeAuthCredentialsDB(t *testing.T, rows ...authFixture) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agent.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open fixture db: %v", err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE auth_credentials (
		provider TEXT NOT NULL,
		credential_type TEXT NOT NULL,
		disabled_cause TEXT,
		updated_at INTEGER NOT NULL)`); err != nil {
		t.Fatalf("create fixture table: %v", err)
	}
	for _, r := range rows {
		if _, err := db.Exec(`INSERT INTO auth_credentials (provider, credential_type, disabled_cause, updated_at)
			VALUES (?,?,?,?)`, r.provider, r.credentialType, r.disabledCause, r.updatedAt); err != nil {
			t.Fatalf("insert fixture row: %v", err)
		}
	}
	return path
}

func TestCredentialTypePicksLatestEnabledPerProvider(t *testing.T) {
	isolateHome(t)
	// Inserted newest-first in places so reading the first or last row cannot pass by accident.
	t.Setenv("USAGEBAR_OMP_AGENT_DB", writeAuthCredentialsDB(t,
		authFixture{"xai", "api_key", "revoked", 500},
		authFixture{"openai", "oauth", nil, 400},
		authFixture{"anthropic", "oauth", "rate limited", 300},
		authFixture{"anthropic", " API_KEY ", nil, 200},
		authFixture{"anthropic", "oauth", nil, 100},
	))

	cases := []struct {
		provider string
		want     string
	}{
		{"anthropic", "api_key"},
		{"openai", "oauth"},
		{"xai", ""},
		{"google", ""},
	}
	for _, tc := range cases {
		if got := CredentialType(tc.provider); got != tc.want {
			t.Errorf("CredentialType(%q) = %q, want %q", tc.provider, got, tc.want)
		}
	}

	t.Setenv("USAGEBAR_OMP_AGENT_DB", filepath.Join(t.TempDir(), "absent.db"))
	if got := CredentialType("anthropic"); got != "" {
		t.Fatalf("missing agent.db CredentialType = %q, want empty", got)
	}
}

func TestPiCredentialTypeReadsKindOnly(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		provider string
		want     string
	}{
		{"type is normalised", `{"anthropic":{"type":" OAuth ","access":"sk-do-not-return"}}`, "anthropic", "oauth"},
		{"non-string type falls through", `{"openai":{"type":7,"credential_type":"api_key"}}`, "openai", "api_key"},
		{"auth_type is the last candidate", `{"xai":{"auth_type":"oauth"}}`, "xai", "oauth"},
		{"absent provider", `{"xai":{"type":"oauth"}}`, "anthropic", ""},
		{"malformed json", `{"anthropic":`, "anthropic", ""},
		{"non-object entry", `{"anthropic":"oauth"}`, "anthropic", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := isolateHome(t)
			writeFixtureFile(t, filepath.Join(home, ".pi", "agent", "auth.json"), tc.body)
			if got := PiCredentialType(tc.provider); got != tc.want {
				t.Fatalf("PiCredentialType(%q) = %q, want %q", tc.provider, got, tc.want)
			}
		})
	}

	t.Run("absent auth.json", func(t *testing.T) {
		isolateHome(t)
		if got := PiCredentialType("anthropic"); got != "" {
			t.Fatalf("PiCredentialType without auth.json = %q, want empty", got)
		}
	})
}

// Catalog: OMP_MODELS_DB outranks PI_MODELS_DB, and a changed path reloads.

func writeModelCacheFixture(t *testing.T, providerID, models string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "models.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open fixture db: %v", err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE model_cache (provider_id TEXT, models TEXT)`); err != nil {
		t.Fatalf("create fixture table: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO model_cache(provider_id, models) VALUES (?, ?)`, providerID, models); err != nil {
		t.Fatalf("insert fixture row: %v", err)
	}
	return path
}

func TestModelCatalogPrecedenceAndPathSwitch(t *testing.T) {
	isolateHome(t)
	ompDB := writeModelCacheFixture(t, "anthropic", `[{"id":"claude-x","contextWindow":200000}]`)
	piDB := writeModelCacheFixture(t, "anthropic", `[{"id":"claude-x","contextWindow":1000000}]`)
	switchDB := writeModelCacheFixture(t, "anthropic", `[{"id":"claude-x","contextWindow":300000}]`)

	wantWindow := func(n int) {
		t.Helper()
		got := ContextWindowFor("anthropic", "claude-x")
		if got == nil || *got != n {
			t.Fatalf("ContextWindowFor = %v, want %d", got, n)
		}
	}
	t.Setenv("OMP_MODELS_DB", ompDB)
	t.Setenv("PI_MODELS_DB", piDB)
	wantWindow(200000) // OMP_MODELS_DB outranks PI_MODELS_DB
	t.Setenv("OMP_MODELS_DB", "")
	wantWindow(1000000) // an empty OMP_MODELS_DB falls through to PI_MODELS_DB
	t.Setenv("OMP_MODELS_DB", switchDB)
	wantWindow(300000) // a different path reloads rather than serving the previous catalog
}

// Activity: burn totals filtered by window bounds, backend, and JSON spacing.

func TestActivityForProviderPathWindowsAndBackends(t *testing.T) {
	path := writeRawSession(t,
		// Included at the exact start bound; compact JSON; component sum.
		`{"type":"message","message":{"role":"assistant","provider":"anthropic","timestamp":1000,"usage":{"input":10,"output":5,"cacheRead":0,"cacheWrite":0,"cost":{"total":0.25}}}}`,
		// Included; totalTokens wins over the component sum.
		`{"type":"message","message":{"role":"assistant","provider":"openai","timestamp":2000,"usage":{"input":999,"output":999,"totalTokens":100,"cost":{"total":1.0}}}}`,
		// Included at the exact end bound; spaced JSON; component sum.
		`{"type": "message", "message": {"role": "assistant", "provider": "anthropic", "timestamp": 5000, "usage": {"input": 20, "output": 6, "cacheRead": 30, "cacheWrite": 4, "cost": {"total": 0.5}}}}`,
		// Excluded from bounded windows: before start.
		`{"type":"message","message":{"role":"assistant","provider":"openai","timestamp":999,"usage":{"totalTokens":1000,"cost":{"total":9}}}}`,
		// Excluded from bounded windows: after end.
		`{"type":"message","message":{"role":"assistant","provider":"anthropic","timestamp":5001,"usage":{"totalTokens":1000,"cost":{"total":9}}}}`,
		// Excluded from bounded windows: no timestamp; included only when unbounded.
		`{"type":"message","message":{"role":"assistant","provider":"anthropic","usage":{"totalTokens":1000,"cost":{"total":9}}}}`,
		// Never counted: not an assistant turn.
		`{"type":"message","message":{"role":"user","timestamp":1500,"usage":{"totalTokens":1000,"cost":{"total":9}}}}`,
		`{"type":"custom","data":"`+strings.Repeat("x", 128<<10)+`"}`,
	)

	cases := []struct {
		name       string
		provider   string
		startMs    int64
		endMs      int64
		wantTokens float64
		wantCost   float64
	}{
		{"window bounds are inclusive and outside turns are dropped", "", 1000, 5000, 175, 1.75},
		{"provider filter keeps one backend inside the window", "anthropic", 1000, 5000, 75, 0.75},
		{"other backend inside the window", "openai", 1000, 5000, 100, 1.0},
		{"zero end leaves the window open", "", 1000, 0, 1175, 10.75},
		{"unbounded counts every assistant turn including missing timestamps", "", 0, 0, 3175, 28.75},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tokens, cost := ActivityForProviderPath(path, tc.provider, tc.startMs, tc.endMs)
			if tokens != tc.wantTokens || !closeEnough(cost, tc.wantCost) {
				t.Fatalf("tokens=%v cost=%v, want tokens=%v cost=%v", tokens, cost, tc.wantTokens, tc.wantCost)
			}
		})
	}
	if got := BackendIDForPath(path); got != "anthropic" {
		t.Fatalf("latest backend after long record = %q, want anthropic", got)
	}

	if tokens, cost := ActivityForProviderPath(filepath.Join(t.TempDir(), "absent.jsonl"), "", 0, 0); tokens != 0 || cost != 0 {
		t.Fatalf("missing file activity = %v/%v, want 0/0", tokens, cost)
	}
}
