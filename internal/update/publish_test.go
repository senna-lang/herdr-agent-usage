/**
 * Tests for account-snapshot fan-out onto sidebar $limit tokens.
 */
package update

import (
	"maps"
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/limits"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/claude"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/codex"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/grok"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/opencode"
)

func intp(v int) *int { return &v }

func window(used float64, minutes int) *limits.LimitWindow {
	return &limits.LimitWindow{UsedPercentage: used, WindowMinutes: intp(minutes)}
}

func TestLimitPublishTargets_SubscriptionPaneGetsMatchingProvider(t *testing.T) {
	providers := []limits.ProviderLimits{{
		ProviderID: "claude",
		Windows:    []limits.LimitWindow{window(28, 300).InSlot(limits.SlotPrimary)},
	}}
	panes := []LimitPublishPane{{
		PaneID:           "w1:p1",
		Resolved:         true,
		BillingMode:      limits.BillingSubscription,
		LimitsProviderID: "claude",
	}}
	got := LimitPublishTargets(providers, panes, 0, "")
	if len(got) != 1 || got[0].PaneID != "w1:p1" || got[0].LimitToken != "5h 72%" {
		t.Fatalf("got %#v", got)
	}
	if got[0].ContextToken != nil {
		t.Fatal("single-profile must not touch $context")
	}
}

func TestLimitPublishTargets_TwoPanesSameAccount(t *testing.T) {
	providers := []limits.ProviderLimits{{
		ProviderID: "claude",
		Windows:    []limits.LimitWindow{window(13, 300).InSlot(limits.SlotPrimary)},
	}}
	panes := []LimitPublishPane{
		{PaneID: "w1:p1", Resolved: true, BillingMode: limits.BillingSubscription, LimitsProviderID: "claude"},
		{PaneID: "w1:p2", Resolved: true, BillingMode: limits.BillingSubscription, LimitsProviderID: "claude"},
	}
	got := LimitPublishTargets(providers, panes, 0, "")
	if len(got) != 2 {
		t.Fatalf("len=%d", len(got))
	}
	if got[0].LimitToken != "5h 87%" || got[1].LimitToken != "5h 87%" {
		t.Fatalf("got %#v", got)
	}
}

func TestLimitPublishTargets_RoutesEachPaneToOwnProvider(t *testing.T) {
	providers := []limits.ProviderLimits{
		{ProviderID: "claude", Windows: []limits.LimitWindow{window(28, 300).InSlot(limits.SlotPrimary)}},
		{ProviderID: "grok", Windows: []limits.LimitWindow{window(86, 10080).InSlot(limits.SlotPrimary)}},
	}
	panes := []LimitPublishPane{
		{PaneID: "p-claude", Resolved: true, BillingMode: limits.BillingSubscription, LimitsProviderID: "claude"},
		{PaneID: "p-grok", Resolved: true, BillingMode: limits.BillingSubscription, LimitsProviderID: "grok"},
	}
	got := LimitPublishTargets(providers, panes, 0, "")
	if len(got) != 2 || got[0].LimitToken != "5h 72%" || got[1].LimitToken != "7d 14%" {
		t.Fatalf("got %#v", got)
	}
}

func TestLimitPublishTargets_SkipsMissingProvider(t *testing.T) {
	got := LimitPublishTargets(nil, []LimitPublishPane{{
		PaneID:           "w1:p1",
		Resolved:         true,
		BillingMode:      limits.BillingSubscription,
		LimitsProviderID: "claude",
	}}, 0, "")
	if len(got) != 0 {
		t.Fatalf("got %#v", got)
	}
}

func TestLimitPublishTargets_SkipsEmptyLimit(t *testing.T) {
	providers := []limits.ProviderLimits{{ProviderID: "claude"}}
	got := LimitPublishTargets(providers, []LimitPublishPane{{
		PaneID:           "w1:p1",
		Resolved:         true,
		BillingMode:      limits.BillingSubscription,
		LimitsProviderID: "claude",
	}}, 0, "")
	if len(got) != 0 {
		t.Fatalf("empty windows must keep last-known-good, got %#v", got)
	}
}

