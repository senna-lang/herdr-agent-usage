/**
 * I/O integration tests for Claude / Grok backend + billing detection.
 *
 * Mirrors the live smoke paths (temp GROK_HOME / CLAUDE_CONFIG_DIR) so a
 * config.toml base_url or settings.json env change surfaces as PaneBackendID
 * and PaneBillingMode without needing a real Bedrock/Ollama call.
 */
package limits

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/providers/grok"
)

const ioTestCwd = "/tmp/herdr-usage-smoke-cwd"

func encodeGrokCwd(cwd string) string {
	return strings.ReplaceAll(url.QueryEscape(cwd), "+", "%20")
}

// clearClaudeDeployEnv removes process-level deployment flags so tests only
// see the temp settings files they write. It also isolates
// HERDR_PLUGIN_CONFIG_DIR at an empty temp dir: DefaultBillingDeps() now
// resolves Claude profiles from that config, and a real machine's
// config.toml (e.g. an id "claude" profile pointing elsewhere) would
// otherwise override these tests' CLAUDE_CONFIG_JSON/CLAUDE_CONFIG_DIR env
// values, since explicit-profile mode ignores env path overrides by design.
func clearClaudeDeployEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"CLAUDE_CODE_USE_BEDROCK",
		"CLAUDE_CODE_USE_VERTEX",
		"CLAUDE_CODE_USE_FOUNDRY",
		"CLAUDE_CODE_USE_MANTLE",
		"ANTHROPIC_BASE_URL",
		"ANTHROPIC_BEDROCK_BASE_URL",
		"ANTHROPIC_BEDROCK_MANTLE_BASE_URL",
		"ANTHROPIC_AWS_BASE_URL",
		"ANTHROPIC_VERTEX_BASE_URL",
		"ANTHROPIC_FOUNDRY_BASE_URL",
		"GROK_MODELS_BASE_URL",
	} {
		t.Setenv(k, "")
	}
	t.Setenv("HERDR_PLUGIN_CONFIG_DIR", t.TempDir())
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func withTempGrokHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("GROK_HOME", home)
	return home
}

func withTempClaudeConfig(t *testing.T) (configDir, jsonPath string) {
	t.Helper()
	clearClaudeDeployEnv(t)
	configDir = t.TempDir()
	jsonPath = filepath.Join(t.TempDir(), "claude.json")
	t.Setenv("CLAUDE_CONFIG_DIR", configDir)
	t.Setenv("CLAUDE_CONFIG_JSON", jsonPath)
	// Avoid a real statusLine cache promoting PAYG → subscription mid-test.
	t.Setenv("HOME", t.TempDir())
	return configDir, jsonPath
}

// withClaudeProfileConfig configures a single [[claude.profiles]] entry
// pointing at configDir/jsonPath, so per-profile billing detection (which
// reads a profile's own ConfigDir rather than the ambient CLAUDE_CONFIG_DIR)
// can find this test's temp settings. Reflects how a real user opts a
// relocated account into isolation: explicit config, not a bare env var.
func withClaudeProfileConfig(t *testing.T, id, configDir, jsonPath string) {
	t.Helper()
	pluginConfigDir := t.TempDir()
	t.Setenv("HERDR_PLUGIN_CONFIG_DIR", pluginConfigDir)
	// TOML literal strings: Windows paths contain backslashes, which basic
	// strings would treat as escapes.
	toml := "[[claude.profiles]]\n" +
		"id = \"" + id + "\"\n" +
		"config_dir = '" + configDir + "'\n" +
		"claude_json_path = '" + jsonPath + "'\n"
	writeFile(t, filepath.Join(pluginConfigDir, "config.toml"), toml)
}

func writeGrokSession(t *testing.T, home, sessionID, modelID string) {
	t.Helper()
	dir := filepath.Join(home, "sessions", encodeGrokCwd(ioTestCwd), sessionID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "signals.json"), `{"contextTokensUsed":100,"contextWindowTokens":200000}`)
	writeFile(t, filepath.Join(dir, "summary.json"), `{"current_model_id":`+jsonQuote(modelID)+`}`)
	// updates.jsonl with one usage event so GrokModelIDFromLines can also work.
	writeFile(t, filepath.Join(dir, "updates.jsonl"),
		`{"timestamp":1800000000,"params":{"update":{"sessionUpdate":"turn_completed","modelId":`+jsonQuote(modelID)+`,"usage":{"totalTokens":42}}}}`+"\n")
}

