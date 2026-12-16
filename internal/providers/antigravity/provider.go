/**
 * UsageProvider for the Antigravity CLI (`agy`).
 *
 * Antigravity exposes context occupancy and weekly quota only through its
 * statusLine, the same delivery mechanism Cursor uses; see the package
 * comment on snapshot.go for why no on-disk usage file is read directly. It
 * is registered as CapOwnsSubscriptionQuota: unlike Cursor, its statusLine
 * payload includes account-wide quota windows (see
 * internal/limits/antigravitylimits.go), so it owns a subscription quota in
 * addition to context.
 */
package antigravity

import (
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/provider"
)

type usageProvider struct{ provider.FuncProvider }

// Provider is the Antigravity CLI UsageProvider.
var Provider = usageProvider{provider.FuncProvider{
	ID:   "agy",
	Func: resolveAntigravityUsage,
}}

func nowUnixMs() int64 { return time.Now().UnixMilli() }

func (usageProvider) DescribeLimitWindow(id string, observedMinutes int) (provider.LimitWindowDescriptor, bool) {
	var slot provider.LimitWindowSlot
	var scope provider.LimitScope
	switch id {
	case "gemini-weekly":
		slot = provider.LimitWindowPrimary
		scope = provider.LimitScope{ID: "gemini", Label: "Gemini"}
	case "3p-weekly":
		slot = provider.LimitWindowSecondary
		scope = provider.LimitScope{ID: "3p", Label: "Third-party"}
	default:
		return provider.LimitWindowDescriptor{}, false
	}
	d := provider.FixedLimitWindow(id, slot, 10080, observedMinutes)
	d.Scope = &scope
	return d, true
}

var _ provider.LimitWindowDescriber = Provider
