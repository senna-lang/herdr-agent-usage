package update

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/herdrcli"
	"github.com/senna-lang/herdr-agent-usage/internal/limits"
	"github.com/senna-lang/herdr-agent-usage/internal/provider"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/claude"
)

func useSidebarQuotaConfig(t *testing.T, config string) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("HERDR_PLUGIN_CONFIG_DIR", root)
	t.Setenv("USAGEBAR_STATE_DIR", filepath.Join(root, "state"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(root, ".claude"))
	if err := os.WriteFile(filepath.Join(root, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

func useQuotaHerdr(t *testing.T, root, listed, pane string) string {
	t.Helper()
	bin := filepath.Join(root, "fake-herdr")
	const script = `#!/bin/sh
case "$1 $2" in
  'pane list') [ -n "$QUOTA_PANES" ] || exit 1; printf '%s\n' "$QUOTA_PANES";;
  'pane get') printf '%s\n' "$QUOTA_PANE";;
  'pane layout')
    if [ -n "$QUOTA_REBIND_ON_LAYOUT" ]; then
      : > "$QUOTA_REBIND_ON_LAYOUT" || exit 1
      printf '%s\n' '{"result":{"layout":{"area":{"x":40}}}}'
    fi
    ;;
  'pane report-metadata') printf '%s\n' "$*" >> "$QUOTA_METADATA";;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(root, "metadata.log")
	t.Setenv("HERDR_BIN_PATH", bin)
	t.Setenv("QUOTA_PANES", listed)
	t.Setenv("QUOTA_PANE", pane)
	t.Setenv("QUOTA_METADATA", log)
	t.Setenv("QUOTA_REBIND_ON_LAYOUT", "")
	return log
}

func quotaMetadata(t *testing.T, log string) string {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRunUpdateForPane_DisabledQuotaClearsWorkingSubscription(t *testing.T) {
	root := useSidebarQuotaConfig(t, `[ui]
providers = ["codex"]
[[claude.profiles]]
id = "codex"
config_dir = "~/.claude"
`)
	log := useQuotaHerdr(t, root, "", `{"result":{"pane":{"agent":"claude","agent_status":"working","tokens":{
  "limit":"5h 72%","limit_mid":"5h 72%","limit_5h_mid":"72% 2h",
  "context":"⛁ 14% (136k)","context_meter":"⛁ 14% (136k)","cache_mid":"cache hit 65%"
}}}}`)

	RunUpdateForPane("p1", false)

	metadata := quotaMetadata(t, log)
	for _, name := range []string{"limit", "limit_mid", "limit_5h_mid"} {
		if !strings.Contains(metadata, "--clear-token "+name+"\n") {
			t.Errorf("stale %s was not cleared from working pane: %q", name, metadata)
		}
	}
	for _, name := range []string{"context", "context_meter", "cache_mid"} {
		if strings.Contains(metadata, "--clear-token "+name+"\n") {
			t.Errorf("nonquota %s was cleared: %q", name, metadata)
		}
	}
}

func TestStartup_DisabledQuotaStripsPrefixAndKeepsAccount(t *testing.T) {
	for _, tt := range []struct {
		name, session, status, label, context, meter, band5h, band7d, wantContext string
	}{
		{
			name: "resolved working", session: "session-work", status: "working", label: "wrong account",
			context: "5h 75% · 7d 25% · ⛁ 14% (136k)", meter: "⛁ 14% (136k)", wantContext: "--token context=⛁ 14% (136k)\n",
			band5h: "5h ▰▰▰▰▰▰▱▱ 75% 1h", band7d: "25% 2d",
		},
		{
			name: "unresolved idle", session: "missing", status: "idle", label: "work",
			context: "5h 75% · 7d 25% · ⛁ 14% (136k)", meter: "⛁ 14% (136k)", wantContext: "--token context=⛁ 14% (136k)\n",
			band5h: "5h ▰▰▰▰▰▰▱▱ 75% 1h", band7d: "25% 2d",
		},
		{
			name: "quota-only context while working", session: "session-work", status: "working", label: "work",
			context: "5h 75% · 7d 25%", wantContext: "--clear-token context\n",
			band5h: "5h ▰▰▰▰▰▰▱▱ 75% 1h", band7d: "25% 2d",
		},
		{
			name: "compact one-window context with no reset", session: "session-work", status: "working", label: "work",
			context: "72%", band5h: "72%", wantContext: "--clear-token context\n",
		},
		{
			name: "standalone context percentage is not a quota", session: "session-work", status: "working", label: "work",
			context: "72%", band5h: "72% 2h",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := useSidebarQuotaConfig(t, `[ui]
providers = []
[[claude.profiles]]
id = "home"
config_dir = "~/.claude"
[[claude.profiles]]
id = "work"
label = "work"
config_dir = "~/claude-work"
`)
			project := filepath.Join(root, "claude-work", "projects", "-tmp")
			if err := os.MkdirAll(project, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(project, "session-work.jsonl"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			log := useQuotaHerdr(t, root, `{"result":{"panes":[{"pane_id":"p1","agent":"claude"}]}}`,
				`{"result":{"pane":{"agent":"claude","agent_status":"`+tt.status+`","agent_session":{"kind":"id","value":"`+tt.session+`"},"tokens":{
  "limit":"`+tt.label+`","limit_low":"`+tt.label+`","limit_5h_high":"`+tt.band5h+`","limit_7d_low":"`+tt.band7d+`",
  "context":"`+tt.context+`","context_meter":"`+tt.meter+`","cache_mid":"cache hit 65%"
}}}}`)

			RepublishOpenAgentPanes()

			metadata := quotaMetadata(t, log)
			for _, want := range []string{"--token limit_high=work\n", "--clear-token limit_5h_high\n"} {
				if !strings.Contains(metadata, want) {
					t.Errorf("missing %q: %q", want, metadata)
				}
			}
			if tt.band7d != "" && !strings.Contains(metadata, "--clear-token limit_7d_low\n") {
				t.Errorf("stale 7d band was not cleared: %q", metadata)
			}
			if tt.wantContext != "" {
				if !strings.Contains(metadata, tt.wantContext) {
					t.Errorf("missing %q: %q", tt.wantContext, metadata)
				}
			} else if strings.Contains(metadata, "--clear-token context\n") || strings.Contains(metadata, "--token context=") {
				t.Errorf("standalone context was overwritten: %q", metadata)
			}
			if tt.label != "work" && !strings.Contains(metadata, "--token limit=work\n") {
				t.Errorf("not updated to the resolved account label: %q", metadata)
			}
			for _, name := range []string{"limit", "context_meter", "cache_mid"} {
				if strings.Contains(metadata, "--clear-token "+name+"\n") {
					t.Errorf("cleared nonquota %s: %q", name, metadata)
				}
			}
		})
	}
}

func TestPublishCollectedLimits_DisabledQuotaPreservesBurnAndContext(t *testing.T) {
	root := useSidebarQuotaConfig(t, `[ui]
providers = []
[[claude.profiles]]
id = "home"
config_dir = "~/.claude"
[[claude.profiles]]
id = "work"
config_dir = "~/claude-work"
`)
	useQuotaHerdr(t, root, `{"result":{"panes":[{"pane_id":"subscription","agent":"claude"},{"pane_id":"account","agent":"claude"},{"pane_id":"payg","agent":"claude"}]}}`, "")
	panes := map[string]map[string]string{
		"subscription": {
			"limit": "5h 72%", "limit_mid": "5h 72%", "limit_5h_mid": "72% 2h",
			// No reset is shown on a narrow context meter. The recorded quota
			// band includes a reset, so it doesn't corroborate this percentage.
			"context": "72%",
		},
		"account": {
			"limit": "work", "limit_mid": "work", "limit_5h_mid": "72% 2h",
		},
		"payg": {
			"limit": "Σ 230k $0.30", "limit_high": "Σ 230k $0.30", "limit_low": "5h 15%", "limit_5h_low": "15% 1h",
			"context": "Σ 230k $0.30 · ⛁ 20% (40k)", "context_meter": "⛁ 20% (40k)",
		},
	}
	writer := metadataTokenWriter{
		set: func(id, _, name, value string) bool {
			panes[id][name] = value
			return true
		},
		clear: func(id, _, name string) bool {
			delete(panes[id], name)
			return true
		},
	}
	agent := "claude"
	PublishCollectedLimitsWith(writer, func(id string) herdrcli.PaneInfo {
		return herdrcli.PaneInfo{Agent: &agent, Tokens: panes[id]}
	}, []limits.ProviderLimits{{Family: "claude", ProviderID: "claude", Windows: []limits.LimitWindow{window(7, 300).InSlot(limits.SlotPrimary)}}}, 0)

	for _, tc := range []struct{ pane, name, want string }{
		{"subscription", "limit", ""},
		{"subscription", "limit_mid", ""},
		{"subscription", "limit_5h_mid", ""},
		{"subscription", "context", "72%"},
		{"account", "limit", "work"},
		{"account", "limit_high", "work"},
		{"account", "limit_mid", ""},
		{"account", "limit_5h_mid", ""},
		{"payg", "limit", "Σ 230k $0.30"},
		{"payg", "limit_high", "Σ 230k $0.30"},
		{"payg", "limit_low", ""},
		{"payg", "limit_5h_low", ""},
		{"payg", "context", "Σ 230k $0.30 · ⛁ 20% (40k)"},
	} {
		if got := panes[tc.pane][tc.name]; got != tc.want {
			t.Errorf("%s/%s = %q, want %q", tc.pane, tc.name, got, tc.want)
		}
	}
}

func TestDisabledQuotaContextIdentity(t *testing.T) {
	const quota = "Fable · Pro 7d 14%"
	const meter = "⛁ 14% (136k)"
	for _, tc := range []struct {
		name, context, raw, band, want string
	}{
		{"no fixed band", quota, "", "", ""},
		{"visible meter", quota + " · " + meter, meter, "", meter},
		{"old hidden meter", quota, meter, "", ""},
		{"independent band lookalike", "72%", "", "72%", "72%"},
		{"different prefix", "Other · " + meter, meter, "", "Other · " + meter},
		{"different meter", quota + " · 33%", meter, "", quota + " · 33%"},
		{"burn", "Σ 230k $0.30", "", "", "Σ 230k $0.30"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tokens := map[string]string{
				"limit": "work", "context": tc.context, "context_quota": quota,
				"context_meter": tc.raw, "limit_5h_mid": tc.band,
			}
			writer := metadataTokenWriter{
				set:   func(_, _, name, value string) bool { tokens[name] = value; return true },
				clear: func(_, _, name string) bool { delete(tokens, name); return true },
			}
			for pass := 1; pass <= 2; pass++ {
				clearDisabledQuotaTokens(writer, "p1", tokens, true, false)
				if tokens["context"] != tc.want || tokens["context_quota"] != "" || tokens["context_meter"] != tc.raw || tokens["limit"] != "work" {
					t.Errorf("pass %d: want context %q with raw meter %q and account intact, got %v", pass, tc.want, tc.raw, tokens)
				}
			}
		})
	}
}

func TestRunUpdateForPane_WorkingQuotaPrefix(t *testing.T) {
	root, profiles := useDuplicateClaudeSession(t, `["claude"]`)
	for _, key := range []string{
		"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_MANTLE", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY",
		"ANTHROPIC_BASE_URL", "ANTHROPIC_AWS_BASE_URL", "ANTHROPIC_BEDROCK_BASE_URL", "ANTHROPIC_BEDROCK_MANTLE_BASE_URL",
		"ANTHROPIC_VERTEX_BASE_URL", "ANTHROPIC_FOUNDRY_BASE_URL",
	} {
		t.Setenv(key, "")
	}
	home, haveHome := findClaudeProfile(profiles, "home")
	work, haveWork := findClaudeProfile(profiles, "work")
	if !haveHome || !haveWork {
		t.Fatal("missing home or work fixture profile")
	}
	if err := os.Remove(filepath.Join(home.ProjectsRoot, "repo", duplicateClaudeSession+".jsonl")); err != nil {
		t.Fatal(err)
	}
	const quota = `{"cachedUsageUtilization":{"utilization":{"five_hour":{"utilization":40}}}}`
	if err := os.WriteFile(work.JSONPath, []byte(quota), 0o600); err != nil {
		t.Fatal(err)
	}
	log := useQuotaHerdr(t, root, "", fmt.Sprintf(`{"result":{"pane":{"agent":"claude","agent_status":"working","cwd":%q,
		"agent_session":{"kind":"id","value":%q},"tokens":{}}}}`, root, duplicateClaudeSession))

	RunUpdateForPane("p1", false)

	metadata := quotaMetadata(t, log)
	for _, want := range []string{"--token limit=work-account\n", "--token context=5h 60% · ", "--token context_quota=5h 60%\n"} {
		if !strings.Contains(metadata, want) {
			t.Errorf("working pane missing %q: %q", want, metadata)
		}
	}
}

func TestPublishCollectedLimits_QuotaUsesRoutedOwner(t *testing.T) {
	root := useSidebarQuotaConfig(t, "[ui]\nproviders = [\"codex\"]\n")
	session := filepath.Join(root, "routed.jsonl")
	if err := os.WriteFile(session, []byte(`{"type":"message","message":{"role":"assistant","provider":"openai-codex-oauth","model":"gpt","usage":{"totalTokens":100}}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	useQuotaHerdr(t, root, `{"result":{"panes":[{"pane_id":"routed","agent":"omp","agent_session":{"kind":"path","value":"`+session+`"}}]}}`, "")
	tokens := map[string]string{"limit": "5h 50%", "limit_5h_mid": "50%"}
	agent := "omp"
	pane := herdrcli.PaneInfo{Agent: &agent, AgentSession: &provider.AgentSession{Kind: "path", Value: session}, Tokens: tokens}
	getPane := func(string) herdrcli.PaneInfo { return pane }
	writer := metadataTokenWriter{
		set:   func(_, _, name, value string) bool { tokens[name] = value; return true },
		clear: func(_, _, name string) bool { delete(tokens, name); return true },
	}
	PublishCollectedLimitsWith(writer, getPane, []limits.ProviderLimits{{Family: "codex", ProviderID: "codex", Windows: []limits.LimitWindow{window(20, 300).InSlot(limits.SlotPrimary)}}}, 0)
	if got := tokens["limit"]; got != "5h 80%" {
		t.Fatalf("route to the allowed quota owner did not refresh $limit: %q", got)
	}

	for _, tt := range []struct {
		name, settings string
		missingSession bool
	}{
		{name: "route owner disabled", settings: `["claude"]`},
		{name: "all quota disabled", settings: `[]`},
		{name: "missing route", settings: `["codex"]`, missingSession: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.missingSession {
				if err := os.Remove(session); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(root, "config.toml"), []byte("[ui]\nproviders = "+tt.settings+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			tokens["limit"] = "5h 72%"
			tokens["limit_5h_mid"] = "72%"
			PublishCollectedLimitsWith(writer, getPane, []limits.ProviderLimits{{Family: "codex", ProviderID: "codex", Windows: []limits.LimitWindow{window(30, 300).InSlot(limits.SlotPrimary)}}}, 0)
			if got := tokens["limit"]; got != "" {
				t.Fatalf("pane without an allowed route kept $limit: %q", got)
			}
		})
	}
}

func TestPublishCollectedLimits_QuotaMatchesFamilyWhenProfileIDsCollide(t *testing.T) {
	rows := []limits.ProviderLimits{
		{Family: "claude", ProviderID: "codex", Windows: []limits.LimitWindow{window(20, 300).InSlot(limits.SlotPrimary)}},
		{Family: "codex", ProviderID: "codex", Windows: []limits.LimitWindow{window(90, 300).InSlot(limits.SlotPrimary)}},
	}
	panes := []LimitPublishPane{
		{PaneID: "p1", Resolved: true, LimitsProviderID: "codex", QuotaFamily: "claude"},
		{PaneID: "p2", Resolved: true, LimitsProviderID: "codex", QuotaFamily: "codex"},
	}
	got := LimitPublishTargets(rows, panes, 0, "")
	if len(got) != 2 || got[0].LimitToken != "5h 80%" || got[1].LimitToken != "5h 10%" {
		t.Fatalf("cross-family id collision misattributed quota: %#v", got)
	}
}

func TestCollectWatchProviders_MissingPaneSnapshotsKeepQuotaPolicy(t *testing.T) {
	for _, tt := range []struct{ setting, want string }{
		{`["claude"]`, "claude"},
		{`["claude", "typo"]`, ""},
		{`[]`, ""},
	} {
		t.Run(tt.setting, func(t *testing.T) {
			root := useSidebarQuotaConfig(t, "[ui]\nproviders = "+tt.setting+"\n")
			useQuotaHerdr(t, root, "", "")
			got := collectWatchProviders(nil, 0, limits.ResolvedQuotaPolicy().Families)
			if tt.want == "" {
				if len(got) != 0 {
					t.Fatalf("missing panes expanded denied quotas: %+v", got)
				}
			} else if len(got) != 1 || got[0].ProviderID != tt.want {
				t.Fatalf("missing panes lost allowed quota %s: %+v", tt.want, got)
			}
		})
	}
}

func TestCollectWatch_ReportsChangedQuotaPolicyErrors(t *testing.T) {
	const valid = "[ui]\nproviders = [\"claude\"]\n"
	const invalid = "[ui]\nproviders = [\"claude\", \"typo\"]\n"
	root := useSidebarQuotaConfig(t, valid)
	useQuotaHerdr(t, root, `{"result":{"panes":[]}}`, "")
	t.Setenv("USAGEBAR_PANE_HEARTBEAT_PATH", filepath.Join(root, "heartbeat"))

	stderrFile, err := os.Create(filepath.Join(root, "watch.stderr"))
	if err != nil {
		t.Fatal(err)
	}
	defer stderrFile.Close()
	prevStderr := os.Stderr
	os.Stderr = stderrFile
	defer func() { os.Stderr = prevStderr }()

	steps := []struct {
		config   string
		wantLogs int
	}{
		{valid, 0},
		{invalid, 1},
		{invalid, 1},
		{valid, 1},
		{invalid, 2},
	}
	now := time.Unix(1_700_000_000, 0)
	stop := make(chan struct{})
	step := 0
	RunWatch(nil, func() time.Time { return now }, func(delay time.Duration) {
		got := quotaMetadata(t, stderrFile.Name())
		const diagnostic = "usagebar watch: [ui] providers has invalid entries at positions 2; use quota family IDs"
		if total := strings.Count(got, diagnostic); total != steps[step].wantLogs {
			t.Errorf("tick %d: got %d diagnostics, want %d: %q", step, total, steps[step].wantLogs, got)
		}
		step++
		if step == len(steps) {
			close(stop)
			return
		}
		now = now.Add(delay)
		if err := os.WriteFile(filepath.Join(root, "config.toml"), []byte(steps[step].config), 0o600); err != nil {
			t.Fatal(err)
		}
		if step == 1 {
			// Diagnostics still run when the panel owns the quota refresh.
			TouchPaneHeartbeat(now)
		}
	}, stop)
	if step != len(steps) {
		t.Fatalf("watch stopped after %d ticks, want %d", step, len(steps))
	}
}

func TestRunUpdateForPane_ClaudeAmbiguousContext(t *testing.T) {
	root := useSidebarQuotaConfig(t, `[ui]
providers = []

[[claude.profiles]]
id = "home"
label = "home-account"
config_dir = "~/.claude"

[[claude.profiles]]
id = "work"
label = "work-account"
config_dir = "~/claude-work"
`)
	const sessionID = "11111111-2222-4333-8444-555555555555"
	now := time.Now()
	transcript := fmt.Sprintf(`{"type":"assistant","sessionId":%q,"timestamp":%q,"message":{"model":"claude-opus-5","usage":{"input_tokens":50000,"output_tokens":1000}}}`+"\n",
		sessionID, now.UTC().Format(time.RFC3339Nano))
	profiles := limits.ResolvedClaudeProfiles()
	if len(profiles) != 2 {
		t.Fatalf("got %d Claude fixture profiles, want 2", len(profiles))
	}
	windows := map[string]int{"home": 200_000, "work": 1_000_000}
	for _, profile := range profiles {
		project := filepath.Join(profile.ProjectsRoot, "repo")
		if err := os.MkdirAll(project, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(project, sessionID+".jsonl"), []byte(transcript), 0o600); err != nil {
			t.Fatal(err)
		}
		input := fmt.Sprintf(`{"session_id":%q,"context_window":{"context_window_size":%d}}`, sessionID, windows[profile.ID])
		observation, ok := claude.ParseContextWindowObservation([]byte(input))
		if !ok {
			t.Fatalf("invalid observation fixture for Claude profile %q", profile.ID)
		}
		if err := profile.WriteContextWindowObservation(profile.ConfigDir, observation, now.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	log := useQuotaHerdr(t, root, "", fmt.Sprintf(`{"result":{"pane":{"agent":"claude","agent_status":"idle","agent_session":{"kind":"id","value":%q}}}}`, sessionID))

	RunUpdateForPane("p1", false)

	metadata := quotaMetadata(t, log)
	for _, name := range []string{"context", "context_meter", "limit", "limit_low", "limit_mid", "limit_high"} {
		if strings.Contains(metadata, "--token "+name+"=") {
			t.Errorf("ambiguous Claude pane published %s: %q", name, metadata)
		}
	}
}

func TestRunUpdateForPane_ClaudeContextAttributionTransition(t *testing.T) {
	root := useSidebarQuotaConfig(t, `[ui]
providers = []
cache_display = true

[[claude.profiles]]
id = "home"
label = "home-account"
config_dir = "~/.claude"

[[claude.profiles]]
id = "work"
label = "work-account"
config_dir = "~/claude-work"
`)
	for _, key := range []string{
		"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_MANTLE", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY",
		"ANTHROPIC_BASE_URL", "ANTHROPIC_AWS_BASE_URL", "ANTHROPIC_BEDROCK_BASE_URL", "ANTHROPIC_BEDROCK_MANTLE_BASE_URL",
		"ANTHROPIC_VERTEX_BASE_URL", "ANTHROPIC_FOUNDRY_BASE_URL",
	} {
		t.Setenv(key, "")
	}
	const sessionID = "11111111-2222-4333-8444-555555555555"
	now := time.Now()
	transcript := []byte(fmt.Sprintf(`{"type":"assistant","sessionId":%q,"timestamp":%q,"message":{"model":"claude-opus-5","usage":{"input_tokens":12500,"cache_read_input_tokens":37500,"output_tokens":1000}}}`+"\n",
		sessionID, now.UTC().Format(time.RFC3339Nano)))
	profiles := limits.ResolvedClaudeProfiles()
	if len(profiles) != 2 {
		t.Fatalf("got %d Claude fixture profiles, want 2", len(profiles))
	}
	windows := map[string]int{"home": 200_000, "work": 500_000}
	paths := make(map[string]string, len(profiles))
	for _, profile := range profiles {
		project := filepath.Join(profile.ProjectsRoot, "repo")
		if err := os.MkdirAll(project, 0o700); err != nil {
			t.Fatal(err)
		}
		paths[profile.ID] = filepath.Join(project, sessionID+".jsonl")
		input := fmt.Sprintf(`{"session_id":%q,"context_window":{"context_window_size":%d}}`, sessionID, windows[profile.ID])
		observation, ok := claude.ParseContextWindowObservation([]byte(input))
		if !ok {
			t.Fatalf("invalid observation fixture for Claude profile %q", profile.ID)
		}
		if err := profile.WriteContextWindowObservation(profile.ConfigDir, observation, now.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	home, work := paths["home"], paths["work"]
	if err := os.WriteFile(home, transcript, 0o600); err != nil {
		t.Fatal(err)
	}
	log := useQuotaHerdr(t, root, "", "")
	refresh := func(t *testing.T, status string, force bool, current map[string]string) (map[string]string, string) {
		t.Helper()
		tokens, err := json.Marshal(current)
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("QUOTA_PANE", fmt.Sprintf(`{"result":{"pane":{"agent":"claude","agent_status":%q,"cwd":%q,"agent_session":{"kind":"id","value":%q},"tokens":%s}}}`,
			status, root, sessionID, tokens))
		if err := os.WriteFile(log, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		RunUpdateForPane("p1", force)
		metadata := quotaMetadata(t, log)
		next := maps.Clone(current)
		for line := range strings.SplitSeq(metadata, "\n") {
			if _, token, ok := strings.Cut(line, " --token "); ok {
				name, value, _ := strings.Cut(token, "=")
				next[name] = value
			} else if _, name, ok := strings.Cut(line, " --clear-token "); ok {
				delete(next, name)
			}
		}
		return next, metadata
	}
	assertAttributed := func(t *testing.T, tokens map[string]string, account, percentage string) {
		t.Helper()
		if tokens["limit"] != account || tokens["limit_high"] != account {
			t.Fatalf("account tokens = %q / %q, want %q in both", tokens["limit"], tokens["limit_high"], account)
		}
		meter := tokens["context_meter"]
		if !strings.Contains(meter, percentage) || tokens["context"] != meter {
			t.Fatalf("context tokens = %q / %q, want matching meters showing %s", tokens["context"], meter, percentage)
		}
		if tokens["cache_mid"] == "" {
			t.Fatal("cache hit band was not published")
		}
	}

	initial, _ := refresh(t, "working", false, map[string]string{})
	assertAttributed(t, initial, "home-account", "25%")

	for _, tc := range []struct {
		name      string
		duplicate bool
		account   string
		percent   string
	}{
		{"missing", false, "home-account", "25%"},
		{"duplicate", true, "work-account", "10%"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backup := home + ".bak"
			if tc.duplicate {
				if err := os.WriteFile(work, transcript, 0o600); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Rename(home, backup); err != nil {
				t.Fatal(err)
			}

			after := initial
			for _, mode := range []struct {
				name, status string
				force        bool
			}{
				{"working", "working", false},
				{"idle", "idle", false},
				{"forced", "working", true},
			} {
				t.Run(mode.name, func(t *testing.T) {
					// Each mode sees the same tokens previously written on the uniquely attributed pane.
					next, writes := refresh(t, mode.status, mode.force, initial)
					after = next
					for _, name := range []string{"context", "context_meter", "limit", "limit_high", "cache_mid"} {
						got, present := next[name]
						if tc.duplicate {
							if present || strings.Contains(writes, " --token "+name+"=") {
								t.Errorf("duplicate transcript left %s = %q or republished it; writes: %q", name, got, writes)
							}
						} else if got != initial[name] {
							t.Errorf("missing transcript changed %s to %q, want prior %q; writes: %q", name, got, initial[name], writes)
						}
					}
				})
			}

			if tc.duplicate {
				if err := os.Remove(home); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Rename(backup, home); err != nil {
				t.Fatal(err)
			}
			t.Run("recovery", func(t *testing.T) {
				recovered, writes := refresh(t, "idle", !tc.duplicate, after)
				assertAttributed(t, recovered, tc.account, tc.percent)
				for _, name := range []string{"context_meter", "limit"} {
					if !strings.Contains(writes, " --token "+name+"="+recovered[name]+"\n") {
						t.Errorf("recovery did not publish %s; writes: %q", name, writes)
					}
				}
			})
		})
	}
}

const duplicateClaudeSession = "11111111-2222-4333-8444-555555555555"

func useDuplicateClaudeSession(t *testing.T, providerAllowlist string) (string, []claude.ClaudeProfile) {
	t.Helper()
	root := useSidebarQuotaConfig(t, `[ui]
providers = `+providerAllowlist+`
cache_display = true

[[claude.profiles]]
id = "home"
label = "home-account"
config_dir = "~/.claude"

[[claude.profiles]]
id = "work"
label = "work-account"
config_dir = "~/claude-work"
`)
	profiles := limits.ResolvedClaudeProfiles()
	if len(profiles) != 2 {
		t.Fatalf("got %d Claude fixture profiles, want 2", len(profiles))
	}
	for _, profile := range profiles {
		writeSidebarClaudeTranscript(t, profile, duplicateClaudeSession)
	}
	return root, profiles
}

func writeSidebarClaudeTranscript(t *testing.T, profile claude.ClaudeProfile, sessionID string) {
	t.Helper()
	project := filepath.Join(profile.ProjectsRoot, "repo")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(project, sessionID+".jsonl")
	transcript := fmt.Sprintf(`{"type":"assistant","sessionId":%q,"message":{"model":"claude-opus-5","usage":{"input_tokens":12500,"cache_read_input_tokens":37500}}}`+"\n", sessionID)
	if err := os.WriteFile(path, []byte(transcript), 0o600); err != nil {
		t.Fatal(err)
	}
}

func sidebarClaudePaneList(sessionID string) string {
	return fmt.Sprintf(`{"result":{"panes":[{"pane_id":"p1","agent":"claude","agent_session":{"kind":"id","value":%q}}]}}`, sessionID)
}

func sidebarClaudePaneInfo(sessionID string, tokens map[string]string) herdrcli.PaneInfo {
	agent, status := "claude", "working"
	return herdrcli.PaneInfo{
		Agent:        &agent,
		AgentStatus:  &status,
		AgentSession: &provider.AgentSession{Kind: "id", Value: sessionID},
		Tokens:       tokens,
	}
}

func priorClaudeSidebarTokens() map[string]string {
	return map[string]string{
		"limit":         "home-account",
		"limit_high":    "home-account",
		"context":       "5h 72% · 7d 15% · ⛁ 25% (50k)",
		"context_meter": "⛁ 25% (50k)",
		"cache_mid":     "cache hit 75.0%",
		"limit_5h_mid":  "72% 2h",
		"limit_7d_low":  "15% 2d",
	}
}

func TestPublishCollectedLimits_ClaudeAttributionTransition(t *testing.T) {
	const missingSession = "22222222-3333-4444-8555-666666666666"
	for _, tc := range []struct{ name, allowlist string }{
		{"all-quota-disabled", `[]`},
		{"claude-quota-denied", `["codex"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := useDuplicateClaudeSession(t, tc.allowlist)
			useQuotaHerdr(t, root, fmt.Sprintf(`{"result":{"panes":[
				{"pane_id":"duplicate","agent":"claude","agent_session":{"kind":"id","value":%[1]q}},
				{"pane_id":"duplicate-provider-only","agent":"claude","agent_session":{"kind":"id","value":%[1]q}},
				{"pane_id":"duplicate-provider-normalized","agent":"claude","agent_session":{"kind":"id","value":%[1]q}},
				{"pane_id":"missing","agent":"claude","agent_session":{"kind":"id","value":%[2]q}}
			]}}`, duplicateClaudeSession, missingSession), "")
			panes := map[string]map[string]string{
				"duplicate":               priorClaudeSidebarTokens(),
				"missing":                 priorClaudeSidebarTokens(),
				"duplicate-provider-only": {"provider": "home"},
				"duplicate-provider-normalized": {
					"provider":      "claude",
					"limit":         "home-account",
					"limit_high":    "home-account",
					"context":       "⛁ 25% (50k)",
					"context_meter": "⛁ 25% (50k)",
					"cache_mid":     "cache hit 75.0%",
				},
			}
			panes["duplicate"]["provider"] = "home"
			panes["missing"]["provider"] = "home"
			wantMissing := maps.Clone(panes["missing"])
			delete(wantMissing, "limit_5h_mid")
			delete(wantMissing, "limit_7d_low")
			wantMissing["context"] = wantMissing["context_meter"]
			writer := metadataTokenWriter{
				set:   func(id, _, name, value string) bool { panes[id][name] = value; return true },
				clear: func(id, _, name string) bool { delete(panes[id], name); return true },
			}
			PublishCollectedLimitsWith(writer, func(id string) herdrcli.PaneInfo {
				if id == "missing" {
					return sidebarClaudePaneInfo(missingSession, panes[id])
				}
				return sidebarClaudePaneInfo(duplicateClaudeSession, panes[id])
			}, nil, 0)

			wantDuplicate := map[string]string{"provider": "claude"}
			for _, pane := range []string{"duplicate", "duplicate-provider-only", "duplicate-provider-normalized"} {
				t.Run(pane, func(t *testing.T) {
					if got := panes[pane]; !maps.Equal(got, wantDuplicate) {
						t.Errorf("duplicate transcript kept %v, want only the generic provider %v", got, wantDuplicate)
					}
				})
			}
			t.Run("missing", func(t *testing.T) {
				if got := panes["missing"]; !maps.Equal(got, wantMissing) {
					t.Errorf("missing transcript kept %v, want quota-only cleanup to leave %v", got, wantMissing)
				}
			})
		})
	}
}

func TestPublishCollectedLimits_ClaudeAmbiguityRecoversWithoutPaneEvent(t *testing.T) {
	for _, tc := range []struct {
		name, allowlist string
		quotaAllowed    bool
		cacheOptOut     bool
	}{
		{"all-quota-disabled", `[]`, false, false},
		{"claude-quota-denied", `["codex"]`, false, false},
		{"claude-quota-allowed", `["claude"]`, true, false},
		{"cache-opted-out", `[]`, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, profiles := useDuplicateClaudeSession(t, tc.allowlist)
			home, ok := findClaudeProfile(profiles, "home")
			if !ok {
				t.Fatal("missing home fixture profile")
			}
			useQuotaHerdr(t, root, sidebarClaudePaneList(duplicateClaudeSession), "")
			tokens := priorClaudeSidebarTokens()
			// Even the old layout without a provider token must be recoverable
			// once the publisher discards its account/context attribution.
			pane := sidebarClaudePaneInfo(duplicateClaudeSession, tokens)
			writer := metadataTokenWriter{
				set:   func(_, _, name, value string) bool { tokens[name] = value; return true },
				clear: func(_, _, name string) bool { delete(tokens, name); return true },
			}
			collected := []limits.ProviderLimits{{Family: "claude", ProviderID: "work", Windows: []limits.LimitWindow{window(72, 300).InSlot(limits.SlotPrimary)}}}
			tick := func() {
				PublishCollectedLimitsWith(writer, func(string) herdrcli.PaneInfo { return pane }, collected, 0)
			}

			tick()
			wantAmbiguous := map[string]string{"provider": "claude"}
			if !maps.Equal(tokens, wantAmbiguous) {
				t.Fatalf("duplicate transcript left %v, want %v before recovery", tokens, wantAmbiguous)
			}
			if err := os.Remove(filepath.Join(home.ProjectsRoot, "repo", duplicateClaudeSession+".jsonl")); err != nil {
				t.Fatal(err)
			}
			// The cache-only refresh can run first; its cache data must not
			// make the account and missing meter ineligible for recovery.
			tokens["cache_mid"] = "cache hit 72.0%"
			if tc.cacheOptOut {
				path := filepath.Join(root, "config.toml")
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				config := strings.Replace(string(data), "cache_display = true", "cache_display = false", 1)
				if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			tick()
			wantCache := "cache hit 75.0%"
			if tc.cacheOptOut {
				wantCache = ""
			}
			if tokens["cache_mid"] != wantCache {
				t.Errorf("cache after recovery = %q, want %q", tokens["cache_mid"], wantCache)
			}
			meter := tokens["context_meter"]
			if !strings.HasPrefix(strings.TrimPrefix(meter, "⛁ "), "5%") {
				t.Errorf("periodic refresh did not restore the 50k context meter: %v", tokens)
			}
			if tc.quotaAllowed {
				if tokens["limit"] != "work-account" || tokens["limit_mid"] != "work-account" ||
					tokens["limit_5h_mid"] != "28%" || tokens["context"] != "5h 28% · "+meter || tokens["context_quota"] != "5h 28%" {
					t.Errorf("recovery did not combine the current quota bands and restored meter: %v", tokens)
				}
			} else {
				if tokens["limit"] != "work-account" || tokens["limit_high"] != "work-account" {
					t.Errorf("periodic refresh did not restore the surviving account: %v", tokens)
				}
				if tokens["context"] != meter {
					t.Errorf("periodic refresh did not restore the standalone 50k context meter: %v", tokens)
				}
				for name, value := range tokens {
					if strings.HasPrefix(name, "limit_") && name != "limit_high" && value != "" {
						t.Errorf("periodic refresh wrote denied quota band %s=%q", name, value)
					}
				}
			}
		})
	}
}

func TestPublishCollectedLimits_AmbiguousListDoesNotClearReboundPane(t *testing.T) {
	const reboundSession = "33333333-4444-4555-8666-777777777777"
	for _, tc := range []struct{ name, allowlist string }{
		{"all-quota-disabled", `[]`},
		{"claude-quota-allowed", `["claude"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, profiles := useDuplicateClaudeSession(t, tc.allowlist)
			work, ok := findClaudeProfile(profiles, "work")
			if !ok {
				t.Fatal("missing work fixture profile")
			}
			writeSidebarClaudeTranscript(t, work, reboundSession)
			useQuotaHerdr(t, root, sidebarClaudePaneList(duplicateClaudeSession), "")
			want := map[string]string{
				"provider":      "work",
				"limit":         "work-account",
				"limit_high":    "work-account",
				"context":       "⛁ 5% (50k)",
				"context_meter": "⛁ 5% (50k)",
				"cache_mid":     "cache hit 75.0%",
			}
			tokens := maps.Clone(want)
			pane := sidebarClaudePaneInfo(reboundSession, tokens)
			writer := metadataTokenWriter{
				set: func(_, _, name, value string) bool {
					tokens[name] = value
					return true
				},
				clear: func(_, _, name string) bool {
					t.Errorf("stale pane list cleared the new binding's %s token", name)
					delete(tokens, name)
					return true
				},
			}

			PublishCollectedLimitsWith(writer, func(string) herdrcli.PaneInfo { return pane }, nil, 0)

			if !maps.Equal(tokens, want) {
				t.Errorf("stale pane list changed new session tokens to %v, want %v", tokens, want)
			}

			// In the recovery direction the listed session is now unique, but
			// its account and meter must not be attached to a newer binding.
			home, ok := findClaudeProfile(profiles, "home")
			if !ok {
				t.Fatal("missing home fixture profile")
			}
			if err := os.Remove(filepath.Join(home.ProjectsRoot, "repo", duplicateClaudeSession+".jsonl")); err != nil {
				t.Fatal(err)
			}
			clear(tokens)
			tokens["provider"] = "claude"
			PublishCollectedLimitsWith(writer, func(string) herdrcli.PaneInfo { return pane }, nil, 0)
			if want := map[string]string{"provider": "claude"}; !maps.Equal(tokens, want) {
				t.Errorf("stale list recovered attribution onto the new binding: %v", tokens)
			}
		})
	}
}

func TestPublishCollectedLimits_ClaudeAmbiguityWaitsForUsableTranscript(t *testing.T) {
	for _, tc := range []struct{ name, allowlist, contextPrefix string }{
		{"all-quota-disabled", `[]`, ""},
		{"claude-quota-allowed", `["claude"]`, "5h 28% · "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, profiles := useDuplicateClaudeSession(t, tc.allowlist)
			home, haveHome := findClaudeProfile(profiles, "home")
			work, haveWork := findClaudeProfile(profiles, "work")
			if !haveHome || !haveWork {
				t.Fatal("missing home or work fixture profile")
			}
			useQuotaHerdr(t, root, sidebarClaudePaneList(duplicateClaudeSession), "")
			tokens := priorClaudeSidebarTokens()
			tokens["provider"] = "home"
			pane := sidebarClaudePaneInfo(duplicateClaudeSession, tokens)
			writer := metadataTokenWriter{
				set:   func(_, _, name, value string) bool { tokens[name] = value; return true },
				clear: func(_, _, name string) bool { delete(tokens, name); return true },
			}
			collected := []limits.ProviderLimits{{Family: "claude", ProviderID: "work", Windows: []limits.LimitWindow{window(72, 300).InSlot(limits.SlotPrimary)}}}
			tick := func() {
				PublishCollectedLimitsWith(writer, func(string) herdrcli.PaneInfo { return pane }, collected, 0)
			}

			tick()
			if want := map[string]string{"provider": "claude"}; !maps.Equal(tokens, want) {
				t.Fatalf("duplicate transcript left %v, want %v before recovery", tokens, want)
			}
			if err := os.Remove(filepath.Join(home.ProjectsRoot, "repo", duplicateClaudeSession+".jsonl")); err != nil {
				t.Fatal(err)
			}
			// The sole matching transcript exists, but Claude has not
			// written a usable usage record to it yet.
			survivor := filepath.Join(work.ProjectsRoot, "repo", duplicateClaudeSession+".jsonl")
			if err := os.Truncate(survivor, 0); err != nil {
				t.Fatal(err)
			}
			tick()
			if tokens["context_meter"] != "" {
				t.Fatalf("empty transcript produced a raw context meter: %v", tokens)
			}
			if tokens["limit"] != "work-account" {
				t.Errorf("unique account must recover before usage is available: %v", tokens)
			}
			if tc.contextPrefix == "" {
				if tokens["context"] != "" || hasSidebarWindowTokens(tokens) {
					t.Errorf("denied quota must stay hidden before usage is available: %v", tokens)
				}
			} else if tokens["context"] != "5h 28%" || tokens["limit_5h_mid"] != "28%" {
				t.Errorf("fresh quota must publish before usage is available: %v", tokens)
			}

			writeSidebarClaudeTranscript(t, work, duplicateClaudeSession)
			tick()
			meter := tokens["context_meter"]
			if !strings.HasPrefix(strings.TrimPrefix(meter, "⛁ "), "5%") ||
				tokens["context"] != tc.contextPrefix+meter || tokens["limit"] != "work-account" {
				t.Errorf("the first usable record did not restore raw and visible context with the surviving account: %v", tokens)
			}
		})
	}
}

func TestPublishCollectedLimits_ReboundDuringAttributionRecovery(t *testing.T) {
	const reboundSession = "33333333-4444-4555-8666-777777777777"
	for _, tc := range []struct{ name, allowlist string }{
		{"all-quota-disabled", `[]`},
		{"claude-quota-allowed", `["claude"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, profiles := useDuplicateClaudeSession(t, tc.allowlist)
			home, ok := findClaudeProfile(profiles, "home")
			if !ok {
				t.Fatal("missing home fixture profile")
			}
			useQuotaHerdr(t, root, sidebarClaudePaneList(duplicateClaudeSession), "")
			oldTokens := priorClaudeSidebarTokens()
			oldTokens["provider"] = "home"
			oldPane := sidebarClaudePaneInfo(duplicateClaudeSession, oldTokens)
			wantRebound := map[string]string{
				"provider":      "home",
				"limit":         "home-account",
				"limit_high":    "home-account",
				"context":       "⛁ 23% (230k)",
				"context_meter": "⛁ 23% (230k)",
				"cache_high":    "cache hit 87.0%",
			}
			reboundTokens := maps.Clone(wantRebound)
			reboundPane := sidebarClaudePaneInfo(reboundSession, reboundTokens)

			// The width query changes the active binding after the first
			// pane get, without requiring concurrent writes or a timer.
			marker := filepath.Join(root, "layout-rebound")
			getPane := func(string) herdrcli.PaneInfo {
				if _, err := os.Stat(marker); err == nil {
					return reboundPane
				} else if !os.IsNotExist(err) {
					t.Fatal(err)
				}
				return oldPane
			}
			writer := metadataTokenWriter{
				set:   func(id, _, name, value string) bool { getPane(id).Tokens[name] = value; return true },
				clear: func(id, _, name string) bool { delete(getPane(id).Tokens, name); return true },
			}
			collected := []limits.ProviderLimits{{Family: "claude", ProviderID: "work", Windows: []limits.LimitWindow{window(72, 300).InSlot(limits.SlotPrimary)}}}
			PublishCollectedLimitsWith(writer, getPane, collected, 0)
			if want := map[string]string{"provider": "claude"}; !maps.Equal(oldTokens, want) {
				t.Fatalf("duplicate transcript left %v, want %v before recovery", oldTokens, want)
			}
			if err := os.Remove(filepath.Join(home.ProjectsRoot, "repo", duplicateClaudeSession+".jsonl")); err != nil {
				t.Fatal(err)
			}
			t.Setenv("QUOTA_REBIND_ON_LAYOUT", marker)

			PublishCollectedLimitsWith(writer, getPane, collected, 0)
			if _, err := os.Stat(marker); err != nil {
				t.Fatalf("recovery did not reach the layout query that rebinds the pane: %v", err)
			}
			if !maps.Equal(reboundTokens, wantRebound) {
				t.Errorf("old binding changed the rebound pane to %v, want %v", reboundTokens, wantRebound)
			}
		})
	}
}

func TestRunUpdateForPane_ClaudeAmbiguousWorkingWithQuotaEnabled(t *testing.T) {
	root, profiles := useDuplicateClaudeSession(t, `["claude"]`)
	for _, profile := range profiles {
		const quota = `{"cachedUsageUtilization":{"utilization":{"five_hour":{"utilization":40}}}}`
		if err := os.WriteFile(profile.JSONPath, []byte(quota), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	prior := priorClaudeSidebarTokens()
	tokens, err := json.Marshal(prior)
	if err != nil {
		t.Fatal(err)
	}
	log := useQuotaHerdr(t, root, "", fmt.Sprintf(`{"result":{"pane":{"agent":"claude","agent_status":"working","cwd":%q,
		"agent_session":{"kind":"id","value":%q},"tokens":%s}}}`, root, duplicateClaudeSession, tokens))

	RunUpdateForPane("p1", false)

	metadata := quotaMetadata(t, log)
	for name := range prior {
		if !strings.Contains(metadata, " --clear-token "+name+"\n") {
			t.Errorf("working pane with duplicate transcripts did not clear %s: %q", name, metadata)
		}
	}
	for _, prefix := range []string{"limit", "context", "cache"} {
		if strings.Contains(metadata, " --token "+prefix) {
			t.Errorf("working pane with duplicate transcripts republished %s metadata: %q", prefix, metadata)
		}
	}
}
