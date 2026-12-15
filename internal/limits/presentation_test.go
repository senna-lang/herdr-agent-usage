package limits

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
)

// Mixed readings exercise the shared window walk, wording, pay-as-you-go
// text, fractional shares, duplicate folding and an unregistered family.
func TestPresentation_MixedInputMatchesPanelAndReport(t *testing.T) {
	const nowMs int64 = 1_800_000_000_000
	five := 300
	week := 10080
	providers := []ProviderLimits{
		{
			ProviderID: "claude-home", Family: claudeFamily, Label: "Claude", ProfileLabel: "home", InUse: true,
			Windows: []LimitWindow{contractWindow(five, 13, 90).InSlot(SlotPrimary),
				{Scope: &LimitScope{ID: "b", Label: "model-β"}, UsedPercentage: 96, RunOut: &RunOutEstimate{MinutesToEmpty: 17, EmptyBeforeReset: true}},
				{Scope: &LimitScope{ID: "a", Label: "model-a"}, UsedPercentage: 43},
			},
			PaneActivity: &ProviderPaneActivity{WindowMinutes: five, TotalTokens: 9, Panes: []PaneActivityShare{
				{PaneID: "a", Label: "alpha", Tokens: 3, SharePercent: 33.3},
				{PaneID: "b", Label: "beta", Tokens: 6, SharePercent: 66.7},
			}},
		},
		{
			ProviderID: "claude-work", Family: claudeFamily, Label: "Claude", ProfileLabel: "work",
			SameAccountAs: "claude-home", InUse: true,
			Windows: []LimitWindow{contractWindow(five, 13, 90).InSlot(SlotPrimary)},
		},
		{
			ProviderID: "claude-old", Family: claudeFamily, Label: "Claude", ProfileLabel: "old", InUse: false,
		},
		{
			ProviderID: "claude-copy", Family: claudeFamily, Label: "Claude", ProfileLabel: "copy",
			SameAccountAs: "claude-old", InUse: true,
			Windows: []LimitWindow{{Slot: SlotSecondary, UsedPercentage: 91, WindowMinutes: &week, RunOut: &RunOutEstimate{MinutesToEmpty: 31, EmptyBeforeReset: true}}},
		},
		{
			ProviderID: "claude-copy-2", Family: claudeFamily, Label: "Claude", ProfileLabel: "copy-2",
			SameAccountAs: "claude-old", InUse: true,
		},
		{
			ProviderID: "codex-main", Family: codexFamily, Label: "profile-id", ProfileID: "main", ProfileLabel: "main", InUse: true,
			Windows: []LimitWindow{contractWindow(week, 40, 60).InSlot(SlotPrimary)},
		},
		{
			ProviderID: "claude-again", Family: claudeFamily, Label: "Claude", ProfileID: "main", ProfileLabel: "main", InUse: true,
			Windows: []LimitWindow{contractWindow(43200, 20, 10*24*60).InSlot(SlotTertiary)},
		},
		{
			ProviderID: "zeta-a", Family: "zeta", Label: "Zeta A", GroupLabel: "Zeta", InUse: true,
		},
		{
			ProviderID: "zeta-b", Family: "zeta", Label: "Zeta B", GroupLabel: "Zeta", ProfileLabel: "desk", InUse: true,
		},
		{
			ProviderID: "quiet", Label: "Quiet", Configured: true, InUse: true, NoReadingYet: true,
		},
	}
	before := append([]ProviderLimits(nil), providers...)
	api := APIProviderUsage{
		BackendID: "deepseek", Label: "DeepSeek", HasCost: true,
		Windows: []APIUsageWindow{{WindowMinutes: 1440, Tokens: 332000, CostUSD: 0.02}},
		Models:  []APIModelUsage{{ModelID: "deepseek-chat", Tokens: 1500, CostUSD: 0.01}},
		PaneActivity: &ProviderPaneActivity{WindowMinutes: 1440, Panes: []PaneActivityShare{
			{PaneID: "p", Label: "term", SharePercent: 100},
		}},
	}
	layout := PanelLayout{Columns: 100, Rows: 80, Collected: true, LimitPercent: core.LimitPercentUsed}
	text := FormatUsagePanel(providers, []APIProviderUsage{api}, nowMs, layout)
	report := BuildCollectReport(CollectReportInput{
		Providers: providers, APIUsage: []APIProviderUsage{api},
		LimitPercent: core.LimitPercentUsed, NowMs: nowMs, Collected: true,
	})
	if len(report.Providers) != len(providers) {
		t.Fatalf("raw rows = %d, want %d", len(report.Providers), len(providers))
	}
	for i := range providers {
		if providers[i].ProviderID != before[i].ProviderID || providers[i].SameAccountAs != before[i].SameAccountAs || providers[i].Label != before[i].Label {
			t.Fatalf("input mutated at %d: %+v", i, providers[i])
		}
	}
	if len(report.DisplayGroups) != 5 {
		t.Fatalf("groups = %+v", report.DisplayGroups)
	}
	home := report.DisplayGroups[0]
	if home.Family != claudeFamily || home.Label != "Claude" || len(home.Members) != 2 {
		t.Fatalf("claude run = %+v", home)
	}
	if home.Members[0].Index != 0 || strings.Join(home.Members[0].AlsoIn, ",") != "work" {
		t.Fatalf("home member = %+v", home.Members[0])
	}
	if home.Members[1].Index != 3 || strings.Join(home.Members[1].AlsoIn, ",") != "copy-2" {
		t.Fatalf("visible copy = %+v", home.Members[1])
	}
	if report.DisplayGroups[1].Label != "Codex" || report.DisplayGroups[1].Members[0].Index != 5 {
		t.Fatalf("codex = %+v", report.DisplayGroups[1])
	}
	again := report.DisplayGroups[2]
	if again.Family != claudeFamily || again.Label != "Claude" || again.Members[0].Index != 6 {
		t.Fatalf("second claude run = %+v", again)
	}
	zeta := report.DisplayGroups[3]
	if zeta.Family != "zeta" || zeta.Label != "Zeta" || len(zeta.Members) != 2 {
		t.Fatalf("unknown family = %+v", zeta)
	}
	quiet := report.DisplayGroups[4]
	if quiet.Label != "Quiet" || quiet.Members[0].Index != 9 {
		t.Fatalf("no-data row = %+v", quiet)
	}
	if strings.Contains(text, "old") {
		t.Fatalf("hidden anchor must stay out of the panel:\n%s", text)
	}
	for _, want := range []string{"also work", "also copy-2", "91% used", "empty in ~31m", "alpha 33.3%", "beta 66.7%", "332k", "$0.02", "1.5k", "Zeta"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
	for _, want := range []string{"model-β", "96% used", "⚠ empty in ~17m", "43% used"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing extra window text %q in:\n%s", want, text)
		}
	}
	layout.Rows = 6
	compact := FormatUsagePanel(providers, []APIProviderUsage{api}, nowMs, layout)
	_, extraTail, ok := strings.Cut(compact, "model-β ")
	extraLine, _, _ := strings.Cut(extraTail, "\n")
	firstExtra, secondExtra, secondOK := strings.Cut(extraLine, "model-a ")
	if !ok || !secondOK || !strings.Contains(firstExtra, "96%⚠") || !strings.Contains(secondExtra, "43%") {
		t.Fatalf("missing compact extra windows or warning:\n%s", compact)
	}
	for _, rendered := range []string{text, compact} {
		if first, second := strings.Index(rendered, "model-β"), strings.Index(rendered, "model-a"); first < 0 || second <= first ||
			strings.Count(rendered, "model-β") != 1 || strings.Count(rendered, "model-a") != 1 {
			t.Fatalf("extra windows are missing, duplicated, or out of order:\n%s", rendered)
		}
	}
	// The second Claude run reports only its tertiary slot. A present slot
	// suppresses the empty 5h/7d placeholders for that row.
	if strings.Count(text, "30d") != 1 {
		t.Fatalf("window tags:\n%s", text)
	}
	if againWin := report.Providers[6].Windows; len(againWin) != 1 || againWin[0].Slot != "tertiary" || againWin[0].Tag != "30d" {
		t.Fatalf("sparse tertiary = %+v", againWin)
	}
	copyWin := report.Providers[3].Windows
	if len(copyWin) != 1 || copyWin[0].Slot != "secondary" || copyWin[0].Tag != "7d" || copyWin[0].DisplayPercent != 91 || copyWin[0].ResetIn != "" || copyWin[0].RunOut == nil || copyWin[0].RunOut.Text != "empty in ~31m" {
		t.Fatalf("sparse warning window = %+v", copyWin)
	}
	homeWin := report.Providers[0].Windows
	if len(homeWin) != 3 || homeWin[0].Slot != "primary" || homeWin[1].Slot != "extra" ||
		homeWin[2].Slot != "extra" || homeWin[2].Tag != "model-a" || homeWin[2].DisplayPercent != 43 {
		t.Fatalf("home window order = %+v", homeWin)
	}
	extra := homeWin[1]
	if extra.Tag != "model-β" || extra.DisplayPercent != 96 || extra.RunOut == nil || extra.RunOut.Text != "empty in ~17m" {
		t.Fatalf("extra window = %+v", extra)
	}
	if quietWin := report.Providers[9].Windows; quietWin == nil || len(quietWin) != 0 {
		t.Fatalf("quiet windows must be a non-nil empty slice: %#v", quietWin)
	}
	share := report.Providers[0].PaneActivity.Panes[0]
	if share.ShareText != "33.3" || strings.Contains(share.ShareText, "%") {
		t.Fatalf("shareText = %q", share.ShareText)
	}
	apiWin := report.APIUsage[0].Windows[0]
	if apiWin.TokensText != "332k" || apiWin.CostText != "$0.02" || report.APIUsage[0].Models[0].TokensText != "1.5k" {
		t.Fatalf("api text = %+v models %+v", apiWin, report.APIUsage[0].Models[0])
	}
	raw, err := json.Marshal(report.DisplayGroups)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "null") {
		t.Fatalf("groups must use empty arrays: %s", raw)
	}
}