func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestIO_GrokCustomModel_PaneIsPayAsYouGoOllama(t *testing.T) {
	home := withTempGrokHome(t)
	clearClaudeDeployEnv(t)
	writeFile(t, filepath.Join(home, "config.toml"), `
[models]
default = "smoke-ollama"

[model.smoke-ollama]
model = "codellama"
base_url = "http://localhost:11434/v1"
name = "Smoke Ollama"
`)
	// OIDC auth would be subscription at account level; custom model must still win.
	writeFile(t, filepath.Join(home, "auth.json"), `{
		"https://auth.x.ai::test": {"auth_mode": "oidc", "email": "t@example.com"}
	}`)
	sid := "smoke-session-ollama"
	writeGrokSession(t, home, sid, "smoke-ollama")

	cwd := ioTestCwd
	pane := OpenPaneSnapshot{PaneID: "g1", Agent: "grok", SessionID: &sid, Cwd: &cwd}

	if got := GrokBackendForModelID("smoke-ollama"); got != "ollama" {
		t.Fatalf("GrokBackendForModelID: got %q want ollama", got)
	}
	if mode := PaneBillingMode("grok", pane, DefaultBillingDeps()); mode != BillingPayAsYouGo {
		t.Fatalf("PaneBillingMode: got %v want PayAsYouGo", mode)
	}
	if back := PaneBackendID("grok", pane); back != "ollama" {
		t.Fatalf("PaneBackendID: got %q want ollama", back)
	}
	// Subscription filter: only-grok open panes on PAYG → exclude grok.
	set := BillingProviderFilter([]OpenPaneSnapshot{pane}, true, DefaultBillingDeps())
	if set["grok"] {
		t.Fatalf("grok should be excluded from subscription providers: %#v", set)
	}
}

func TestIO_GrokBuiltinModel_SubscriptionKeepsNoBackend(t *testing.T) {
	home := withTempGrokHome(t)
	clearClaudeDeployEnv(t)
	writeFile(t, filepath.Join(home, "config.toml"), `
[models]
default = "grok-4.5"
`)
	writeFile(t, filepath.Join(home, "auth.json"), `{
		"https://auth.x.ai::test": {"auth_mode": "oidc", "email": "t@example.com"}
	}`)
	sid := "smoke-session-xai"
	writeGrokSession(t, home, sid, "grok-4.5")

	cwd := ioTestCwd
	pane := OpenPaneSnapshot{PaneID: "g2", Agent: "grok", SessionID: &sid, Cwd: &cwd}

	if got := GrokBackendForModelID("grok-4.5"); got != "xai" {
		t.Fatalf("GrokBackendForModelID: got %q want xai", got)
	}
	// Pane session is xAI → Unknown at pane; account OIDC → Subscription.
	if mode := PaneBillingMode("grok", pane, DefaultBillingDeps()); mode != BillingSubscription {
		t.Fatalf("PaneBillingMode: got %v want Subscription", mode)
	}
	if back := PaneBackendID("grok", pane); back != "" {
		t.Fatalf("PaneBackendID on subscription must be empty, got %q", back)
	}
	set := BillingProviderFilter([]OpenPaneSnapshot{pane}, true, DefaultBillingDeps())
	if !set["grok"] {
		t.Fatalf("grok subscription pane must keep provider: %#v", set)
	}
}

func TestIO_GrokModelsBaseURLEnvOverride(t *testing.T) {
	home := withTempGrokHome(t)
	clearClaudeDeployEnv(t)
	writeFile(t, filepath.Join(home, "config.toml"), `[models]
default = "grok-4.5"
`)
	t.Setenv("GROK_MODELS_BASE_URL", "https://api.together.xyz/v1")
	if got := GrokBackendForModelID("grok-4.5"); got != "together" {
		t.Fatalf("env override: got %q want together", got)
	}
}

func TestIO_ClaudeBedrockSettings_PaneIsPayAsYouGo(t *testing.T) {
	configDir, jsonPath := withTempClaudeConfig(t)
	withClaudeProfileConfig(t, "claude", configDir, jsonPath)
	// Account still looks like a subscription — Bedrock env must win.
	writeFile(t, jsonPath, `{
		"cachedUsageUtilization": {"utilization": {"five_hour": {"utilization": 10}}},
		"oauthAccount": {"billingType": "stripe_subscription"}
	}`)
	writeFile(t, filepath.Join(configDir, "settings.json"), `{
		"env": {"CLAUDE_CODE_USE_BEDROCK": "1", "AWS_REGION": "us-east-1"}
	}`)

	cwd := ioTestCwd
	pane := OpenPaneSnapshot{PaneID: "c1", Agent: "claude", Cwd: &cwd}

	if got := AccountClaudeBackendID(); got != "bedrock" {
		t.Fatalf("AccountClaudeBackendID: got %q want bedrock", got)
	}
	if mode := PaneBillingMode("claude", pane, DefaultBillingDeps()); mode != BillingPayAsYouGo {
		t.Fatalf("PaneBillingMode: got %v want PayAsYouGo", mode)
	}
	if back := PaneBackendID("claude", pane); back != "bedrock" {
		t.Fatalf("PaneBackendID: got %q want bedrock", back)
	}
	set := BillingProviderFilter([]OpenPaneSnapshot{pane}, true, DefaultBillingDeps())
	if set["claude"] {
		t.Fatalf("claude bedrock pane should be excluded: %#v", set)
	}
}

