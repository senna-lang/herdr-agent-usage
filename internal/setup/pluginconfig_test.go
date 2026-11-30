/**
 * Tests for plugin config seed/parse
 */
package setup

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
)

func TestParsePluginConfigTOML_Defaults(t *testing.T) {
	raw := DefaultPluginConfigTOML(DefaultPluginConfig)
	if !contains(raw, "[ui]") || !contains(raw, `limit_percent = "remaining"`) {
		t.Fatalf("seed missing remaining default:\n%s", raw)
	}
	cfg := ParsePluginConfigTOML(raw)
	if !cfg.NotifyEnabled {
		t.Fatal("expected enabled")
	}
	if cfg.LimitPercent != core.LimitPercentRemaining {
		t.Fatalf("limit_percent=%q", cfg.LimitPercent)
	}
	if !reflect.DeepEqual(cfg.RemainingThresholds, []int{50, 20, 10, 5}) {
		t.Fatalf("thresholds=%v", cfg.RemainingThresholds)
	}
}

func TestParsePluginConfigTOML_CacheDisplay(t *testing.T) {
	if !DefaultPluginConfig.CacheDisplay {
		t.Fatal("cache display must default to enabled")
	}
	raw := DefaultPluginConfigTOML(DefaultPluginConfig)
	if !contains(raw, "cache_display = true") {
		t.Fatalf("seed missing cache display default:\n%s", raw)
	}
	if ParsePluginConfigTOML("[ui]\ncache_display = false").CacheDisplay {
		t.Fatal("cache display setting ignored")
	}
}

func TestParsePluginConfigTOML_Custom(t *testing.T) {
	cfg := ParsePluginConfigTOML(`
[notify]
enabled = false
remaining_thresholds = [30, 10]
`)
	if cfg.NotifyEnabled {
		t.Fatal("expected disabled")
	}
	if cfg.LimitPercent != core.LimitPercentRemaining {
		t.Fatal("missing [ui] must stay remaining")
	}
	if !reflect.DeepEqual(cfg.RemainingThresholds, []int{30, 10}) {
		t.Fatalf("thresholds=%v", cfg.RemainingThresholds)
	}
}

func TestParsePluginConfigTOML_LimitPercentUsed(t *testing.T) {
	cfg := ParsePluginConfigTOML(`
[ui]
limit_percent = "used"
`)
	if cfg.LimitPercent != core.LimitPercentUsed {
		t.Fatalf("got %q", cfg.LimitPercent)
	}
}

func TestParsePluginConfigTOML_LimitPercentInvalidFallsBack(t *testing.T) {
	cfg := ParsePluginConfigTOML(`
[ui]
limit_percent = "burned"
`)
	if cfg.LimitPercent != core.LimitPercentRemaining {
		t.Fatalf("got %q", cfg.LimitPercent)
	}
}

func TestParsePluginConfigTOML_ClaudeProfiles(t *testing.T) {
	cfg := ParsePluginConfigTOML(`
[[claude.profiles]]
id = "claude"
label = "Claude"
config_dir = "/home/u/.claude"
claude_json_path = "/home/u/.claude.json"

[[claude.profiles]]
id = "claude-secondary"
label = "Claude (secondary)"
config_dir = "/home/u/.claude-m"
`)
	if len(cfg.ClaudeProfiles) != 2 {
		t.Fatalf("want 2 profiles, got %d", len(cfg.ClaudeProfiles))
	}
	p0 := cfg.ClaudeProfiles[0]
	if p0.ID != "claude" || p0.ConfigDir != "/home/u/.claude" || p0.JSONPath != "/home/u/.claude.json" {
		t.Fatalf("p0 = %+v", p0)
	}
	p1 := cfg.ClaudeProfiles[1]
	if p1.ID != "claude-secondary" || p1.Label != "Claude (secondary)" || p1.ConfigDir != "/home/u/.claude-m" {
		t.Fatalf("p1 = %+v", p1)
	}
	// notify defaults still apply when [notify] is absent.
	if !cfg.NotifyEnabled {
		t.Fatal("expected notify default enabled")
	}
}

