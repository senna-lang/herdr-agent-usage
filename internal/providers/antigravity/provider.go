/**
 * UsageProvider for the Antigravity CLI (`agy`).
 *
 * Antigravity supplies context occupancy and account quota through its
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

// QuotaWindows lists the statusLine meters in report order. Only the
// weekly meters own legacy slots. Each pool shares a scope across periods.
func QuotaWindows() []provider.LimitWindowDescriptor {
	gemini := &provider.LimitScope{ID: "gemini", Label: "Gemini"}
	thirdParty := &provider.LimitScope{ID: "3p", Label: "Third-party"}
	return []provider.LimitWindowDescriptor{
		{ID: "gemini-weekly", Scope: gemini, Slot: provider.LimitWindowPrimary, WindowMinutes: 10080},
		{ID: "3p-weekly", Scope: thirdParty, Slot: provider.LimitWindowSecondary, WindowMinutes: 10080},
		{ID: "gemini-5h", Scope: gemini, WindowMinutes: 300},
		{ID: "3p-5h", Scope: thirdParty, WindowMinutes: 300},
	}
}

func (usageProvider) DescribeLimitWindow(id string, observedMinutes int) (provider.LimitWindowDescriptor, bool) {
	for _, meter := range QuotaWindows() {
		if meter.ID == id {
			d := provider.FixedLimitWindow(id, meter.Slot, meter.WindowMinutes, observedMinutes)
			d.Scope = meter.Scope
			return d, true
		}
	}
	return provider.LimitWindowDescriptor{}, false
}

var _ provider.LimitWindowDescriber = Provider