func TestIO_ClaudeSubscriptionWithoutDeployEnv(t *testing.T) {
	configDir, jsonPath := withTempClaudeConfig(t)
	writeFile(t, jsonPath, `{
		"cachedUsageUtilization": {"utilization": {"five_hour": {"utilization": 10}}},
		"oauthAccount": {"billingType": "stripe_subscription"}
	}`)
	writeFile(t, filepath.Join(configDir, "settings.json"), `{"model":"opus"}`)

	cwd := ioTestCwd
	pane := OpenPaneSnapshot{PaneID: "c2", Agent: "claude", Cwd: &cwd}

	if got := AccountClaudeBackendID(); got != "anthropic" {
		t.Fatalf("fallback backend: got %q", got)
	}
	if mode := PaneBillingMode("claude", pane, DefaultBillingDeps()); mode != BillingSubscription {
		t.Fatalf("PaneBillingMode: got %v want Subscription", mode)
	}
	if back := PaneBackendID("claude", pane); back != "" {
		t.Fatalf("subscription PaneBackendID must be empty, got %q", back)
	}
}

func TestIO_ClaudeProjectSettingsOverrideUser(t *testing.T) {
	configDir, jsonPath := withTempClaudeConfig(t)
	writeFile(t, jsonPath, `{"oauthAccount":{"billingType":"stripe_subscription"},"cachedUsageUtilization":{"utilization":{}}}`)
	// User settings: no cloud flag.
	writeFile(t, filepath.Join(configDir, "settings.json"), `{"env":{}}`)
	// Project settings: Vertex.
	proj := t.TempDir()
	writeFile(t, filepath.Join(proj, ".claude", "settings.json"), `{
		"env": {"CLAUDE_CODE_USE_VERTEX": "1"}
	}`)

	pane := OpenPaneSnapshot{PaneID: "c3", Agent: "claude", Cwd: &proj}
	if back := PaneBackendID("claude", pane); back != "vertex" {
		t.Fatalf("project settings must win: got %q", back)
	}
	if mode := PaneBillingMode("claude", pane, DefaultBillingDeps()); mode != BillingPayAsYouGo {
		t.Fatalf("mode: got %v", mode)
	}
}

func TestIO_ClaudeProcessEnvWinsOverEmptySettings(t *testing.T) {
	_, jsonPath := withTempClaudeConfig(t)
	writeFile(t, jsonPath, `{"oauthAccount":{"billingType":"stripe_subscription"},"cachedUsageUtilization":{"utilization":{}}}`)
	// No settings env — process flag only.
	t.Setenv("CLAUDE_CODE_USE_FOUNDRY", "1")

	cwd := ioTestCwd
	pane := OpenPaneSnapshot{PaneID: "c4", Agent: "claude", Cwd: &cwd}
	if back := PaneBackendID("claude", pane); back != "foundry" {
		t.Fatalf("process env: got %q want foundry", back)
	}
}

func TestIO_BillingProviderFilter_MixedGrokPanes(t *testing.T) {
	// One xAI pane + one ollama pane → grok subscription block stays visible.
	home := withTempGrokHome(t)
	clearClaudeDeployEnv(t)
	writeFile(t, filepath.Join(home, "config.toml"), `
[model.smoke-ollama]
base_url = "http://localhost:11434/v1"
`)
	writeFile(t, filepath.Join(home, "auth.json"), `{
		"https://auth.x.ai::test": {"auth_mode": "oidc"}
	}`)
	writeGrokSession(t, home, "sid-xai", "grok-4.5")
	writeGrokSession(t, home, "sid-ollama", "smoke-ollama")

	cwd := ioTestCwd
	xaiID, ollamaID := "sid-xai", "sid-ollama"
	panes := []OpenPaneSnapshot{
		{PaneID: "gx", Agent: "grok", SessionID: &xaiID, Cwd: &cwd},
		{PaneID: "go", Agent: "grok", SessionID: &ollamaID, Cwd: &cwd},
	}
	set := BillingProviderFilter(panes, true, DefaultBillingDeps())
	if !set["grok"] {
		t.Fatalf("mixed panes must keep grok subscription: %#v", set)
	}
	if PaneBackendID("grok", panes[0]) != "" {
		t.Fatalf("xai pane backend should be empty")
	}
	if PaneBackendID("grok", panes[1]) != "ollama" {
		t.Fatalf("ollama pane backend: got %q", PaneBackendID("grok", panes[1]))
	}
}

