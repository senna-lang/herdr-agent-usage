/**
 * Tests for sidebar metadata write routing and retry behavior.
 */
package update

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/herdrcli"
	"github.com/senna-lang/herdr-agent-usage/internal/limits"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/claude"
	_ "modernc.org/sqlite"
)

func stringPtr(s string) *string { return &s }

func TestPaneCwdForUpdate_OMPPiPreferPaneCwdWithoutSession(t *testing.T) {
	paneCwd := "/project"
	foregroundCwd := "/project/.venv/lib"
	for _, agent := range []string{"omp", "pi"} {
		got := paneCwdForUpdate(herdrcli.PaneInfo{
			Agent:         stringPtr(agent),
			Cwd:           &paneCwd,
			ForegroundCwd: &foregroundCwd,
		})
		if got == nil || *got != paneCwd {
			t.Fatalf("%s: got %v want %q", agent, got, paneCwd)
		}
	}
}

func TestPaneCwdForUpdate_OtherAgentsPreferForegroundCwd(t *testing.T) {
	paneCwd := "/project"
	foregroundCwd := "/project/subdir"
	got := paneCwdForUpdate(herdrcli.PaneInfo{
		Agent:         stringPtr("codex"),
		Cwd:           &paneCwd,
		ForegroundCwd: &foregroundCwd,
	})
	if got == nil || *got != foregroundCwd {
		t.Fatalf("got %v want %q", got, foregroundCwd)
	}
}

func TestRunUpdate_RefreshesWorkingPane(t *testing.T) {
	root := t.TempDir()
	logPath := filepath.Join(root, "metadata.log")
	binPath := filepath.Join(root, "fake-herdr")
	script := `#!/bin/sh
if [ "$1" = pane ] && [ "$2" = get ]; then
  printf '%s\n' '{"result":{"pane":{"agent":"omp","agent_status":"working","label":"review-pane","cwd":"/tmp","tokens":{}}}}'
  exit 0
fi
if [ "$1" = pane ] && [ "$2" = report-metadata ]; then
  printf '%s\n' "$*" >> "$REVIEW_METADATA_LOG"
fi
`
	if err := os.WriteFile(binPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERDR_PANE_ID", "test-pane")
	t.Setenv("HERDR_BIN_PATH", binPath)
	t.Setenv("REVIEW_METADATA_LOG", logPath)
	t.Setenv("OMP_SESSIONS_ROOT", filepath.Join(root, "sessions"))
	t.Setenv("HOME", root)

	RunUpdate(false)

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("working pane produced no metadata refresh: %v", err)
	}
	if !strings.Contains(string(data), "--token title=review-pane") {
		t.Fatalf("metadata calls = %q", data)
	}
}

func TestKimi_RunUpdate_RefreshesWorkingPane_UndoClearsAndMissingRetains(t *testing.T) {
	const (
		paneID    = "pane-1"
		sessionID = "session-example"
		usage90k  = `{"type":"usage.record","agentId":"main","usageScope":"turn","usage":{"inputOther":90000,"inputCacheRead":0,"inputCacheCreation":0}}`
		undo      = `{"type":"context.undo","agentId":"main","count":1,"time":3}`
	)
	cases := []struct {
		name      string
		wire      string
		context   string
		wantClear bool
	}{
		{
			name:      "undo",
			wire:      usage90k + "\n" + undo + "\n",
			context:   "5h 88% · ⛁ 90k",
			wantClear: true,
		},
		{
			name:    "missing",
			context: "⛁ 90k",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			dir := filepath.Join(home, "sessions", "wd_project_123", sessionID)
			if err := os.MkdirAll(filepath.Join(dir, "agents", "main"), 0o700); err != nil {
				t.Fatal(err)
			}
			if tc.wire != "" {
				wirePath := filepath.Join(dir, "agents", "main", "wire.jsonl")
				if err := os.WriteFile(wirePath, []byte(tc.wire), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			entry, err := json.Marshal(struct {
				SessionID  string `json:"sessionId"`
				SessionDir string `json:"sessionDir"`
				WorkDir    string `json:"workDir"`
			}{sessionID, dir, "/tmp"})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(home, "session_index.jsonl"), append(entry, '\n'), 0o600); err != nil {
				t.Fatal(err)
			}
			pane := `{"result":{"pane":{"agent":"kimi","agent_status":"working","label":"review-pane","cwd":"/tmp","agent_session":{"kind":"id","value":"` + sessionID + `"},"tokens":{"context":"` + tc.context + `","context_meter":"⛁ 90k","cache_mid":"36%"}}}}`
			root := useSidebarQuotaConfig(t, "[ui]\nproviders = []\n")
			t.Setenv("KIMI_CODE_HOME", home)
			log := useQuotaHerdr(t, root, "", pane)
			RunUpdateForPane(paneID, false)
			data, err := os.ReadFile(log)
			if err != nil {
				t.Fatalf("working pane produced no metadata refresh: %v", err)
			}
			text := string(data)
			for _, name := range []string{"context", "context_meter", "cache_mid"} {
				cleared := strings.Contains(text, "--clear-token "+name+"\n")
				changed := strings.Contains(text, "--token "+name+"=")
				if cleared != tc.wantClear || changed {
					t.Fatalf("%s metadata = %q", name, text)
				}
			}
		})
	}
}

