/**
 * Tests for plugin config seed/parse
 */
package setup

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/providers"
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

func TestParsePluginConfig_ProviderPolicy(t *testing.T) {
	familyIDs := "quota family IDs (" + strings.Join(providers.IDsWithCapability(providers.CapOwnsSubscriptionQuota), ", ") + ")"
	cases := []struct {
		name, raw string
		disabled  bool
		wantError string
	}{
		{name: "absent UI"},
		{name: "absent providers", raw: "[ui]\nlimit_percent = \"used\"\n"},
		{name: "empty", raw: "[ui]\nproviders = []\n", disabled: true},
		{name: "unknown", raw: "[ui]\nproviders = [\"codx\"]\n", disabled: true, wantError: "invalid entries at positions 1;"},
		{name: "mixed", raw: "[ui]\nproviders = [\"claude\", \"codx\", \"cursor\"]\n", disabled: true, wantError: "invalid entries at positions 2, 3; use " + familyIDs},
		{name: "blank", raw: "[ui]\nproviders = [\"\", \"  \"]\n", disabled: true, wantError: "invalid entries at positions 1, 2;"},
		{name: "profile ID", raw: "[ui]\nproviders = [\"claude-work\"]\n[[claude.profiles]]\nid = \"claude-work\"\nconfig_dir = \"~/.claude-work\"\n", disabled: true, wantError: "not profile IDs"},
		{name: "not an array", raw: "[ui]\nproviders = \"claude\"\n", disabled: true, wantError: "must be an array of " + familyIDs},
		{name: "non-string entry", raw: "[ui]\nproviders = [\"claude\", 42]\n", disabled: true, wantError: "invalid entries at positions 2;"},
		{name: "malformed TOML", raw: "[ui]\nproviders = [\n", disabled: true, wantError: "invalid TOML at line"},
		{name: "wrong config field type", raw: "[notify]\nenabled = \"yes\"\n", disabled: true, wantError: "invalid config; check TOML syntax and field types"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			policy := ParsePluginConfigTOML(tc.raw).QuotaPolicy
			if policy.Disabled() != tc.disabled || policy.Allows("claude") == tc.disabled ||
				(policy.Families == nil) == tc.disabled || len(policy.Families) != 0 {
				t.Fatalf("policy = %+v, want disabled = %t", policy, tc.disabled)
			}
			if tc.wantError == "" {
				if policy.Err != nil {
					t.Fatalf("unexpected error: %v", policy.Err)
				}
				return
			}
			if policy.Err == nil || !strings.Contains(policy.Err.Error(), "[ui] providers") {
				t.Fatalf("missing [ui] providers diagnostic: %v", policy.Err)
			}
			if !strings.Contains(policy.Err.Error(), tc.wantError) {
				t.Errorf("diagnostic missing %q: %v", tc.wantError, policy.Err)
			}
		})
	}
}

func TestParsePluginConfig_ProviderPolicyUsesFamiliesNotProfiles(t *testing.T) {
	const raw = `
[ui]
limit_percent = "used"
providers = [" CLAUDE ", "claude"]

[[claude.profiles]]
id = "personal"
config_dir = "~/.claude"

[[claude.profiles]]
id = "work"
config_dir = "~/.claude-work"
`
	cfg := ParsePluginConfigTOML(raw)
	policy := cfg.QuotaPolicy
	if policy.Err != nil || policy.Disabled() || len(policy.Families) != 1 ||
		!policy.Allows("claude") || policy.Allows("work") || policy.Allows("codex") {
		t.Fatalf("policy = %+v, want only the Claude family", policy)
	}
	bad := ParsePluginConfigTOML(strings.Replace(raw, `[" CLAUDE ", "claude"]`, `["claude", 42]`, 1))
	if !bad.QuotaPolicy.Disabled() || bad.QuotaPolicy.Err == nil {
		t.Fatalf("bad policy = %+v, want an error and no quota families", bad.QuotaPolicy)
	}
	badType := ParsePluginConfigTOML(strings.Replace(raw, `[" CLAUDE ", "claude"]`, `"claude"`, 1))
	for _, got := range []PluginConfig{cfg, bad, badType} {
		if got.LimitPercent != core.LimitPercentUsed || len(got.ClaudeProfiles) != 2 ||
			got.ClaudeProfiles[0].ID != "personal" || got.ClaudeProfiles[1].ID != "work" {
			t.Fatalf("settings and both configured profiles must be preserved: %+v", got)
		}
	}
}

