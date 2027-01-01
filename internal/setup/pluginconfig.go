/**
 * Seeds and loads the plugin-specific config (HERDR_PLUGIN_CONFIG_DIR).
 * Lives in a separate space from the main Herdr config.toml.
 *
 * Parsing uses a real TOML decoder (BurntSushi) so array-of-tables
 * ([[claude.profiles]], [[codex.profiles]]) is handled correctly; the seed body
 * is still authored as a string for readable inline comments.
 */
package setup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/providers"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/claude"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/codex"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/grok"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/opencode"
)

// DefaultRemainingThresholds are the toast remaining-% buckets.
var DefaultRemainingThresholds = []int{50, 20, 10, 5}

// PluginConfig is the plugin-local config shape.
type PluginConfig struct {
	RemainingThresholds []int
	// NotifyEnabled is the plugin-side intent (separate from host toast delivery).
	NotifyEnabled bool
	// NotifyDelivery says who sends due toasts: "herdr" (default) through the
	// herdr CLI from the hooks and the statusLine bridge, or "external", where
	// those stay silent and a host collects them with `usagebar notify --json`.
	NotifyDelivery string
	// LimitPercent is the presentation direction for quota percentages.
	// remaining (default) shows headroom; used shows consumption. Notify
	// firing still uses remaining thresholds.
	LimitPercent core.LimitPercent
	// CacheDisplay controls both sidebar cache tokens and the Agent Usage pane's
	// red-band cache warning.
	CacheDisplay bool
	// SidebarWindows selects the $limit presentation: "shortest" (default, the
	// numerically tightest window) or "all" (every present window on one row).
	SidebarWindows string
	// SidebarBars adds eight-column bars to the per-window sidebar tokens.
	SidebarBars bool
	// QuotaPolicy controls subscription quota collection by provider family.
	QuotaPolicy QuotaPolicy
	// ClaudeProfiles are the configured [[claude.profiles]] entries (unresolved).
	// Empty means the single implicit "claude" profile is synthesized downstream.
	ClaudeProfiles []claude.ProfileSpec
	// ClaudeShowModelLimits opts into showing model-scoped weekly quota buckets
	// (e.g. Fable 7d, Opus 7d, Sonnet 7d) fetched from Anthropic's
	// /api/oauth/usage endpoint using Claude Code's .credentials.json.
	ClaudeShowModelLimits bool
	// CodexProfiles are the configured [[codex.profiles]] entries (unresolved).
	// Empty means the single implicit "codex" profile is synthesized downstream.
	CodexProfiles []codex.ProfileSpec
	// CodexShowEmail opts into showing the current local login email as
	// separate metadata in Herdr Desktop and JSON reports. It is read from
	// auth.json's id_token and does not identify the owner of a quota reading.
	CodexShowEmail   bool
	GrokProfiles     []grok.ProfileSpec
	OpenCodeProfiles []opencode.ProfileSpec
	// Ccflare is the optional [ccflare] proxy source (empty URL = disabled).
	Ccflare CcflareConfig
}

// CcflareConfig is the [ccflare] table: a better-ccflare dashboard whose
// accounts appear as extra Claude rows. It carries no credentials.
type CcflareConfig struct {
	// URL is the trimmed dashboard base URL; "" disables the source. It is kept
	// as written even when malformed so the collector can report it, which keeps
	// config parsing free of side effects.
	URL string
}

// QuotaPolicy is the [ui] providers allowlist for subscription quotas.
type QuotaPolicy struct {
	// Families is nil for no restriction and nonnil empty to allow nothing.
	Families map[string]bool
	// Err explains an invalid or unreadable config. Families is empty on error.
	Err error
}

// Allows reports whether the canonical quota family is allowed.
func (p QuotaPolicy) Allows(family string) bool {
	return p.Families == nil || p.Families[family]
}

// Disabled reports whether no subscription quota families are allowed.
func (p QuotaPolicy) Disabled() bool {
	return p.Families != nil && len(p.Families) == 0
}

// DefaultPluginConfig is the seed default.
var DefaultPluginConfig = PluginConfig{
	RemainingThresholds: append([]int(nil), DefaultRemainingThresholds...),
	NotifyEnabled:       true,
	NotifyDelivery:      NotifyDeliveryHerdr,
	LimitPercent:        core.LimitPercentRemaining,
	CacheDisplay:        true,
	SidebarWindows:      SidebarWindowsShortest,
}

// Toast delivery modes ([notify] delivery).
const (
	NotifyDeliveryHerdr    = "herdr"
	NotifyDeliveryExternal = "external"
)

