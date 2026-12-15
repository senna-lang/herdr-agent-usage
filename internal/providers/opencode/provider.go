/**
 * UsageProvider for OpenCode.
 *
 * When the herdr integration is present, uses the session id from
 * agent_session.kind=id. Otherwise, matches session.directory against the
 * pane cwd and picks the most recent session.
 */
package opencode

import (
	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/provider"
)

// Provider is the OpenCode UsageProvider.
var Provider = paneProfileProvider{provider.FuncProvider{
	ID:   "opencode",
	Func: resolveOpenCodeUsage,
}}

func resolveOpenCodeUsage(input provider.UsageResolveInput) *core.ContextUsage {
	return ResolveUsageForOpenCode(provider.SessionID(input), input.Cwd)
}

func (paneProfileProvider) DescribeLimitWindow(id string, observedMinutes int) (provider.LimitWindowDescriptor, bool) {
	switch id {
	case "rolling-5h":
		return provider.FixedLimitWindow(id, provider.LimitWindowPrimary, 300, observedMinutes), true
	case "weekly":
		return provider.FixedLimitWindow(id, provider.LimitWindowSecondary, 10080, observedMinutes), true
	case "monthly":
		return provider.FixedLimitWindow(id, provider.LimitWindowTertiary, 43200, observedMinutes), true
	}
	return provider.LimitWindowDescriptor{}, false
}

var _ provider.LimitWindowDescriber = Provider
