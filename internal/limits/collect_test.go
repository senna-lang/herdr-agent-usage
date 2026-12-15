/**
 * Tests for CollectAllProviderLimits facade.
 */
package limits

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/setup"
)

func TestCollectAllProviderLimits_OrderAndStubs(t *testing.T) {
	got := CollectAllProviderLimits(nil, 100, CollectOptions{})
	// Walked, not copied: display order is the profile families followed by
	// every single-collector quota spec, so a newly registered quota-owning
	// provider appears here without this test being edited.
	wantIDs := []string{"claude", "codex", "opencode", "grok"}
	for _, spec := range singleCollectorQuotaSpecs {
		wantIDs = append(wantIDs, spec.id)
	}
	if len(got) != len(wantIDs) {
		t.Fatalf("len=%d want %d", len(got), len(wantIDs))
	}
	for i, id := range wantIDs {
		if got[i].ProviderID != id {
			t.Fatalf("[%d] id=%q want %q", i, got[i].ProviderID, id)
		}
		if got[i].Note == nil || !containsStr(*got[i].Note, "not configured") {
			t.Fatalf("[%d] expected stub note, got %v", i, got[i].Note)
		}
	}
}

func TestCollectAllProviderLimits_WithCollectorsAndAttach(t *testing.T) {
	cwd := "/tmp"
	got := CollectAllProviderLimits(&cwd, 200, CollectOptions{
		Claude: []ClaudeProfileCollector{{
			ID: "claude", Label: "Claude",
			Collector: func(c *string, now int64) ProviderLimits {
				return ProviderLimits{ProviderID: "claude", Label: "Claude", Source: "test", FetchedAtMs: now}
			},
		}},
		Codex: []CodexProfileCollector{{
			ID: "codex", Label: "Codex",
			Collector: func(c *string, now int64) ProviderLimits {
				if c == nil || *c != "/tmp" {
					t.Fatal("cwd not passed")
				}
				return ProviderLimits{ProviderID: "codex", Label: "Codex", Source: "test", FetchedAtMs: now}
			},
		}},
		Attach: func(providers []ProviderLimits, nowMs int64) []ProviderLimits {
			// Derived for the same reason as the display-order test above.
			want := 4 + len(singleCollectorQuotaSpecs)
			if nowMs != 200 || len(providers) != want {
				t.Fatalf("attach args: len=%d want %d", len(providers), want)
			}
			providers[0].PaneActivity = &ProviderPaneActivity{WindowMinutes: 300, TotalTokens: 1}
			return providers
		},
	})
	if got[0].PaneActivity == nil || got[0].PaneActivity.TotalTokens != 1 {
		t.Fatalf("attach not applied: %+v", got[0])
	}
	if got[1].Source != "test" {
		t.Fatalf("codex=%+v", got[1])
	}
}

func TestCollectAllProviderLimits_OnlyFiltersProviders(t *testing.T) {
	got := CollectAllProviderLimits(nil, 100, CollectOptions{
		Only: map[string]bool{"claude": true, "grok": true},
	})
	if len(got) != 2 {
		t.Fatalf("len=%d, want 2", len(got))
	}
	if got[0].ProviderID != "claude" || got[1].ProviderID != "grok" {
		t.Fatalf("ids=%q,%q want claude,grok (display order kept)", got[0].ProviderID, got[1].ProviderID)
	}
}

func TestCollectAllProviderLimits_OnlyEmptyHidesAll(t *testing.T) {
	got := CollectAllProviderLimits(nil, 100, CollectOptions{Only: map[string]bool{}})
	if len(got) != 0 {
		t.Fatalf("len=%d, want 0", len(got))
	}
}

func TestCollectAllProviderLimits_OnlySkipsFilteredCollectors(t *testing.T) {
	codexCalled := false
	got := CollectAllProviderLimits(nil, 100, CollectOptions{
		Only: map[string]bool{"claude": true},
		Codex: []CodexProfileCollector{{
			ID: "codex", Label: "Codex",
			Collector: func(_ *string, now int64) ProviderLimits {
				codexCalled = true
				return ProviderLimits{ProviderID: "codex", Label: "Codex", Source: "test", FetchedAtMs: now}
			},
		}},
		Attach: func(providers []ProviderLimits, _ int64) []ProviderLimits {
			if len(providers) != 1 {
				t.Fatalf("attach got %d providers, want 1 (filtered)", len(providers))
			}
			return providers
		},
	})
	if codexCalled {
		t.Fatal("codex collector ran despite being filtered out")
	}
	if len(got) != 1 || got[0].ProviderID != "claude" {
		t.Fatalf("got %+v", got)
	}
}

