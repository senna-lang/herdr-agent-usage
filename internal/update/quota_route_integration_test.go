package update

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/limits"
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

func TestSidebarQuotaOptOut_CleansCustomWindowTag(t *testing.T) {
	limits.SetSidebarWindows("")
	limits.SetSidebarBars(false)
	const meter = "⛁ 14% (136k)"
	const burn = "Σ 230k $0.30"
	reset := int64(7200)
	row := limits.ProviderLimits{Primary: window(28, 24*60)}
	row.Primary.ResetsAt = &reset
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