func TestParsePluginConfigTOML_CodexProfiles(t *testing.T) {
	cfg := ParsePluginConfigTOML(`
[[codex.profiles]]
id = "codex"
label = "personal"
codex_home = "/home/u/.codex"

[[codex.profiles]]
id = "dev"
label = "product"
codex_home = "/home/u/.codex-dev"
`)
	if len(cfg.CodexProfiles) != 2 {
		t.Fatalf("want 2 profiles, got %d", len(cfg.CodexProfiles))
	}
	p0 := cfg.CodexProfiles[0]
	if p0.ID != "codex" || p0.Label != "personal" || p0.CodexHome != "/home/u/.codex" {
		t.Fatalf("p0 = %+v", p0)
	}
	p1 := cfg.CodexProfiles[1]
	if p1.ID != "dev" || p1.Label != "product" || p1.CodexHome != "/home/u/.codex-dev" {
		t.Fatalf("p1 = %+v", p1)
	}
}

func TestParsePluginConfigTOML_GrokAndOpenCodeProfiles(t *testing.T) {
	cfg := ParsePluginConfigTOML(`
[[grok.profiles]]
id = "grok-personal"
label = "Grok Personal"
grok_home = "/home/u/.grok-personal"

[[opencode.profiles]]
id = "opencode-work"
label = "OpenCode Work"
data_dir = "/home/u/.local/share/opencode-work"
`)

	if len(cfg.GrokProfiles) != 1 {
		t.Fatalf("Grok profiles = %+v", cfg.GrokProfiles)
	}
	if got := cfg.GrokProfiles[0]; got.ID != "grok-personal" || got.Label != "Grok Personal" || got.GrokHome != "/home/u/.grok-personal" {
		t.Fatalf("Grok profile = %+v", got)
	}
	if len(cfg.OpenCodeProfiles) != 1 {
		t.Fatalf("OpenCode profiles = %+v", cfg.OpenCodeProfiles)
	}
	if got := cfg.OpenCodeProfiles[0]; got.ID != "opencode-work" || got.Label != "OpenCode Work" || got.DataDir != "/home/u/.local/share/opencode-work" {
		t.Fatalf("OpenCode profile = %+v", got)
	}
}

func TestParsePluginConfigTOML_NoProfilesByDefault(t *testing.T) {
	cfg := ParsePluginConfigTOML(DefaultPluginConfigTOML(DefaultPluginConfig))
	if len(cfg.ClaudeProfiles) != 0 {
		t.Fatalf("seed must not define active Claude profiles, got %+v", cfg.ClaudeProfiles)
	}
	if len(cfg.CodexProfiles) != 0 {
		t.Fatalf("seed must not define active Codex profiles, got %+v", cfg.CodexProfiles)
	}
}

