/**
 * UsageProvider for Kilo Code.
 *
 * Herdr's Kilo integration reports agent_session.kind=id with a `ses_…` id,
 * the same shape Codex and OpenCode report, so resolution is keyed on that id
 * and falls back to the pane cwd only when the reported id no longer exists.
 */
package kilo

import (
	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/provider"
)

type usageProvider struct{ provider.FuncProvider }

// Provider is the Kilo Code UsageProvider.
var Provider = usageProvider{provider.FuncProvider{
	ID:   "kilo",
	Func: resolveKiloUsage,
}}

func resolveKiloUsage(input provider.UsageResolveInput) *core.ContextUsage {
	return ResolveUsageForKilo(provider.SessionID(input), input.Cwd)
}

func (usageProvider) DescribeLimitWindow(id string, observedMinutes int) (provider.LimitWindowDescriptor, bool) {
	if id == "kilo-pass:subscription:1mo" {
		return provider.FixedLimitWindow(id, provider.LimitWindowTertiary, 43200, observedMinutes), true
	}
	return provider.LimitWindowDescriptor{}, false
}

var _ provider.LimitWindowDescriber = Provider