func TestLimitPublishTargets_SkipsPayAsYouGo(t *testing.T) {
	providers := []limits.ProviderLimits{{
		ProviderID: "claude",
		Windows:    []limits.LimitWindow{window(28, 300).InSlot(limits.SlotPrimary)},
	}}
	got := LimitPublishTargets(providers, []LimitPublishPane{{
		PaneID:           "w1:p1",
		Resolved:         true,
		BillingMode:      limits.BillingPayAsYouGo,
		LimitsProviderID: "claude",
	}}, 0, "")
	if len(got) != 0 {
		t.Fatalf("PAYG must stay on the event path, got %#v", got)
	}
}

func TestLimitPublishTargets_SkipsUnresolved(t *testing.T) {
	providers := []limits.ProviderLimits{{
		ProviderID: "claude",
		Windows:    []limits.LimitWindow{window(28, 300).InSlot(limits.SlotPrimary)},
	}}
	got := LimitPublishTargets(providers, []LimitPublishPane{{
		PaneID:           "w1:p1",
		Resolved:         false,
		BillingMode:      limits.BillingSubscription,
		LimitsProviderID: "claude",
	}}, 0, "")
	if len(got) != 0 {
		t.Fatalf("got %#v", got)
	}
}

func TestLimitPublishTargets_UnknownBillingFailOpen(t *testing.T) {
	providers := []limits.ProviderLimits{{
		ProviderID: "opencode",
		Windows:    []limits.LimitWindow{window(20, 300).InSlot(limits.SlotPrimary)},
	}}
	got := LimitPublishTargets(providers, []LimitPublishPane{{
		PaneID:           "w1:p1",
		Resolved:         true,
		BillingMode:      limits.BillingUnknown,
		LimitsProviderID: "opencode",
	}}, 0, "")
	if len(got) != 1 || got[0].LimitToken != "5h 80%" {
		t.Fatalf("unknown billing must fail open, got %#v", got)
	}
}

func TestLimitPublishTargets_MultiProfileMovesPercentToContext(t *testing.T) {
	providers := []limits.ProviderLimits{{
		ProviderID: "claude",
		Windows:    []limits.LimitWindow{window(28, 300).InSlot(limits.SlotPrimary)},
	}}
	got := LimitPublishTargets(providers, []LimitPublishPane{{
		PaneID:           "w1:p1",
		Resolved:         true,
		BillingMode:      limits.BillingSubscription,
		LimitsProviderID: "claude",
		MultiProfile:     true,
		AccountLabel:     "user@example.com",
		Tokens:           map[string]string{"context_meter": "⛁ 14% (136k)", "context": "5h 99% · ⛁ 14% (136k)"},
	}}, 0, "")
	if len(got) != 1 {
		t.Fatalf("len=%d", len(got))
	}
	if got[0].LimitToken != "user@example.com" {
		t.Fatalf("limit=%q", got[0].LimitToken)
	}
	if got[0].ContextToken == nil || *got[0].ContextToken != "5h 72% · ⛁ 14% (136k)" {
		t.Fatalf("context=%v", got[0].ContextToken)
	}
}

func TestLimitPublishTargets_MultiProfileWithoutAccountLabelKeepsLimitRow(t *testing.T) {
	providers := []limits.ProviderLimits{{
		ProviderID: "claude",
		Windows:    []limits.LimitWindow{window(28, 300).InSlot(limits.SlotPrimary)},
	}}
	got := LimitPublishTargets(providers, []LimitPublishPane{{
		PaneID:           "w1:p1",
		Resolved:         true,
		BillingMode:      limits.BillingSubscription,
		LimitsProviderID: "claude",
		MultiProfile:     true,
	}}, 0, "")
	if len(got) != 1 || got[0].LimitToken != "5h 72%" || got[0].ContextToken != nil {
		t.Fatalf("got %#v", got)
	}
}

