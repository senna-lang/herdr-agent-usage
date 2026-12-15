/**
 * Tests for FormatLimitsPanel.
 * Color is disabled in the default layout so assertions use plain text.
 */
package limits

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
)

var wide = PanelLayout{Columns: 60, Rows: 9999, Color: false}

func sampleProvider() ProviderLimits {
	r1, r2 := int64(2_000_000_000), int64(2_000_500_000)
	wm1, wm2 := 300, 10080
	plan := "Plus"
	return ProviderLimits{
		ProviderID: "codex",
		Label:      "Codex",
		Windows: []LimitWindow{{Slot: SlotPrimary, UsedPercentage: 10, ResetsAt: &r1, WindowMinutes: &wm1},
			{Slot: SlotSecondary, UsedPercentage: 40, ResetsAt: &r2, WindowMinutes: &wm2},
		},
		PlanType:    &plan,
		Source:      "rollout",
		FetchedAtMs: 1_700_000_000_000,
	}
}

func assertNoANSI(t *testing.T, text string) {
	t.Helper()
	if strings.Contains(text, "\x1b[") {
		t.Fatalf("unexpected ANSI in %q", text)
	}
}

func TestFormatProviderBlock_HeaderBar(t *testing.T) {
	text := FormatProviderBlock(sampleProvider(), wide, 1_700_000_000_000)
	for _, want := range []string{"Codex", "Plus", "5h", "7d", "90% left", "60% left", "█"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "source:") {
		t.Fatal("should not contain source")
	}
	assertNoANSI(t, text)
}

func TestFormatProviderBlock_UsedPercentInvertsNumberAndBarNotTone(t *testing.T) {
	layout := PanelLayout{Columns: 60, Rows: 9999, Color: false, LimitPercent: core.LimitPercentUsed}
	text := FormatProviderBlock(sampleProvider(), layout, 1_700_000_000_000)
	for _, want := range []string{"10% used", "40% used"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "left") {
		t.Fatalf("used mode must not say left:\n%s", text)
	}
	colored := FormatProviderBlock(sampleProvider(), PanelLayout{Columns: 60, Rows: 9999, Color: true, LimitPercent: core.LimitPercentUsed}, 0)
	if !strings.Contains(colored, "\x1b[32m") {
		t.Fatal("tone must stay remaining-based (green at 90% left / 10% used)")
	}
}

func TestFormatLimitsPanel_UsedCompactInvertsInlinePercent(t *testing.T) {
	layout := PanelLayout{Columns: 60, Rows: 9, Color: false, LimitPercent: core.LimitPercentUsed}
	compact := FormatLimitsPanel([]ProviderLimits{sampleProvider(), sampleProvider(), sampleProvider()}, 1_700_000_000_000, layout)
	if !strings.Contains(compact, "10%") || strings.Contains(compact, "90%") {
		t.Fatalf("compact used mode should show consumed percent:\n%s", compact)
	}
}

func TestFormatProviderBlock_EmDash(t *testing.T) {
	text := FormatProviderBlock(ProviderLimits{
		ProviderID: "opencode", Label: "OpenCode", Source: "none", FetchedAtMs: 0,
	}, wide, 0)
	if !strings.Contains(text, "5h") || !strings.Contains(text, "7d") || !strings.Contains(text, "—") {
		t.Fatalf("got:\n%s", text)
	}
	if strings.Contains(text, "note:") {
		t.Fatal("note should not show")
	}
}

func TestFormatProviderBlock_PaneActivity(t *testing.T) {
	p := sampleProvider()
	p.PaneActivity = &ProviderPaneActivity{
		WindowMinutes: 300, TotalTokens: 1000,
		Panes: []PaneActivityShare{
			{PaneID: "w1:p1", Label: "codex-a", Tokens: 700, SharePercent: 70},
			{PaneID: "w1:p2", Label: "codex-b", Tokens: 300, SharePercent: 30},
		},
	}
	text := FormatProviderBlock(p, wide, 1_700_000_000_000)
	for _, want := range []string{"5h share", "codex-a 70%", "codex-b 30%"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q", want)
		}
	}
}

func TestFormatProviderBlock_RunOutWarn(t *testing.T) {
	wm := 300
	plan := "Pro"
	text := FormatProviderBlock(ProviderLimits{
		ProviderID: "claude", Label: "Claude", PlanType: &plan, Source: "cache",
		Windows: []LimitWindow{{Slot: SlotPrimary,
			UsedPercentage: 76, WindowMinutes: &wm,
			RunOut: &RunOutEstimate{MinutesToEmpty: 57, EmptyBeforeReset: true},
		}},
	}, wide, 0)
	if !strings.Contains(text, "empty in ~") || !strings.Contains(text, "57m") {
		t.Fatalf("got:\n%s", text)
	}
}

