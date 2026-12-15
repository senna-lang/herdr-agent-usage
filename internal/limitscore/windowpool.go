/**
 * Account-keyed pool of rate-limit window observations.
 *
 * A rate-limit window belongs to the ACCOUNT, not to the agent that happened
 * to observe it. codexlimits.go already states this for Codex ("rate limits
 * are account-wide: every session records the same primary/secondary
 * window"), and it holds for every provider here. Yet each collector binds
 * its data source to one vendor CLI's private files, so an account driven
 * through another harness reports "no data" even when its real windows sit
 * on disk, recorded by whoever did make the request.
 *
 * This pool closes that gap: observations are keyed by (provider, account),
 * and a collector whose own sources are empty borrows the newest observation
 * for ITS account from any observer.
 *
 * Two rules are load-bearing, because a wrong borrow is worse than an honest
 * blank:
 *   1. The account join is strict — a borrow that cannot be shown to concern
 *      the same account is refused (SelectAccountWindows).
 *   2. A borrowed row always names its observer, its account (or says the
 *      account is unverified), and its age (BorrowedProviderLimits). It must
 *      never render as first-hand current data.
 */
package limitscore

import (
	"slices"
	"sort"
	"strconv"
	"strings"

	providercontract "github.com/senna-lang/herdr-agent-usage/internal/provider"
	"github.com/senna-lang/herdr-agent-usage/internal/providers"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/omp"
)

// AccountWindows is one agent's observation of one account's windows.
type AccountWindows struct {
	// ProviderID is the collector id this observation feeds (claude, codex,
	// grok, opencode) — not the harness that recorded it.
	ProviderID string
	// AccountKey is the observer's raw account key. It is NOT an identity:
	// OMP composes it from the credential shape, so one account appears under
	// several keys ("oauth|account:…|email:…" and "oauth|secret:…").
	AccountKey string
	// AccountID and Email are the stable identity, when the observer has one.
	AccountID string
	Email     string
	Windows   []LimitWindow
	// ObservedAtMs is when the observing agent saw these numbers.
	ObservedAtMs int64
	// Observer names who recorded it, for display attribution.
	Observer string
}

// hasWindow reports whether the observation carries anything displayable.
func (a AccountWindows) hasWindow() bool {
	return len(a.Windows) != 0
}

// identity collapses the observer's keys to one stable account identity.
func (a AccountWindows) identity() string {
	if a.AccountID != "" {
		return a.AccountID
	}
	if a.Email != "" {
		return strings.ToLower(a.Email)
	}
	return a.AccountKey
}

// identified reports whether the observer named the account at all. An
// unidentified observation can be neither confirmed nor refuted against a
// wanted account.
func (a AccountWindows) identified() bool {
	return a.AccountID != "" || a.Email != ""
}

// identifies reports whether this observation belongs to account want, which
// may be an email or an account id.
func (a AccountWindows) identifies(want string) bool {
	want = strings.ToLower(strings.TrimSpace(want))
	if want == "" {
		return false
	}
	if strings.EqualFold(a.Email, want) || strings.EqualFold(a.AccountID, want) {
		return true
	}
	// OMP embeds both inside its composed key.
	return strings.Contains(strings.ToLower(a.AccountKey), want)
}

type windowSlot = providercontract.LimitWindowSlot

const (
	slotNone      = providercontract.LimitWindowNone
	slotPrimary   = providercontract.LimitWindowPrimary
	slotSecondary = providercontract.LimitWindowSecondary
	slotTertiary  = providercontract.LimitWindowTertiary
)

// describeLimitWindow delegates both recognition and normalization to the
// registered quota owner. A label alone cannot establish a supported meter.
func describeLimitWindow(providerID, id string, observedMinutes int) (providercontract.LimitWindowDescriptor, bool) {
	p, ok := providers.FindProvider(providerID).(providercontract.LimitWindowDescriber)
	if !ok {
		return providercontract.LimitWindowDescriptor{}, false
	}
	return p.DescribeLimitWindow(id, observedMinutes)
}