// NormalizeNotifyDelivery maps a config value to a known mode, defaulting to
// herdr delivery for anything unrecognised.
func NormalizeNotifyDelivery(v string) string {
	if strings.EqualFold(strings.TrimSpace(v), NotifyDeliveryExternal) {
		return NotifyDeliveryExternal
	}
	return NotifyDeliveryHerdr
}

// HerdrDelivers reports whether the herdr CLI path should send toasts.
func (c PluginConfig) HerdrDelivers() bool {
	return c.NotifyEnabled && c.NotifyDelivery != NotifyDeliveryExternal
}

// Sidebar $limit presentation modes.
const (
	SidebarWindowsShortest = "shortest"
	SidebarWindowsAll      = "all"
	SidebarWindowsCompact  = "compact"
)

// NormalizeSidebarWindows maps a config value to a known mode, defaulting to
// "shortest" for anything unrecognised.
func NormalizeSidebarWindows(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case SidebarWindowsAll:
		return SidebarWindowsAll
	case SidebarWindowsCompact:
		return SidebarWindowsCompact
	default:
		return SidebarWindowsShortest
	}
}

// pluginConfigWire mirrors the on-disk TOML shape for decoding.
type pluginConfigWire struct {
	Notify struct {
		Enabled             *bool   `toml:"enabled"`
		RemainingThresholds []int   `toml:"remaining_thresholds"`
		Delivery            *string `toml:"delivery"`
	} `toml:"notify"`
	UI struct {
		LimitPercent   *string `toml:"limit_percent"`
		CacheDisplay   *bool   `toml:"cache_display"`
		SidebarWindows *string `toml:"sidebar_windows"`
		SidebarBars    *bool   `toml:"sidebar_bars"`
		// Validate this field separately so a wrong type does not discard other settings.
		Providers any `toml:"providers"`
	} `toml:"ui"`
	Claude struct {
		ShowModelLimits *bool         `toml:"show_model_limits"`
		Profiles        []profileWire `toml:"profiles"`
	} `toml:"claude"`
	Codex struct {
		ShowEmail *bool              `toml:"show_email"`
		Profiles  []codexProfileWire `toml:"profiles"`
	} `toml:"codex"`

	Grok struct {
		Profiles []grokProfileWire `toml:"profiles"`
	} `toml:"grok"`
	OpenCode struct {
		Profiles []openCodeProfileWire `toml:"profiles"`
	} `toml:"opencode"`
	Ccflare struct {
		URL *string `toml:"url"`
	} `toml:"ccflare"`
}

type profileWire struct {
	ID             string `toml:"id"`
	Label          string `toml:"label"`
	ConfigDir      string `toml:"config_dir"`
	ClaudeJSONPath string `toml:"claude_json_path"`
}

type codexProfileWire struct {
	ID        string `toml:"id"`
	Label     string `toml:"label"`
	CodexHome string `toml:"codex_home"`
}

type grokProfileWire struct {
	ID       string `toml:"id"`
	Label    string `toml:"label"`
	GrokHome string `toml:"grok_home"`
}

type openCodeProfileWire struct {
	ID      string `toml:"id"`
	Label   string `toml:"label"`
	DataDir string `toml:"data_dir"`
}

// ResolvePluginConfigDir resolves the plugin config directory.
// HERDR_PLUGIN_CONFIG_DIR wins. Otherwise the directory is
// <Herdr config dir>/plugins/config/usagebar, the same place Herdr's
// plugin_config_dir("usagebar") uses. HERDR_CONFIG and HERDR_CONFIG_PATH
// name the Herdr config file only; they do not move this directory.
func ResolvePluginConfigDir(env map[string]string) string {
	if fromEnv := env["HERDR_PLUGIN_CONFIG_DIR"]; fromEnv != "" {
		return fromEnv
	}
	return filepath.Join(herdrConfigDir(env), "plugins", "config", "usagebar")
}

// PluginConfigPath is config.toml under the plugin config dir.
func PluginConfigPath(configDir string) string {
	return filepath.Join(configDir, "config.toml")
}

