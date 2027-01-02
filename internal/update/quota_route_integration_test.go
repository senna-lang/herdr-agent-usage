package update

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/limits"
	_ "modernc.org/sqlite"
)

func TestRunUpdateForPane_QuotaRoutesOnlyToAllowedOwner(t *testing.T) {
	for _, tt := range []struct {
		name, providers string
		allowed         bool
	}{
		{"allowed", `["codex"]`, true},
		{"blocked", `["claude"]`, false},
		{"deny all", `[]`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := useSidebarQuotaConfig(t, "[ui]\nproviders = "+tt.providers+"\n")
			t.Setenv("USAGEBAR_OMP_AGENT_DB", filepath.Join(root, "missing-agent.db"))
			dir := filepath.Join(root, ".codex", "sessions", "2026", "01", "01")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			const rate = `{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":20,"window_minutes":300},"plan_type":"plus"}}}`
			if err := os.WriteFile(filepath.Join(dir, "rollout-codex.jsonl"), []byte(rate+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			session := filepath.Join(root, "routed.jsonl")
			const transcript = `{"type":"message","message":{"role":"assistant","provider":"openai-codex-oauth","model":"gpt","usage":{"totalTokens":100}}}`
			if err := os.WriteFile(session, []byte(transcript+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			log := useQuotaHerdr(t, root, "", fmt.Sprintf(`{"result":{"pane":{
  "agent":"omp","agent_status":"working","agent_session":{"kind":"path","value":%q},
  "tokens":{"limit":"5h 72%%","limit_5h_mid":"72%%"}
}}}`, session))

			RunUpdateForPane("p1", false)

			metadata := quotaMetadata(t, log)
			if tt.allowed {
				for _, want := range []string{"--token provider=codex\n", "--token limit=5h 80%\n"} {
					if !strings.Contains(metadata, want) {
						t.Errorf("allowed route missing %q: %q", want, metadata)
					}
				}
				return
			}
			for _, want := range []string{"--clear-token limit\n", "--clear-token limit_5h_mid\n"} {
				if !strings.Contains(metadata, want) {
					t.Errorf("blocked route left stale quota; missing %q: %q", want, metadata)
				}
			}
			if strings.Contains(metadata, "--token provider=codex\n") || strings.Contains(metadata, "--token limit=") {
				t.Errorf("blocked route published quota metadata: %q", metadata)
			}
		})
	}
}

func TestSidebarQuotaOptOut_MixedWindowSummary(t *testing.T) {
	t.Cleanup(func() {
		limits.SetSidebarWindows("")
		limits.SetSidebarBars(false)
	})
	reset := int64(7200)
	row := limits.ProviderLimits{Windows: []limits.LimitWindow{
		{Slot: limits.SlotPrimary, WindowMinutes: intp(300), UsedPercentage: 28, ResetsAt: &reset},
		{Slot: limits.SlotSecondary, Scope: &limits.LimitScope{ID: "shared", Label: "Shared Pool"}, WindowMinutes: intp(10080), UsedPercentage: 86, ResetsAt: &reset},
		{Slot: limits.SlotTertiary, Scope: &limits.LimitScope{ID: "daily", Label: "Daily Pool"}, UsedPercentage: 70},
		{Scope: &limits.LimitScope{ID: "extended", Label: "Extended Pool"}, WindowMinutes: intp(20160), UsedPercentage: 55, ResetsAt: &reset},
	}}
	for _, mode := range []string{"all", "compact"} {
		for _, bars := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/bars=%t", mode, bars), func(t *testing.T) {
				limits.SetSidebarWindows(mode)
				limits.SetSidebarBars(bars)
				tokens := map[string]string{"limit": "work", "context": limits.FormatSidebarLimit(row, 0, "")}
				for _, band := range limits.FormatSidebarWindowBands(row, "", 0) {
					tokens["limit_"+band.Tag+"_"+band.Band.Suffix()] = band.Text
				}
				if meter, clear := contextWithoutQuota(tokens); !clear || meter != "" {
					t.Errorf("quota-only context retained: %v", tokens)
				}
				for _, nearMiss := range []string{
					strings.Replace(tokens["context"], "Shared Pool", "Other Pool", 1),
					strings.Replace(tokens["context"], "14%", "15%", 1),
					tokens["context"] + " · 45%",
					tokens["context"] + " · ⛁ 45% (90k)",
					tokens["context"] + " · Shared Pool 7d 15%",
				} {
					tokens["context"] = nearMiss
					if _, clear := contextWithoutQuota(tokens); clear {
						t.Errorf("independent context cleared: %v", tokens)
					}
				}
			})
		}
	}
}

