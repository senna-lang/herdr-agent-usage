package omp

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/provider"
)

// OMP and Pi share this adapter. The sidebar percentage must use the latest
// assistant turn's model, not an earlier model from the same session.
func TestSidebarContextContract_UsesLatestModelWindow(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "models.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE model_cache (provider_id TEXT, models TEXT)`); err != nil {
		t.Fatal(err)
	}
	models := `[
		{"id":"small-model","contextWindow":200000},
		{"id":"large-model","contextWindow":1000000}
	]`
	if _, err := db.Exec(`INSERT INTO model_cache(provider_id, models) VALUES (?, ?)`, "deepseek", models); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	sessionPath := filepath.Join(dir, "session.jsonl")
	lines := []string{
		`{"type":"message","message":{"role":"assistant","provider":"deepseek","model":"small-model","contextSnapshot":{"promptTokens":100000},"usage":{"totalTokens":100000}}}`,
		`{"type":"message","message":{"role":"assistant","provider":"deepseek","model":"large-model","contextSnapshot":{"promptTokens":250000},"usage":{"totalTokens":250000}}}`,
	}
	if err := os.WriteFile(sessionPath, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("OMP_MODELS_DB", dbPath)
	globalModelWindows = modelWindowCache{}
	t.Cleanup(func() { globalModelWindows = modelWindowCache{} })

	usage := ResolveUsageForPath(sessionPath)
	if usage == nil || usage.ContextTokens != 250_000 || usage.WindowTokens == nil || *usage.WindowTokens != 1_000_000 {
		t.Fatalf("latest model usage = %+v", usage)
	}
	status := core.FormatUsageStatus(*usage, core.FormatUsageOptions{})
	if !strings.Contains(status, "25%") || !strings.Contains(status, "250k") {
		t.Fatalf("status %q does not reflect 250k / 1M", status)
	}
}

func TestOMPProvider_RehomesStaleSessionPath(t *testing.T) {
	root := t.TempDir()
	cwd := "/Users/senna/Documents/Repos/life"
	filename := "2026-08-10T01-06-25-252Z_019fe934-e364-7000-a8e5-6c59127e8a7a.jsonl"
	dir := filepath.Join(root, EncodeOMPSessionDir(cwd))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, filename), []byte(`{"type":"message","message":{"role":"assistant","provider":"openai","model":"gpt-5","contextSnapshot":{"promptTokens":59000}}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OMP_SESSIONS_ROOT", root)

	usage := Provider.ResolveUsage(provider.UsageResolveInput{
		Session: &provider.AgentSession{
			Kind:  "path",
			Value: filepath.Join(root, "home-life-legacy", filename),
		},
		Cwd: &cwd,
	})
	if usage == nil || usage.ContextTokens != 59000 {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestOMPProvider_DoesNotUseLatestSessionForIDOnlyInput(t *testing.T) {
	root := t.TempDir()
	cwd := "/Users/senna/Documents/Repos/life"
	dir := filepath.Join(root, EncodeOMPSessionDir(cwd))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "2026-08-11T01-00-00Z_other-pane.jsonl"), []byte(`{"type":"message","message":{"role":"assistant","provider":"openai","model":"gpt-5","contextSnapshot":{"promptTokens":59000}}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OMP_SESSIONS_ROOT", root)

	usage := Provider.ResolveUsage(provider.UsageResolveInput{
		Session: &provider.AgentSession{Kind: "id", Value: "missing-session-id"},
		Cwd:     &cwd,
	})
	if usage != nil {
		t.Fatalf("usage = %+v; ID-only session must not inherit another pane's transcript", usage)
	}
}

func TestOpenTranscriptOMPAndPi(t *testing.T) {
	isolateHome(t)
	root := t.TempDir()
	ompRoot := filepath.Join(root, "omp", "sessions")
	piRoot := filepath.Join(root, "pi", "sessions")
	t.Setenv("OMP_SESSIONS_ROOT", ompRoot)
	t.Setenv("PI_SESSIONS_ROOT", piRoot)
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("OMP_MODELS_DB", writeModelCacheFixture(t, "anthropic", `[{"id":"claude-x","contextWindow":1000000}]`))
	writePiModelFile(t, filepath.Join(root, "pi", "models-store.json"), `{
		"anthropic": {"models":[{"id":"claude-x","contextWindow":200000}]}
	}`)

	const filename = "2026-12-04T00-00-00_7d3c2a10-5b1e-4c8f-9a2d-0e6f4b8c1a95.jsonl"
	ompPath := filepath.Join(ompRoot, "-project", filename)
	piPath := filepath.Join(piRoot, "--project--", filename)
	advisor := filepath.Join(filepath.Dir(ompPath), "nested", "__advisor.scope-reminder.jsonl")
	otherOMP := filepath.Join(ompRoot, "-second-project", filename)
	now := time.Unix(1, 0)
	writeTranscript(t, ompPath, 250_000, now)
	writeTranscript(t, piPath, 60_000, now)
	writeTranscript(t, advisor, 100_000, now)
	writeTranscript(t, otherOMP, 500_000, now)

	for _, tc := range []struct {
		name       string
		adapter    provider.OpenTranscriptUsageProvider
		rootEnv    string
		path       string
		other      string
		tokens     int
		percentage string
	}{
		{"omp", Provider, "OMP_SESSIONS_ROOT", ompPath, piPath, 250_000, "25%"},
		{"pi", PiProvider, "PI_SESSIONS_ROOT", piPath, ompPath, 60_000, "30%"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			unclean := filepath.Dir(tc.path) + "/./" + filepath.Base(tc.path)
			if got := tc.adapter.ResolveOpenTranscriptUsage([]string{tc.other, advisor, unclean}); got != nil {
				t.Fatalf("unproven path supplied usage: %+v", got)
			}
			got := tc.adapter.ResolveOpenTranscriptUsage([]string{tc.other, tc.path, advisor, tc.path})
			if got == nil || got.ContextTokens != tc.tokens {
				t.Fatalf("got %+v, want %d tokens", got, tc.tokens)
			}
			if status := core.FormatUsageStatus(*got, core.FormatUsageOptions{}); !strings.Contains(status, tc.percentage) {
				t.Fatalf("status = %q, want %s", status, tc.percentage)
			}

			alias := filepath.Join(t.TempDir(), "sessions")
			if err := os.Symlink(filepath.Dir(filepath.Dir(tc.path)), alias); err != nil {
				t.Fatal(err)
			}
			t.Setenv(tc.rootEnv, alias)
			observed, err := filepath.EvalSymlinks(tc.path)
			if err != nil {
				t.Fatal(err)
			}
			got = tc.adapter.ResolveOpenTranscriptUsage([]string{observed})
			if got == nil || got.ContextTokens != tc.tokens {
				t.Fatalf("physical path %q with root %q: got %+v, want %d tokens", observed, alias, got, tc.tokens)
			}
		})
	}

	if got := Provider.ResolveOpenTranscriptUsage([]string{ompPath, ompPath, otherOMP}); got != nil {
		t.Fatalf("multiple open OMP transcripts supplied usage: %+v", got)
	}
}