func TestLimitPublishTargets_UsedPercentInvertsSidebarNumber(t *testing.T) {
	providers := []limits.ProviderLimits{{
		ProviderID: "claude",
		Windows:    []limits.LimitWindow{window(28, 300).InSlot(limits.SlotPrimary)},
	}}
	got := LimitPublishTargets(providers, []LimitPublishPane{{
		PaneID:           "w1:p1",
		Resolved:         true,
		BillingMode:      limits.BillingSubscription,
		LimitsProviderID: "claude",
	}}, 0, core.LimitPercentUsed)
	if len(got) != 1 || got[0].LimitToken != "5h 28%" {
		t.Fatalf("got %#v", got)
	}
}

func TestApplyLimitPublishTargets_SkipsUnchangedLimit(t *testing.T) {
	set := map[string]int{}
	writer := metadataTokenWriter{
		set: func(paneID, _, name, _ string) bool {
			set[paneID+"/"+name]++
			return true
		},
		clear: func(_, _, _ string) bool { return true },
	}
	tokens := map[string]string{"limit": "5h 72%"}
	applyLimitPublishTarget(writer, tokens, LimitPublishTarget{PaneID: "w1:p1", LimitToken: "5h 72%"})
	if set["w1:p1/limit"] != 0 {
		t.Fatalf("unchanged token was written: %v", set)
	}
}

func TestApplyLimitPublishTargets_WritesChangedLimitAndContext(t *testing.T) {
	set := map[string]string{}
	writer := metadataTokenWriter{
		set: func(paneID, _, name, value string) bool {
			set[paneID+"/"+name] = value
			return true
		},
		clear: func(_, _, _ string) bool { return true },
	}
	ctx := "5h 72% · ⛁ 14% (136k)"
	tokens := map[string]string{"limit": "old@example.com", "context": "5h 99% · ⛁ 14% (136k)"}
	applyLimitPublishTarget(writer, tokens, LimitPublishTarget{PaneID: "w1:p1", LimitToken: "user@example.com", ContextToken: &ctx})
	if set["w1:p1/limit"] != "user@example.com" || set["w1:p1/context"] != ctx {
		t.Fatalf("got %v", set)
	}
}

func TestLimitPublishTargets_CarriesBandFamilyForPeriodicRefresh(t *testing.T) {
	providers := []limits.ProviderLimits{{
		ProviderID: "claude",
		Windows: []limits.LimitWindow{window(62, 300).InSlot(limits.SlotPrimary),
			window(4, 10080).InSlot(limits.SlotSecondary),
		},
	}}
	panes := []LimitPublishPane{{
		PaneID:           "w1:p1",
		Resolved:         true,
		BillingMode:      limits.BillingSubscription,
		LimitsProviderID: "claude",
	}}
	got := LimitPublishTargets(providers, panes, 0, "")
	if len(got) != 1 {
		t.Fatalf("got %#v", got)
	}
	target := got[0]
	if !target.UpdateBands {
		t.Fatal("periodic publish must update the band family")
	}
	if target.RemainingPercent != 38 {
		t.Fatalf("RemainingPercent = %v, want 38 (tightest window)", target.RemainingPercent)
	}
	if len(target.WindowBands) != 2 || target.WindowBands[0].Tag != "5h" {
		t.Fatalf("WindowBands = %#v", target.WindowBands)
	}
}

