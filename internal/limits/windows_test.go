package limits

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestWindowScopePresentationAndReport(t *testing.T) {
	five, seven, hour := 300, 10080, 60
	reset := runNow/1000 + 2*3600
	north := &LimitScope{ID: "north", Label: "North"}
	south := &LimitScope{ID: "south", Label: "South"}
	p := ProviderLimits{ProviderID: "synthetic", Label: "Account", Windows: []LimitWindow{
		{Slot: SlotPrimary, ID: "a5", Scope: north, WindowMinutes: &five, UsedPercentage: 1},
		{Slot: SlotSecondary, ID: "b7", Scope: south, WindowMinutes: &seven, UsedPercentage: 2},
		{Slot: SlotTertiary, ID: "a7", Scope: &LimitScope{ID: "north", Label: "Renamed"}, WindowMinutes: &seven, UsedPercentage: 3, ResetsAt: &reset, RunOut: &RunOutEstimate{MinutesToEmpty: 17, EmptyBeforeReset: true}},
		{ID: "b5", Scope: south, WindowMinutes: &five, UsedPercentage: 4},
		{ID: "solo", Scope: &LimitScope{ID: "solo", Label: "Solo"}, WindowMinutes: &hour, UsedPercentage: 5},
		{Scope: &LimitScope{Label: "No duration"}, UsedPercentage: 6},
		{WindowMinutes: &five, UsedPercentage: 7},
	}}
	layout := PanelLayout{Columns: 220, Rows: 40}
	text := FormatProviderBlock(p, layout, runNow)
	rest := text
	for _, part := range []string{"North", "5h", "99% left", "7d", "97% left", "2h 0m", "empty in ~17m", "South", "7d", "98% left", "5h", "96% left", "Solo 1h", "95% left", "No duration", "94% left", "5h", "93% left"} {
		var ok bool
		_, rest, ok = strings.Cut(rest, part)
		if !ok {
			t.Fatalf("missing or out of order %q:\n%s", part, text)
		}
	}
	if strings.Count(text, "North") != 1 || strings.Count(text, "South") != 1 || strings.Contains(text, "Renamed") {
		t.Fatalf("repeated scope:\n%s", text)
	}
	report := BuildCollectReport(CollectReportInput{Providers: []ProviderLimits{p}, NowMs: runNow})
	windows := report.Providers[0].Windows
	layout.Rows = 1
	compact := FormatLimitsPanel([]ProviderLimits{p}, runNow, layout)
	tags := []string{"North 5h", "South 7d", "Renamed 7d", "South 5h", "Solo 1h", "No duration", "5h"}
	slots := []string{"primary", "secondary", "tertiary", "extra", "extra", "extra", "extra"}
	if len(windows) != len(tags) {
		t.Fatalf("unexpected windows: %+v", windows)
	}
	line, _, _ := strings.Cut(strings.TrimSpace(compact), "\n")
	items := strings.Split(line, "  ")
	if len(items) != len(tags)+1 || items[0] != p.Label {
		t.Fatalf("unexpected compact row: %q", line)
	}
	percentages := []string{"99%", "98%", "97%⚠", "96%", "95%", "94%", "93%"}
	for i, w := range windows {
		if w.ID != p.Windows[i].ID || !reflect.DeepEqual(w.Scope, p.Windows[i].Scope) || w.Tag != tags[i] || w.Slot != slots[i] {
			t.Fatalf("window %d: %+v\n%s", i, w, compact)
		}
		meter, tagged := strings.CutPrefix(items[i+1], tags[i]+" ")
		_, percent, _ := strings.Cut(meter, " ")
		if !tagged || percent != percentages[i] {
			t.Fatalf("compact item %d: got %q, want %q with %s", i, items[i+1], tags[i], percentages[i])
		}
	}
	if windows[2].DurationTag != "7d" || windows[2].RunOut.Text != "empty in ~17m" || windows[5].DurationTag != "" || windows[5].WindowMinutes != nil {
		t.Fatalf("period and warning: %+v", windows)
	}
	raw, err := json.Marshal(windows[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"durationTag":"5h"`, `"id":"a5"`, `"scope":{"id":"north","label":"North"}`} {
		if !strings.Contains(string(raw), key) {
			t.Fatalf("missing %s: %s", key, raw)
		}
	}
}

func TestWindowScopeGroupingRequiresStableID(t *testing.T) {
	a := &LimitScope{ID: "a", Label: "Same"}
	b := &LimitScope{ID: "b", Label: "Same"}
	unnamed := &LimitScope{Label: "Same"}
	rows := richWindows([]LimitWindow{{Scope: a}, {Scope: b}, {Scope: a, WindowMinutes: intPtr(90)}, {Scope: unnamed}, {Scope: unnamed}}, "", runNow)
	if len(rows) != 5 || rows[0].heading != "Same" || rows[0].tag != "—" || rows[1].tag != "90m" {
		t.Fatalf("rows = %+v", rows)
	}
	for _, row := range rows[2:] {
		if row.heading != "" || row.tag != "Same" {
			t.Fatalf("merged by label: %+v", rows)
		}
	}
}

func TestRunOutWindowIdentityReorderRenameAndIsolation(t *testing.T) {
	reset := runNow/1000 + 120*60
	base := ProviderLimits{Family: "family", ProviderID: "personal", Account: "private@example.test"}
	burst := LimitWindow{ID: "burst", Scope: &LimitScope{ID: "a", Label: "Initial"}, WindowMinutes: intPtr(300), ResetsAt: &reset}
	idle := LimitWindow{ID: "idle", Scope: &LimitScope{ID: "b", Label: "Initial"}, WindowMinutes: intPtr(300), UsedPercentage: 72, ResetsAt: &reset}
	history := UsageHistory{"personal:primary": {{T: runNow - 5*runMin, Used: 5}}}
	for i := 5; i > 0; i-- {
		burst.UsedPercentage = 80 - 2*float64(i)
		base.Windows = []LimitWindow{burst, idle}
		history = EnrichRunOut([]ProviderLimits{base}, history, runNow-int64(i)*runMin, runOpts).History
	}
	burst.UsedPercentage = 80
	burst.Scope = &LimitScope{ID: "a", Label: "Renamed"}
	base.Windows = []LimitWindow{idle, burst}
	alias := base
	alias.ProviderID = "work"
	other := base
	other.Account = "someone-else"
	foreign := base
	foreign.Family = "other"
	unverified := base
	unverified.Account = ""
	result := EnrichRunOut([]ProviderLimits{alias, base, other, foreign, unverified}, history, runNow, runOpts)
	for i, p := range result.Providers {
		if p.Windows[0].RunOut != nil || (p.Windows[1].RunOut != nil) != (i < 2) {
			t.Fatalf("row %d projections: %+v", i, p.Windows)
		}
	}
	key := historyKey(base, "burst")
	if len(result.History[key]) != 6 || len(history[key]) != 5 || base.Windows[1].RunOut != nil {
		t.Fatalf("duplicate sample or mutated input: %v", result.History)
	}
	raw, err := json.Marshal(result.History)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{base.Account, "Initial", "Renamed", "personal:primary"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("unsafe key: %s", raw)
		}
	}
	// Without a proven account the provider profile is the isolation boundary.
	otherProfile := unverified
	otherProfile.ProfileID = "work"
	if historyKey(unverified, "burst") == historyKey(otherProfile, "burst") {
		t.Fatal("unverified profiles shared a series")
	}
	duplicate := base
	anonymous := burst
	anonymous.ID = ""
	duplicate.Windows = []LimitWindow{burst, burst, anonymous}
	skipped := EnrichRunOut([]ProviderLimits{duplicate}, history, runNow, runOpts)
	if !reflect.DeepEqual(history, skipped.History) {
		t.Fatalf("ambiguous windows recorded: %+v", skipped.History)
	}
	for _, w := range skipped.Providers[0].Windows {
		if w.RunOut != nil {
			t.Fatalf("ambiguous history reused: %+v", w)
		}
	}
}

func TestWindowSharingExpiryAndExtraOnlyPolicy(t *testing.T) {
	past, future := runNow/1000-10, runNow/1000+10
	source := ProviderLimits{Family: "example", ProviderID: "one", Account: "same", FetchedAtMs: runNow - 30_000, Windows: []LimitWindow{
		{ID: "elapsed", Scope: &LimitScope{ID: "a", Label: "A"}, UsedPercentage: 100, ResetsAt: &past, RunOut: &RunOutEstimate{EmptyBeforeReset: true}},
		{ID: "live", Scope: &LimitScope{ID: "b", Label: "B"}, UsedPercentage: 77, WindowMinutes: intPtr(120), ResetsAt: &future},
	}}
	target := ProviderLimits{Family: "example", ProviderID: "two", Account: "same", FetchedAtMs: 1, Windows: []LimitWindow{{Slot: SlotPrimary, ID: "obsolete"}}}
	shared := ShareAccountWindows([]ProviderLimits{target, source})
	if !reflect.DeepEqual(shared[0].Windows, source.Windows) || shared[1].SameAccountAs != "two" || target.Windows[0].ID != "obsolete" {
		t.Fatalf("sharing: %+v", shared)
	}
	expired := expireElapsedWindows(shared[0], runNow)
	w := expired.Windows[0]
	if w.ID != "elapsed" || w.Scope.ID != "a" || w.ResetsAt != nil || w.RunOut != nil || w.UsedPercentage != 0 || expired.Windows[1] != source.Windows[1] || source.Windows[0].UsedPercentage != 100 {
		t.Fatalf("expiry: %+v input=%+v", expired.Windows, source.Windows)
	}
	if !expired.HasWindows() || expired.Window(SlotPrimary) != nil || MinRemainingPercent(expired) != 23 || len(FormatSidebarWindowBands(expired, "", runNow)) != 0 {
		t.Fatalf("extra-only policy: %+v", expired)
	}
	if got := FormatSidebarLimit(expired, runNow, ""); got != "B 2h 23%" {
		t.Fatalf("shortest: %q", got)
	}
}

func TestWindowLegacyCacheAndDebugRoundTrip(t *testing.T) {
	old := `{"fetchedAtMs":100,"accountId":"proof","outcome":"fetched","limits":{"ProviderID":"sample","Secondary":{"usedPercentage":10,"windowMinutes":10080},"Tertiary":{"usedPercentage":30,"label":"Fable 7d","windowMinutes":10080},"Extra":[null,{"usedPercentage":50,"label":"Opus 7d","windowMinutes":10080}]}}`
	var entry quotaCacheEntry
	if err := json.Unmarshal([]byte(old), &entry); err != nil {
		t.Fatal(err)
	}
	cache := quotaCache{successTTLMs: 1000}
	p, ok := cache.replay(entry, "proof", 101)
	if !ok || p.ProviderID != "sample" || len(p.Windows) != 3 || p.Window(SlotPrimary) != nil || p.Window(SlotSecondary).UsedPercentage != 10 || p.Window(SlotTertiary).Scope.Label != "Fable" || p.Windows[2].ID != "" || windowTag(&p.Windows[2]) != "Opus 7d" {
		t.Fatalf("legacy: %+v", p)
	}
	if _, ok := cache.replay(entry, "another", 101); ok {
		t.Fatal("legacy snapshot replayed to other account")
	}
	p.Windows[1].ID = "model:weekly"
	p.Windows[1].Scope.ID = "model"
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var reread ProviderLimits
	if err := json.Unmarshal(raw, &reread); err != nil || !reflect.DeepEqual(reread, p) || strings.Contains(string(raw), `"Tertiary"`) {
		t.Fatalf("canonical round trip: %s, %v", raw, err)
	}
	debug, err := json.Marshal(DebugSnapshot(p))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(debug), `"Windows"`) || !strings.Contains(string(debug), `"Primary":null`) || !strings.Contains(string(debug), `"label":"Fable 7d"`) || !strings.Contains(string(debug), `"Extra":[{`) {
		t.Fatalf("debug: %s", debug)
	}
}

func TestWindowClaudeNativeAndOAuthScopes(t *testing.T) {
	const payload = `{"five_hour":{"utilization":25},"limits":[{"kind":"weekly_scoped","percent":42,"scope":{"model":{"id":"fable","display_name":"Fable"}}},{"kind":"weekly_scoped","percent":43,"scope":{"model":{"display_name":"New"}}}]}`
	native := ProviderLimitsFromClaudeJSON(`{"cachedUsageUtilization":{"utilization":`+payload+`}}`, runNow)
	oauth, err := parseClaudeOAuthUsage([]byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	if native == nil || len(native.Windows) != 3 || !reflect.DeepEqual(native.Windows, oauth.Windows) {
		t.Fatalf("native=%+v oauth=%+v", native, oauth)
	}
	if native.Windows[0].ID != "anthropic:5h" || native.Windows[1].ID == "" || native.Windows[1].Scope.ID != "fable" || native.Windows[1].Slot != SlotTertiary || windowTag(&native.Windows[1]) != "Fable 7d" || native.Windows[2].ID != "" || native.Windows[2].Scope.ID != "" || windowTag(&native.Windows[2]) != "New 7d" {
		t.Fatalf("identity: %+v", native.Windows)
	}
}
