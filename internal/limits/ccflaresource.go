/**
 * Offers the accounts of a better-ccflare proxy
 * (https://github.com/tombii/better-ccflare) as a Claude quota account source
 * and decides whether an open Claude pane talks to that proxy.
 */
package limits

import (
	"net/url"
	"strings"
	"sync"

	"github.com/senna-lang/herdr-agent-usage/internal/providers/claude"
	"github.com/senna-lang/herdr-agent-usage/internal/setup"
)

// CcflareAccountSources returns the account source of the [ccflare] proxy, or
// none without a URL. Building it reads neither the proxy nor its cache.
func CcflareAccountSources(cfg setup.CcflareConfig) []QuotaAccountSource {
	if cfg.URL == "" {
		return nil
	}
	return []QuotaAccountSource{{
		Family:      claudeFamily,
		MatchesPane: claudePaneMatcher(cfg.URL),
		Collect: func(nowMs int64) []ProviderLimits {
			return CollectCcflareAccounts(nowMs, CollectCcflareOptions{URL: cfg.URL})
		},
	}}
}

// claudePaneMatcher matches Claude panes whose effective API endpoint is
// rawURL. It reports which proxy a pane uses, never which account.
func claudePaneMatcher(rawURL string) func(OpenPaneSnapshot) bool {
	want, wantOK := parseAPIEndpoint(rawURL)
	profiles := sync.OnceValue(ResolvedClaudeProfiles)
	return func(pane OpenPaneSnapshot) bool {
		if !wantOK {
			return false
		}
		got, ok := claudePaneEndpoint(profiles(), pane)
		return ok && got == want
	}
}

// claudePaneEndpoint is the API endpoint a Claude pane is configured for. A
// pane whose profile cannot be resolved may run any of them, so its endpoint is
// known only when every profile yields the same one. It is unknown for another
// agent or a pane without a working directory.
func claudePaneEndpoint(profiles []claude.ClaudeProfile, pane OpenPaneSnapshot) (apiEndpoint, bool) {
	harness := agentToProvider[strings.ToLower(pane.Agent)]
	cwd := cwdStr(pane)
	// Without cwd the project settings, which can override the base URL, would
	// be read relative to this process.
	if harness != claudeFamily || cwd == "" {
		return apiEndpoint{}, false
	}
	pane.Agent = harness
	candidates := profiles
	if id, ok := BuildHarnessPaneProviderResolver(profiles, nil, nil, nil).ProviderID(pane); ok {
		profile, found := profileByIDIn(profiles, id)
		if !found {
			return apiEndpoint{}, false
		}
		candidates = []claude.ClaudeProfile{profile}
	}
	var common apiEndpoint
	for i, profile := range candidates {
		endpoint, ok := claudeProfileEndpoint(profile, cwd)
		if !ok || (i > 0 && endpoint != common) {
			return apiEndpoint{}, false
		}
		common = endpoint
	}
	return common, len(candidates) > 0
}

// claudeProfileEndpoint is the API endpoint of one profile in a project. It is
// unknown for a cloud backend or a missing or unusable base URL.
func claudeProfileEndpoint(profile claude.ClaudeProfile, cwd string) (apiEndpoint, bool) {
	env := loadClaudeEnvIn(profile.ConfigDir, cwd)
	if claudeCloudSelected(env) {
		return apiEndpoint{}, false
	}
	return parseAPIEndpoint(env["ANTHROPIC_BASE_URL"])
}

// claudeCloudSelected reports a cloud deployment flag. Such a pane does not
// send its requests to ANTHROPIC_BASE_URL.
func claudeCloudSelected(env map[string]string) bool {
	for _, key := range []string{
		"CLAUDE_CODE_USE_BEDROCK",
		"CLAUDE_CODE_USE_MANTLE",
		"CLAUDE_CODE_USE_VERTEX",
		"CLAUDE_CODE_USE_FOUNDRY",
	} {
		if envTruthy(env, key) {
			return true
		}
	}
	return false
}

// apiEndpoint is the comparable form of a base URL.
type apiEndpoint struct{ scheme, host, port, path string }

// parseAPIEndpoint normalizes an http(s) base URL: scheme and host case, the
// default port and a trailing slash do not distinguish endpoints.
func parseAPIEndpoint(raw string) (apiEndpoint, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return apiEndpoint{}, false
	}
	var defaultPort string
	switch u.Scheme {
	case "http":
		defaultPort = "80"
	case "https":
		defaultPort = "443"
	default:
		return apiEndpoint{}, false
	}
	port := u.Port()
	if port == "" {
		port = defaultPort
	}
	return apiEndpoint{u.Scheme, strings.ToLower(u.Hostname()), port, strings.TrimRight(u.EscapedPath(), "/")}, true
}
