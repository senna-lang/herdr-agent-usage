/**
 * UsageProvider for Grok Build.
 *
 * When no session is provided, falls back to pane cwd combined with
 * unique live entries in active_sessions.json, then the most recent
 * historical session if nothing is live.
 */

package grok

import (
	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/provider"
)

// Provider is the Grok UsageProvider.
var Provider = paneProfileProvider{provider.FuncProvider{
	ID:   "grok",
	Func: resolveGrokUsage,
}}

func resolveGrokUsage(input provider.UsageResolveInput) *core.ContextUsage {
	return ResolveUsageForGrok(provider.SessionID(input), input.Cwd)
}

func (paneProfileProvider) DescribeLimitWindow(id string, observedMinutes int) (provider.LimitWindowDescriptor, bool) {
	switch id {
	case "xai-oauth:credits:1w":
		return provider.FixedLimitWindow(id, provider.LimitWindowPrimary, 10080, observedMinutes), true
	case "xai-oauth:included:1mo":
		return provider.FixedLimitWindow(id, provider.LimitWindowSecondary, 43200, observedMinutes), true
	}
	return provider.LimitWindowDescriptor{}, false
}

var _ provider.LimitWindowDescriber = Provider
