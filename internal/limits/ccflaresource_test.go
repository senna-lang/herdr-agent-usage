/**
 * Tests for wiring the better-ccflare rows into an options build.
 *
 * The properties under test: a disabled source never reaches the fetcher, the
 * fetch happens at most once per options build however often the collector
 * list, the billing deps or the collectors are read, the rows ride the
 * Claude family without a provider registration, and the quota filters treat
 * them like a local Claude profile (kept with a Claude pane, gone without).
 *
 * The fetch seam is swapped for a counter, so no test reaches the network or
 * the developer's real cache. The configured URL is an unroutable
 * placeholder as a second line of defence.
 */
package limits

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/setup"
)

const ccflareWiringURL = "http://ccflare.invalid"

// stubCcflareRows replaces the fetch seam with a counter returning one
// healthy row per id, and restores the seam when the test ends.
func stubCcflareRows(t *testing.T, ids ...string) *int {
	t.Helper()
	calls := new(int)
	previous := collectCcflareSource
	t.Cleanup(func() { collectCcflareSource = previous })
	collectCcflareSource = func(nowMs int64, opts CollectCcflareOptions) []ProviderLimits {
		*calls++
		fiveHour := 300
		rows := make([]ProviderLimits, len(ids))
		for i, id := range ids {
			rows[i] = ProviderLimits{
				ProviderID:   id,
				Label:        "ccflare " + id,
				Family:       claudeFamily,
				GroupLabel:   ccflareGroupLabel,
				AccountLabel: id,
				Account:      id,
				Source:       ccflareSource,
				Configured:   true,
				FetchedAtMs:  nowMs,
				Primary:      &LimitWindow{UsedPercentage: 40, WindowMinutes: &fiveHour},
			}
		}
		return rows
	}
	return calls
}

// sandboxCcflareConfig isolates HOME and the plugin config dir and writes the
// given TOML as the user's config.
func sandboxCcflareConfig(t *testing.T, toml string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("HERDR_PLUGIN_CONFIG_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
}

const ccflareWiringIDA = "claude-ccflare-a"
const ccflareWiringIDB = "claude-ccflare-b"

var claudePaneOpen = []OpenPaneSnapshot{{PaneID: "p1", Agent: "claude"}}

func TestCcflareSource_DisabledSourcesMakeNoCalls(t *testing.T) {
	for _, tc := range []struct {
		name     string
		families map[string]bool
		url      string
	}{
		{"empty url", nil, ""},
		{"claude family not allowed", map[string]bool{"codex": true}, ccflareWiringURL},
		{"no family allowed", map[string]bool{}, ccflareWiringURL},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := stubCcflareRows(t, ccflareWiringIDA)
			source := newCcflareSource(tc.families, setup.CcflareConfig{URL: tc.url}, []string{"claude"})
			if ids := source.ids(); len(ids) != 0 {
				t.Fatalf("ids = %v, want none", ids)
			}
			if collectors := source.collectors(); len(collectors) != 0 {
				t.Fatalf("collectors = %d, want none", len(collectors))
			}
			if *calls != 0 {
				t.Fatalf("fetch seam called %d times, want 0", *calls)
			}
		})
	}
}

func TestCcflareSource_DropsRowsCollidingWithLocalProfileOrEarlierRow(t *testing.T) {
	stubCcflareRows(t, "claude", ccflareWiringIDA, ccflareWiringIDA, ccflareWiringIDB)
	source := newCcflareSource(nil, setup.CcflareConfig{URL: ccflareWiringURL}, []string{"claude"})
	want := []string{ccflareWiringIDA, ccflareWiringIDB}
	if got := source.ids(); !slices.Equal(got, want) {
		t.Fatalf("ids = %v, want %v", got, want)
	}
	if got := len(source.collectors()); got != len(want) {
		t.Fatalf("collectors = %d, want %d", got, len(want))
	}
}

func TestCcflareSource_CollectorsReplayTheFetchedRowWithoutFetching(t *testing.T) {
	calls := stubCcflareRows(t, ccflareWiringIDA)
	source := newCcflareSource(nil, setup.CcflareConfig{URL: ccflareWiringURL}, nil)
	collectors := source.collectors()
	for range 3 {
		row := collectors[0].Collector(nil, 1)
		if row.ProviderID != ccflareWiringIDA || row.Primary == nil {
			t.Fatalf("row = %+v", row)
		}
	}
	_ = source.collectors()
	if *calls != 1 {
		t.Fatalf("fetch seam called %d times, want 1", *calls)
	}
}

func TestDefaultCollectOptions_CcflareRowsFollowLocalClaudeProfilesInOneFetch(t *testing.T) {
	sandboxCcflareConfig(t, "[ccflare]\nurl = \""+ccflareWiringURL+"\"\n")
	calls := stubCcflareRows(t, ccflareWiringIDA, ccflareWiringIDB)

	opts := DefaultCollectOptionsWithFamilies(map[string]bool{claudeFamily: true})
	var ids []string
	for _, collector := range opts.Claude {
		ids = append(ids, collector.ID)
	}
	if want := []string{"claude", ccflareWiringIDA, ccflareWiringIDB}; !slices.Equal(ids, want) {
		t.Fatalf("Claude collectors = %v, want %v", ids, want)
	}

	rows := CollectAllProviderLimits(nil, 1_800_000_000_000, opts)
	var got []string
	for _, row := range rows {
		got = append(got, row.ProviderID)
		if row.Family != claudeFamily {
			t.Fatalf("row %s family = %q, want claude", row.ProviderID, row.Family)
		}
	}
	if want := []string{"claude", ccflareWiringIDA, ccflareWiringIDB}; !slices.Equal(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}

	// Reading the billing deps again and again must not fetch again, and
	// must not grow the id list it hands out.
	for range 3 {
		billing := opts.billingDeps().ClaudeProfileIDs
		if want := []string{"claude", ccflareWiringIDA, ccflareWiringIDB}; !slices.Equal(billing, want) {
			t.Fatalf("billing Claude ids = %v, want %v", billing, want)
		}
	}
	if *calls != 1 {
		t.Fatalf("fetch seam called %d times, want exactly 1", *calls)
	}
}

