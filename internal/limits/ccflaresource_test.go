// Tests for matching Claude panes to the [ccflare] proxy.
package limits

import (
	"path/filepath"
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/setup"
)

// isolateClaudeEnv hides the developer's Claude settings and deployment env
// and returns the scratch config dir of the default profile and of the plugin.
func isolateClaudeEnv(t *testing.T) (claudeDir, pluginDir string) {
	t.Helper()
	home := t.TempDir()
	claudeDir = filepath.Join(home, ".claude")
	pluginDir = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)
	t.Setenv("HERDR_PLUGIN_CONFIG_DIR", pluginDir)
	for _, key := range []string{
		"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY", "CLAUDE_CODE_USE_MANTLE",
		"ANTHROPIC_BASE_URL",
	} {
		t.Setenv(key, "")
	}
	return claudeDir, pluginDir
}

func proxyMatcher(t *testing.T, proxyURL string) func(OpenPaneSnapshot) bool {
	t.Helper()
	sources := CcflareAccountSources(setup.CcflareConfig{URL: proxyURL})
	if len(sources) != 1 || sources[0].Family != claudeFamily {
		t.Fatalf("sources = %+v, want one Claude source", sources)
	}
	return sources[0].MatchesPane
}

func claudePane(t *testing.T) OpenPaneSnapshot {
	cwd := t.TempDir()
	return OpenPaneSnapshot{PaneID: "p1", Agent: "claude", Cwd: &cwd}
}

func TestCcflareAccountSources_NoneWithoutURL(t *testing.T) {
	if sources := CcflareAccountSources(setup.CcflareConfig{}); len(sources) != 0 {
		t.Fatalf("sources = %+v, want none", sources)
	}
}

func TestCcflarePaneMatch_Endpoint(t *testing.T) {
	const proxy = "http://proxy.example.invalid:8080/gw"
	for _, tc := range []struct {
		name, proxy, base string
		want              bool
	}{
		{"identical", proxy, proxy, true},
		{"scheme and host case", proxy, "HTTP://Proxy.Example.INVALID:8080/gw", true},
		{"trailing slash", proxy, proxy + "/", true},
		{"configured trailing slash", proxy + "/", proxy, true},
		{"default http port", "http://proxy.example.invalid", "http://proxy.example.invalid:80", true},
		{"default https port", "https://proxy.example.invalid:443", "https://proxy.example.invalid", true},
		{"other port", proxy, "http://proxy.example.invalid:8081/gw", false},
		{"implicit against explicit port", proxy, "http://proxy.example.invalid/gw", false},
		{"other base path", proxy, "http://proxy.example.invalid:8080/other", false},
		{"missing base path", proxy, "http://proxy.example.invalid:8080", false},
		{"base path case", proxy, "http://proxy.example.invalid:8080/GW", false},
		{"other scheme", proxy, "https://proxy.example.invalid:8080/gw", false},
		{"other host", proxy, "http://gateway.example.invalid:8080/gw", false},
		{"no base URL", proxy, "", false},
		{"unparsable", proxy, "http://[::1", false},
		{"no scheme", proxy, "proxy.example.invalid:8080/gw", false},
		{"generic label", proxy, "gateway", false},
		{"unsupported scheme", "ftp://proxy.example.invalid", "ftp://proxy.example.invalid", false},
		{"unusable configured URL", "proxy", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateClaudeEnv(t)
			t.Setenv("ANTHROPIC_BASE_URL", tc.base)
			if got := proxyMatcher(t, tc.proxy)(claudePane(t)); got != tc.want {
				t.Fatalf("base %q against %q: match=%v, want %v", tc.base, tc.proxy, got, tc.want)
			}
		})
	}
}

func TestCcflarePaneMatch_CloudBackendIsNoMatch(t *testing.T) {
	const proxy = "http://proxy.example.invalid"
	for _, flag := range []string{
		"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_MANTLE", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY",
	} {
		t.Run(flag, func(t *testing.T) {
			isolateClaudeEnv(t)
			t.Setenv("ANTHROPIC_BASE_URL", proxy)
			t.Setenv(flag, "1")
			if proxyMatcher(t, proxy)(claudePane(t)) {
				t.Fatalf("%s pane matched the proxy", flag)
			}
		})
	}
}

func TestCcflarePaneMatch_EffectiveSettingsOfThePane(t *testing.T) {
	const proxy = "http://proxy.example.invalid"
	claudeDir, _ := isolateClaudeEnv(t)
	writeFile(t, filepath.Join(claudeDir, "settings.json"), `{"env":{"ANTHROPIC_BASE_URL":"`+proxy+`"}}`)
	matches := proxyMatcher(t, proxy)

	if !matches(claudePane(t)) {
		t.Fatal("user settings endpoint did not match")
	}
	direct := claudePane(t)
	writeFile(t, filepath.Join(*direct.Cwd, ".claude", "settings.local.json"), `{"env":{"ANTHROPIC_BASE_URL":"https://api.anthropic.com"}}`)
	if matches(direct) {
		t.Fatal("project settings override was ignored")
	}
	other := claudePane(t)
	other.Agent = "codex"
	if matches(other) {
		t.Fatal("a pane of another agent matched")
	}
}

