package limits

import "testing"

// The everyday config dir signed into a dedicated profile's account shares
// that account's freshest windows and points at the dedicated row.
func TestShareAccountWindows_JoinsTheSameAccountAcrossDirs(t *testing.T) {
	plan := "Max"
	fresh := &LimitWindow{UsedPercentage: 40}
	old := &LimitWindow{UsedPercentage: 5}
	age := 300
	entries := []ProviderLimits{
		{ProviderID: "claude-1", Family: "claude", ProfileLabel: "claude-1", Account: "a@example.com", Primary: old, FetchedAtMs: 100, StaleMinutes: &age, Source: "claude.json cachedUsageUtilization"},
		{ProviderID: "claude-2", Family: "claude", ProfileLabel: "claude-2", Account: "b@example.com", Primary: old, FetchedAtMs: 100},
		{ProviderID: "claude", Family: "claude", ProfileLabel: "claude", Account: "a@example.com", Primary: fresh, FetchedAtMs: 900, PlanType: &plan, Source: "claude statusLine cache"},
		{ProviderID: "codex", Family: "codex", ProfileLabel: "codex", Account: "a@example.com", Primary: old, FetchedAtMs: 50},
		{ProviderID: "grok", Family: "grok"},
	}

	got := ShareAccountWindows(entries)

	one := got[0]
	if one.Primary != fresh || one.FetchedAtMs != 900 || one.StaleMinutes != nil || one.SameAccountAs != "" {
		t.Fatalf("claude-1 = %+v, want the fresher reading and to stay the account's row", one)
	}
	if one.Source != "claude statusLine cache via claude" || one.PlanType == nil || *one.PlanType != "Max" {
		t.Fatalf("claude-1 source/plan = %q/%v", one.Source, one.PlanType)
	}
	if got[2].SameAccountAs != "claude-1" || got[2].Primary != fresh {
		t.Fatalf("claude = %+v, want it folded into claude-1", got[2])
	}
	// Other accounts, other families and unknown accounts are untouched.
	if got[1].SameAccountAs != "" || got[1].Primary != old {
		t.Fatalf("claude-2 = %+v", got[1])
	}
	if got[3].SameAccountAs != "" || got[3].Primary != old {
		t.Fatalf("codex = %+v, a shared email across families is not one account", got[3])
	}
	if got[4].SameAccountAs != "" {
		t.Fatalf("grok = %+v", got[4])
	}
	// The input slice is not modified.
	if entries[0].Primary != old {
		t.Fatal("input mutated")
	}
}

// A folded entry never toasts: its account's row already does.
func TestCheckProviderPrimaryLimits_SkipsAFoldedAccount(t *testing.T) {
	var titles []string
	CheckProviderPrimaryLimits(
		[]ProviderLimits{notifyTestProvider(func(p *ProviderLimits) { p.SameAccountAs = "codex-main" })},
		ProviderNotifyState{},
		notifyNowMs,
		func(title, _ string) bool { titles = append(titles, title); return true },
		defaultClaudeProfiles,
	)
	if len(titles) != 0 {
		t.Fatalf("titles = %v", titles)
	}
}

// A dedicated dir that has not run yet is stamped "now" with no windows; it
// must still take its account's reading from the dir that has one.
func TestShareAccountWindows_FillsAnEmptyDedicatedRow(t *testing.T) {
	note := "no ~/.claude.json utilization and no statusLine cache"
	seen := &LimitWindow{UsedPercentage: 91}
	got := ShareAccountWindows([]ProviderLimits{
		{ProviderID: "claude-1", Family: "claude", Account: "a@example.com", FetchedAtMs: 1000, Note: &note, Source: "none", NoReadingYet: true},
		{ProviderID: "claude-2", Family: "claude", Account: "b@example.com", FetchedAtMs: 1000, Note: &note, Source: "none", NoReadingYet: true},
		{ProviderID: "claude", Family: "claude", ProfileLabel: "claude", Account: "b@example.com", FetchedAtMs: 500, Secondary: seen, Source: "claude statusLine cache"},
	})
	two := got[1]
	if two.Secondary != seen || two.Status() != StatusOK || two.Note != nil || two.Source != "claude statusLine cache via claude" {
		t.Fatalf("claude-2 = %+v, want the ~/.claude reading", two)
	}
	if got[2].SameAccountAs != "claude-2" {
		t.Fatalf("claude = %+v", got[2])
	}
	if one := got[0]; one.Status() != StatusNoData || one.SameAccountAs != "" {
		t.Fatalf("claude-1 = %+v, want no-data on its own row", one)
	}
}

// An account's extra windows belong to its reading: a row that takes the
// freshest reading takes them too, and one that has none of its own loses
// the stale ones.
func TestShareAccountWindows_CarriesExtraWindows(t *testing.T) {
	extra := []NamedWindow{{ID: "weekly-scoped", Label: "Scoped 7d", Window: LimitWindow{UsedPercentage: 33}}}
	old := &LimitWindow{UsedPercentage: 5}
	got := ShareAccountWindows([]ProviderLimits{
		{ProviderID: "claude-1", Family: "claude", Account: "a@example.com", Primary: old, FetchedAtMs: 100},
		{ProviderID: "claude", Family: "claude", Account: "a@example.com", Primary: &LimitWindow{UsedPercentage: 40}, Extra: extra, FetchedAtMs: 900},
	})
	if len(got[0].Extra) != 1 || got[0].Extra[0].ID != "weekly-scoped" {
		t.Fatalf("claude-1 extra = %+v, want the fresher reading's extra windows", got[0].Extra)
	}
	if got[1].SameAccountAs != "claude-1" || len(got[1].Extra) != 1 {
		t.Fatalf("claude = %+v", got[1])
	}
}