func TestFamilyDisplayLabel_MatchesEveryRegisteredQuotaFamily(t *testing.T) {
	for _, spec := range quotaProfileSpecs {
		got := familyDisplayLabel(ProviderLimits{Family: spec.family, Label: "profile", GroupLabel: "other", ProfileLabel: "p"})
		if got != spec.label {
			t.Errorf("profile family %q label = %q, want %q", spec.family, got, spec.label)
		}
	}
	for _, spec := range singleCollectorQuotaSpecs {
		got := familyDisplayLabel(ProviderLimits{Family: spec.id, Label: "profile", GroupLabel: "other", ProfileLabel: "p"})
		if got != spec.label {
			t.Errorf("single family %q label = %q, want %q", spec.id, got, spec.label)
		}
	}
}

func TestPlanDisplayGroups_LegacyGroupLabelAndUnmarkedRows(t *testing.T) {
	rows := []ProviderLimits{
		{ProviderID: "a", Label: "claude-a", GroupLabel: "Claude", AccountLabel: "a@x"},
		{ProviderID: "b", Label: "claude-b", GroupLabel: "Claude", AccountLabel: "b@x"},
		{ProviderID: "solo", Label: "Solo"},
	}
	groups := planDisplayGroups(rows, false)
	if len(groups) != 2 || groups[0].Label != "Claude" || len(groups[0].Members) != 2 || groups[1].Label != "Solo" {
		t.Fatalf("groups = %+v", groups)
	}
	text := FormatLimitsPanel(rows, 1_700_000_000_000, PanelLayout{Columns: 80, Rows: 40})
	if strings.Count(text, "Claude") != 1 || !strings.Contains(text, "a@x") || !strings.Contains(text, "Solo") {
		t.Fatalf("legacy panel:\n%s", text)
	}
}