func TestIO_MultipleClaudeProfiles_IndependentBilling(t *testing.T) {
	clearClaudeDeployEnv(t)
	t.Setenv("HOME", t.TempDir())

	configDirA := t.TempDir()
	jsonPathA := filepath.Join(t.TempDir(), "claude-a.json")
	configDirB := t.TempDir()
	jsonPathB := filepath.Join(t.TempDir(), "claude-b.json")

	pluginConfigDir := t.TempDir()
	t.Setenv("HERDR_PLUGIN_CONFIG_DIR", pluginConfigDir)
	// TOML literal strings: Windows paths contain backslashes, which basic
	// strings would treat as escapes.
	toml := "[[claude.profiles]]\n" +
		"id = \"claude\"\n" +
		"config_dir = '" + configDirA + "'\n" +
		"claude_json_path = '" + jsonPathA + "'\n\n" +
		"[[claude.profiles]]\n" +
		"id = \"claude-secondary\"\n" +
		"config_dir = '" + configDirB + "'\n" +
		"claude_json_path = '" + jsonPathB + "'\n"
	writeFile(t, filepath.Join(pluginConfigDir, "config.toml"), toml)

	// Profile A: Bedrock deployment env -> pay-as-you-go.
	writeFile(t, jsonPathA, `{
		"cachedUsageUtilization": {"utilization": {"five_hour": {"utilization": 10}}},
		"oauthAccount": {"billingType": "stripe_subscription"}
	}`)
	writeFile(t, filepath.Join(configDirA, "settings.json"), `{
		"env": {"CLAUDE_CODE_USE_BEDROCK": "1", "AWS_REGION": "us-east-1"}
	}`)

	// Profile B: plain subscription, no deployment env.
	writeFile(t, jsonPathB, `{
		"cachedUsageUtilization": {"utilization": {"five_hour": {"utilization": 5}}},
		"oauthAccount": {"billingType": "stripe_subscription"}
	}`)
	writeFile(t, filepath.Join(configDirB, "settings.json"), `{"model":"opus"}`)

	cwd := ioTestCwd
	paneA := OpenPaneSnapshot{PaneID: "pa", Agent: "claude", Cwd: &cwd}
	paneB := OpenPaneSnapshot{PaneID: "pb", Agent: "claude", Cwd: &cwd}

	if mode := PaneBillingMode("claude", paneA, DefaultBillingDeps()); mode != BillingPayAsYouGo {
		t.Fatalf("profile A: got %v want PayAsYouGo", mode)
	}
	if mode := PaneBillingMode("claude-secondary", paneB, DefaultBillingDeps()); mode != BillingSubscription {
		t.Fatalf("profile B: got %v want Subscription", mode)
	}

	set := BillingProviderFilter([]OpenPaneSnapshot{paneA, paneB}, true, DefaultBillingDeps())
	if set["claude"] {
		t.Fatalf("profile A (bedrock) should be excluded: %#v", set)
	}
	if !set["claude-secondary"] {
		t.Fatalf("profile B (subscription) should be kept: %#v", set)
	}
}

func TestOMPPath_DoesNotUseLatestSessionForIDOnlyPane(t *testing.T) {
	root := t.TempDir()
	cwd := ioTestCwd
	dir := filepath.Join(root, "-tmp-herdr-usage-smoke-cwd")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "2026-08-11T01-00-00Z_other-pane.jsonl"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OMP_SESSIONS_ROOT", root)

	got := ompSessionPath(OpenPaneSnapshot{SessionID: sp("opaque-session-id"), Cwd: sp(cwd)})
	if got != "" {
		t.Fatalf("got %q; ID-only session must not inherit another pane's transcript", got)
	}
}

func TestPaneBillingModeWith_GrokProfileUsesConfiguredHome(t *testing.T) {
	clearClaudeDeployEnv(t)
	home := t.TempDir()
	writeFile(t, filepath.Join(home, "config.toml"), `
[model.work]
model = "codellama"
base_url = "http://localhost:11434/v1"
`)
	sessionID := "work-session"
	writeGrokSession(t, home, sessionID, "work")
	cwd := ioTestCwd
	pane := OpenPaneSnapshot{Agent: "grok", SessionID: &sessionID, Cwd: &cwd}

	mode := paneBillingModeWith(
		nil,
		nil,
		[]grok.GrokProfile{{ID: "grok-work", Home: home}},
		nil,
		"grok-work",
		pane,
	)
	if mode != BillingPayAsYouGo {
		t.Fatalf("mode = %v, want PayAsYouGo", mode)
	}
}