// DefaultPluginConfigTOML is the default config.toml body.
func DefaultPluginConfigTOML(config PluginConfig) string {
	if len(config.RemainingThresholds) == 0 {
		config = DefaultPluginConfig
	}
	parts := make([]string, len(config.RemainingThresholds))
	for i, n := range config.RemainingThresholds {
		parts[i] = strconv.Itoa(n)
	}
	thresholds := strings.Join(parts, ", ")
	enabled := "false"
	if config.NotifyEnabled {
		enabled = "true"
	}
	return strings.Join([]string{
		"# Agent Usage (usagebar) plugin config",
		"# Path: herdr plugin config-dir usagebar",
		"",
		"[notify]",
		"enabled = " + enabled,
		"# remaining % thresholds that may fire a toast (once per window/bucket)",
		"remaining_thresholds = [" + thresholds + "]",
		"",
		"[ui]",
		"# remaining (default): % left / higher is safer. used: fill as you burn.",
		`limit_percent = "` + string(core.ParseLimitPercent(string(config.LimitPercent))) + `"`,
		"# Set false to hide cache data from both sidebar and Agent Usage.",
		"cache_display = " + strconv.FormatBool(config.CacheDisplay),
		"# Sidebar $limit row: shortest (default) shows the tightest window only;",
		"# all shows every window tagged (5h 72% · 7d 90% · 30d 41%);",
		"# compact shows bare percentages (72%/90%/41%) when space is tight.",
		`sidebar_windows = "` + NormalizeSidebarWindows(config.SidebarWindows) + `"`,
		`sidebar_bars = ` + strconv.FormatBool(config.SidebarBars),
		"# Subscription quotas only: omit providers for all families, or set [] to disable quotas.",
		"# Use family IDs, not profile IDs; all configured profiles in each family are eligible.",
		"# Invalid entries disable all quotas. --all skips the open-pane filter, not this list.",
		`# providers = ["claude", "codex"]`,
		"",
		"# Multi-account Claude: uncomment and add one block per account.",

		"# Absence of any profile keeps the single default account (fully backward",
		"# compatible). config_dir must be unique per profile and may use ~.",
		"#",
		"# Once any profile exists, declare the default account too: bare `claude`",
		"# sets no CLAUDE_CONFIG_DIR, so the ~/.claude account is only recorded if",
		"# a profile claims that dir. `usagebar setup` warns when it is uncovered.",
		"#",
		"# [[claude.profiles]]",
		"# id = \"claude\"",
		"# label = \"Claude\"",
		"# config_dir = \"~/.claude\"",
		"# claude_json_path = \"~/.claude.json\"   # optional; defaults per config_dir",
		"#",
		"# [[claude.profiles]]",
		"# id = \"claude-secondary\"",
		"# label = \"Claude (secondary)\"",
		"# config_dir = \"~/.claude-secondary\"",
		"",
		"# Show Claude model-scoped weekly limits (e.g. Fable 7d, Opus 7d, Sonnet 7d).",
		"# Off by default. Queries Anthropic's /api/oauth/usage using Claude Code's",
		"# .credentials.json (cached locally for 3m).",
		"# [claude]",
		"# show_model_limits = true",
		"",
		"# Multi-account Codex: uncomment and add one block per CODEX_HOME.",
		"# Absence of any profile keeps the single default account at ~/.codex.",
		"# Once any profile exists, declare the default account too: bare `codex`",
		"# sets no CODEX_HOME, so ~/.codex is only recorded if a profile claims",
		"# that dir. `usagebar setup` warns when it is uncovered.",
		"#",
		"# [[codex.profiles]]",
		"# id = \"codex\"",
		"# label = \"personal\"",
		"# codex_home = \"~/.codex\"",
		"#",
		"# [[codex.profiles]]",
		"# id = \"dev\"",
		"# label = \"product\"",
		"# codex_home = \"~/.codex-dev\"",
		"",
		"# Show the current Codex login email separately in Herdr Desktop and JSON reports.",
		"# Off by default. The email comes from auth.json and does not identify",
		"# the owner of a quota reading.",
		"# [codex]",
		"# show_email = true",
		"",
		"# Multi-account Grok: one GROK_HOME per profile.",
		"# [[grok.profiles]]",
		"# id = \"grok\"",
		"# label = \"personal\"",
		"# grok_home = \"~/.grok\"",
		"#",
		"# Multi-account OpenCode: one OPENCODE_DATA_DIR per profile.",
		"# [[opencode.profiles]]",
		"# id = \"opencode\"",
		"# label = \"personal\"",
		"# data_dir = \"~/.local/share/opencode\"",
		"",
		"# Claude accounts behind a better-ccflare proxy: one Claude row per proxy account.",
		"# [ccflare]",
		"# url = \"http://ccflare.example.lan:8080\"",
		"",
	}, "\n")
}