func TestFormatProviderBlock_NoRunOutWhenHolds(t *testing.T) {
	wm := 300
	holds := FormatProviderBlock(ProviderLimits{
		ProviderID: "codex", Label: "Codex", Source: "rollout",
		Windows: []LimitWindow{{Slot: SlotPrimary,
			UsedPercentage: 20, WindowMinutes: &wm,
			RunOut: &RunOutEstimate{MinutesToEmpty: 600, EmptyBeforeReset: false},
		}},
	}, wide, 0)
	if strings.Contains(holds, "empty in") {
		t.Fatal("should not warn")
	}
	if strings.Contains(FormatProviderBlock(sampleProvider(), wide, 0), "empty in") {
		t.Fatal("sample should not warn")
	}
}

func TestFormatProviderBlock_Color(t *testing.T) {
	text := FormatProviderBlock(sampleProvider(), PanelLayout{Columns: 60, Rows: 9999, Color: true}, 0)
	if !strings.Contains(text, "\x1b[") {
		t.Fatal("expected ANSI")
	}
}

func TestFormatLimitsPanel_Hints(t *testing.T) {
	text := FormatLimitsPanel([]ProviderLimits{sampleProvider()}, 1_700_000_000_000, wide)
	if strings.Contains(text, "Agent Usage") {
		t.Fatal("should not duplicate pane label")
	}
	if !strings.Contains(text, "q quit") || !strings.Contains(text, "Codex") {
		t.Fatalf("got:\n%s", text)
	}
}

func TestFormatLimitsPanel_Empty(t *testing.T) {
	text := FormatLimitsPanel(nil, 1_700_000_000_000, wide)
	if !strings.Contains(text, "no usage data") {
		t.Fatalf("got:\n%s", text)
	}
}

func TestFormatLimitsPanel_EmptyMessageOverride(t *testing.T) {
	layout := wide
	layout.EmptyMessage = "(no agent panes open)"
	text := FormatLimitsPanel(nil, 1_700_000_000_000, layout)
	if !strings.Contains(text, "no agent panes open") {
		t.Fatalf("got:\n%s", text)
	}
	if strings.Contains(text, "no usage data") {
		t.Fatalf("default message should be replaced, got:\n%s", text)
	}
}

func TestFormatLimitsPanel_CompactTier(t *testing.T) {
	three := []ProviderLimits{
		func() ProviderLimits { p := sampleProvider(); p.Label = "A"; return p }(),
		func() ProviderLimits { p := sampleProvider(); p.Label = "B"; return p }(),
		func() ProviderLimits { p := sampleProvider(); p.Label = "C"; return p }(),
	}
	rich := FormatLimitsPanel(three, 1_700_000_000_000, PanelLayout{Columns: 60, Rows: 9999, Color: false})
	compact := FormatLimitsPanel(three, 1_700_000_000_000, PanelLayout{Columns: 60, Rows: 9, Color: false})
	if len(strings.Split(compact, "\n")) >= len(strings.Split(rich, "\n")) {
		t.Fatal("compact should be shorter")
	}
	for _, name := range []string{"A", "B", "C", "90%"} {
		if !strings.Contains(compact, name) {
			t.Fatalf("missing %q", name)
		}
	}
}

func TestFormatLimitsPanel_CompactWarn(t *testing.T) {
	wm := 300
	warned := sampleProvider()
	warned.Windows[0] = LimitWindow{Slot: SlotPrimary,
		UsedPercentage: 90, WindowMinutes: &wm,
		RunOut: &RunOutEstimate{MinutesToEmpty: 20, EmptyBeforeReset: true},
	}
	compact := FormatLimitsPanel([]ProviderLimits{warned, warned, warned}, 1_700_000_000_000, PanelLayout{Columns: 60, Rows: 9, Color: false})
	if !strings.Contains(compact, "⚠") {
		t.Fatalf("got:\n%s", compact)
	}
}

