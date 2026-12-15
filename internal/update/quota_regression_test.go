package update

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/limits"
)

func TestQuotaRegressionSidebarOptOut(t *testing.T) {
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
	// A unique but still empty session resolves the working profile without
	// supplying any raw context that could hide a stale quota-only summary.
	project := filepath.Join(root, "claude-work", "projects", "-tmp")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	const session = "session-work"
	if err := os.WriteFile(filepath.Join(project, session+".jsonl"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	useQuotaHerdr(t, root, sidebarClaudePaneList(session), "")
	t.Cleanup(func() { limits.SetSidebarWindows(""); limits.SetSidebarBars(false) })
	scoped := limits.LimitWindow{Slot: limits.SlotTertiary, Scope: &limits.LimitScope{ID: "model", Label: "Fable Pro"}, WindowMinutes: intp(10080), UsedPercentage: 86}
	unknown := limits.LimitWindow{Slot: limits.SlotPrimary, UsedPercentage: 28}
	const burn = "Σ 230k $0.30"
	const meter = "⛁ 14% (136k)"
	for _, tc := range []struct {
		name, mode               string
		bars                     bool
		reading                  limits.LimitWindow
		wantSummary, independent string
	}{
		{"scoped compact", "compact", false, scoped, "Fable Pro 7d 14%", "14%"},
		{"scoped compact with bars", "compact", true, scoped, "Fable Pro 7d 14%", "14%"},
		{"unknown duration", "", false, unknown, "— 72%", meter},
	} {
		t.Run(tc.name, func(t *testing.T) {
			limits.SetSidebarWindows(tc.mode)
			limits.SetSidebarBars(tc.bars)
			row := limits.ProviderLimits{Family: "claude", ProviderID: "work", Windows: []limits.LimitWindow{tc.reading}}
			pane := LimitPublishPane{PaneID: "p1", Resolved: true, BillingMode: limits.BillingSubscription, QuotaFamily: "claude", LimitsProviderID: "work", MultiProfile: true, AccountLabel: "work"}
			targets := LimitPublishTargets([]limits.ProviderLimits{row}, []LimitPublishPane{pane}, 0, "")
			if len(targets) != 1 || targets[0].LimitToken != "work" || targets[0].ContextToken == nil || *targets[0].ContextToken != tc.wantSummary || len(targets[0].WindowBands) != 1 {
				t.Fatalf("unexpected multi-profile publication: %+v", targets)
			}
			target := targets[0]
			band := target.WindowBands[0]
			bandName := "limit_" + band.Tag + "_" + band.Band.Suffix()
			for _, update := range []struct {
				name string
				run  func()
			}{
				{"event", func() { RunUpdateForPane("p1", false) }},
				{"periodic", func() { PublishCollectedLimits(nil, 0) }},
			} {
				for _, prior := range []struct {
					name, context string
					clear         bool
				}{
					{"quota only", *target.ContextToken, true},
					{"PAYG", burn, false},
					{"independent context", tc.independent, false},
				} {
					t.Run(update.name+"/"+prior.name, func(t *testing.T) {
						tokens := map[string]string{"limit": target.LimitToken, "context": prior.context, bandName: band.Text}
						raw, err := json.Marshal(tokens)
						if err != nil {
							t.Fatal(err)
						}
						t.Setenv("QUOTA_PANE", fmt.Sprintf(`{"result":{"pane":{"agent":"claude","agent_status":"working","agent_session":{"kind":"id","value":%q},"tokens":%s}}}`, session, raw))
						log := filepath.Join(t.TempDir(), "metadata.log")
						t.Setenv("QUOTA_METADATA", log)
						update.run()
						metadata := quotaMetadata(t, log)
						if !strings.Contains(metadata, "--clear-token "+bandName+"\n") || strings.Contains(metadata, "--clear-token limit\n") {
							t.Errorf("expected band cleanup with account intact: %q", metadata)
						}
						cleared := strings.Contains(metadata, "--clear-token context\n")
						if cleared != prior.clear || strings.Contains(metadata, "--token context=") {
							t.Errorf("context %q with band %q: want clear=%v, writes=%q", prior.context, band.Text, prior.clear, metadata)
						}
					})
				}
			}
		})
	}
}

func TestQuotaSummaryIdentityOptOut(t *testing.T) {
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
	const session = "session-work"
	project := filepath.Join(root, "claude-work", "projects", "-tmp")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, session+".jsonl"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	useQuotaHerdr(t, root, sidebarClaudePaneList(session), "")
	limits.SetSidebarWindows("compact")
	limits.SetSidebarBars(false)
	t.Cleanup(func() { limits.SetSidebarWindows("") })

	pane := LimitPublishPane{
		PaneID: "p1", Resolved: true, BillingMode: limits.BillingSubscription,
		MultiProfile: true, AccountLabel: "work",
	}
	fable := limits.LimitWindow{Slot: limits.SlotSecondary, Scope: &limits.LimitScope{ID: "model", Label: "Fable · Pro"}, WindowMinutes: intp(10080), UsedPercentage: 86}
	short := limits.LimitWindow{Slot: limits.SlotPrimary, WindowMinutes: intp(300), UsedPercentage: 28}
	fixed := limits.LimitWindow{Slot: limits.SlotSecondary, Scope: &limits.LimitScope{ID: "fixed", Label: "Pool"}, WindowMinutes: intp(10080), UsedPercentage: 86}
	extra := limits.LimitWindow{Scope: &limits.LimitScope{ID: "extra", Label: "Pool"}, WindowMinutes: intp(10080), UsedPercentage: 55}
	for _, tc := range []struct {
		name    string
		windows []limits.LimitWindow
		want    string
	}{
		{"separator in label", []limits.LimitWindow{fable}, "Fable · Pro 7d 14%"},
		{"separator in multi-window label", []limits.LimitWindow{short, fable}, "72% · Fable · Pro 7d 14%"},
		{"distinct scopes sharing label and duration", []limits.LimitWindow{fixed, extra}, "Pool 7d 14% · Pool 7d 45%"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := limits.ProviderLimits{Family: "claude", ProviderID: "work", Windows: tc.windows}
			target, ok := limitPublishTarget(row, pane, 0, "")
			if !ok {
				t.Fatal("missing periodic publication")
			}
			rec := newBandRecorder()
			applyLimitPublishTarget(rec.writer(), pane.Tokens, target)
			// Replay the entire publication, not a reconstruction from the visible bands.
			tokens := make(map[string]string, len(rec.set))
			for key, value := range rec.set {
				tokens[strings.TrimPrefix(key, pane.PaneID+"/")] = value
			}
			if tokens["limit"] != pane.AccountLabel || tokens["context"] != tc.want || tokens["context_meter"] != "" {
				t.Fatalf("want account %q and quota-only context %q, published %v", pane.AccountLabel, tc.want, tokens)
			}
			raw, err := json.Marshal(tokens)
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("QUOTA_PANE", fmt.Sprintf(`{"result":{"pane":{"agent":"claude","agent_status":"working","agent_session":{"kind":"id","value":%q},"tokens":%s}}}`, session, raw))
			for _, update := range []struct {
				name string
				run  func()
			}{
				{"periodic", func() { PublishCollectedLimits(nil, 0) }},
				{"event", func() { RunUpdateForPane(pane.PaneID, false) }},
			} {
				t.Run(update.name, func(t *testing.T) {
					log := filepath.Join(t.TempDir(), "metadata.log")
					t.Setenv("QUOTA_METADATA", log)
					update.run()
					metadata := quotaMetadata(t, log)
					if !strings.Contains(metadata, "--clear-token context\n") || strings.Contains(metadata, "--token context=") {
						t.Errorf("opt-out did not remove quota-only context %q: %q", tc.want, metadata)
					}
					if strings.Contains(metadata, "--clear-token limit\n") || strings.Contains(metadata, "--token limit=") {
						t.Errorf("opt-out changed account %q: %q", pane.AccountLabel, metadata)
					}
				})
			}
		})
	}
}