func TestParsePluginConfig_ProviderPolicyAcceptsRegistryQuotaFamilies(t *testing.T) {
	ids := providers.IDsWithCapability(providers.CapOwnsSubscriptionQuota)
	quoted := make([]string, len(ids))
	for i, id := range ids {
		quoted[i] = strconv.Quote(id)
	}
	policy := ParsePluginConfigTOML("[ui]\nproviders = [" + strings.Join(quoted, ", ") + "]\n").QuotaPolicy
	if policy.Err != nil || policy.Disabled() || len(policy.Families) != len(ids) {
		t.Fatalf("policy = %+v, want all registry quota families %v", policy, ids)
	}
	for _, id := range ids {
		if !policy.Allows(id) {
			t.Errorf("policy did not allow registered quota family %q", id)
		}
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

func TestResolvePluginConfigDir_Windows(t *testing.T) {
	withBridgeOS(t, "windows")
	appdata := `C:\Users\me\AppData\Roaming`
	explicit := `D:\plugin-config`
	if got := ResolvePluginConfigDir(map[string]string{
		"HERDR_PLUGIN_CONFIG_DIR": explicit,
		"HERDR_CONFIG":            `D:\legacy.toml`,
		"HERDR_CONFIG_PATH":       `D:\custom.toml`,
		"XDG_CONFIG_HOME":         `D:\xdg`,
		"APPDATA":                 appdata,
	}); got != explicit {
		t.Fatalf("explicit plugin dir: got %q", got)
	}
	if got := ResolvePluginConfigDir(map[string]string{
		"HERDR_CONFIG_PATH": `D:\custom.toml`,
		"XDG_CONFIG_HOME":   `D:\xdg`,
		"APPDATA":           appdata,
	}); got != filepath.Join(`D:\xdg`, "herdr", "plugins", "config", "usagebar") {
		t.Fatalf("custom herdr config file moved plugin dir: %q", got)
	}
	if got := ResolvePluginConfigDir(map[string]string{
		"APPDATA":           appdata,
		"HERDR_CONFIG_PATH": `D:\custom.toml`,
	}); got != filepath.Join(appdata, "herdr", "plugins", "config", "usagebar") {
		t.Fatalf("APPDATA default: got %q", got)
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
	missing := LoadPluginConfig(t.TempDir())
	if !reflect.DeepEqual(missing.RemainingThresholds, DefaultRemainingThresholds) {
		t.Fatalf("missing file thresholds = %v, want defaults", missing.RemainingThresholds)
	}
	if policy := missing.QuotaPolicy; policy.Families != nil || policy.Err != nil || !policy.Allows("claude") {
		t.Fatalf("missing file policy = %+v, want unrestricted quotas", policy)
	}
}

func TestLoadPluginConfig_ProviderPolicyRejectsConfigDirectory(t *testing.T) {
	dir := t.TempDir()
	path := PluginConfigPath(dir)
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	policy := LoadPluginConfig(dir).QuotaPolicy
	if !policy.Disabled() || policy.Allows("claude") || policy.Err == nil {
		t.Fatalf("unreadable file policy = %+v, want an error and no quota families", policy)
	}
	for _, want := range []string{"[ui] providers", path} {
		if !strings.Contains(policy.Err.Error(), want) {
			t.Errorf("diagnostic missing %q: %v", want, policy.Err)
		}
	}
}

func TestParsePluginConfigTOML_CodexShowEmail(t *testing.T) {
	if ParsePluginConfigTOML("").CodexShowEmail {
		t.Fatal("show_email must default to false")
	}
	if !ParsePluginConfigTOML("[codex]\nshow_email = true").CodexShowEmail {
		t.Fatal("[codex] show_email = true not applied")
	}
	if ParsePluginConfigTOML("[codex]\nshow_email = false").CodexShowEmail {
		t.Fatal("[codex] show_email = false not applied")
	}
	// It sits beside the profiles array without disturbing it.
	cfg := ParsePluginConfigTOML("[codex]\nshow_email = true\n\n[[codex.profiles]]\nid = \"dev\"\ncodex_home = \"~/.codex-dev\"\n")
	if !cfg.CodexShowEmail || len(cfg.CodexProfiles) != 1 {
		t.Fatalf("show_email with profiles: %+v", cfg)
	}
}

func TestParsePluginConfigTOML_ClaudeShowModelLimits(t *testing.T) {
	if ParsePluginConfigTOML("").ClaudeShowModelLimits {
		t.Fatal("show_model_limits must default to false")
	}
	if !ParsePluginConfigTOML("[claude]\nshow_model_limits = true").ClaudeShowModelLimits {
		t.Fatal("[claude] show_model_limits = true not applied")
	}
	if ParsePluginConfigTOML("[claude]\nshow_model_limits = false").ClaudeShowModelLimits {
		t.Fatal("[claude] show_model_limits = false not applied")
	}
	// It sits beside the profiles array without disturbing it.
	cfg := ParsePluginConfigTOML("[claude]\nshow_model_limits = true\n\n[[claude.profiles]]\nid = \"work\"\nconfig_dir = \"~/.claude-work\"\n")
	if !cfg.ClaudeShowModelLimits || len(cfg.ClaudeProfiles) != 1 {
		t.Fatalf("show_model_limits with profiles: %+v", cfg)
	}
}

func TestParsePluginConfigTOML_Ccflare(t *testing.T) {
	cases := []struct {
		name, raw, want string
	}{
		{name: "absent table", raw: "[ui]\nsidebar_bars = true\n", want: ""},
		{name: "empty document", raw: "", want: ""},
		{name: "table without url", raw: "[ccflare]\n", want: ""},
		{name: "empty url", raw: "[ccflare]\nurl = \"\"\n", want: ""},
		{name: "blank url", raw: "[ccflare]\nurl = \"  \\t \"\n", want: ""},
		{name: "plain url", raw: "[ccflare]\nurl = \"http://ccflare.example.lan:8080\"\n", want: "http://ccflare.example.lan:8080"},
		{name: "url is trimmed", raw: "[ccflare]\nurl = \"  http://ccflare.example.lan:8080/ \"\n", want: "http://ccflare.example.lan:8080/"},
		// The parser stays side-effect free: the collector reports invalid URLs.
		{name: "invalid url is kept as written", raw: "[ccflare]\nurl = \"not a url\"\n", want: "not a url"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := ParsePluginConfigTOML(tc.raw)
			if cfg.Ccflare.URL != tc.want {
				t.Fatalf("Ccflare.URL = %q, want %q", cfg.Ccflare.URL, tc.want)
			}
			if cfg.QuotaPolicy.Err != nil {
				t.Fatalf("unexpected quota policy error: %v", cfg.QuotaPolicy.Err)
			}
		})
	}
}

func TestParsePluginConfigTOML_CcflareSitsBesideOtherSettings(t *testing.T) {
	cfg := ParsePluginConfigTOML("[notify]\nremaining_thresholds = [30, 10]\n\n[ccflare]\nurl = \"http://ccflare.example.lan:8080\"\n\n[[claude.profiles]]\nid = \"claude\"\nconfig_dir = \"~/.claude\"\n")
	if cfg.Ccflare.URL != "http://ccflare.example.lan:8080" ||
		!reflect.DeepEqual(cfg.RemainingThresholds, []int{30, 10}) || len(cfg.ClaudeProfiles) != 1 {
		t.Fatalf("ccflare beside other settings: %+v", cfg)
	}
}

// A wrong type for url follows the package's rule for every other typed field
// (see "wrong config field type" in TestParsePluginConfig_ProviderPolicy): the
// decode fails as a whole, the other settings fall back to defaults, and
// subscription quotas fail closed. The error never echoes the offending value.
func TestParsePluginConfigTOML_CcflareWrongTypeFailsClosed(t *testing.T) {
	cfg := ParsePluginConfigTOML("[notify]\nremaining_thresholds = [30, 10]\n\n[ccflare]\nurl = 424242\n")
	if cfg.Ccflare.URL != "" {
		t.Fatalf("wrong-typed url must leave ccflare disabled, got %q", cfg.Ccflare.URL)
	}
	if !reflect.DeepEqual(cfg.RemainingThresholds, DefaultRemainingThresholds) {
		t.Fatalf("thresholds = %v, want defaults after a failed decode", cfg.RemainingThresholds)
	}
	if !cfg.QuotaPolicy.Disabled() || cfg.QuotaPolicy.Err == nil {
		t.Fatalf("quota policy = %+v, want fail-closed with a diagnostic", cfg.QuotaPolicy)
	}
	if strings.Contains(cfg.QuotaPolicy.Err.Error(), "424242") {
		t.Fatalf("diagnostic echoes source text: %v", cfg.QuotaPolicy.Err)
	}
}

func TestDefaultPluginConfigTOML_CcflareBlockIsCommented(t *testing.T) {
	raw := DefaultPluginConfigTOML(DefaultPluginConfig)
	for _, want := range []string{
		"# [ccflare]\n",
		"# url = \"http://ccflare.example.lan:8080\"",
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("seed missing %q:\n%s", want, raw)
		}
	}
	// Every line that mentions the table or key must be a comment.
	for _, line := range strings.Split(raw, "\n") {
		if (strings.Contains(line, "[ccflare]") || strings.HasPrefix(strings.TrimSpace(line), "url")) &&
			!strings.HasPrefix(line, "#") {
			t.Errorf("uncommented ccflare line in seed: %q", line)
		}
	}
	cfg := ParsePluginConfigTOML(raw)
	if cfg.Ccflare.URL != "" || cfg.QuotaPolicy.Err != nil {
		t.Fatalf("seed must parse with ccflare disabled, got %+v", cfg)
	}
}
