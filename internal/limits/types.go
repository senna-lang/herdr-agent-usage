/**
 * Per-provider rate-limit snapshot used for display.
 *
 * The concrete definitions live in internal/limitscore, one layer below both
 * internal/limits and every provider package, since provider adapters must
 * construct ProviderLimits without importing internal/limits (see
 * internal/limitscore/types.go). These aliases keep every existing call site
 * in this package unqualified.
 */
package limits

import (
	"github.com/senna-lang/herdr-agent-usage/internal/limitscore"
	"github.com/senna-lang/herdr-agent-usage/internal/provider"
)

type RunOutEstimate = limitscore.RunOutEstimate

type LimitWindow = limitscore.LimitWindow
type LimitScope = limitscore.LimitScope

const (
	SlotPrimary   = provider.LimitWindowPrimary
	SlotSecondary = provider.LimitWindowSecondary
	SlotTertiary  = provider.LimitWindowTertiary
)

// identifiedWindow stamps an adapter-owned reading before normalization.
func identifiedWindow(w *LimitWindow, id string) *LimitWindow {
	if w != nil {
		w.ID = id
	}
	return w
}

type ProviderLimits = limitscore.ProviderLimits

type ProviderPaneActivity = limitscore.ProviderPaneActivity

type Status = limitscore.Status

const (
	StatusOK          = limitscore.StatusOK
	StatusStale       = limitscore.StatusStale
	StatusNeedsLogin  = limitscore.StatusNeedsLogin
	StatusNoData      = limitscore.StatusNoData
	StatusUnavailable = limitscore.StatusUnavailable
)