// windowMinutesFromLabel returns the duration explicitly recorded by OMP.
func windowMinutesFromLabel(label string) int {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "5h", "5 hour", "5 hours":
		return 300
	case "7d", "7 day", "7 days", "weekly":
		return 10080
	case "30d", "30 day", "30 days", "monthly":
		return 43200
	default:
		return 0
	}
}

// windowFromUsageFraction converts an OMP row to a display window. The
// fraction may exceed 1 for an exhausted window; remaining cannot go
// negative, so it clamps at fully used. resets_at is epoch ms upstream and
// epoch seconds in LimitWindow.
func windowFromUsageFraction(usedFraction float64, resetsAtMs int64, d providercontract.LimitWindowDescriptor) *LimitWindow {
	used := usedFraction * 100
	if used < 0 {
		used = 0
	}
	if used > 100 {
		used = 100
	}
	w := WindowFromDescriptor(d, used)
	if resetsAtMs > 0 {
		sec := resetsAtMs / 1000
		w.ResetsAt = &sec
	}
	return &w
}

// AccountWindowsFromOMP folds OMP's usage_history rows into per-account
// observations.
//
// Rows reach a collector through the one shared route table
// (SubscriptionRouteForProviderAuth): a usage_history row only exists for a
// subscription account, which is what "oauth" asserts there. Providers the
// table does not route are skipped rather than guessed.
func AccountWindowsFromOMP(rows []omp.UsageWindow) []AccountWindows {
	// Oldest first, so a newer row for the same slot overwrites an older one.
	ordered := slices.Clone(rows)
	sort.SliceStable(ordered, func(i, j int) bool {
		a, b := ordered[i], ordered[j]
		if a.RecordedAtMs != b.RecordedAtMs {
			return a.RecordedAtMs < b.RecordedAtMs
		}
		// Break simultaneous observations by source key, not input/query order.
		if a.LimitID != b.LimitID {
			return a.LimitID > b.LimitID
		}
		return a.AccountKey > b.AccountKey
	})

	type key struct{ provider, account string }
	index := make(map[key]*AccountWindows)
	order := make([]key, 0, len(ordered))

	for _, row := range ordered {
		route, ok := SubscriptionRouteForProviderAuth(row.Provider, "oauth")
		if !ok {
			continue
		}
		descriptor, ok := describeLimitWindow(route.CollectorProviderID, row.LimitID, windowMinutesFromLabel(row.WindowLabel))
		if !ok {
			continue
		}
		candidate := AccountWindows{
			ProviderID: route.CollectorProviderID,
			AccountKey: row.AccountKey,
			AccountID:  row.AccountID,
			Email:      row.Email,
			Observer:   "OMP",
		}
		k := key{route.CollectorProviderID, candidate.identity()}
		acc, seen := index[k]
		if !seen {
			acc = &candidate
			index[k] = acc
			order = append(order, k)
		}
		if acc.Email == "" {
			acc.Email = row.Email
		}
		if acc.AccountID == "" {
			acc.AccountID = row.AccountID
		}
		// Keep the slot winners in observation order until all slots are final.
		// A slot temporarily sharing another's ID may be reused by a new meter.
		for i, w := range acc.Windows {
			if w.Slot == descriptor.Slot {
				acc.Windows = slices.Delete(acc.Windows, i, i+1)
				break
			}
		}
		window := windowFromUsageFraction(row.UsedFraction, row.ResetsAtMs, descriptor)
		acc.Windows = append(acc.Windows, *window)
		if row.RecordedAtMs > acc.ObservedAtMs {
			acc.ObservedAtMs = row.RecordedAtMs
		}
	}

	out := make([]AccountWindows, 0, len(order))
	for _, k := range order {
		acc := index[k]
		// Only equal, non-empty IDs prove a migration. Keep the newest slot.
		for i := len(acc.Windows) - 2; i >= 0; i-- {
			id := acc.Windows[i].ID
			if id != "" && slices.ContainsFunc(acc.Windows[i+1:], func(w LimitWindow) bool { return w.ID == id }) {
				acc.Windows = slices.Delete(acc.Windows, i, i+1)
			}
		}
		sort.Slice(acc.Windows, func(i, j int) bool { return acc.Windows[i].Slot < acc.Windows[j].Slot })
		out = append(out, *acc)
	}
	return out
}