func TestApplyLimitPublishTargets_QuotaChangeRefreshesBandsAndClearsOld(t *testing.T) {
	rec := newBandRecorder()
	// Simulate a live pane: the writer mutates the token map so each publish
	// sees the state the previous one left, like herdr's real metadata does.
	tokens := map[string]string{"limit": "5h 72%", "limit_high": "5h 72%"}
	writer := metadataTokenWriter{
		set: func(paneID, _, name, value string) bool {
			rec.set[paneID+"/"+name] = value
			tokens[name] = value
			return true
		},
		clear: func(paneID, _, name string) bool {
			rec.cleared[paneID+"/"+name] = true
			delete(tokens, name)
			return true
		},
	}
	panes := []LimitPublishPane{{
		PaneID:           "w1:p1",
		Resolved:         true,
		BillingMode:      limits.BillingSubscription,
		LimitsProviderID: "claude",
		Tokens:           tokens,
	}}

	// Quota drops 72% -> 38% remaining (mid band).
	targets := LimitPublishTargets([]limits.ProviderLimits{{
		ProviderID: "claude",
		Windows:    []limits.LimitWindow{window(62, 300).InSlot(limits.SlotPrimary)},
	}}, panes, 0, "")
	for _, target := range targets {
		applyLimitPublishTarget(writer, tokens, target)
	}
	if rec.set["w1:p1/limit_mid"] != "5h 38%" {
		t.Fatalf("mid band not refreshed: %v", rec.set)
	}
	if !rec.cleared["w1:p1/limit_high"] {
		t.Fatalf("old high band not cleared: %v", rec.cleared)
	}
}

func TestQuotaProfileTransitionOptOut(t *testing.T) {
	limits.SetSidebarWindows("shortest")
	for _, tc := range []struct {
		name, meter, combined string
	}{
		{"quota only", "", "5h 72%"},
		{"with meter", "⛁ 14% (136k)", "5h 72% · ⛁ 14% (136k)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tokens := map[string]string{}
			want := map[string]string{}
			if tc.meter != "" {
				tokens["context_meter"] = tc.meter
				want["context_meter"] = tc.meter
				want["context"] = tc.meter
			}
			writer := metadataTokenWriter{
				set:   func(_, _, name, value string) bool { tokens[name] = value; return true },
				clear: func(_, _, name string) bool { delete(tokens, name); return true },
			}
			pane := LimitPublishPane{
				PaneID: "p1", Resolved: true, BillingMode: limits.BillingSubscription,
				MultiProfile: true, AccountLabel: "work", Tokens: tokens,
			}
			publish := func(used float64) {
				t.Helper()
				row := limits.ProviderLimits{Windows: []limits.LimitWindow{window(used, 300).InSlot(limits.SlotPrimary)}}
				target, ok := limitPublishTarget(row, pane, 0, "")
				if !ok {
					t.Fatal("missing periodic publication")
				}
				applyLimitPublishTarget(writer, tokens, target)
			}
			publish(28)
			if tokens["limit"] != "work" || tokens["context"] != tc.combined {
				t.Fatalf("expected account and initial quota in context, got %v", tokens)
			}

			pane.MultiProfile = false
			pane.AccountLabel = ""
			publish(62)
			if tokens["limit"] != "5h 38%" {
				t.Fatalf("expected updated quota in single-profile limit, got %v", tokens)
			}

			clearDisabledQuotaTokens(writer, pane.PaneID, tokens, pane.MultiProfile, false)
			if !maps.Equal(tokens, want) {
				t.Errorf("opt-out after profile transition left %v, want %v", tokens, want)
			}
		})
	}
}