func TestDefaultCollectOptions_CcflareDisabledByUIProviders(t *testing.T) {
	for _, tc := range []struct{ name, providers string }{
		{"other family only", `["codex"]`},
		{"nothing allowed", `[]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sandboxCcflareConfig(t, "[ui]\nproviders = "+tc.providers+"\n[ccflare]\nurl = \""+ccflareWiringURL+"\"\n")
			calls := stubCcflareRows(t, ccflareWiringIDA)

			opts := DefaultCollectOptions()
			CollectAllProviderLimits(nil, 1_800_000_000_000, opts)
			if opts.billingDeps != nil {
				_ = opts.billingDeps()
			}
			opts.FilterQuotaProviders(claudePaneOpen, true, true)
			if *calls != 0 {
				t.Fatalf("fetch seam called %d times, want 0", *calls)
			}
		})
	}
}

func TestDefaultCollectOptions_CcflareEmptyURLMakesNoCall(t *testing.T) {
	sandboxCcflareConfig(t, "")
	calls := stubCcflareRows(t, ccflareWiringIDA)
	opts := DefaultCollectOptionsWithFamilies(map[string]bool{claudeFamily: true})
	CollectAllProviderLimits(nil, 1_800_000_000_000, opts)
	_ = opts.billingDeps()
	if *calls != 0 || len(opts.Claude) != 1 {
		t.Fatalf("calls = %d, Claude collectors = %d; want 0 and 1", *calls, len(opts.Claude))
	}
}

func TestDefaultCollectOptionsForReport_CcflareFollowsTheReportConfigSnapshot(t *testing.T) {
	// The disk config says one thing, the report's snapshot another: the
	// snapshot wins, as it does for the Codex settings.
	sandboxCcflareConfig(t, "[ccflare]\nurl = \"http://disk-config.invalid\"\n")
	calls := stubCcflareRows(t, ccflareWiringIDA)

	snapshotOff := DefaultCollectOptionsForReport(setup.PluginConfig{})
	_ = snapshotOff.billingDeps()
	if *calls != 0 {
		t.Fatalf("snapshot without [ccflare] still fetched %d times", *calls)
	}

	snapshotOn := DefaultCollectOptionsForReport(setup.PluginConfig{Ccflare: setup.CcflareConfig{URL: ccflareWiringURL}})
	if got := snapshotOn.billingDeps().ClaudeProfileIDs; !slices.Contains(got, ccflareWiringIDA) {
		t.Fatalf("billing Claude ids = %v, want %s among them", got, ccflareWiringIDA)
	}
	if *calls != 1 {
		t.Fatalf("fetch seam called %d times, want 1", *calls)
	}
}

func TestFilterQuotaProviders_KeepsCcflareRowsWithAClaudePaneOpen(t *testing.T) {
	for _, tc := range []struct {
		name     string
		families map[string]bool
	}{
		{"no family policy", nil},
		{"claude family allowed", map[string]bool{claudeFamily: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sandboxCcflareConfig(t, "[ccflare]\nurl = \""+ccflareWiringURL+"\"\n")
			stubCcflareRows(t, ccflareWiringIDA, ccflareWiringIDB)
			opts := DefaultCollectOptionsWithFamilies(tc.families)

			opts.FilterQuotaProviders(claudePaneOpen, true, true)
			for _, id := range []string{ccflareWiringIDA, ccflareWiringIDB} {
				if !ccflareRowKept(opts, id) {
					t.Fatalf("%s dropped with a Claude pane open (Only=%v, quotaProviders=%v)", id, opts.Only, opts.quotaProviders)
				}
			}
		})
	}
}

func TestFilterQuotaProviders_DropsCcflareRowsWithoutPanesLikeLocalProfiles(t *testing.T) {
	for _, tc := range []struct {
		name     string
		families map[string]bool
	}{
		{"no family policy", nil},
		{"claude family allowed", map[string]bool{claudeFamily: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sandboxCcflareConfig(t, "[ccflare]\nurl = \""+ccflareWiringURL+"\"\n")
			stubCcflareRows(t, ccflareWiringIDA)
			opts := DefaultCollectOptionsWithFamilies(tc.families)

			opts.FilterQuotaProviders(nil, true, true)
			for _, id := range []string{"claude", ccflareWiringIDA} {
				if ccflareRowKept(opts, id) {
					t.Fatalf("%s kept with no pane open (Only=%v, quotaProviders=%v)", id, opts.Only, opts.quotaProviders)
				}
			}
		})
	}
}

// ccflareRowKept reports whether a Claude-family row id survives the filter
// FilterQuotaProviders installed, whichever of the two filter forms the
// options use.
func ccflareRowKept(opts CollectOptions, id string) bool {
	if opts.Families == nil {
		return opts.Only[id]
	}
	return opts.quotaProviders[quotaProvider{claudeFamily, id}]
}
