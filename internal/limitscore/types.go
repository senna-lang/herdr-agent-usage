/**
 * Per-provider rate-limit snapshot used for display.
 *
 * Lives below internal/limits and every provider package: both sides need
 * ProviderLimits (limits to render it, provider adapters to construct it), so
 * it cannot live in internal/limits itself without an import cycle. See
 * windowpool.go for the account-window pool that also lives here for the
 * same reason.
 */
package limitscore

import providercontract "github.com/senna-lang/herdr-agent-usage/internal/provider"

// RunOutEstimate projects when a window will be exhausted at the recently
// observed consumption pace (approach B). Attached to a window after the
// history pass; the formatter only reads it.
type RunOutEstimate struct {
	// MinutesToEmpty until empty. 0 means already empty.
	MinutesToEmpty float64 `json:"minutesToEmpty"`
	// EmptyBeforeReset is true when projected to empty before its reset (only then warn).
	EmptyBeforeReset bool `json:"emptyBeforeReset"`
}

// LimitScope is shared by the adapter contract and the canonical snapshot.
type LimitScope = providercontract.LimitScope

// WindowFromDescriptor applies the same normalized metadata to native and
// borrowed readings. Missing measurements stay absent.
func WindowFromDescriptor(d providercontract.LimitWindowDescriptor, used float64) LimitWindow {
	w := LimitWindow{ID: d.ID, Scope: d.Scope, Slot: d.Slot, UsedPercentage: used}
	if d.WindowMinutes > 0 {
		minutes := d.WindowMinutes
		w.WindowMinutes = &minutes
	}
	return w
}

// LimitWindow is one rate-limit window snapshot.
type LimitWindow struct {
	// ID is the adapter's stable account-local meter key, never a display label.
	ID    string      `json:"id,omitempty"`
	Scope *LimitScope `json:"scope,omitempty"`
	// Slot preserves legacy notification and sidebar policy. Zero means extra.
	Slot providercontract.LimitWindowSlot `json:"slot,omitempty"`
	// UsedPercentage (0-100). Remaining display = 100 - used.
	UsedPercentage float64 `json:"usedPercentage"`
	// ResetsAt is unix epoch seconds. Nil when unknown.
	ResetsAt *int64 `json:"resetsAt,omitempty"`
	// WindowMinutes hints the window length for display labels.
	WindowMinutes *int `json:"windowMinutes,omitempty"`

	// RunOut projection from the recent-pace history pass. Nil when there is
	// not enough history, the pace is flat/negative, or it holds until reset.
	RunOut *RunOutEstimate `json:"runOut,omitempty"`
}

// ProviderLimits is a per-provider rate-limit snapshot used for display.
type ProviderLimits struct {
	ProviderID string
	Label      string
	// Windows are in adapter order, with absent readings omitted.
	Windows     []LimitWindow
	PlanType    *string
	Source      string
	FetchedAtMs int64
	Note        *string
	// PaneActivity is per-pane token activity share over the smallest window.
	PaneActivity *ProviderPaneActivity
	// GroupLabel nests this entry under one shared heading in the panel
	// (e.g. multiple configured Claude accounts under "Claude") instead of
	// its own top-level block. Only takes effect when 2+ entries share the
	// same non-empty GroupLabel; a lone entry renders as if it were empty.
	GroupLabel string
	// AccountLabel is shown in place of Label for the per-account line inside
	// a group (e.g. the account's real login email), so members sharing one
	// GroupLabel stay distinguishable. Ignored outside a group.
	AccountLabel string
	// ProfileID, ProfileLabel and Identity name the configured account this
	// entry was collected for, as separate facts rather than folded into
	// Label/AccountLabel: the id and label from its [[<family>.profiles]]
	// entry (or the family default), and the most specific identity the
	// adapter can show (e.g. the account's home directory or login email).
	// Empty for providers without per-account profiles.
	ProfileID    string
	ProfileLabel string
	Identity     string
	// CurrentLoginEmail is optional local login information for display. It
	// does not identify which account a quota reading belongs to.
	CurrentLoginEmail string `json:",omitempty"`
	// RoutedOnly marks windows that belong to an account another harness uses.
	// Only panes routed to that account draw on them; ForPane drops them elsewhere.
	RoutedOnly bool `json:",omitempty"`
	// Account is the opaque join key for one family when the adapter can prove
	// the account, else "". It is not a display email and never a path: two
	// entries of one family with the same Account are the same account seen
	// through two config dirs.
	Account string
	// SameAccountAs is the ProviderID of an earlier entry (in collection
	// order) of the same family and Account. Renderers fold this entry into
	// that one instead of showing the account twice, and toasts skip it.
	SameAccountAs string
	// Family is the provider family this entry belongs to (the registered
	// agent id: "claude", "codex", ...), shared by every configured account
	// of that provider while ProviderID is per account.
	Family string
	// StaleMinutes is set when the windows come from an observation older
	// than the adapter's freshness bound (the same age the "stale ~Nm ago"
	// Note reports). Nil means fresh or unknown.
	StaleMinutes *int
	// Configured is true when the entry comes from an explicit
	// [[<family>.profiles]] entry rather than the implicit default.
	Configured bool
	// InUse says the provider is in use on this machine (see
	// limits.MarkInUse); hosts hide entries that are not.
	InUse bool
	// Installed is adapter evidence that this harness is present, independent
	// of a successful reading. MarkInUse treats it as in use. Adapters set it;
	// the shared check does not branch on provider id.
	Installed bool
	// NoReadingYet marks an entry whose source simply has not recorded a
	// reading yet (the agent has not run with this account), as opposed to
	// a broken or missing source.
	NoReadingYet bool
	// Home is the account's config/home directory (a Claude config_dir, a
	// CODEX_HOME, ...), where its agent writes the readings this entry is
	// collected from. Empty for providers without per-account profiles.
	Home string
	// Action is the command the user must run to restore this provider's
	// data (e.g. "grok login"), when the adapter knows one. Empty otherwise.
	Action string
}