func TestCollectAllProviderLimits_MultipleClaudeProfiles(t *testing.T) {
	got := CollectAllProviderLimits(nil, 100, CollectOptions{
		Claude: []ClaudeProfileCollector{
			{ID: "claude", Label: "Claude", Collector: func(_ *string, now int64) ProviderLimits {
				return ProviderLimits{ProviderID: "claude", Label: "Claude", Source: "test-a", FetchedAtMs: now}
			}},
			{ID: "claude-secondary", Label: "Claude (secondary)", Collector: func(_ *string, now int64) ProviderLimits {
				return ProviderLimits{ProviderID: "claude-secondary", Label: "Claude (secondary)", Source: "test-b", FetchedAtMs: now}
			}},
		},
		Only: map[string]bool{"claude": true, "claude-secondary": true, "codex": true, "opencode": true, "grok": true},
	})
	if len(got) != 5 {
		t.Fatalf("len=%d want 5: %+v", len(got), got)
	}
	if got[0].ProviderID != "claude" || got[0].Source != "test-a" {
		t.Fatalf("profile 1 = %+v", got[0])
	}
	if got[1].ProviderID != "claude-secondary" || got[1].Source != "test-b" {
		t.Fatalf("profile 2 = %+v", got[1])
	}
	if got[2].ProviderID != "codex" {
		t.Fatalf("codex should follow all claude profiles, got %+v", got[2])
	}
}

func TestCollectAllProviderLimits_ClaudeProfileFilteredByOnly(t *testing.T) {
	secondaryCalled := false
	got := CollectAllProviderLimits(nil, 100, CollectOptions{
		Claude: []ClaudeProfileCollector{
			{ID: "claude", Label: "Claude", Collector: func(_ *string, now int64) ProviderLimits {
				return ProviderLimits{ProviderID: "claude", Label: "Claude", Source: "test-a", FetchedAtMs: now}
			}},
			{ID: "claude-secondary", Label: "Claude (secondary)", Collector: func(_ *string, now int64) ProviderLimits {
				secondaryCalled = true
				return ProviderLimits{ProviderID: "claude-secondary", Label: "Claude (secondary)", Source: "test-b", FetchedAtMs: now}
			}},
		},
		Only: map[string]bool{"claude": true},
	})
	if len(got) != 1 || got[0].ProviderID != "claude" {
		t.Fatalf("got %+v", got)
	}
	if secondaryCalled {
		t.Fatal("a sibling cannot share when the selected profile has no account")
	}
}

