/**
 * Tests for Claude provider session-kind interpretation.
 */
package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/provider"
)

func TestProvider_AgentID(t *testing.T) {
	if Provider.AgentID() != "claude" {
		t.Fatalf("got %q", Provider.AgentID())
	}
}

func TestProvider_NullCases(t *testing.T) {
	if Provider.ResolveUsage(provider.UsageResolveInput{
		Session: &provider.AgentSession{Kind: "path", Value: "/tmp/x"},
	}) != nil {
		t.Fatal("expected nil for non-id kind")
	}
	if Provider.ResolveUsage(provider.UsageResolveInput{
		Session: &provider.AgentSession{Kind: "id", Value: ""},
	}) != nil {
		t.Fatal("expected nil for empty value")
	}
	if Provider.ResolveUsage(provider.UsageResolveInput{Session: nil}) != nil {
		t.Fatal("expected nil for no session")
	}
	if Provider.ResolveUsage(provider.UsageResolveInput{
		Session: &provider.AgentSession{Kind: "id", Value: "00000000-0000-0000-0000-000000000000"},
	}) != nil {
		t.Fatal("expected nil for unknown UUID")
	}
}

const providerTestSessionID = "7d3c2a10-5b1e-4c8f-9a2d-0e6f4b8c1a95"

// writeProviderTranscript writes the session file with one assistant usage row
// followed by a valid 64 KiB metadata line. Resolution must scan past the
// metadata line to reach the usage row.
func writeProviderTranscript(t *testing.T, root string, row map[string]int) {
	t.Helper()
	path := writeSessionFile(t, root, "-home-user-proj", providerTestSessionID)
	meta, err := json.Marshal(map[string]any{
		"type": "ai-title", "aiTitle": strings.Repeat("t", 64*1024),
	})
	if err != nil {
		t.Fatal(err)
	}
	content := assistantLine(false, "claude-sonnet-5", row) + "\n" + string(meta) + "\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func resolveProviderSession(kind, value string) *core.ContextUsage {
	return Provider.ResolveUsage(provider.UsageResolveInput{
		Session: &provider.AgentSession{Kind: kind, Value: value},
	})
}

// assertProviderUsage checks the mapped provider output: exact context tokens,
// the claude-sonnet-5 1M window, and the session cache counters.
func assertProviderUsage(t *testing.T, got *core.ContextUsage, contextTokens, fresh, cacheRead, cacheCreation int) {
	t.Helper()
	if got == nil {
		t.Fatal("expected usage, got nil")
	}
	if got.ContextTokens != contextTokens || got.Compacted {
		t.Fatalf("context=%d compacted=%v, want context=%d", got.ContextTokens, got.Compacted, contextTokens)
	}
	if got.WindowTokens == nil {
		t.Fatal("window nil, want 1000000")
	}
	if *got.WindowTokens != 1_000_000 {
		t.Fatalf("window=%d, want 1000000", *got.WindowTokens)
	}
	sc := got.SessionCache
	if sc == nil || sc.FreshInputTokens != fresh || sc.ReadTokens != cacheRead || sc.CreationTokens != cacheCreation {
		t.Fatalf("session cache=%+v, want fresh=%d read=%d creation=%d", sc, fresh, cacheRead, cacheCreation)
	}
}

