// Tests for the account sources of CollectAllProviderLimits.
package limits

import (
	"maps"
	"slices"
	"testing"
)

// countedSource is a source with one row per id that counts Collect calls.
func countedSource(family string, matches bool, ids ...string) (QuotaAccountSource, *int) {
	calls := new(int)
	return QuotaAccountSource{
		Family:      family,
		MatchesPane: func(OpenPaneSnapshot) bool { return matches },
		Collect: func(nowMs int64) []ProviderLimits {
			*calls++
			rows := make([]ProviderLimits, len(ids))
			for i, id := range ids {
				rows[i] = ProviderLimits{ProviderID: id, Label: id, Configured: true, FetchedAtMs: nowMs}
			}
			return rows
		},
	}, calls
}

func localCollectors(ids ...string) []ClaudeProfileCollector {
	collectors := make([]ClaudeProfileCollector, len(ids))
	for i, id := range ids {
		collectors[i] = ClaudeProfileCollector{ID: id, Label: id, Collector: func(_ *string, nowMs int64) ProviderLimits {
			return ProviderLimits{ProviderID: id, Label: id, FetchedAtMs: nowMs}
		}}
	}
	return collectors
}

func rowIDs(rows []ProviderLimits) []string {
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ProviderID
	}
	return ids
}

func TestAccountSources_RowsFollowTheirFamilyInBothFilterModes(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts CollectOptions
		want []string
	}{
		{
			name: "no family policy",
			opts: CollectOptions{Only: map[string]bool{"claude": true, "work": true, "codex": true}},
			want: []string{"claude", "work", "proxy-a", "proxy-b", "codex"},
		},
		{
			name: "family policy",
			opts: CollectOptions{Families: map[string]bool{claudeFamily: true, codexFamily: true}},
			want: []string{"claude", "work", "proxy-a", "proxy-b", "codex"},
		},
		{
			name: "billing filter hides every local Claude row",
			opts: CollectOptions{Only: map[string]bool{"codex": true}},
			want: []string{"proxy-a", "proxy-b", "codex"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, calls := countedSource(claudeFamily, true, "proxy-a", "proxy-b")
			opts := tc.opts
			opts.Claude = localCollectors("claude", "work")
			opts.Codex = localCollectors("codex")
			opts.AccountSources = []QuotaAccountSource{source}

			rows := CollectAllProviderLimits(nil, 100, opts)

			if got := rowIDs(rows); !slices.Equal(got, tc.want) {
				t.Fatalf("rows %v, want %v", got, tc.want)
			}
			if *calls != 1 {
				t.Fatalf("Collect ran %d times, want 1", *calls)
			}
			for _, row := range rows {
				if row.ProviderID == "proxy-a" && (row.Family != claudeFamily || !row.InUse) {
					t.Fatalf("source row %+v, want its source's family and in use", row)
				}
			}
		})
	}
}

func TestAccountSources_ShownWhenNoLocalRowIsBilled(t *testing.T) {
	source, calls := countedSource(claudeFamily, true, "proxy-a")
	local := 0
	opts := CollectOptions{
		Families: map[string]bool{claudeFamily: true},
		Claude: []ClaudeProfileCollector{{ID: "claude", Collector: func(*string, int64) ProviderLimits {
			local++
			return ProviderLimits{ProviderID: "claude"}
		}}},
		AccountSources: []QuotaAccountSource{source},
		quotaProviders: map[quotaProvider]bool{},
	}

	rows := CollectAllProviderLimits(nil, 100, opts)

	if got := rowIDs(rows); !slices.Equal(got, []string{"proxy-a"}) || *calls != 1 || local != 0 {
		t.Fatalf("rows %v, source calls %d, local calls %d", got, *calls, local)
	}
}

func TestAccountSources_FamilyPolicySkipsCollect(t *testing.T) {
	for name, families := range map[string]map[string]bool{
		"other family": {codexFamily: true},
		"nothing":      {},
	} {
		t.Run(name, func(t *testing.T) {
			source, calls := countedSource(claudeFamily, true, "proxy-a")
			rows := CollectAllProviderLimits(nil, 100, CollectOptions{
				Families:       families,
				Codex:          localCollectors("codex"),
				AccountSources: []QuotaAccountSource{source},
			})
			if *calls != 0 || slices.Contains(rowIDs(rows), "proxy-a") {
				t.Fatalf("Collect ran %d times, rows %v", *calls, rowIDs(rows))
			}
		})
	}
}