func TestDefaultCollectOptions_MultiProfileGroupsEveryProfileUnderClaude(t *testing.T) {
	pluginConfigDir := t.TempDir()
	t.Setenv("HERDR_PLUGIN_CONFIG_DIR", pluginConfigDir)
	dirLabeled := t.TempDir()
	dirUnlabeled := t.TempDir()
	if err := os.WriteFile(filepath.Join(dirLabeled, ".claude.json"),
		[]byte(`{"oauthAccount":{"emailAddress":"primary@example.com"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirUnlabeled, ".claude.json"),
		[]byte(`{"oauthAccount":{"emailAddress":"secondary@example.com"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	toml := "[[claude.profiles]]\n" +
		"id = \"claude\"\n" +
		"label = \"My Work Account\"\n" +
		"config_dir = \"" + dirLabeled + "\"\n\n" +
		"[[claude.profiles]]\n" +
		"id = \"claude-secondary\"\n" +
		"config_dir = \"" + dirUnlabeled + "\"\n"
	if err := os.WriteFile(filepath.Join(pluginConfigDir, "config.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	opts := DefaultCollectOptions()
	if len(opts.Claude) != 2 {
		t.Fatalf("want 2 claude collectors, got %d", len(opts.Claude))
	}
	// The explicit label must be preserved as Label; AccountLabel carries the
	// real email so the panel can show it instead once grouped.
	if opts.Claude[0].Label != "My Work Account" {
		t.Fatalf("explicit label must be preserved, got %q", opts.Claude[0].Label)
	}
	got0 := opts.Claude[0].Collector(nil, 0)
	if got0.GroupLabel != "Claude" {
		t.Fatalf("labeled profile should be grouped under Claude, got %q", got0.GroupLabel)
	}
	if got0.AccountLabel != "primary@example.com" {
		t.Fatalf("labeled profile should still resolve AccountLabel from its email, got %q", got0.AccountLabel)
	}
	// The unlabeled profile keeps its id as Label, plus the same grouping.
	if opts.Claude[1].Label != "claude-secondary" {
		t.Fatalf("unlabeled profile label should default to id, got %q", opts.Claude[1].Label)
	}
	got1 := opts.Claude[1].Collector(nil, 0)
	if got1.GroupLabel != "Claude" {
		t.Fatalf("unlabeled profile should be grouped under Claude, got %q", got1.GroupLabel)
	}
	if got1.AccountLabel != "secondary@example.com" {
		t.Fatalf("unlabeled profile should resolve AccountLabel from its email, got %q", got1.AccountLabel)
	}
	// Email without organizationUuid is display identity, not a join key.
	if got0.Account != "" {
		t.Fatalf("Account = %q, email alone must not prove an account", got0.Account)
	}
	if got0.ProfileID != "claude" || got0.ProfileLabel != "My Work Account" || got0.Identity != "primary@example.com" {
		t.Fatalf("profile identity = %q/%q/%q", got0.ProfileID, got0.ProfileLabel, got0.Identity)
	}
	if got1.ProfileID != "claude-secondary" || got1.ProfileLabel != "claude-secondary" || got1.Identity != "secondary@example.com" {
		t.Fatalf("profile identity = %q/%q/%q", got1.ProfileID, got1.ProfileLabel, got1.Identity)
	}
}

func TestDefaultCollectOptions_SingleProfileNotGrouped(t *testing.T) {
	pluginConfigDir := t.TempDir()
	t.Setenv("HERDR_PLUGIN_CONFIG_DIR", pluginConfigDir)
	// Isolate from the real machine's ~/.claude.json (age/content varies by
	// machine and would otherwise make this test's Note assertion flaky).
	t.Setenv("HOME", t.TempDir())
	// No [[claude.profiles]] configured -> single synthesized default; grouping
	// only kicks in once there are 2+ profiles to disambiguate.
	opts := DefaultCollectOptions()
	if len(opts.Claude) != 1 {
		t.Fatalf("want 1 (default) claude collector, got %d", len(opts.Claude))
	}
	got := opts.Claude[0].Collector(nil, 0)
	if got.GroupLabel != "" {
		t.Fatalf("single-profile mode should not set GroupLabel, got %q", got.GroupLabel)
	}
	if got.AccountLabel != "" {
		t.Fatalf("single-profile mode should not set AccountLabel, got %q", got.AccountLabel)
	}
	// Identity fields are stamped even when nothing is grouped; without a
	// readable login email the identity falls back to the config dir.
	// Nothing recorded yet is "no data", not a failure.
	if got.Status() != StatusNoData || !strings.HasSuffix(got.Home, ".claude") {
		t.Fatalf("Status = %q, Home = %q", got.Status(), got.Home)
	}
	if got.ProfileID != "claude" || got.ProfileLabel != "Claude" || !strings.HasSuffix(got.Identity, ".claude") {
		t.Fatalf("profile identity = %q/%q/%q", got.ProfileID, got.ProfileLabel, got.Identity)
	}
}

func TestCollectAllProviderLimits_MultipleCodexProfiles(t *testing.T) {
	got := CollectAllProviderLimits(nil, 100, CollectOptions{
		Codex: []CodexProfileCollector{
			{ID: "codex", Label: "personal", Collector: func(_ *string, now int64) ProviderLimits {
				return ProviderLimits{ProviderID: "codex", Label: "personal", Source: "test-a", FetchedAtMs: now}
			}},
			{ID: "dev", Label: "product", Collector: func(_ *string, now int64) ProviderLimits {
				return ProviderLimits{ProviderID: "dev", Label: "product", Source: "test-b", FetchedAtMs: now}
			}},
		},
		Only: map[string]bool{"claude": true, "codex": true, "dev": true, "opencode": true, "grok": true},
	})
	if len(got) != 5 {
		t.Fatalf("len=%d want 5: %+v", len(got), got)
	}
	if got[1].ProviderID != "codex" || got[1].Source != "test-a" {
		t.Fatalf("profile 1 = %+v", got[1])
	}
	if got[2].ProviderID != "dev" || got[2].Source != "test-b" {
		t.Fatalf("profile 2 = %+v", got[2])
	}
	if got[3].ProviderID != "opencode" {
		t.Fatalf("opencode should follow all codex profiles, got %+v", got[3])
	}
}

func TestCollectAllProviderLimits_CodexProfileFilteredByOnly(t *testing.T) {
	devCalled := false
	got := CollectAllProviderLimits(nil, 100, CollectOptions{
		Codex: []CodexProfileCollector{
			{ID: "codex", Label: "personal", Collector: func(_ *string, now int64) ProviderLimits {
				return ProviderLimits{ProviderID: "codex", Label: "personal", Source: "test-a", FetchedAtMs: now}
			}},
			{ID: "dev", Label: "product", Collector: func(_ *string, now int64) ProviderLimits {
				devCalled = true
				return ProviderLimits{ProviderID: "dev", Label: "product", Source: "test-b", FetchedAtMs: now}
			}},
		},
		Only: map[string]bool{"codex": true},
	})
	if len(got) != 1 || got[0].ProviderID != "codex" {
		t.Fatalf("got %+v", got)
	}
	if devCalled {
		t.Fatal("a sibling cannot share when the selected profile has no account")
	}
}

func TestDefaultCollectOptions_MultiProfileGroupsEveryProfileUnderCodex(t *testing.T) {
	pluginConfigDir := t.TempDir()
	t.Setenv("HERDR_PLUGIN_CONFIG_DIR", pluginConfigDir)
	t.Setenv("HOME", t.TempDir())
	dirPersonal := t.TempDir()
	dirDev := t.TempDir()
	toml := "[[codex.profiles]]\n" +
		"id = \"codex\"\n" +
		"label = \"personal\"\n" +
		"codex_home = \"" + dirPersonal + "\"\n\n" +
		"[[codex.profiles]]\n" +
		"id = \"dev\"\n" +
		"codex_home = \"" + dirDev + "\"\n"
	if err := os.WriteFile(filepath.Join(pluginConfigDir, "config.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	opts := DefaultCollectOptions()
	if len(opts.Codex) != 2 {
		t.Fatalf("want 2 codex collectors, got %d", len(opts.Codex))
	}
	if opts.Codex[0].Label != "personal" {
		t.Fatalf("explicit label must be preserved, got %q", opts.Codex[0].Label)
	}
	got0 := opts.Codex[0].Collector(nil, 0)
	if got0.GroupLabel != "Codex" {
		t.Fatalf("labeled profile should be grouped under Codex, got %q", got0.GroupLabel)
	}
	if got0.AccountLabel != "personal" {
		t.Fatalf("AccountLabel should be the profile label, got %q", got0.AccountLabel)
	}
	if opts.Codex[1].Label != "dev" {
		t.Fatalf("unlabeled profile label should default to id, got %q", opts.Codex[1].Label)
	}
	got1 := opts.Codex[1].Collector(nil, 0)
	if got1.GroupLabel != "Codex" || got1.AccountLabel != "dev" {
		t.Fatalf("unlabeled profile grouping = %q/%q", got1.GroupLabel, got1.AccountLabel)
	}
	// Codex has no email, so the identity is the profile's codex_home.
	if got0.Home != dirPersonal {
		t.Fatalf("Home = %q, want the codex_home", got0.Home)
	}
	if got0.ProfileID != "codex" || got0.ProfileLabel != "personal" || got0.Identity != dirPersonal {
		t.Fatalf("profile identity = %q/%q/%q", got0.ProfileID, got0.ProfileLabel, got0.Identity)
	}
	if got1.ProfileID != "dev" || got1.Identity != dirDev {
		t.Fatalf("profile identity = %q/%q/%q", got1.ProfileID, got1.ProfileLabel, got1.Identity)
	}
}

func TestCollectAllProviderLimits_MultipleGrokAndOpenCodeProfiles(t *testing.T) {
	got := CollectAllProviderLimits(nil, 100, CollectOptions{
		Grok: []GrokProfileCollector{
			{ID: "grok-personal", Label: "Personal", Collector: func(_ *string, now int64) ProviderLimits {
				return ProviderLimits{ProviderID: "grok-personal", Label: "Personal", Source: "grok-personal", FetchedAtMs: now}
			}},
			{ID: "grok-work", Label: "Work", Collector: func(_ *string, now int64) ProviderLimits {
				return ProviderLimits{ProviderID: "grok-work", Label: "Work", Source: "grok-work", FetchedAtMs: now}
			}},
		},
		OpenCode: []OpenCodeProfileCollector{
			{ID: "opencode-personal", Label: "Personal", Collector: func(_ *string, now int64) ProviderLimits {
				return ProviderLimits{ProviderID: "opencode-personal", Label: "Personal", Source: "opencode-personal", FetchedAtMs: now}
			}},
			{ID: "opencode-work", Label: "Work", Collector: func(_ *string, now int64) ProviderLimits {
				return ProviderLimits{ProviderID: "opencode-work", Label: "Work", Source: "opencode-work", FetchedAtMs: now}
			}},
		},
		Only: map[string]bool{
			"grok-personal":     true,
			"grok-work":         true,
			"opencode-personal": true,
			"opencode-work":     true,
		},
	})

	if len(got) != 4 {
		t.Fatalf("profiles = %+v", got)
	}
	want := []string{"opencode-personal", "opencode-work", "grok-personal", "grok-work"}
	for i, providerID := range want {
		if got[i].ProviderID != providerID || got[i].Source != providerID {
			t.Fatalf("row %d = %+v, want %q", i, got[i], providerID)
		}
	}
}

func TestCollectAllProviderLimitsExpiresElapsedWindows(t *testing.T) {
	nowMs := int64(1_000_000_000_000)
	past := nowMs/1000 - 60
	future := nowMs/1000 + 3600
	win := 300
	opts := CollectOptions{
		Codex: []CodexProfileCollector{{ID: "codex", Label: "Codex", Collector: func(_ *string, _ int64) ProviderLimits {
			return ProviderLimits{
				ProviderID: "codex",
				Windows: []LimitWindow{{Slot: SlotPrimary, UsedPercentage: 96, ResetsAt: &past, WindowMinutes: &win},
					{Slot: SlotSecondary, UsedPercentage: 18, ResetsAt: &future},
				},
				FetchedAtMs: nowMs - 5*60*60_000,
			}
		}}},
		Only: map[string]bool{"codex": true},
	}
	got := CollectAllProviderLimits(nil, nowMs, opts)
	if len(got) != 1 {
		t.Fatalf("want 1 provider, got %d", len(got))
	}
	p := got[0].Window(SlotPrimary)
	if p.UsedPercentage != 0 || p.ResetsAt != nil || p.WindowMinutes == nil || *p.WindowMinutes != win {
		t.Errorf("elapsed primary not reset: %+v", *p)
	}
	if s := got[0].Window(SlotSecondary); s.UsedPercentage != 18 || s.ResetsAt == nil {
		t.Errorf("live secondary changed: %+v", *s)
	}
}

// Expiry hinges on the exact reset instant: a window whose reset has arrived
// is zeroed only when its usage was observed before that reset.
func TestCollectAllProviderLimitsExpiryBoundaries(t *testing.T) {
	nowMs := int64(1_000_000_000_000)
	now := nowMs / 1000
	future := now + 3600
	win := 300
	cases := []struct {
		name      string
		resetSec  int64
		fetchedMs int64
		expired   bool
	}{
		{"reset ahead keeps usage", now + 1, nowMs - 60_000, false},
		{"reset now, observed before reset expires", now, nowMs - 60_000, true},
		{"reset now, observed at reset keeps usage", now, nowMs, false},
		{"reset passed, observed before reset expires", now - 1, nowMs - 60_000, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetsAt := tc.resetSec
			opts := CollectOptions{
				Codex: []CodexProfileCollector{{ID: "codex", Label: "Codex", Collector: func(_ *string, _ int64) ProviderLimits {
					return ProviderLimits{
						ProviderID: "codex",
						Windows: []LimitWindow{{Slot: SlotPrimary, UsedPercentage: 96, ResetsAt: &resetsAt, WindowMinutes: &win},
							{Slot: SlotSecondary, UsedPercentage: 18, ResetsAt: &future},
						},
						FetchedAtMs: tc.fetchedMs,
					}
				}}},
				Only: map[string]bool{"codex": true},
			}
			got := CollectAllProviderLimits(nil, nowMs, opts)
			if len(got) != 1 {
				t.Fatalf("want 1 provider, got %d", len(got))
			}
			p := got[0].Window(SlotPrimary)
			if tc.expired {
				if p.UsedPercentage != 0 || p.ResetsAt != nil || p.WindowMinutes == nil || *p.WindowMinutes != win {
					t.Fatalf("primary not expired: %+v", *p)
				}
			} else if p.UsedPercentage != 96 || p.ResetsAt == nil || *p.ResetsAt != tc.resetSec {
				t.Fatalf("primary changed: %+v", *p)
			}
			if s := got[0].Window(SlotSecondary); s.UsedPercentage != 18 {
				t.Fatalf("live secondary changed: %+v", *s)
			}
		})
	}
}

// A rolling estimate computed now must keep its usage even when the oldest
// event is about to leave the window and resetsAt rounds down to now.
func TestCollectAllProviderLimitsKeepsFreshRollingWindow(t *testing.T) {
	nowMs := int64(1_000_000_000_500)
	for _, untilOldestExpiresMs := range []int64{0, 500, 1500} {
		events := []CostEvent{
			{CreatedMs: nowMs - fiveHourMs + untilOldestExpiresMs, CostUSD: 6},
			{CreatedMs: nowMs - 60_000, CostUSD: 3},
		}
		opts := CollectOptions{
			OpenCode: []OpenCodeProfileCollector{{ID: "opencode", Label: "OpenCode", Collector: func(_ *string, now int64) ProviderLimits {
				return ProviderLimitsFromGoCostEvents(events, now)
			}}},
			Only: map[string]bool{"opencode": true},
		}
		got := CollectAllProviderLimits(nil, nowMs, opts)
		if p := got[0].Window(SlotPrimary); p.UsedPercentage != 75 || p.ResetsAt == nil {
			t.Errorf("%dms until oldest expires: primary = %+v, want 75%% with resetsAt", untilOldestExpiresMs, *p)
		}
	}
}

// Every entry names its family, so a renderer can group and badge accounts
// whose provider ids are arbitrary profile ids.
func TestCollectAllProviderLimits_StampsTheFamily(t *testing.T) {
	got := CollectAllProviderLimits(nil, 100, CollectOptions{
		Claude: []ClaudeProfileCollector{{ID: "claude-2", Label: "work", Collector: func(_ *string, now int64) ProviderLimits {
			return ProviderLimits{ProviderID: "claude-2", Label: "work", FetchedAtMs: now}
		}}},
		Codex: []CodexProfileCollector{{ID: "dev", Label: "dev", Collector: func(_ *string, now int64) ProviderLimits {
			return ProviderLimits{ProviderID: "dev", Label: "dev", FetchedAtMs: now}
		}}},
	})
	want := map[string]string{"claude-2": "claude", "dev": "codex", "opencode": "opencode", "grok": "grok"}
	for _, spec := range singleCollectorQuotaSpecs {
		want[spec.id] = spec.id
	}
	if len(got) != len(want) {
		t.Fatalf("got %d entries, want %d", len(got), len(want))
	}
	for _, p := range got {
		if p.Family != want[p.ProviderID] {
			t.Errorf("%s: Family = %q, want %q", p.ProviderID, p.Family, want[p.ProviderID])
		}
	}
}

func TestWatchDirs_ListsCodexSessionsAndWatchFilesListsClaudeCaches(t *testing.T) {
	pluginConfigDir := t.TempDir()
	t.Setenv("HERDR_PLUGIN_CONFIG_DIR", pluginConfigDir)
	home := t.TempDir()
	t.Setenv("HOME", home)
	work, codexHome := filepath.Join(home, ".claude-work"), filepath.Join(home, ".codex-dev")
	personal := filepath.Join(home, ".claude")
	toml := "[[claude.profiles]]\nid = \"claude\"\nconfig_dir = \"" + personal + "\"\n\n" +
		"[[claude.profiles]]\nid = \"work\"\nconfig_dir = \"" + work + "\"\n\n" +
		"[[codex.profiles]]\nid = \"dev\"\ncodex_home = \"" + codexHome + "\"\n"
	if err := os.WriteFile(filepath.Join(pluginConfigDir, "config.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := DefaultCollectOptionsForReport(setup.LoadPluginConfig(pluginConfigDir))
	if got, want := opts.WatchDirs(), []string{filepath.Join(codexHome, "sessions")}; !slices.Equal(got, want) {
		t.Fatalf("WatchDirs() = %v, want %v", got, want)
	}
	wantFiles := []string{
		filepath.Join(personal, "herdr-usagebar", "claude-limits-latest.json"),
		filepath.Join(work, "herdr-usagebar", "claude-limits-latest.json"),
	}
	if got := WatchFiles(); strings.Join(got, "\n") != strings.Join(wantFiles, "\n") {
		t.Fatalf("WatchFiles() = %v, want %v", got, wantFiles)
	}
}

func TestCollectClaudeModelLimitsOptIn(t *testing.T) {
	configDir, profileDir := t.TempDir(), t.TempDir()
	t.Setenv("HERDR_PLUGIN_CONFIG_DIR", configDir)
	t.Setenv("USAGEBAR_OMP_AGENT_DB", filepath.Join(configDir, "missing-agent.db"))

	statusDir := filepath.Join(profileDir, "herdr-usagebar")
	if err := os.MkdirAll(statusDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeClaudeJSONFile(t, filepath.Join(statusDir, "claude-limits-latest.json"), `{
		"fetchedAtMs": 1000,
		"fiveHour": {"usedPercentage": 11, "windowMinutes": 300},
		"sevenDay": {"usedPercentage": 22, "windowMinutes": 10080},
		"accountEmail": "dev@example.com",
		"organizationUuid": "org-1"
	}`)

	type window struct {
		tag  string
		used float64
	}
	legacy := []window{{"5h", 29}, {"7d", 50}}
	status := []window{{"5h", 11}, {"7d", 22}}
	scoped := []window{{"5h", 29}, {"7d", 50}, {"Fable 7d", 86}, {"Opus 7d", 41}}
	const aggregates = `"five_hour":{"utilization":29},"seven_day":{"utilization":50},`
	const scopedLimits = `"limits":[
		{"kind":"weekly_scoped","percent":86,"scope":{"model":{"display_name":"Fable"}}},
		{"kind":"weekly_scoped","percent":41,"scope":{"model":{"display_name":"Opus"}}}
	]`
	fixtures := []struct {
		name, utilization string
		disabled, enabled []window
	}{
		{"weekly_scoped", aggregates + scopedLimits, legacy, scoped},
		{"legacy_models", aggregates + `"seven_day_fable":{"utilization":86},"seven_day_opus":{"utilization":41}`, legacy, scoped},
		{"scoped_only", scopedLimits, status, scoped[2:]},
		{"malformed_limits", aggregates + `"limits":"not an array"`, legacy, status},
		{"malformed_legacy_model", aggregates + `"seven_day_fable":false`, legacy, status},
		{"malformed_precise", `"five_hour":{"utilization":29,"utilization_precise":"not a number"},"seven_day":{"utilization":50}`, legacy, status},
		{"extended_aggregate_fallbacks", `"five_hour":{"utilization_precise":29},"limits":[{"kind":"weekly_all","percent":50}]`, status, legacy},
		{"unclamped_aggregates", `"five_hour":{"utilization":-1},"seven_day":{"utilization":101}`,
			[]window{{"5h", -1}, {"7d", 101}}, []window{{"5h", 0}, {"7d", 100}}},
	}
	const nowMs = 3000
	for _, mode := range []struct {
		name, config string
		enabled      bool
	}{
		{"absent", "", false},
		{"false", "[claude]\nshow_model_limits = false\n", false},
		{"true", "[claude]\nshow_model_limits = true\n", true},
	} {
		t.Run(mode.name, func(t *testing.T) {
			config := "[ui]\nproviders = [\"claude\"]\n" + mode.config +
				fmt.Sprintf("[[claude.profiles]]\nid = \"claude\"\nconfig_dir = %q\n", filepath.ToSlash(profileDir))
			if err := os.WriteFile(setup.PluginConfigPath(configDir), []byte(config), 0o644); err != nil {
				t.Fatal(err)
			}
			for _, entry := range []struct {
				name string
				opts CollectOptions
			}{
				{"disk", DefaultCollectOptions()},
				{"report", DefaultCollectOptionsForReport(setup.LoadPluginConfig(configDir))},
			} {
				t.Run(entry.name, func(t *testing.T) {
					for _, fixture := range fixtures {
						t.Run(fixture.name, func(t *testing.T) {
							writeClaudeJSONFile(t, filepath.Join(profileDir, ".claude.json"), `{
								"oauthAccount":{"emailAddress":"dev@example.com","organizationUuid":"org-1","organizationRateLimitTier":"max_20x"},
								"cachedUsageUtilization":{"fetchedAtMs":2000,"utilization":{`+fixture.utilization+`}}
							}`)
							report := BuildCollectReport(CollectReportInput{
								Providers: CollectAllProviderLimits(nil, nowMs, entry.opts),
								Filter:    CollectFilterAll,
								NowMs:     nowMs,
							})
							if len(report.Providers) != 1 || report.Providers[0].ProviderID != "claude" {
								t.Fatalf("expected one Claude provider, got %+v", report.Providers)
							}
							provider := report.Providers[0]
							if provider.PlanType == nil || *provider.PlanType != "Max 20x" {
								t.Fatalf("Claude plan = %v, want Max 20x", provider.PlanType)
							}
							got := make([]window, 0, len(provider.Windows))
							for _, w := range provider.Windows {
								got = append(got, window{w.Tag, w.UsedPercent})
							}
							want := fixture.disabled
							if mode.enabled {
								want = fixture.enabled
							}
							if !slices.Equal(got, want) {
								t.Fatalf("Claude windows = %v from %q, want %v", got, provider.Source, want)
							}
						})
					}
				})
			}
		})
	}
}

func TestCollectReportKeepsCodexProfileSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name, policy string
		wantRows     int
	}{
		{"explicit", "[ui]\nproviders = [\"codex\"]\n", 1},
		{"unset", "", 1},
		{"denied", "[ui]\nproviders = []\n", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, configDir := t.TempDir(), t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("HERDR_PLUGIN_CONFIG_DIR", configDir)
			path := setup.PluginConfigPath(configDir)
			oldHome, newHome := filepath.Join(home, "old-home"), filepath.Join(home, "new-home")
			const nowMs = 1767225601000 // One second after the rollout event.
			sessionID := "old-session"
			day := filepath.Join(oldHome, "sessions", "2026", "01", "01")
			if err := os.MkdirAll(day, 0o755); err != nil {
				t.Fatal(err)
			}
			rollout := `{"type":"event_msg","timestamp":"2026-01-01T00:00:00Z","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":500}},"rate_limits":{"primary":{"used_percent":14,"window_minutes":300,"resets_at":1767229200}}}}` + "\n"
			if err := os.WriteFile(filepath.Join(day, "rollout-2026-01-01T00-00-00-"+sessionID+".jsonl"), []byte(rollout), 0o644); err != nil {
				t.Fatal(err)
			}
			oldConfig := tc.policy + "[[codex.profiles]]\nid = \"old\"\ncodex_home = \"" + oldHome + "\"\n"
			if err := os.WriteFile(path, []byte(oldConfig), 0o644); err != nil {
				t.Fatal(err)
			}
			opts := DefaultCollectOptionsForReport(setup.ParsePluginConfigTOML(oldConfig))

			newConfig := tc.policy + "[[codex.profiles]]\nid = \"new\"\ncodex_home = \"" + newHome + "\"\n"
			if err := os.WriteFile(path, []byte(newConfig), 0o644); err != nil {
				t.Fatal(err)
			}
			panes := []OpenPaneSnapshot{{PaneID: "p1", Agent: "codex", SessionID: &sessionID}}
			opts.FilterQuotaProviders(panes, true, true)
			opts.BindPaneActivity(panes)
			report := BuildCollectReport(CollectReportInput{
				Providers: CollectAllProviderLimits(nil, nowMs, opts),
				WatchDirs: opts.WatchDirs(),
				Filter:    CollectFilterOpenPanes,
				NowMs:     nowMs,
			})
			if rows := report.Providers; len(rows) != tc.wantRows || (tc.wantRows != 0 && (rows[0].ProviderID != "old" || rows[0].Home != oldHome)) {
				t.Errorf("provider rows = %+v, want %d from the original profile %q", rows, tc.wantRows, oldHome)
			} else if tc.wantRows != 0 && (rows[0].PaneActivity == nil || rows[0].PaneActivity.TotalTokens != 500) {
				t.Errorf("original profile activity = %+v, want 500 total tokens", rows[0].PaneActivity)
			}
			if want := []string{filepath.Join(oldHome, "sessions")}; !slices.Equal(report.WatchDirs, want) {
				t.Errorf("watchDirs = %v, want %v", report.WatchDirs, want)
			}
		})
	}
}