func TestSeedPluginConfigIfMissing(t *testing.T) {
	dir := t.TempDir()
	if !SeedPluginConfigIfMissing(dir) {
		t.Fatal("first seed should write")
	}
	if SeedPluginConfigIfMissing(dir) {
		t.Fatal("second seed should not write")
	}
	text, err := os.ReadFile(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !contains(string(text), "[notify]") {
		t.Fatal("missing [notify]")
	}
	if !LoadPluginConfig(dir).NotifyEnabled {
		t.Fatal("expected enabled")
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 ||
		func() bool {
			for i := 0; i+len(sub) <= len(s); i++ {
				if s[i:i+len(sub)] == sub {
					return true
				}
			}
			return false
		}())
}

func TestSidebarBarsConfig(t *testing.T) {
	if ParsePluginConfigTOML("[ui]\n").SidebarBars {
		t.Fatal("bars must default off")
	}
	cfg := ParsePluginConfigTOML("[ui]\nsidebar_bars = true\nlimit_percent = \"used\"\n")
	if !cfg.SidebarBars || cfg.LimitPercent != core.LimitPercentUsed {
		t.Fatalf("config: %+v", cfg)
	}
	if !ParsePluginConfigTOML(DefaultPluginConfigTOML(cfg)).SidebarBars {
		t.Fatal("seed dropped bars setting")
	}
}

func TestParsePluginConfigTOML_NotifyDelivery(t *testing.T) {
	cases := []struct {
		raw       string
		want      string
		herdrSend bool
	}{
		{"", NotifyDeliveryHerdr, true},
		{"[notify]\ndelivery = \"external\"\n", NotifyDeliveryExternal, false},
		{"[notify]\ndelivery = \"EXTERNAL\"\n", NotifyDeliveryExternal, false},
		{"[notify]\ndelivery = \"carrier pigeon\"\n", NotifyDeliveryHerdr, true},
		{"[notify]\nenabled = false\n", NotifyDeliveryHerdr, false},
	}
	for _, tc := range cases {
		cfg := ParsePluginConfigTOML(tc.raw)
		if cfg.NotifyDelivery != tc.want || cfg.HerdrDelivers() != tc.herdrSend {
			t.Errorf("%q: delivery = %q herdr = %v, want %q %v", tc.raw, cfg.NotifyDelivery, cfg.HerdrDelivers(), tc.want, tc.herdrSend)
		}
	}
}

// [ui] providers keeps only ids of registered quota providers; typos are
// reported rather than kept as filters that match nothing.
func TestParsePluginConfig_ProvidersDropsUnknownIDs(t *testing.T) {
	cfg := ParsePluginConfigTOML("[ui]\nproviders = [\" Claude \", \"codx\", \"\", \"devin\", \"cursor\"]\n")

	if got := strings.Join(cfg.Providers, ","); got != "claude,devin" {
		t.Fatalf("Providers = %q, want claude,devin", got)
	}
	// cursor is registered but owns no quota, so it cannot be collected.
	if got := strings.Join(cfg.UnknownProviders, ","); got != "codx,cursor" {
		t.Fatalf("UnknownProviders = %q, want codx,cursor", got)
	}

	if cfg := ParsePluginConfigTOML("[ui]\nlimit_percent = \"used\"\n"); len(cfg.Providers) != 0 || len(cfg.UnknownProviders) != 0 {
		t.Fatalf("unset providers = %v / %v", cfg.Providers, cfg.UnknownProviders)
	}
}

func TestProviderListReport(t *testing.T) {
	if got := providerListReportLines(nil, nil); got != nil {
		t.Fatalf("unset list must print nothing: %q", got)
	}
	ok := strings.Join(providerListReportLines([]string{"claude"}, nil), "\n")
	if !strings.Contains(ok, "ui providers: claude") || strings.Contains(ok, "!") {
		t.Fatalf("valid list = %q", ok)
	}
	partial := strings.Join(providerListReportLines([]string{"claude"}, []string{"codx"}), "\n")
	if !strings.Contains(partial, "ignored unknown [ui] providers: codx") || strings.Contains(partial, "every provider") {
		t.Fatalf("partial = %q", partial)
	}
	none := strings.Join(providerListReportLines(nil, []string{"codx"}), "\n")
	if !strings.Contains(none, "every provider is collected") || strings.Contains(none, "ui providers:") {
		t.Fatalf("all-unknown = %q", none)
	}
}

func TestParsePluginConfigTOML_ThresholdBounds(t *testing.T) {
	cases := []struct {
		name, raw string
		want      []int
	}{
		{"edges accepted", "[notify]\nremaining_thresholds = [1, 100]\n", []int{1, 100}},
		{"zero falls back", "[notify]\nremaining_thresholds = [0, 10]\n", DefaultRemainingThresholds},
		{"over 100 falls back", "[notify]\nremaining_thresholds = [10, 101]\n", DefaultRemainingThresholds},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ParsePluginConfigTOML(tc.raw).RemainingThresholds; !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("thresholds = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestResolvePluginConfigDir_Precedence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got := ResolvePluginConfigDir(map[string]string{"HERDR_PLUGIN_CONFIG_DIR": "/explicit", "XDG_CONFIG_HOME": "/xdg"}); got != "/explicit" {
		t.Fatalf("explicit override: got %q", got)
	}
	if got := ResolvePluginConfigDir(map[string]string{"XDG_CONFIG_HOME": "/xdg"}); got != filepath.Join("/xdg", "herdr", "plugins", "config", "usagebar") {
		t.Fatalf("XDG: got %q", got)
	}
	if got := ResolvePluginConfigDir(map[string]string{}); got != filepath.Join(home, ".config", "herdr", "plugins", "config", "usagebar") {
		t.Fatalf("home default: got %q", got)
	}
}

func TestLoadPluginConfig_ReadsConfigFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(PluginConfigPath(dir), []byte("[notify]\nremaining_thresholds = [30, 10]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := LoadPluginConfig(dir).RemainingThresholds; !reflect.DeepEqual(got, []int{30, 10}) {
		t.Fatalf("file thresholds = %v, want [30 10]", got)
	}
	if got := LoadPluginConfig(t.TempDir()).RemainingThresholds; !reflect.DeepEqual(got, DefaultRemainingThresholds) {
		t.Fatalf("missing file thresholds = %v, want defaults", got)
	}
}