func TestCcflarePaneMatch_UsesThePaneProfile(t *testing.T) {
	const proxy = "http://proxy.example.invalid"
	_, pluginDir := isolateClaudeEnv(t)
	proxied, direct := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(pluginDir, "config.toml"),
		"[[claude.profiles]]\nid = \"proxied\"\nconfig_dir = \""+proxied+"\"\n"+
			"[[claude.profiles]]\nid = \"direct\"\nconfig_dir = \""+direct+"\"\n")
	writeFile(t, filepath.Join(proxied, "settings.json"), `{"env":{"ANTHROPIC_BASE_URL":"`+proxy+`"}}`)
	writeFile(t, filepath.Join(proxied, "projects", "p", "session-proxied.jsonl"), "{}\n")
	writeFile(t, filepath.Join(direct, "projects", "p", "session-direct.jsonl"), "{}\n")
	matches := proxyMatcher(t, proxy)

	for _, tc := range []struct {
		session string
		want    bool
	}{
		{"session-proxied", true},
		{"session-direct", false},
		// No profile owns it, so its settings are unknown.
		{"session-unknown", false},
	} {
		pane := claudePane(t)
		pane.SessionID = &tc.session
		if got := matches(pane); got != tc.want {
			t.Fatalf("%s: match=%v, want %v", tc.session, got, tc.want)
		}
	}
}

// A pane whose profile is unknown may run any of them.
func TestCcflarePaneMatch_UnresolvedProfileNeedsEveryProfile(t *testing.T) {
	const proxy = "http://proxy.example.invalid"
	const proxied = `{"env":{"ANTHROPIC_BASE_URL":"` + proxy + `"}}`
	for _, tc := range []struct {
		name, first, second string
		want                bool
	}{
		{"every profile proxied", proxied, proxied, true},
		{"one profile elsewhere", proxied, `{"env":{"ANTHROPIC_BASE_URL":"https://api.anthropic.com"}}`, false},
		{"the first profile elsewhere", `{"env":{"ANTHROPIC_BASE_URL":"https://api.anthropic.com"}}`, proxied, false},
		{"one profile on a cloud backend", proxied, `{"env":{"ANTHROPIC_BASE_URL":"` + proxy + `","CLAUDE_CODE_USE_BEDROCK":"1"}}`, false},
		{"one profile without a base URL", proxied, `{}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, pluginDir := isolateClaudeEnv(t)
			first, second := t.TempDir(), t.TempDir()
			writeFile(t, filepath.Join(pluginDir, "config.toml"),
				"[[claude.profiles]]\nid = \"first\"\nconfig_dir = \""+first+"\"\n"+
					"[[claude.profiles]]\nid = \"second\"\nconfig_dir = \""+second+"\"\n")
			writeFile(t, filepath.Join(first, "settings.json"), tc.first)
			writeFile(t, filepath.Join(second, "settings.json"), tc.second)

			if got := proxyMatcher(t, proxy)(claudePane(t)); got != tc.want {
				t.Fatalf("match=%v, want %v", got, tc.want)
			}
		})
	}
}

// Project settings can override the base URL, and without a working directory
// they cannot be read.
func TestCcflarePaneMatch_NoWorkingDirectoryIsNoMatch(t *testing.T) {
	const proxy = "http://proxy.example.invalid"
	isolateClaudeEnv(t)
	t.Setenv("ANTHROPIC_BASE_URL", proxy)
	matches := proxyMatcher(t, proxy)

	empty := ""
	for name, cwd := range map[string]*string{"unset": nil, "empty": &empty} {
		if matches(OpenPaneSnapshot{PaneID: "p1", Agent: "claude", Cwd: cwd}) {
			t.Errorf("%s cwd: pane matched the proxy", name)
		}
	}
}

// Notifications, watch and sidebar updates collect with the default options.
func TestDefaultCollectOptions_AttachNoAccountSource(t *testing.T) {
	_, pluginDir := isolateClaudeEnv(t)
	writeFile(t, filepath.Join(pluginDir, "config.toml"), "[ccflare]\nurl = \"http://proxy.example.invalid\"\n")
	cfg := setup.LoadPluginConfig(pluginDir)
	if cfg.Ccflare.URL == "" {
		t.Fatal("fixture did not configure the proxy")
	}
	for name, opts := range map[string]CollectOptions{
		"default": DefaultCollectOptions(),
		"report":  DefaultCollectOptionsForReport(cfg),
	} {
		if len(opts.AccountSources) != 0 {
			t.Fatalf("%s options attach %d account sources", name, len(opts.AccountSources))
		}
	}
}