func TestRunUpdateForPane_DisabledQuotaKeepsHermesSessionBurnAndCache(t *testing.T) {
	root := useSidebarQuotaConfig(t, "[ui]\nproviders = []\n")
	db, err := sql.Open("sqlite", filepath.Join(root, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE sessions (
 id TEXT PRIMARY KEY, model TEXT, model_config TEXT,
 input_tokens INTEGER, output_tokens INTEGER, cache_read_tokens INTEGER,
 cache_write_tokens INTEGER, billing_provider TEXT, billing_mode TEXT,
 cost_status TEXT);
CREATE TABLE messages (
 id INTEGER PRIMARY KEY, session_id TEXT, role TEXT, content TEXT, active INTEGER);
INSERT INTO sessions VALUES
 ('hermes-session','model-x','{}',100000,25000,300000,50000,'llm-rosetta','chat_completions','unknown')`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	logPath := filepath.Join(root, "metadata.log")
	binPath := filepath.Join(root, "fake-herdr")
	script := `#!/bin/sh
if [ "$1" = pane ] && [ "$2" = get ]; then
  printf '%s\n' '{"result":{"pane":{"agent":"hermes","agent_session":{"agent":"hermes","kind":"id","value":"hermes-session"},"agent_status":"idle","cwd":"/tmp","tokens":{}}}}'
  exit 0
fi
if [ "$1" = pane ] && [ "$2" = report-metadata ]; then
  printf '%s\n' "$*" >> "$REVIEW_METADATA_LOG"
fi
`
	if err := os.WriteFile(binPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERDR_BIN_PATH", binPath)
	t.Setenv("REVIEW_METADATA_LOG", logPath)
	t.Setenv("HERMES_HOME", root)
	t.Setenv("HOME", root)

	RunUpdateForPane("p1", false)

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("Hermes pane produced no metadata: %v", err)
	}
	metadata := string(data)
	for _, want := range []string{
		"--token provider=llm-rosetta",
		"--token limit=Σ 475k",
		"--token cache_mid=cache hit 66.7%",
	} {
		if !strings.Contains(metadata, want) {
			t.Errorf("metadata missing %q: %q", want, metadata)
		}
	}
	if strings.Contains(metadata, "--token context=") {
		t.Errorf("unavailable context was published: %q", metadata)
	}
}

func TestWriteMetadataTokenWith_SkipsWhenServerCurrent(t *testing.T) {
	setCalls := 0
	clearCalls := 0
	writer := metadataTokenWriter{
		set: func(_, _, _, _ string) bool {
			setCalls++
			return true
		},
		clear: func(_, _, _ string) bool {
			clearCalls++
			return true
		},
	}

	current := map[string]string{"limit": "5h 72%"}
	writeMetadataTokenWith(writer, current, "w1:p1", "limit", "5h 72%", false)
	if setCalls != 0 || clearCalls != 0 {
		t.Fatalf("set=%d clear=%d", setCalls, clearCalls)
	}
	writeMetadataTokenWith(writer, current, "w1:p1", "limit", "5h 60%", false)
	if setCalls != 1 || clearCalls != 0 {
		t.Fatalf("set=%d clear=%d", setCalls, clearCalls)
	}
}

func TestWriteMetadataTokenWith_WritesWhenServerLacksToken(t *testing.T) {
	setCalls := 0
	writer := metadataTokenWriter{
		set: func(_, _, _, _ string) bool {
			setCalls++
			return true
		},
		clear: func(_, _, _ string) bool { return true },
	}

	writeMetadataTokenWith(writer, nil, "w1:p1", "provider", "claude", false)
	if setCalls != 1 {
		t.Fatalf("set=%d", setCalls)
	}
}

func TestWriteMetadataTokenWith_ClearOfAbsentTokenIsNoOp(t *testing.T) {
	setCalls := 0
	clearCalls := 0
	writer := metadataTokenWriter{
		set: func(_, _, _, _ string) bool {
			setCalls++
			return true
		},
		clear: func(_, _, _ string) bool {
			clearCalls++
			return true
		},
	}

	writeMetadataTokenWith(writer, nil, "w1:p1", "context", "", false)
	if setCalls != 0 || clearCalls != 0 {
		t.Fatalf("set=%d clear=%d", setCalls, clearCalls)
	}
	writeMetadataTokenWith(writer, map[string]string{"context": "old"}, "w1:p1", "context", "", false)
	if setCalls != 0 || clearCalls != 1 {
		t.Fatalf("set=%d clear=%d", setCalls, clearCalls)
	}
}

func TestFormatSidebarProviderWith_PayAsYouGoNamesBackendOnly(t *testing.T) {
	backendFor := func(providerID string, pane limits.OpenPaneSnapshot) string {
		return "deepseek"
	}
	// The backend replaces the harness rather than appending to it: the
	// sidebar is too narrow to carry both.
	got := formatSidebarProviderWith(backendFor, "opencode", "opencode", limits.OpenPaneSnapshot{})
	if got != "deepseek" {
		t.Fatalf("got %q want %q", got, "deepseek")
	}
}

func TestFormatSidebarProviderWith_SubscriptionKeepsHarnessOnly(t *testing.T) {
	// Subscription panes, non-OpenCode panes, and unresolvable sessions all
	// fall back to the bare harness name.
	backendFor := func(providerID string, pane limits.OpenPaneSnapshot) string {
		return ""
	}
	if got := formatSidebarProviderWith(backendFor, "claude", "claude", limits.OpenPaneSnapshot{}); got != "claude" {
		t.Fatalf("got %q want %q", got, "claude")
	}
}

func TestFormatSidebarProviderWith_EmptyAgentRendersNothing(t *testing.T) {
	backendFor := func(providerID string, pane limits.OpenPaneSnapshot) string {
		return "deepseek"
	}
	if got := formatSidebarProviderWith(backendFor, "", "opencode", limits.OpenPaneSnapshot{}); got != "" {
		t.Fatalf("got %q want empty", got)
	}
}

func TestFormatSidebarProviderWith_OMPPiNameCurrentBackend(t *testing.T) {
	backendFor := func(providerID string, pane limits.OpenPaneSnapshot) string {
		return "deepseek"
	}
	if got := formatSidebarProviderWith(backendFor, "omp", "omp", limits.OpenPaneSnapshot{}); got != "deepseek" {
		t.Fatalf("omp: got %q want deepseek", got)
	}
	if got := formatSidebarProviderWith(backendFor, "pi", "pi", limits.OpenPaneSnapshot{}); got != "deepseek" {
		t.Fatalf("pi: got %q want deepseek", got)
	}
}

func TestFormatSidebarProviderWith_OMPPiWithoutBackendRendersNothing(t *testing.T) {
	backendFor := func(providerID string, pane limits.OpenPaneSnapshot) string { return "" }
	if got := formatSidebarProviderWith(backendFor, "omp", "omp", limits.OpenPaneSnapshot{}); got != "" {
		t.Fatalf("omp: got %q want empty", got)
	}
	if got := formatSidebarProviderWith(backendFor, "pi", "pi", limits.OpenPaneSnapshot{}); got != "" {
		t.Fatalf("pi: got %q want empty", got)
	}
}

func TestSidebarSecondRowContract(t *testing.T) {
	five, seven := 300, 10080
	tests := []struct {
		name                  string
		mode                  limits.BillingMode
		fallback, display     string
		providerLimits        *limits.ProviderLimits
		tokens, cost          float64
		hasSessionBilling     bool
		wantProvider, wantLim string
	}{
		{
			name: "Claude subscription uses provider and shortest numeric window",
			mode: limits.BillingSubscription, fallback: "claude", display: "claude",
			providerLimits: &limits.ProviderLimits{
				Windows: []limits.LimitWindow{{Slot: limits.SlotPrimary, UsedPercentage: 66, WindowMinutes: &seven},
					{Slot: limits.SlotSecondary, UsedPercentage: 13, WindowMinutes: &five},
				},
			},
			wantProvider: "claude", wantLim: "5h 87%",
		},
		{
			name: "routed harness subscription names billing provider",
			mode: limits.BillingSubscription, fallback: "omp", display: "opencode-go",
			providerLimits: &limits.ProviderLimits{
				Windows: []limits.LimitWindow{{Slot: limits.SlotPrimary, UsedPercentage: 0, WindowMinutes: &five}},
			},
			wantProvider: "opencode-go", wantLim: "5h 100%",
		},
		{
			name: "Codex subscription keeps provider supplied seven day minimum",
			mode: limits.BillingSubscription, fallback: "codex", display: "codex",
			providerLimits: &limits.ProviderLimits{
				Windows: []limits.LimitWindow{{Slot: limits.SlotPrimary, UsedPercentage: 67, WindowMinutes: &seven}},
			},
			wantProvider: "codex", wantLim: "7d 33%",
		},
		{
			name: "Grok subscription uses its seven day provider window",
			mode: limits.BillingSubscription, fallback: "omp", display: "grok",
			providerLimits: &limits.ProviderLimits{
				Windows: []limits.LimitWindow{{Slot: limits.SlotPrimary, UsedPercentage: 86, WindowMinutes: &seven}},
			},
			wantProvider: "grok", wantLim: "7d 14%",
		},
		{
			name: "unknown billing preserves fail open subscription display",
			mode: limits.BillingUnknown, fallback: "opencode", display: "",
			providerLimits: &limits.ProviderLimits{
				Windows: []limits.LimitWindow{{Slot: limits.SlotPrimary, UsedPercentage: 20, WindowMinutes: &five}},
			},
			wantProvider: "opencode", wantLim: "5h 80%",
		},
		{
			name: "unknown billing with recorded session facts shows backend burn",
			mode: limits.BillingUnknown, fallback: "llm-rosetta", display: "",
			tokens: 475_000, hasSessionBilling: true,
			wantProvider: "llm-rosetta", wantLim: "Σ 475k",
		},
		{
			name: "token only API burn omits dollars",
			mode: limits.BillingPayAsYouGo, fallback: "deepseek", display: "",
			tokens: 425_000, hasSessionBilling: true,
			wantProvider: "deepseek", wantLim: "Σ 425k",
		},
		{
			name: "cost capable harness includes dollars",
			mode: limits.BillingPayAsYouGo, fallback: "deepseek", display: "",
			tokens: 425_000, cost: 0.04, hasSessionBilling: true,
			wantProvider: "deepseek", wantLim: "Σ 425k $0.04",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			providerText, limitText := formatSidebarBillingTokens(
				tt.mode, tt.fallback, tt.display, tt.providerLimits,
				tt.tokens, tt.cost, tt.hasSessionBilling, 1_800_000_000_000, "",
			)
			if providerText != tt.wantProvider || limitText != tt.wantLim {
				t.Fatalf("got provider=%q limit=%q, want provider=%q limit=%q", providerText, limitText, tt.wantProvider, tt.wantLim)
			}
		})
	}
}

func TestResolveSidebarAccountLabel_PrefersEmailOverLabel(t *testing.T) {
	dir := t.TempDir()
	jsonPath := dir + "/.claude.json"
	if err := os.WriteFile(jsonPath, []byte(`{"oauthAccount":{"emailAddress":"you@example.com"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	profile := claude.ClaudeProfile{ID: "claude", Label: "My Work Account", JSONPath: jsonPath}
	if got := resolveSidebarAccountLabel(profile); got != "you@example.com" {
		t.Fatalf("got %q want email", got)
	}
}

func TestResolveSidebarAccountLabel_FallsBackToLabelWithoutEmail(t *testing.T) {
	profile := claude.ClaudeProfile{ID: "claude-secondary", Label: "claude-secondary", JSONPath: t.TempDir() + "/missing.json"}
	if got := resolveSidebarAccountLabel(profile); got != "claude-secondary" {
		t.Fatalf("got %q want label fallback", got)
	}
}

func TestCombineLimitAndContext(t *testing.T) {
	cases := []struct{ limitText, statusText, want string }{
		{"5h 88%", "⛁ 14% (136k)", "5h 88% · ⛁ 14% (136k)"},
		{"", "⛁ 14% (136k)", "⛁ 14% (136k)"},
		{"5h 88%", "", "5h 88%"},
		{"", "", ""},
	}
	for _, c := range cases {
		if got := combineLimitAndContext(c.limitText, c.statusText); got != c.want {
			t.Fatalf("combineLimitAndContext(%q, %q) = %q, want %q", c.limitText, c.statusText, got, c.want)
		}
	}
}

func TestReserveColumnsFor(t *testing.T) {
	base := 20
	got := reserveColumnsFor(&base, "you@example.com")
	if got == nil {
		t.Fatal("want non-nil budget")
	}
	// 20 - (15 for the email + 3 for " · ") = 2, floored to 3.
	if *got != 3 {
		t.Fatalf("got %d want 3 (floored)", *got)
	}

	wide := 60
	got = reserveColumnsFor(&wide, "you@example.com")
	if *got != 60-len("you@example.com")-3 {
		t.Fatalf("got %d want %d", *got, 60-len("you@example.com")-3)
	}

	if got := reserveColumnsFor(nil, "you@example.com"); got != nil {
		t.Fatal("nil budget must stay nil")
	}
	if got := reserveColumnsFor(&wide, ""); *got != wide {
		t.Fatal("empty prefix must not shrink the budget")
	}
}

// Herdr can report agents usagebar has no provider for. $title stands in for
// Herdr's own tab/pane tokens, so skipping such a pane leaves its row blank.
func TestRunUpdateForPane_UnregisteredAgentWritesTitleAndProvider(t *testing.T) {
	// A working pane normally keeps its last values between reads. An
	// unregistered agent has nothing to re-read, so it must clear them too.
	for _, status := range []string{"idle", "working"} {
		t.Run(status, func(t *testing.T) {
			root := t.TempDir()
			logPath := filepath.Join(root, "metadata.log")
			binPath := filepath.Join(root, "fake-herdr")
			script := `#!/bin/sh
if [ "$1" = pane ] && [ "$2" = get ]; then
  printf '%s\n' '{"result":{"pane":{"agent":"my-agent","agent_status":"` + status + `","label":"review-pane","cwd":"/tmp","tokens":{"limit":"5h 88%","context":"10%","cache_high":"cache hit 90%","limit_high":"5h 88%","limit_5h_low":"8% 3h","context_meter":"⛁ 10%"}}}}'
  exit 0
fi
if [ "$1" = pane ] && [ "$2" = report-metadata ]; then
  printf '%s\n' "$*" >> "$REVIEW_METADATA_LOG"
fi
`
			if err := os.WriteFile(binPath, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("HERDR_BIN_PATH", binPath)
			t.Setenv("REVIEW_METADATA_LOG", logPath)
			t.Setenv("HOME", root)

			RunUpdateForPane("p1", false)

			data, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatalf("unregistered agent pane produced no metadata: %v", err)
			}
			// Tokens left over from a previous agent in the same pane must not sit
			// beside the new agent's name.
			for _, want := range []string{
				"--token title=review-pane",
				"--token provider=my-agent",
				"--clear-token limit",
				"--clear-token limit_high",
				"--clear-token limit_5h_low",
				"--clear-token context",
				"--clear-token context_meter",
				"--clear-token cache_high",
			} {
				if !strings.Contains(string(data), want) {
					t.Errorf("metadata missing %q: %q", want, data)
				}
			}
		})
	}
}