// Status is the provider-neutral health of one ProviderLimits entry, so a
// renderer can choose its look without parsing the free-text Note.
type Status string

const (
	// StatusOK has at least one window and no freshness or login problem.
	StatusOK Status = "ok"
	// StatusStale has windows, but they are older than the freshness bound.
	StatusStale Status = "stale"
	// StatusNeedsLogin needs the user to run Action before data can return.
	StatusNeedsLogin Status = "needs-login"
	// StatusNoData has no windows only because the agent has not recorded
	// a reading for this account yet; it fills in once the agent runs.
	StatusNoData Status = "no-data"
	// StatusUnavailable has no windows and no known fix.
	StatusUnavailable Status = "unavailable"
)

// AllStatuses lists every Status, for exhaustive contract tests.
var AllStatuses = []Status{StatusOK, StatusStale, StatusNeedsLogin, StatusNoData, StatusUnavailable}

// InSlot returns a copy carrying the legacy policy slot, not an identity.
func (w LimitWindow) InSlot(slot providercontract.LimitWindowSlot) LimitWindow {
	w.Slot = slot
	return w
}

// WindowsFromSlots normalizes sparse adapter readings once at the boundary.
func WindowsFromSlots(primary, secondary, tertiary *LimitWindow, extra ...*LimitWindow) []LimitWindow {
	slots := [...]*LimitWindow{slotPrimary: primary, slotSecondary: secondary, slotTertiary: tertiary}
	count := len(extra)
	for _, w := range slots {
		if w != nil {
			count++
		}
	}
	if count == 0 {
		return nil
	}
	windows := make([]LimitWindow, 0, count)
	for slot, w := range slots {
		if w != nil {
			windows = append(windows, w.InSlot(windowSlot(slot)))
		}
	}
	for _, w := range extra {
		if w != nil {
			windows = append(windows, w.InSlot(slotNone))
		}
	}
	return windows
}

func windowBySlot(windows []LimitWindow, slot windowSlot) *LimitWindow {
	for i := range windows {
		if windows[i].Slot == slot {
			return &windows[i]
		}
	}
	return nil
}

// Window returns a fixed policy slot or nil. List consumers iterate Windows instead.
func (p ProviderLimits) Window(slot providercontract.LimitWindowSlot) *LimitWindow {
	return windowBySlot(p.Windows, slot)
}

// HasWindows reports whether any limit window is present.
func (p ProviderLimits) HasWindows() bool { return len(p.Windows) != 0 }

// ForPane returns the snapshot as shown to a pane. Routed-only windows are
// withheld from panes that do not draw on that account.
func (p ProviderLimits) ForPane(routed bool) ProviderLimits {
	if !p.RoutedOnly || routed {
		return p
	}
	p.Windows = nil
	return p
}

// Status derives the entry's health from the structured fields adapters set
// (Action, StaleMinutes, windows); it never inspects Note. A required login
// wins over staleness because old windows cannot refresh until it is done.
func (p ProviderLimits) Status() Status {
	switch {
	case p.Action != "":
		return StatusNeedsLogin
	case !p.HasWindows() && p.NoReadingYet:
		return StatusNoData
	case !p.HasWindows():
		return StatusUnavailable
	case p.StaleMinutes != nil:
		return StatusStale
	default:
		return StatusOK
	}
}

// ProviderPaneActivity is windowed per-pane activity for one provider.
type ProviderPaneActivity struct {
	// WindowMinutes used for the aggregation.
	WindowMinutes int
	TotalTokens   int
	Panes         []PaneActivityShare
}

// PaneActivityShare is a pane's share of provider activity.
type PaneActivityShare struct {
	PaneID string
	Label  string
	Tokens float64
	// SharePercent is 0-100. Zero when the sum is zero.
	SharePercent float64
}