func TestLimitPublishTargets_MultiProfileConsecutivePublishesKeepOnlyMeter(t *testing.T) {
	defer limits.SetSidebarWindows("shortest")
	limits.SetSidebarWindows("all")

	pane := LimitPublishPane{
		PaneID:           "w1:p1",
		Resolved:         true,
		BillingMode:      limits.BillingSubscription,
		LimitsProviderID: "claude",
		MultiProfile:     true,
		AccountLabel:     "user@example.com",
		Tokens: map[string]string{
			"limit":         "user@example.com",
			"context_meter": "⛁ 14% (136k)",
			"context":       "5h 72% · 7d 30% · ⛁ 14% (136k)",
		},
	}

	first := LimitPublishTargets([]limits.ProviderLimits{{
		ProviderID: "claude",
		Windows: []limits.LimitWindow{window(40, 300).InSlot(limits.SlotPrimary),
			window(80, 10080).InSlot(limits.SlotSecondary),
		},
	}}, []LimitPublishPane{pane}, 0, "")
	if len(first) != 1 || first[0].ContextToken == nil {
		t.Fatalf("got %#v", first)
	}
	got := *first[0].ContextToken
	want := "5h 60% · 7d 20% · ⛁ 14% (136k)"
	if got != want {
		t.Fatalf("tick 1 context = %q, want %q", got, want)
	}

	// Tick 2: the pane now carries tick 1's output. The prefix must be
	// replaced whole — the first " · " is no longer the prefix boundary.
	pane.Tokens["context"] = got
	second := LimitPublishTargets([]limits.ProviderLimits{{
		ProviderID: "claude",
		Windows: []limits.LimitWindow{window(50, 300).InSlot(limits.SlotPrimary),
			window(90, 10080).InSlot(limits.SlotSecondary),
		},
	}}, []LimitPublishPane{pane}, 0, "")
	got2 := *second[0].ContextToken
	want2 := "5h 50% · 7d 10% · ⛁ 14% (136k)"
	if got2 != want2 {
		t.Fatalf("tick 2 context = %q, want %q (stale windows stacked?)", got2, want2)
	}
}

func TestLimitPublishTargets_ConsecutivePublishesWithoutMeter(t *testing.T) {
	tests := []struct {
		mode       string
		initial    string
		wantFirst  string
		wantSecond string
	}{
		{"all", "5h 72% · 7d 30% · ⛁ 14% (136k)", "5h 60% · 7d 20%", "5h 50% · 7d 10%"},
		{"compact", "72% · 30% · ⛁ 14% (136k)", "60% · 20%", "50% · 10%"},
	}
	for _, tt := range tests {
		for _, meterState := range []string{"absent", "empty"} {
			t.Run(tt.mode+"/"+meterState, func(t *testing.T) {
				limits.SetSidebarWindows(tt.mode)
				t.Cleanup(func() { limits.SetSidebarWindows("shortest") })
				tokens := map[string]string{"context": tt.initial}
				if meterState == "empty" {
					tokens["context_meter"] = ""
				}
				pane := LimitPublishPane{
					PaneID:           "w1:p1",
					Resolved:         true,
					BillingMode:      limits.BillingSubscription,
					LimitsProviderID: "claude",
					MultiProfile:     true,
					AccountLabel:     "personal",
					Tokens:           tokens,
				}
				ticks := []struct {
					usedShort float64
					usedWeek  float64
					want      string
				}{
					{40, 80, tt.wantFirst},
					{50, 90, tt.wantSecond},
				}
				for i, tick := range ticks {
					providers := []limits.ProviderLimits{{ProviderID: "claude", Windows: []limits.LimitWindow{window(tick.usedShort, 300).InSlot(limits.SlotPrimary), window(tick.usedWeek, 10080).InSlot(limits.SlotSecondary)}}}
					targets := LimitPublishTargets(providers, []LimitPublishPane{pane}, 0, "")
					if len(targets) != 1 || targets[0].ContextToken == nil {
						t.Fatalf("tick %d: missing context target: %#v", i+1, targets)
					}
					if targets[0].LimitToken != pane.AccountLabel {
						t.Errorf("tick %d: account label = %q", i+1, targets[0].LimitToken)
					}
					got := *targets[0].ContextToken
					if got != tick.want {
						t.Errorf("tick %d: context = %q, want %q", i+1, got, tick.want)
					}
					pane.Tokens["context"] = got
				}
			})
		}
	}
}