func TestFormatLimitsPanel_NoSoftWrap(t *testing.T) {
	wm1, wm2 := 300, 10080
	r1, r2 := int64(2_000_000_000), int64(2_000_500_000)
	plan := "Pro"
	rich := ProviderLimits{
		ProviderID: "claude", Label: "Claude", PlanType: &plan, Source: "cache",
		Windows: []LimitWindow{{Slot: SlotPrimary,
			UsedPercentage: 82, WindowMinutes: &wm1, ResetsAt: &r1,
			RunOut: &RunOutEstimate{MinutesToEmpty: 23, EmptyBeforeReset: true},
		},
			{Slot: SlotSecondary,
				UsedPercentage: 71, WindowMinutes: &wm2, ResetsAt: &r2,
				RunOut: &RunOutEstimate{MinutesToEmpty: 4080, EmptyBeforeReset: true},
			},
		},
		PaneActivity: &ProviderPaneActivity{
			WindowMinutes: 300, TotalTokens: 100,
			Panes: []PaneActivityShare{
				{PaneID: "a", Label: "claude", Tokens: 81, SharePercent: 81.5},
				{PaneID: "b", Label: "claude", Tokens: 10, SharePercent: 10.5},
				{PaneID: "__other__", Label: "closed / other", Tokens: 8, SharePercent: 8},
			},
		},
	}
	for _, columns := range []int{20, 24, 30, 32, 38, 40, 44, 50, 60, 80} {
		for _, rows := range []int{8, 16, 40} {
			text := FormatLimitsPanel([]ProviderLimits{rich, rich, rich}, 1_700_000_000_000, PanelLayout{Columns: columns, Rows: rows, Color: false})
			for _, line := range strings.Split(text, "\n") {
				if utf8.RuneCountInString(line) > columns {
					t.Fatalf("line wider than %d: %q (%d)", columns, line, utf8.RuneCountInString(line))
				}
			}
		}
	}
}

func TestFormatLimitsPanel_RowBudget(t *testing.T) {
	many := make([]ProviderLimits, 4)
	for i := range many {
		p := sampleProvider()
		p.Label = "P" + string(rune('0'+i))
		many[i] = p
	}
	text := FormatLimitsPanel(many, 1_700_000_000_000, PanelLayout{Columns: 40, Rows: 15, Color: false})
	if len(strings.Split(text, "\n")) > 16 {
		t.Fatalf("too many lines: %d", len(strings.Split(text, "\n")))
	}
}

func TestFormatProviderBlock_Note(t *testing.T) {
	p := sampleProvider()
	note := "stale ~45m ago"
	p.Note = &note
	text := FormatProviderBlock(p, wide, 1_700_000_000_000)
	if !strings.Contains(text, "stale ~45m ago") {
		t.Fatalf("note not rendered:\n%s", text)
	}
}

func TestFormatProviderBlock_NoteTruncatesToFitWidth(t *testing.T) {
	narrow := PanelLayout{Columns: 20, Rows: 9999, Color: false}
	note := "a very long note that does not fit in a narrow pane at all"
	line := noteLine(&note, narrow)
	if utf8.RuneCountInString(line) > narrow.Columns+1 {
		t.Fatalf("note line exceeds width budget: %q", line)
	}
	if !strings.Contains(line, "…") {
		t.Fatalf("expected truncation ellipsis: %q", line)
	}
}

func TestFormatProviderBlock_NoNoteWhenAbsent(t *testing.T) {
	text := FormatProviderBlock(sampleProvider(), wide, 1_700_000_000_000)
	if strings.Contains(text, "…") {
		t.Fatalf("unexpected truncation with no note:\n%s", text)
	}
}

func claudeProfileSample(accountEmail string, usedPct float64) ProviderLimits {
	r1, r2 := int64(2_000_000_000), int64(2_000_500_000)
	wm1, wm2 := 300, 10080
	plan := "Pro"
	return ProviderLimits{
		ProviderID:   "claude-" + accountEmail,
		Label:        "claude-" + accountEmail,
		AccountLabel: accountEmail,
		ProfileLabel: "profile-" + accountEmail,
		GroupLabel:   "Claude",
		Windows: []LimitWindow{{Slot: SlotPrimary, UsedPercentage: usedPct, ResetsAt: &r1, WindowMinutes: &wm1},
			{Slot: SlotSecondary, UsedPercentage: usedPct, ResetsAt: &r2, WindowMinutes: &wm2},
		},
		PlanType:    &plan,
		Source:      "claude.json cachedUsageUtilization",
		FetchedAtMs: 1_700_000_000_000,
	}
}

