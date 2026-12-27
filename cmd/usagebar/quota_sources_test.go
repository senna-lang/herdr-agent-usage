// Command-level tests for which entrypoints collect the account sources.
package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/limits"
	"github.com/senna-lang/herdr-agent-usage/internal/setup"
)

const sourceProxyURL = "http://proxy.example.invalid:8080"

const sourceProxyConfig = "[ccflare]\nurl = \"" + sourceProxyURL + "\"\n"

// A pane without a working directory never matches the proxy.
const projectPaneJSON = `[{"paneId":"p1","agent":"claude","cwd":"/nonexistent/project"}]`

const twoClaudePanesJSON = `[{"paneId":"p1","agent":"claude","cwd":"/nonexistent/project"},` +
	`{"paneId":"p2","agent":"claude","cwd":"/nonexistent/project"}]`

// countSourceCollects keeps the real pane matching and replaces the fetch with
// one row, returning how often it ran.
func countSourceCollects(t *testing.T) *int {
	t.Helper()
	calls := new(int)
	original := displayAccountSources
	t.Cleanup(func() { displayAccountSources = original })
	displayAccountSources = func(cfg setup.PluginConfig) []limits.QuotaAccountSource {
		sources := original(cfg)
		for i := range sources {
			sources[i].Collect = func(nowMs int64) []limits.ProviderLimits {
				*calls++
				return []limits.ProviderLimits{{ProviderID: "proxy-a", Label: "proxy account", Source: "test", Configured: true, FetchedAtMs: nowMs}}
			}
		}
		return sources
	}
	return calls
}

func collectV1(t *testing.T, args ...string) limits.CollectReport {
	t.Helper()
	raw := captureStdout(t, func() {
		runCollectJSON(append([]string{"--format", "v1"}, args...), testPluginConfig())
	})
	var report limits.CollectReport
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatalf("decode %q: %v", raw, err)
	}
	return report
}

func reportRowIDs(report limits.CollectReport) string {
	ids := make([]string, len(report.Providers))
	for i, row := range report.Providers {
		ids[i] = row.ProviderID
	}
	return strings.Join(ids, ",")
}

func TestCollectAccountSources(t *testing.T) {
	const claudeOnly = "[ui]\nproviders = [\"claude\"]\n"
	for _, tc := range []struct {
		name, config, base string
		args               []string
		wantCalls          int
		wantRows           string
	}{
		{name: "all", config: claudeOnly + sourceProxyConfig, args: []string{"--all"}, wantCalls: 1, wantRows: "claude,proxy-a"},
		// Both panes are pay-as-you-go through the proxy, so the local row
		// stays hidden as before.
		{name: "two proxied panes", config: claudeOnly + sourceProxyConfig, base: sourceProxyURL, args: []string{"--panes", twoClaudePanesJSON}, wantCalls: 1, wantRows: "proxy-a"},
		{name: "one direct pane", config: claudeOnly + sourceProxyConfig, args: []string{"--panes", projectPaneJSON}, wantRows: "claude"},
		{name: "another gateway", config: claudeOnly + sourceProxyConfig, base: "http://gateway.example.invalid", args: []string{"--panes", projectPaneJSON}},
		{name: "no panes", config: claudeOnly + sourceProxyConfig, base: sourceProxyURL, args: []string{"--panes", "[]"}},
		// The fake herdr fails, so the pane list is unknown.
		{name: "panes unknown", config: claudeOnly + sourceProxyConfig, base: sourceProxyURL},
		{name: "no URL", config: claudeOnly, args: []string{"--all"}, wantRows: "claude"},
		{name: "family disabled", config: "[ui]\nproviders = [\"codex\"]\n" + sourceProxyConfig, base: sourceProxyURL, args: []string{"--all"}, wantRows: "codex"},
		{name: "empty family list", config: "[ui]\nproviders = []\n" + sourceProxyConfig, base: sourceProxyURL, args: []string{"--all"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateHostEnv(t, tc.config, 40)
			t.Setenv("ANTHROPIC_BASE_URL", tc.base)
			calls := countSourceCollects(t)

			report := collectV1(t, append([]string{"--quotas-only"}, tc.args...)...)

			if *calls != tc.wantCalls || reportRowIDs(report) != tc.wantRows {
				t.Fatalf("calls=%d rows=%q, want %d %q", *calls, reportRowIDs(report), tc.wantCalls, tc.wantRows)
			}
		})
	}
}

// Without a family policy the billing filter is an id allowlist.
func TestCollectAccountSourcesWithoutFamilyPolicy(t *testing.T) {
	isolateHostEnv(t, sourceProxyConfig, 40)
	t.Setenv("ANTHROPIC_BASE_URL", sourceProxyURL)
	calls := countSourceCollects(t)

	report := collectV1(t, "--quotas-only", "--panes", projectPaneJSON)

	if *calls != 1 || reportRowIDs(report) != "proxy-a" {
		t.Fatalf("calls=%d rows=%q, want the proxy account only", *calls, reportRowIDs(report))
	}
}

func TestLimitsPaneShowsAccountSources(t *testing.T) {
	isolateHostEnv(t, sourceProxyConfig, 40)
	calls := countSourceCollects(t)
	cfg := testPluginConfig()

	out := captureStdout(t, func() {
		if err := runLimitsPane([]string{"--once", "--all"}, cfg, ""); err != nil {
			t.Error(err)
		}
	})

	if *calls != 1 || !strings.Contains(string(out), "proxy account") {
		t.Fatalf("calls=%d, panel:\n%s", *calls, out)
	}
}

func TestNotifyNeverCollectsAccountSources(t *testing.T) {
	isolateHostEnv(t, "[notify]\nenabled = true\n"+sourceProxyConfig, 85)
	t.Setenv("ANTHROPIC_BASE_URL", sourceProxyURL)
	calls := countSourceCollects(t)

	captureStdout(t, func() {
		runNotify(testPluginConfig())
		runNotifyJSON([]string{"--panes", projectPaneJSON}, testPluginConfig())
	})

	if *calls != 0 {
		t.Fatalf("notifications collected account sources %d times", *calls)
	}
}