func TestAccountSources_OpenPanesNeedAMatch(t *testing.T) {
	two := []OpenPaneSnapshot{{PaneID: "p1", Agent: "claude"}, {PaneID: "p2", Agent: "claude"}}
	for _, families := range map[string]map[string]bool{
		"no family policy": nil,
		"family policy":    {claudeFamily: true},
	} {
		for _, tc := range []struct {
			name       string
			panes      []OpenPaneSnapshot
			panesOK    bool
			matches    bool
			activeOnly bool
			wantCalls  int
		}{
			{name: "all mode needs no pane", wantCalls: 1},
			{name: "two matching panes", panes: two, panesOK: true, matches: true, activeOnly: true, wantCalls: 1},
			{name: "no matching pane", panes: two, panesOK: true, activeOnly: true},
			{name: "no panes", panesOK: true, matches: true, activeOnly: true},
			{name: "pane list unknown", panes: two, matches: true, activeOnly: true},
		} {
			source, calls := countedSource(claudeFamily, tc.matches, "proxy-a")
			opts := CollectOptions{
				Families:       families,
				AccountSources: []QuotaAccountSource{source},
				billingDeps:    func() BillingDeps { return BillingDeps{} },
				activeProviderSet: func([]OpenPaneSnapshot) map[string]bool {
					return map[string]bool{}
				},
			}
			opts.FilterQuotaProviders(tc.panes, tc.panesOK, tc.activeOnly)

			rows := CollectAllProviderLimits(nil, 100, opts)

			shown := 0
			for _, row := range rows {
				if row.ProviderID == "proxy-a" {
					shown++
				}
			}
			if *calls != tc.wantCalls || shown != tc.wantCalls {
				t.Fatalf("%s (families %v): %d calls, %d rows, want %d", tc.name, families, *calls, shown, tc.wantCalls)
			}
		}
	}
}

func TestAccountSources_LeaveBillingFilterUnchanged(t *testing.T) {
	panes := []OpenPaneSnapshot{{PaneID: "p1", Agent: "claude"}}
	deps := func() BillingDeps {
		return BillingDeps{
			ClaudeProfileIDs: []string{"claude"},
			PaneMode:         func(string, OpenPaneSnapshot) BillingMode { return BillingPayAsYouGo },
		}
	}
	source, _ := countedSource(claudeFamily, true, "proxy-a")
	for _, families := range []map[string]bool{nil, {claudeFamily: true}} {
		plain := CollectOptions{Families: families, billingDeps: deps, activeProviderSet: func([]OpenPaneSnapshot) map[string]bool {
			return map[string]bool{"claude": true}
		}}
		proxied := plain
		proxied.AccountSources = []QuotaAccountSource{source}

		plain.FilterQuotaProviders(panes, true, true)
		proxied.FilterQuotaProviders(panes, true, true)

		if !maps.Equal(plain.Only, proxied.Only) || !maps.Equal(plain.quotaProviders, proxied.quotaProviders) {
			t.Fatalf("families %v: filter changed: %v/%v vs %v/%v", families, plain.Only, plain.quotaProviders, proxied.Only, proxied.quotaProviders)
		}
		if got := rowIDs(CollectAllProviderLimits(nil, 100, proxied)); !slices.Equal(got, []string{"proxy-a"}) {
			t.Fatalf("families %v: rows %v, want the pay-as-you-go profile hidden", families, got)
		}
	}
}

func TestAccountSources_RowsStayOutOfSharingAndPaneActivity(t *testing.T) {
	window := func(used float64, resetsAt int64) []LimitWindow {
		return []LimitWindow{{ID: "w", UsedPercentage: used, ResetsAt: &resetsAt}}
	}
	nowMs := int64(2_000_000)
	var attached []string
	rows := CollectAllProviderLimits(nil, nowMs, CollectOptions{
		Claude: []ClaudeProfileCollector{{ID: "claude", Collector: func(*string, int64) ProviderLimits {
			return ProviderLimits{ProviderID: "claude", Account: "same", FetchedAtMs: nowMs, Windows: window(10, 3_000)}
		}}},
		Only: map[string]bool{"claude": true},
		AccountSources: []QuotaAccountSource{{Family: claudeFamily, Collect: func(int64) []ProviderLimits {
			return []ProviderLimits{
				{ProviderID: "proxy-a", Account: "same", FetchedAtMs: nowMs, Windows: window(70, 3_000)},
				// Observed before a reset that has since passed.
				{ProviderID: "proxy-b", FetchedAtMs: 500_000, Windows: window(90, 1_000)},
			}
		}}},
		Attach: func(rows []ProviderLimits, _ int64) []ProviderLimits {
			attached = rowIDs(rows)
			return rows
		},
	})

	if !slices.Equal(attached, []string{"claude"}) {
		t.Fatalf("pane activity saw %v, want local rows only", attached)
	}
	if len(rows) != 3 || rows[1].SameAccountAs != "" || rows[1].Windows[0].UsedPercentage != 70 {
		t.Fatalf("source row was joined to the local account: %+v", rows)
	}
	if rows[2].Windows[0].UsedPercentage != 0 || rows[2].Windows[0].ResetsAt != nil {
		t.Fatalf("elapsed window kept its reading: %+v", rows[2].Windows[0])
	}
}

// A source row without a reading is shown only through the shared rule.
func TestAccountSources_RowsPassThroughMarkInUse(t *testing.T) {
	for _, tc := range []struct {
		name       string
		families   map[string]bool
		configured bool
		want       bool
	}{
		{name: "configured row without a reading", configured: true, want: true},
		{name: "row with nothing to show"},
		{name: "listed family", families: map[string]bool{claudeFamily: true}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := CollectAllProviderLimits(nil, 100, CollectOptions{
				Families: tc.families,
				Only:     map[string]bool{},
				AccountSources: []QuotaAccountSource{{Family: claudeFamily, Collect: func(int64) []ProviderLimits {
					return []ProviderLimits{{ProviderID: "proxy-a", Configured: tc.configured}}
				}}},
			})
			if len(rows) != 1 || rows[0].InUse != tc.want {
				t.Fatalf("rows %+v, want one with InUse=%v", rows, tc.want)
			}
		})
	}
}