func TestPresentation_UninstalledNoReadingStaysHidden(t *testing.T) {
	rows := MarkInUse([]ProviderLimits{
		{ProviderID: "gone", Label: "Uninstalled", NoReadingYet: true},
		{ProviderID: "kept", Label: "Configured", NoReadingYet: true, Configured: true, Family: codexFamily},
	}, false)
	if rows[0].InUse || !rows[1].InUse {
		t.Fatalf("MarkInUse = %v %v", rows[0].InUse, rows[1].InUse)
	}
	report := BuildCollectReport(CollectReportInput{Providers: rows, Collected: true, NowMs: 1_700_000_000_000})
	if len(report.Providers) != 2 || report.Providers[0].ProviderID != "gone" || report.Providers[1].ProviderID != "kept" {
		t.Fatalf("raw rows = %+v", report.Providers)
	}
	if len(report.DisplayGroups) != 1 || report.DisplayGroups[0].Members[0].Index != 1 {
		t.Fatalf("groups = %+v", report.DisplayGroups)
	}
	shown := FormatUsagePanel(rows, nil, 1_700_000_000_000, PanelLayout{Columns: 80, Rows: 40, Collected: true})
	if strings.Contains(shown, "Uninstalled") || !strings.Contains(shown, "Configured") {
		t.Fatalf("collected panel:\n%s", shown)
	}
	raw := FormatUsagePanel(rows, nil, 1_700_000_000_000, PanelLayout{Columns: 80, Rows: 40})
	if !strings.Contains(raw, "Uninstalled") || !strings.Contains(raw, "Configured") {
		t.Fatalf("unmarked panel:\n%s", raw)
	}
}