// SelectAccountWindows picks the observation a collector may borrow for
// providerID, or nil when borrowing cannot be shown to concern the right
// account.
//
// wantAccount is the identity the pane bills to, empty when the collector
// cannot name it. The rules, in order:
//   - An exact identity match always wins.
//   - Identities exist for this provider but none match the wanted account →
//     refuse. Showing account A's numbers on a pane billing account B is
//     worse than showing nothing.
//   - Nobody named the account (the observer records some providers by
//     opaque key only) → borrow only when a single account was observed, and
//     let BorrowedProviderLimits label it unverified.
func SelectAccountWindows(observations []AccountWindows, providerID, wantAccount string) *AccountWindows {
	var candidates []AccountWindows
	for _, o := range observations {
		if o.ProviderID == providerID && o.hasWindow() {
			candidates = append(candidates, o)
		}
	}
	if len(candidates) == 0 {
		return nil
	}

	if strings.TrimSpace(wantAccount) != "" {
		var matched []AccountWindows
		anyIdentified := false
		for _, c := range candidates {
			if c.identified() {
				anyIdentified = true
			}
			if c.identifies(wantAccount) {
				matched = append(matched, c)
			}
		}
		switch {
		case len(matched) > 0:
			candidates = matched
		case anyIdentified:
			return nil
		default:
			if !singleAccount(candidates) {
				return nil
			}
		}
	} else if !singleAccount(candidates) {
		return nil
	}

	newest := candidates[0]
	for _, c := range candidates[1:] {
		if c.ObservedAtMs > newest.ObservedAtMs {
			newest = c
		}
	}
	return &newest
}

// singleAccount reports whether every candidate is the same account.
func singleAccount(candidates []AccountWindows) bool {
	first := candidates[0].identity()
	for _, c := range candidates[1:] {
		if c.identity() != first {
			return false
		}
	}
	return true
}

// observationAge renders how long ago an observation was taken.
func observationAge(observedAtMs, nowMs int64) string {
	minutes := int((nowMs - observedAtMs) / 60_000)
	if minutes < 1 {
		return "just now"
	}
	if minutes < 60 {
		return "~" + strconv.Itoa(minutes) + "m ago"
	}
	return "~" + strconv.Itoa(minutes/60) + "h ago"
}

// BorrowedProviderLimits renders another agent's observation as this
// provider's row. Attribution, account and age are not optional: without them
// a borrowed number is indistinguishable from a first-hand one.
func BorrowedProviderLimits(o AccountWindows, providerID, label string, nowMs int64) ProviderLimits {
	account := "account unverified"
	if o.Email != "" {
		account = "account " + o.Email
	}
	// An observation with no timestamp is dated "now" so the row is not
	// treated as stale, and its age is reported as unknown rather than
	// computed from the epoch — the row must not claim both at once.
	age := "age unknown"
	fetched := nowMs
	if o.ObservedAtMs > 0 {
		age = observationAge(o.ObservedAtMs, nowMs)
		fetched = o.ObservedAtMs
	}
	note := strings.Join([]string{account, "via " + o.Observer, age}, " · ")
	return ProviderLimits{
		ProviderID:  providerID,
		Label:       label,
		Windows:     o.Windows,
		Source:      strings.ToLower(o.Observer) + " usage_history",
		FetchedAtMs: fetched,
		Note:        &note,
	}
}