func TestFormatUsagePanel_GroupsMultipleClaudeProfilesUnderSharedHeading(t *testing.T) {
	providers := []ProviderLimits{
		claudeProfileSample("you@example.com", 12),
		claudeProfileSample("colleague@example.com", 32),
	}
	text := FormatLimitsPanel(providers, 1_700_000_000_000, wide)
	if !strings.Contains(text, "Claude\n") && !strings.Contains(text, "Claude ") {
		t.Fatalf("expected a single shared Claude heading:\n%s", text)
	}
	for _, want := range []string{"you@example.com · Pro", "colleague@example.com · Pro"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing account line %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "profile-you@example.com") || strings.Contains(text, "profile-colleague@example.com") {
		t.Fatalf("account label must stay the grouped heading:\n%s", text)
	}
	// Only one "Claude" heading, not one per account.
	if strings.Count(text, "Claude") != 1 {
		t.Fatalf("want exactly one Claude heading, got %d:\n%s", strings.Count(text, "Claude"), text)
	}
}

func TestFormatUsagePanel_SingleClaudeProfileNotGrouped(t *testing.T) {
	p := claudeProfileSample("you@example.com", 12)
	p.GroupLabel = ""
	p.AccountLabel = ""
	p.Label = "Claude"
	text := FormatLimitsPanel([]ProviderLimits{p}, 1_700_000_000_000, wide)
	if !strings.Contains(text, "Claude · Pro") {
		t.Fatalf("expected ungrouped single profile to keep its own header:\n%s", text)
	}
	if strings.Contains(text, "you@example.com") {
		t.Fatalf("single profile should not show an account email line:\n%s", text)
	}
}

func TestFormatUsagePanel_GroupsMultipleCodexProfilesUnderSharedHeading(t *testing.T) {
	providers := []ProviderLimits{
		codexProfileSample("personal", 4),
		codexProfileSample("product", 36),
	}
	text := FormatLimitsPanel(providers, 1_700_000_000_000, wide)
	if strings.Count(text, "Codex") != 1 {
		t.Fatalf("want exactly one Codex heading, got %d:\n%s", strings.Count(text, "Codex"), text)
	}
	for _, want := range []string{"personal", "product"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing account line %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "profile-personal") || strings.Contains(text, "profile-product") {
		t.Fatalf("account label must stay the grouped heading:\n%s", text)
	}
}