func TestPresentation_SameIDInAnotherFamilyDoesNotShadowAnchor(t *testing.T) {
	rows := []ProviderLimits{
		{ProviderID: "main", Family: codexFamily, Label: "Codex", ProfileLabel: "foreign", InUse: true},
		{ProviderID: "main", Family: claudeFamily, Label: "Claude", ProfileLabel: "home", InUse: true},
		{ProviderID: "work", Family: claudeFamily, Label: "Claude", ProfileLabel: "work", SameAccountAs: "main", InUse: true},
	}
	report := BuildCollectReport(CollectReportInput{Providers: rows, Collected: true, NowMs: 1})
	if len(report.DisplayGroups) != 2 {
		t.Fatalf("groups = %+v", report.DisplayGroups)
	}
	claude := report.DisplayGroups[1]
	if len(claude.Members) != 1 || claude.Members[0].Index != 1 || strings.Join(claude.Members[0].AlsoIn, ",") != "work" {
		t.Fatalf("claude member = %+v", claude.Members)
	}
	if len(claude.Members[0].AlsoInIndices) != 1 || claude.Members[0].AlsoInIndices[0] != 2 {
		t.Fatalf("indices = %v", claude.Members[0].AlsoInIndices)
	}
	text := FormatUsagePanel(rows, nil, 1, PanelLayout{Columns: 80, Rows: 40, Collected: true})
	if !strings.Contains(text, "also work") {
		t.Fatalf("panel:\n%s", text)
	}
}

func TestPresentation_HiddenSameFamilyAnchorIgnoresOtherFamilyID(t *testing.T) {
	rows := []ProviderLimits{
		{ProviderID: "main", Family: codexFamily, Label: "Codex", ProfileLabel: "foreign", InUse: true},
		{ProviderID: "main", Family: claudeFamily, Label: "Claude", ProfileLabel: "hidden", InUse: false},
		{ProviderID: "c1", Family: claudeFamily, Label: "Claude", ProfileLabel: "one", SameAccountAs: "main", InUse: true},
		{ProviderID: "c2", Family: claudeFamily, Label: "Claude", ProfileLabel: "two", SameAccountAs: "main", InUse: true},
	}
	report := BuildCollectReport(CollectReportInput{Providers: rows, Collected: true, NowMs: 1})
	if len(report.Providers) != 4 {
		t.Fatalf("raw rows = %d", len(report.Providers))
	}
	claude := report.DisplayGroups[1]
	if len(claude.Members) != 1 || claude.Members[0].Index != 2 || strings.Join(claude.Members[0].AlsoIn, ",") != "two" {
		t.Fatalf("folded copy = %+v", claude)
	}
	text := FormatUsagePanel(rows, nil, 1, PanelLayout{Columns: 80, Rows: 40, Collected: true})
	if strings.Contains(text, "hidden") || !strings.Contains(text, "also two") {
		t.Fatalf("panel:\n%s", text)
	}
}

func TestPresentation_VisibleAnchorAcrossFamilyFencePreventsFallback(t *testing.T) {
	rows := []ProviderLimits{
		{ProviderID: "main", Family: claudeFamily, Label: "Claude", ProfileLabel: "home", InUse: true},
		{ProviderID: "mid", Family: codexFamily, Label: "Codex", ProfileLabel: "mid", InUse: true},
		{ProviderID: "copy", Family: claudeFamily, Label: "Claude", ProfileLabel: "copy", SameAccountAs: "main", InUse: true},
		{ProviderID: "copy2", Family: claudeFamily, Label: "Claude", ProfileLabel: "copy2", SameAccountAs: "main", InUse: true},
	}
	report := BuildCollectReport(CollectReportInput{Providers: rows, Collected: true, NowMs: 1})
	again := report.DisplayGroups[2]
	if again.Family != claudeFamily || len(again.Members) != 2 {
		t.Fatalf("second run = %+v", again)
	}
	if again.Members[0].Index != 2 || len(again.Members[0].AlsoIn) != 0 || again.Members[1].Index != 3 {
		t.Fatalf("members = %+v", again.Members)
	}
	text := FormatUsagePanel(rows, nil, 1, PanelLayout{Columns: 80, Rows: 40, Collected: true})
	if strings.Contains(text, "also ") {
		t.Fatalf("fence must keep both copies:\n%s", text)
	}
}