// validThresholds keeps the historical rule: every value must be 1..100, else
// the whole set is rejected in favor of the default.
func validThresholds(in []int) ([]int, bool) {
	if len(in) == 0 {
		return nil, false
	}
	out := make([]int, 0, len(in))
	for _, n := range in {
		if n <= 0 || n > 100 {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

// ParsePluginConfigTOML decodes config and fails closed for quotas on errors.
func ParsePluginConfigTOML(raw string) PluginConfig {
	cfg := PluginConfig{
		NotifyEnabled:       DefaultPluginConfig.NotifyEnabled,
		NotifyDelivery:      DefaultPluginConfig.NotifyDelivery,
		RemainingThresholds: append([]int(nil), DefaultPluginConfig.RemainingThresholds...),
		LimitPercent:        DefaultPluginConfig.LimitPercent,
		CacheDisplay:        DefaultPluginConfig.CacheDisplay,
	}

	var wire pluginConfigWire
	if _, err := toml.Decode(raw, &wire); err != nil {
		// TOML errors can contain source text. Report only the structured line number.
		if parseErr, ok := err.(toml.ParseError); ok && parseErr.Position.Line > 0 {
			cfg.QuotaPolicy = deniedQuotaPolicy(fmt.Errorf("cannot evaluate [ui] providers: invalid TOML at line %d", parseErr.Position.Line))
		} else {
			cfg.QuotaPolicy = deniedQuotaPolicy(errors.New("cannot evaluate [ui] providers: invalid config; check TOML syntax and field types"))
		}
		return cfg
	}
	if wire.Notify.Enabled != nil {
		cfg.NotifyEnabled = *wire.Notify.Enabled
	}
	if wire.Notify.Delivery != nil {
		cfg.NotifyDelivery = NormalizeNotifyDelivery(*wire.Notify.Delivery)
	}
	if thr, ok := validThresholds(wire.Notify.RemainingThresholds); ok {
		cfg.RemainingThresholds = thr
	}
	if wire.UI.LimitPercent != nil {
		cfg.LimitPercent = core.ParseLimitPercent(*wire.UI.LimitPercent)
	}
	if wire.UI.CacheDisplay != nil {
		cfg.CacheDisplay = *wire.UI.CacheDisplay
	}
	if wire.Claude.ShowModelLimits != nil {
		cfg.ClaudeShowModelLimits = *wire.Claude.ShowModelLimits
	}
	if wire.Codex.ShowEmail != nil {
		cfg.CodexShowEmail = *wire.Codex.ShowEmail
	}
	if wire.UI.SidebarBars != nil {
		cfg.SidebarBars = *wire.UI.SidebarBars
	}
	if wire.UI.SidebarWindows != nil {
		cfg.SidebarWindows = NormalizeSidebarWindows(*wire.UI.SidebarWindows)
	}
	if wire.Ccflare.URL != nil {
		cfg.Ccflare.URL = strings.TrimSpace(*wire.Ccflare.URL)
	}
	cfg.QuotaPolicy = parseQuotaPolicy(wire.UI.Providers)

	for _, p := range wire.Claude.Profiles {
		cfg.ClaudeProfiles = append(cfg.ClaudeProfiles, claude.ProfileSpec{
			ID:        p.ID,
			Label:     p.Label,
			ConfigDir: p.ConfigDir,
			JSONPath:  p.ClaudeJSONPath,
		})
	}
	for _, p := range wire.Codex.Profiles {
		cfg.CodexProfiles = append(cfg.CodexProfiles, codex.ProfileSpec{
			ID:        p.ID,
			Label:     p.Label,
			CodexHome: p.CodexHome,
		})
	}
	for _, p := range wire.Grok.Profiles {
		cfg.GrokProfiles = append(cfg.GrokProfiles, grok.ProfileSpec{ID: p.ID, Label: p.Label, GrokHome: p.GrokHome})
	}
	for _, p := range wire.OpenCode.Profiles {
		cfg.OpenCodeProfiles = append(cfg.OpenCodeProfiles, opencode.ProfileSpec{ID: p.ID, Label: p.Label, DataDir: p.DataDir})
	}
	return cfg
}

func deniedQuotaPolicy(err error) QuotaPolicy {
	return QuotaPolicy{Families: map[string]bool{}, Err: err}
}

func parseQuotaPolicy(raw any) QuotaPolicy {
	if raw == nil {
		return QuotaPolicy{}
	}
	ids, ok := raw.([]any)
	if !ok {
		return deniedQuotaPolicy(fmt.Errorf("[ui] providers must be an array of quota family IDs (%s)", quotaFamilyIDList()))
	}
	families := make(map[string]bool, len(ids))
	var invalid []string
	for i, value := range ids {
		if id, ok := value.(string); ok {
			id = strings.ToLower(strings.TrimSpace(id))
			if providers.ProviderHasCapability(id, providers.CapOwnsSubscriptionQuota) {
				families[id] = true
				continue
			}
		}
		invalid = append(invalid, strconv.Itoa(i+1))
	}
	if len(invalid) != 0 {
		return deniedQuotaPolicy(fmt.Errorf("[ui] providers has invalid entries at positions %s; use quota family IDs (%s), not profile IDs",
			strings.Join(invalid, ", "), quotaFamilyIDList()))
	}
	return QuotaPolicy{Families: families}
}

func quotaFamilyIDList() string {
	return strings.Join(providers.IDsWithCapability(providers.CapOwnsSubscriptionQuota), ", ")
}

// SeedPluginConfigIfMissing writes default config.toml when missing; returns true if created.
func SeedPluginConfigIfMissing(configDir string) bool {
	_ = os.MkdirAll(configDir, 0o755)
	path := PluginConfigPath(configDir)
	if _, err := os.Stat(path); err == nil {
		return false
	}
	_ = os.WriteFile(path, []byte(DefaultPluginConfigTOML(DefaultPluginConfig)), 0o644)
	return true
}

// ResolveClaudeProfiles loads the plugin config and resolves its
// [[claude.profiles]] into concrete profiles (synthesizing the single implicit
// default when none are configured). Shared by the write side (statusLine
// routing) and the read side (panel/sidebar/notify).
func ResolveClaudeProfiles(env map[string]string) []claude.ClaudeProfile {
	cfg := LoadPluginConfig(ResolvePluginConfigDir(env))
	home, _ := os.UserHomeDir()
	return claude.ResolveProfiles(cfg.ClaudeProfiles, env, home)
}

// ResolveActiveClaudeProfile resolves the configured profiles and picks the one
// this process is running as, using its own CLAUDE_CONFIG_DIR. Write side only
// (statusLine): the read side cannot see that env var. The full profile list is
// returned alongside so a caller can report an unmatched config dir.
func ResolveActiveClaudeProfile(env map[string]string) (claude.ClaudeProfile, []claude.ClaudeProfile, bool) {
	profiles := ResolveClaudeProfiles(env)
	home, _ := os.UserHomeDir()
	profile, ok := claude.ResolveActiveProfile(profiles, env["CLAUDE_CONFIG_DIR"], home)
	return profile, profiles, ok
}

// ResolveCodexProfiles loads the plugin config and resolves its
// [[codex.profiles]] into concrete profiles (synthesizing the single implicit
// default when none are configured).
func ResolveCodexProfiles(env map[string]string) []codex.CodexProfile {
	cfg := LoadPluginConfig(ResolvePluginConfigDir(env))
	return cfg.ResolveCodexProfiles(env)
}

// ResolveCodexProfiles resolves profiles from this config without loading it again.
func (c PluginConfig) ResolveCodexProfiles(env map[string]string) []codex.CodexProfile {
	home, _ := os.UserHomeDir()
	return codex.ResolveProfiles(c.CodexProfiles, env, home)
}

// ResolveActiveCodexProfile picks the profile matching this process's
// CODEX_HOME. Empty CODEX_HOME means the default ~/.codex account.
func ResolveActiveCodexProfile(env map[string]string) (codex.CodexProfile, []codex.CodexProfile, bool) {
	profiles := ResolveCodexProfiles(env)
	home, _ := os.UserHomeDir()
	profile, ok := codex.ResolveActiveProfile(profiles, env["CODEX_HOME"], home)
	return profile, profiles, ok
}

func ResolveGrokProfiles(env map[string]string) []grok.GrokProfile {
	cfg := LoadPluginConfig(ResolvePluginConfigDir(env))
	home, _ := os.UserHomeDir()
	return grok.ResolveProfiles(cfg.GrokProfiles, env, home)
}

func ResolveOpenCodeProfiles(env map[string]string) []opencode.OpenCodeProfile {
	cfg := LoadPluginConfig(ResolvePluginConfigDir(env))
	home, _ := os.UserHomeDir()
	return opencode.ResolveProfiles(cfg.OpenCodeProfiles, env, home)
}

// LoadPluginConfig loads config.toml. Missing files use defaults; other read
// errors keep the defaults for other settings but disable subscription quotas.
func LoadPluginConfig(configDir string) PluginConfig {
	path := PluginConfigPath(configDir)
	raw, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			cfg := DefaultPluginConfig
			cfg.QuotaPolicy = deniedQuotaPolicy(fmt.Errorf("cannot read config for [ui] providers: %w", err))
			return cfg
		}
		return DefaultPluginConfig
	}
	return ParsePluginConfigTOML(string(raw))
}