// TestProvider_ProjectsRootDefaultAndOverride proves that the id-kind path reads
// $HOME/.claude/projects when CLAUDE_PROJECTS_ROOT is unset, that the override
// replaces that root when set, and that only kind "id" reads a transcript.
func TestProvider_ProjectsRootDefaultAndOverride(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_PROJECTS_ROOT", "")
	if err := os.Unsetenv("CLAUDE_PROJECTS_ROOT"); err != nil {
		t.Fatal(err)
	}

	writeProviderTranscript(t, filepath.Join(home, ".claude", "projects"), map[string]int{
		"input_tokens": 1000, "cache_read_input_tokens": 200000,
		"cache_creation_input_tokens": 0, "output_tokens": 50,
	})
	// Default root: 1000 + 200000 + 0 context tokens.
	assertProviderUsage(t, resolveProviderSession("id", providerTestSessionID), 201_000, 1_000, 200_000, 0)

	override := t.TempDir()
	t.Setenv("CLAUDE_PROJECTS_ROOT", override)
	writeProviderTranscript(t, override, map[string]int{
		"input_tokens": 3000, "cache_read_input_tokens": 50000,
		"cache_creation_input_tokens": 4000, "output_tokens": 10,
	})
	// Override wins over the HOME copy of the same session: 3000 + 50000 + 4000.
	assertProviderUsage(t, resolveProviderSession("id", providerTestSessionID), 57_000, 3_000, 50_000, 4_000)

	// Only kind "id" reads a transcript, even when the value is a real fixture ID.
	for _, kind := range []string{"path", "ID"} {
		if got := resolveProviderSession(kind, providerTestSessionID); got != nil {
			t.Fatalf("kind %q resolved usage: %+v", kind, got)
		}
	}

	// An override without this session must not fall back to HOME.
	t.Setenv("CLAUDE_PROJECTS_ROOT", t.TempDir())
	if got := resolveProviderSession("id", providerTestSessionID); got != nil {
		t.Fatalf("empty override fell back to HOME: %+v", got)
	}
}

// TestProvider_MissingHomeWithoutOverrideSkipsRelativeRoot proves that with no
// HOME and no override the provider does not read a relative .claude/projects
// directory from the working directory.
func TestProvider_MissingHomeWithoutOverrideSkipsRelativeRoot(t *testing.T) {
	cwd := t.TempDir()
	writeProviderTranscript(t, filepath.Join(cwd, ".claude", "projects"), map[string]int{
		"input_tokens": 1000, "cache_read_input_tokens": 200000,
		"cache_creation_input_tokens": 0, "output_tokens": 50,
	})
	t.Chdir(cwd)
	t.Setenv("HOME", "")
	t.Setenv("CLAUDE_PROJECTS_ROOT", "")
	if err := os.Unsetenv("CLAUDE_PROJECTS_ROOT"); err != nil {
		t.Fatal(err)
	}
	if got := resolveProviderSession("id", providerTestSessionID); got != nil {
		t.Fatalf("resolved usage without HOME: %+v", got)
	}
}

func TestOpenTranscriptClaudeExactCustomProjects(t *testing.T) {
	ambient := filepath.Join(t.TempDir(), "projects")
	custom := filepath.Join(t.TempDir(), "projects")
	t.Setenv("CLAUDE_PROJECTS_ROOT", ambient)
	writeProviderTranscript(t, ambient, map[string]int{"input_tokens": 500_000})
	writeProviderTranscript(t, custom, map[string]int{
		"input_tokens": 50_000, "cache_read_input_tokens": 150_000,
		"cache_creation_input_tokens": 50_000, "output_tokens": 42,
	})
	const project = "-home-user-proj"
	exact := filepath.Join(custom, project, providerTestSessionID+".jsonl")
	subagent := writeSessionFile(t, filepath.Join(custom, project, providerTestSessionID), "subagents", providerTestSessionID)
	malformed := writeSessionFile(t, custom, project, "not-a-uuid")
	for _, path := range []string{subagent, malformed} {
		if err := os.WriteFile(path, []byte(assistantLine(false, "", nil)+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := Provider.ResolveOpenTranscriptUsage([]string{path}); got != nil {
			t.Fatalf("unproven path %q supplied usage: %+v", path, got)
		}
	}

	got := Provider.ResolveOpenTranscriptUsage([]string{subagent, malformed, exact})
	assertProviderUsage(t, got, 250_000, 50_000, 150_000, 50_000)
	if status := core.FormatUsageStatus(*got, core.FormatUsageOptions{}); !strings.Contains(status, "25%") {
		t.Fatalf("status = %q, want 25%%", status)
	}
}