// writeRoutedXAIObservationDB writes OMP's agent.db with one xAI meter observed
// a minute ago at 90% used, so the borrowed remaining figure is 10%.
func writeRoutedXAIObservationDB(t *testing.T, path string, nowMs int64) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE usage_history (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		recorded_at INTEGER NOT NULL,
		provider TEXT NOT NULL,
		account_key TEXT NOT NULL,
		email TEXT,
		account_id TEXT,
		limit_id TEXT NOT NULL,
		label TEXT NOT NULL,
		window_label TEXT,
		used_fraction REAL,
		status TEXT,
		resets_at INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO usage_history
		(recorded_at, provider, account_key, email, account_id, limit_id,
		 label, window_label, used_fraction, status, resets_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		nowMs-60_000, "xai-oauth", "oauth|account:acct|email:xai@example.com", "xai@example.com", "acct",
		"xai-oauth:credits:1w", "Grok", "", 0.9, "ok", nowMs+24*3_600_000); err != nil {
		t.Fatal(err)
	}
}

// A Cursor-signed Grok login has no xAI token, so Grok's own meters stay empty.
// OMP panes routed from xai-oauth still bill that xAI account, so they keep its
// observed windows on both the event and periodic publish paths.
func TestCursorLoginKeepsRoutedXAIQuota(t *testing.T) {
	for _, agent := range []string{"omp", "grok"} {
		for _, path := range []string{"event", "periodic"} {
			t.Run(agent+"/"+path, func(t *testing.T) {
				nowMs := time.Now().UnixMilli()
				root := useSidebarQuotaConfig(t, "[ui]\nproviders = [\"grok\"]\n")
				// Any xAI request or grok launch would fail here, not reach a network.
				t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9")
				t.Setenv("HTTP_PROXY", "http://127.0.0.1:9")
				t.Setenv("USAGEBAR_ENABLE_GROK_RPC", "")
				grokHome := filepath.Join(root, "grok")
				if err := os.MkdirAll(grokHome, 0o700); err != nil {
					t.Fatal(err)
				}
				const auth = `{"cursor::session":{"key":"made-up-cursor-token","auth_mode":"oidc"}}`
				if err := os.WriteFile(filepath.Join(grokHome, "auth.json"), []byte(auth), 0o600); err != nil {
					t.Fatal(err)
				}
				t.Setenv("GROK_HOME", grokHome)
				dbPath := filepath.Join(root, "agent.db")
				writeRoutedXAIObservationDB(t, dbPath, nowMs)
				t.Setenv("USAGEBAR_OMP_AGENT_DB", dbPath)
				session := filepath.Join(root, "routed.jsonl")
				const transcript = `{"type":"message","message":{"role":"assistant","provider":"xai-oauth","model":"grok-4","usage":{"totalTokens":100}}}`
				if err := os.WriteFile(session, []byte(transcript+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				sessionRef := fmt.Sprintf(`"agent_session":{"kind":"path","value":%q}`, session)
				log := useQuotaHerdr(t,
					root,
					fmt.Sprintf(`{"result":{"panes":[{"pane_id":"p1","agent":%q,%s}]}}`, agent, sessionRef),
					fmt.Sprintf(`{"result":{"pane":{"agent":%q,"agent_status":"working",%s}}}`, agent, sessionRef),
				)

				if path == "event" {
					RunUpdateForPane("p1", false)
				} else {
					rows := limits.CollectAllProviderLimits(nil, nowMs, limits.DefaultCollectOptionsWithFamilies(map[string]bool{"grok": true}))
					PublishCollectedLimits(rows, nowMs)
				}

				// A pane that writes nothing leaves no log behind.
				data, err := os.ReadFile(log)
				if err != nil && !errors.Is(err, os.ErrNotExist) {
					t.Fatal(err)
				}
				metadata := string(data)
				if agent == "omp" {
					if !strings.Contains(metadata, "--token limit=7d 10%\n") {
						t.Errorf("routed pane lost the observed xAI quota: %q", metadata)
					}
					return
				}
				if strings.Contains(metadata, "--token limit") {
					t.Errorf("Grok pane showed routed xAI quota: %q", metadata)
				}
			})
		}
	}
}

func TestSidebarQuotaOptOut_ShortestMultipleBands(t *testing.T) {
	t.Cleanup(func() {
		limits.SetSidebarWindows("")
		limits.SetSidebarBars(false)
	})
	limits.SetSidebarWindows("")
	reset := int64(7200)
	row := limits.ProviderLimits{Windows: []limits.LimitWindow{
		{Slot: limits.SlotPrimary, WindowMinutes: intp(300), UsedPercentage: 28, ResetsAt: &reset},
		{Slot: limits.SlotSecondary, WindowMinutes: intp(10080), UsedPercentage: 86, ResetsAt: &reset},
	}}
	for _, bars := range []bool{false, true} {
		t.Run(fmt.Sprintf("bars=%t", bars), func(t *testing.T) {
			limits.SetSidebarBars(bars)
			shortest := limits.FormatSidebarLimit(row, 0, "")
			bands := limits.FormatSidebarWindowBands(row, "", 0)
			if len(bands) != 2 {
				t.Fatalf("expected two fixed bands, got %v", bands)
			}
			tokens := map[string]string{"context": shortest}
			for _, band := range bands {
				tokens["limit_"+band.Tag+"_"+band.Band.Suffix()] = band.Text
			}
			if meter, clear := contextWithoutQuota(tokens); !clear || meter != "" {
				t.Errorf("shortest quota-only context retained: %v", tokens)
			}
			for _, nearMiss := range []string{
				shortest + " · Extended Pool 14d 45%",
				shortest + " · " + shortest,
			} {
				tokens["context"] = nearMiss
				if _, clear := contextWithoutQuota(tokens); clear {
					t.Errorf("context cleared without matching both fixed bands: %v", tokens)
				}
			}
		})
	}
}

func TestSidebarQuotaOptOut_RequiresMatchingBand(t *testing.T) {
	for _, tc := range []struct {
		context, band string
	}{
		{"Team A 7d 14%", "Team B 7d 14%"},
		{"Team A 14%", "Team A 7d 14%"},
		{"Team A 7d 14%", "Team A 7d progress 14%"},
		{"Team A 7d 14% 1h", "Team A 7d 14% 2h"},
		{"Team A 7d 14% 2", "Team A 7d 14% 2"},
		{"14% 2h", "Team A 7d 14% 2h"},
		{"14%", "14% 2h"},
		{"— 14%", "Team A 14%"},
		{"Team A 7d 14%", ""},
		{"Team A 7d 14% · Other Pool 7d 33%", "33%"},
		{"Team A 7d 14% · Other Pool 7d 123%", "Team A 7d 14%"},
		{"72% · 42", "72%"},
	} {
		tokens := map[string]string{"context": tc.context, "limit_7d_low": tc.band}
		if _, clear := contextWithoutQuota(tokens); clear {
			t.Errorf("context %q cleared with band %q", tc.context, tc.band)
		}
	}
}

func TestSidebarQuotaOptOut_CleansCustomWindowTag(t *testing.T) {
	limits.SetSidebarWindows("")
	limits.SetSidebarBars(false)
	const meter = "⛁ 14% (136k)"
	const burn = "Σ 230k $0.30"
	reset := int64(7200)
	row := limits.ProviderLimits{Windows: []limits.LimitWindow{window(28, 24*60).InSlot(limits.SlotPrimary)}}
	row.Window(limits.SlotPrimary).ResetsAt = &reset
	quota := limits.FormatSidebarLimit(row, 0, "")
	bands := limits.FormatSidebarWindowBands(row, "", 0)
	for _, update := range []struct {
		name string
		run  func()
	}{
		{"event", func() { RunUpdateForPane("p1", false) }},
		{"periodic", func() { PublishCollectedLimits(nil, 0) }},
	} {
		t.Run(update.name, func(t *testing.T) {
			for _, tt := range []struct {
				name, limit, context, contextMeter, wantContextWrite string
			}{
				{"quota only", quota, quota, "", "--clear-token context\n"},
				{"quota and context", quota, quota + " · " + meter, meter, "--token context=" + meter + "\n"},
				{"burn and context", burn, burn + " · " + meter, meter, ""},
			} {
				t.Run(tt.name, func(t *testing.T) {
					root := useSidebarQuotaConfig(t, "[ui]\nproviders = []\n")
					t.Setenv("CODEX_HOME", filepath.Join(root, "codex"))
					bandName := "limit_" + bands[0].Tag + "_" + bands[0].Band.Suffix()
					log := useQuotaHerdr(t, root, `{"result":{"panes":[{"pane_id":"p1","agent":"codex"}]}}`,
						fmt.Sprintf(`{"result":{"pane":{"agent":"codex","agent_status":"working","tokens":{
"limit":%q, %q:%q, "context":%q, "context_meter":%q
}}}}`, tt.limit, bandName, bands[0].Text, tt.context, tt.contextMeter))

					update.run()

					metadata := quotaMetadata(t, log)
					if !strings.Contains(metadata, "--clear-token "+bandName+"\n") {
						t.Errorf("stale window band was not cleared: %q", metadata)
					}
					if cleared := strings.Contains(metadata, "--clear-token limit\n"); cleared != (tt.limit == quota) {
						t.Errorf("unexpected limit clear=%v: %q", cleared, metadata)
					}
					if tt.wantContextWrite != "" {
						if !strings.Contains(metadata, tt.wantContextWrite) {
							t.Errorf("missing %q: %q", tt.wantContextWrite, metadata)
						}
					} else if strings.Contains(metadata, "--clear-token context\n") || strings.Contains(metadata, "--token context=") {
						t.Errorf("PAYG context was overwritten: %q", metadata)
					}
					if strings.Contains(metadata, "--clear-token context_meter\n") {
						t.Errorf("raw context meter was cleared: %q", metadata)
					}
				})
			}
		})
	}
}