func TestFormatLimitsPanel_FoldedSharesStayOnTheirOwnRows(t *testing.T) {
	week := 10080
	anchor := ProviderLimits{
		ProviderID: "main", Family: codexFamily, Label: "Codex", ProfileLabel: "main", InUse: true,
		Windows: []LimitWindow{{Slot: SlotPrimary, UsedPercentage: 10, WindowMinutes: &week}},
		PaneActivity: &ProviderPaneActivity{WindowMinutes: week, Panes: []PaneActivityShare{
			{Label: "alpha", SharePercent: 50},
		}},
	}
	alias := ProviderLimits{
		ProviderID: "copy", Family: codexFamily, Label: "Codex", ProfileLabel: "laptop", SameAccountAs: "main", InUse: true,
		PaneActivity: &ProviderPaneActivity{WindowMinutes: 300, Panes: []PaneActivityShare{
			{Label: "build", SharePercent: 33.3},
		}},
	}
	bare := ProviderLimits{
		ProviderID: "bare", Family: codexFamily, SameAccountAs: "main", InUse: true,
		PaneActivity: &ProviderPaneActivity{WindowMinutes: 1440, Panes: []PaneActivityShare{
			{Label: "ghost", SharePercent: 25},
		}},
	}
	layout := PanelLayout{Columns: 80, Rows: 40, Collected: true}
	text := FormatLimitsPanel([]ProviderLimits{anchor, alias, bare}, 1_700_000_000_000, layout)
	for _, want := range []string{"alpha 50%", "build 33.3%", "laptop", "ghost 25%", "7d share", "5h share", "24h share"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
	only := ProviderLimits{
		ProviderID: "main", Family: codexFamily, Label: "Codex", ProfileLabel: "main", InUse: true,
		Windows: []LimitWindow{{Slot: SlotPrimary, UsedPercentage: 10, WindowMinutes: &week}},
	}
	aliasOnly := FormatLimitsPanel([]ProviderLimits{only, alias}, 1_700_000_000_000, layout)
	if !strings.Contains(aliasOnly, "build 33.3%") || !strings.Contains(aliasOnly, "laptop") || strings.Contains(aliasOnly, "alpha") {
		t.Fatalf("alias-only share:\n%s", aliasOnly)
	}
}

func TestFormatLimitsPanel_GroupedRichAliasHintFitsContentWidth(t *testing.T) {
	week := 10080
	long := strings.Repeat("x", 80)
	rows := []ProviderLimits{
		{
			ProviderID: "a", Family: claudeFamily, Label: "Claude", AccountLabel: "home", ProfileLabel: "home", InUse: true,
			Windows: []LimitWindow{{Slot: SlotPrimary, UsedPercentage: 10, WindowMinutes: &week}},
		},
		{
			ProviderID: "b", Family: claudeFamily, Label: "Claude", AccountLabel: "other", ProfileLabel: "other", InUse: true,
			Windows: []LimitWindow{{Slot: SlotPrimary, UsedPercentage: 20, WindowMinutes: &week}},
		},
		{
			ProviderID: "c", Family: claudeFamily, Label: "Claude", AccountLabel: "copy", ProfileLabel: long, SameAccountAs: "a", InUse: true,
		},
	}
	text := FormatLimitsPanel(rows, 1_700_000_000_000, PanelLayout{Columns: richMinColumns, Rows: 80, Collected: true})
	found := false
	for _, line := range strings.Split(text, "\n") {
		if !strings.Contains(line, "also") {
			continue
		}
		found = true
		if !strings.Contains(line, "…") || strings.Contains(line, long) {
			t.Fatalf("alias hint = %q", line)
		}
		if plainWidth(line) > richMinColumns {
			t.Fatalf("alias hint width %d > %d: %q", plainWidth(line), richMinColumns, line)
		}
	}
	if !found {
		t.Fatalf("missing alias hint:\n%s", text)
	}
}

func TestFormatUsagePanel_LowCachePaneWarning(t *testing.T) {
	provider := sampleProvider()
	layout := PanelLayout{
		Columns: 80,
		Rows:    40,
		LowCachePanes: []LowCachePane{{
			Label:      "research",
			HitPercent: 43.1,
		}},
	}
	text := FormatUsagePanel([]ProviderLimits{provider}, nil, 1_700_000_000_000, layout)
	warning := "⚠ low cache performance: research 43.1%"
	if !strings.Contains(text, warning) {
		t.Fatalf("missing low-cache warning:\n%s", text)
	}
	if strings.Index(text, warning) <= strings.Index(text, "Codex") {
		t.Fatalf("warning must follow provider content:\n%s", text)
	}

	withoutWarnings := FormatUsagePanel([]ProviderLimits{provider}, nil, 1_700_000_000_000, PanelLayout{Columns: 80, Rows: 40})
	if strings.Contains(withoutWarnings, "low cache performance") {
		t.Fatalf("unexpected cache warning:\n%s", withoutWarnings)
	}
}

func TestFormatUsagePanel_CollectedHidesUnusedAndKeepsNoData(t *testing.T) {
	week := 10080
	rows := []ProviderLimits{
		{ProviderID: "gone", Label: "Gone", InUse: false, Windows: []LimitWindow{{Slot: SlotPrimary, UsedPercentage: 10, WindowMinutes: &week}}},
		{ProviderID: "quiet", Label: "Quiet", Configured: true, InUse: true, NoReadingYet: true},
		{ProviderID: "live", Label: "Live", InUse: true, Windows: []LimitWindow{{Slot: SlotPrimary, UsedPercentage: 10, WindowMinutes: &week}}},
	}
	shown := FormatUsagePanel(rows, nil, 1_700_000_000_000, PanelLayout{Columns: 80, Rows: 40, Collected: true})
	if strings.Contains(shown, "Gone") || !strings.Contains(shown, "Quiet") || !strings.Contains(shown, "Live") {
		t.Fatalf("collected panel:\n%s", shown)
	}
	raw := FormatUsagePanel(rows, nil, 1_700_000_000_000, PanelLayout{Columns: 80, Rows: 40})
	if !strings.Contains(raw, "Gone") {
		t.Fatalf("unmarked callers still render InUse false:\n%s", raw)
	}
}

func codexProfileSample(accountLabel string, usedPct float64) ProviderLimits {
	r1 := int64(2_000_000_000)
	wm1 := 10080
	return ProviderLimits{
		ProviderID:   "codex-" + accountLabel,
		Label:        "codex-" + accountLabel,
		AccountLabel: accountLabel,
		ProfileLabel: "profile-" + accountLabel,
		GroupLabel:   "Codex",
		Windows:      []LimitWindow{{Slot: SlotPrimary, UsedPercentage: usedPct, ResetsAt: &r1, WindowMinutes: &wm1}},
		Source:       "codex rollout",
		FetchedAtMs:  1_700_000_000_000,
	}
}