// Multi-profile identity applies only to the agent's own family with more than
// one profile configured; other families never leak into it.
func TestSidebarAccountIdentity_MultiOnlyForOwnFamilyWithSeveralProfiles(t *testing.T) {
	claudeOne := []claude.ClaudeProfile{{ID: "c1", Label: "work"}}
	claudeTwo := []claude.ClaudeProfile{{ID: "c1", Label: "work"}, {ID: "c2", Label: "home"}}
	codexOne := []codex.CodexProfile{{ID: "x1", Label: "cx-a"}}
	codexTwo := []codex.CodexProfile{{ID: "x1", Label: "cx-a"}, {ID: "x2", Label: "cx-b"}}
	grokTwo := []grok.GrokProfile{{ID: "g1", Label: "gk-a"}, {ID: "g2", Label: "gk-b"}}
	openCodeTwo := []opencode.OpenCodeProfile{{ID: "o1", Label: "oc-a"}, {ID: "o2", Label: "oc-b"}}
	tests := []struct {
		name             string
		agent            string
		providerID       string
		claudeProfiles   []claude.ClaudeProfile
		codexProfiles    []codex.CodexProfile
		grokProfiles     []grok.GrokProfile
		openCodeProfiles []opencode.OpenCodeProfile
		wantMulti        bool
		wantAccount      string
	}{
		{name: "claude single profile is not multi", agent: "claude", providerID: "c1", claudeProfiles: claudeOne, wantMulti: false, wantAccount: ""},
		{name: "claude two profiles label the matched one", agent: "claude", providerID: "c2", claudeProfiles: claudeTwo, wantMulti: true, wantAccount: "home"},
		{name: "claude unknown provider is multi without label", agent: "claude", providerID: "missing", claudeProfiles: claudeTwo, wantMulti: true, wantAccount: ""},
		{name: "codex single profile is not multi", agent: "codex", providerID: "x1", codexProfiles: codexOne, wantMulti: false, wantAccount: ""},
		{name: "codex two profiles label the matched one", agent: "codex", providerID: "x2", codexProfiles: codexTwo, wantMulti: true, wantAccount: "cx-b"},
		{name: "grok two profiles label the matched one", agent: "grok", providerID: "g1", grokProfiles: grokTwo, wantMulti: true, wantAccount: "gk-a"},
		{name: "opencode two profiles label the matched one", agent: "opencode", providerID: "o2", openCodeProfiles: openCodeTwo, wantMulti: true, wantAccount: "oc-b"},
		{name: "codex agent ignores multi claude profiles", agent: "codex", providerID: "c2", claudeProfiles: claudeTwo, codexProfiles: codexOne, wantMulti: false, wantAccount: ""},
		{name: "claude agent ignores multi codex profiles", agent: "claude", providerID: "x2", claudeProfiles: claudeOne, codexProfiles: codexTwo, wantMulti: false, wantAccount: ""},
		{name: "unknown agent is never multi", agent: "gemini", providerID: "c1", claudeProfiles: claudeTwo, codexProfiles: codexTwo, grokProfiles: grokTwo, openCodeProfiles: openCodeTwo, wantMulti: false, wantAccount: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			profiles := paneProfiles{
				claude: tc.claudeProfiles, codex: tc.codexProfiles, grok: tc.grokProfiles, openCode: tc.openCodeProfiles,
				resolver: limits.BuildHarnessPaneProviderResolver(tc.claudeProfiles, tc.codexProfiles, tc.grokProfiles, tc.openCodeProfiles),
			}
			multi := profiles.resolver.MultipleProfiles(tc.agent)
			account := profiles.sidebarAccountLabel(tc.agent, tc.providerID)
			if multi != tc.wantMulti || account != tc.wantAccount {
				t.Fatalf("got (%v, %q), want (%v, %q)", multi, account, tc.wantMulti, tc.wantAccount)
			}
		})
	}
}
