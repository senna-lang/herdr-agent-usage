/**
 * Shared, JSON-free presentation of quota rows for the text panel and the
 * collect v1 document.
 *
 * One ordered walk of the primary, secondary, tertiary and extra windows
 * supplies tags, percents, bar fill, colour band, reset and run-out wording. Only
 * slots the provider reported are presented. The text panel alone adds empty
 * 5h and 7d placeholders when a row has no windows.
 *
 * Display groups are a read-only plan over the original provider slice:
 * indexes stay zero-based into that slice, SameAccountAs duplicates fold
 * only inside one family, and inputs are not modified.
 */
package limits

import (
	"strconv"

	"github.com/senna-lang/herdr-agent-usage/internal/bar"
	"github.com/senna-lang/herdr-agent-usage/internal/core"
)

// windowView is the derived wording for one slot. BarFill is the 0–1
// fraction stored in v1; fill is the 0–100 value the text bar renderer takes.
type windowView struct {
	window   *LimitWindow
	heading  string
	tag      string
	remain   int
	display  int
	fill     float64
	barFill  float64
	band     bar.BarTone
	resetIn  string
	warnText string
}

// displayGroup is one contiguous run of providers that share a heading.
type displayGroup struct {
	Family  string
	Label   string
	Members []displayMember
}

// displayMember points at the original providers index. AlsoIn lists labels of
// folded duplicates in input order, skipping unlabeled rows. AlsoInIndices
// lists every folded row's original index, including unlabeled rows.
type displayMember struct {
	Index         int
	AlsoIn        []string
	AlsoInIndices []int
}

// quotaDuration labels only measured periods. A slot is a routing hint,
// not a duration: e.g. a primary window can itself be weekly.
func quotaDuration(w *LimitWindow) string {
	if w.WindowMinutes == nil || *w.WindowMinutes <= 0 {
		return ""
	}
	m := *w.WindowMinutes
	switch {
	case m == 1440:
		return "24h"
	case m%1440 == 0:
		return strconv.Itoa(m/1440) + "d"
	case m%60 == 0:
		return strconv.Itoa(m/60) + "h"
	default:
		return strconv.Itoa(m) + "m"
	}
}

func scopeName(scope *LimitScope) string {
	if scope == nil {
		return ""
	}
	if scope.Label != "" {
		return scope.Label
	}
	return scope.ID
}

func windowTag(w *LimitWindow) string {
	tag := quotaDuration(w)
	if name := scopeName(w.Scope); name != "" {
		if tag == "" {
			return name
		}
		return name + " " + tag
	}
	if tag == "" {
		return "—"
	}
	return tag
}

// richWindows groups only proven scope IDs within this account. The first
// occurrence determines group order; the report and compact view stay flat.
func richWindows(windows []LimitWindow, percent core.LimitPercent, nowMs int64) []windowView {
	if len(windows) == 0 {
		return []windowView{{tag: "5h"}, {tag: "7d"}}
	}
	groups := make(map[string][]int)
	for i := range windows {
		if scope := windows[i].Scope; scope != nil && scope.ID != "" {
			groups[scope.ID] = append(groups[scope.ID], i)
		}
	}
	out := make([]windowView, 0, len(windows))
	for i := range windows {
		w := &windows[i]
		if w.Scope == nil || len(groups[w.Scope.ID]) < 2 {
			out = append(out, viewWindow(w, percent, nowMs))
			continue
		}
		indices := groups[w.Scope.ID]
		if i != indices[0] {
			continue
		}
		for _, j := range indices {
			view := viewWindow(&windows[j], percent, nowMs)
			if i == j {
				view.heading = scopeName(w.Scope)
			}
			view.tag = quotaDuration(view.window)
			if view.tag == "" {
				view.tag = "—"
			}
			out = append(out, view)
		}
	}
	return out
}

// viewWindow derives the percent, bar, band, reset and warning text.
func viewWindow(w *LimitWindow, percent core.LimitPercent, nowMs int64) windowView {
	view := windowView{window: w, tag: windowTag(w)}
	if percent == "" {
		percent = core.LimitPercentRemaining
	}
	remain := remainingOf(w.UsedPercentage)
	view.remain = remain
	view.display = percent.DisplayPercent(remain)
	view.fill = percent.BarFill(remain)
	view.barFill = view.fill / 100
	view.band = bar.ToneForRemaining(float64(remain))
	if w.ResetsAt != nil && *w.ResetsAt > 0 {
		view.resetIn = formatResetIn(*w.ResetsAt*1000 - nowMs)
	}
	if w.RunOut != nil && w.RunOut.EmptyBeforeReset {
		view.warnText = "empty in ~" + formatShortDuration(w.RunOut.MinutesToEmpty)
	}
	return view
}

// costText is the panel's USD column. It is empty when the backend has no cost.
func costText(hasCost bool, usd float64) string {
	if !hasCost {
		return ""
	}
	return formatCompactCost(usd)
}

// aliasLabel is the profile name shown for a folded duplicate.
func aliasLabel(p ProviderLimits) string {
	if p.ProfileLabel != "" {
		return p.ProfileLabel
	}
	if p.AccountLabel != "" {
		return p.AccountLabel
	}
	return p.Label
}

// groupedMemberLabel is the per-account line under a shared heading.
// Account identity wins over the profile label, then the row label.
// aliasLabel keeps its own order for folded duplicate hints.
func groupedMemberLabel(p ProviderLimits) string {
	if p.AccountLabel != "" {
		return p.AccountLabel
	}
	if p.ProfileLabel != "" {
		return p.ProfileLabel
	}
	return p.Label
}

// familyDisplayLabel is the heading for a family, including a singleton.
// Registered quota families use their collector label. Anything else falls
// back to a non-empty GroupLabel, then the row label. No separate vendor list.
func familyDisplayLabel(p ProviderLimits) string {
	if p.Family != "" {
		if spec := quotaProfileSpecFor(p.Family); spec != nil {
			return spec.label
		}
		for _, spec := range singleCollectorQuotaSpecs {
			if spec.id == p.Family {
				return spec.label
			}
		}
	}
	if p.GroupLabel != "" {
		return p.GroupLabel
	}
	if p.Label != "" {
		return p.Label
	}
	return p.Family
}

// shownInDisplay reports whether a row is drawn. Collected snapshots already
// ran MarkInUse, so the filter is InUse alone: a configured no-reading row is
// in use and stays, and an uninstalled no-reading row stays hidden. Unmarked
// callers show every row, including a zero InUse.
func shownInDisplay(p ProviderLimits, collected bool) bool {
	return !collected || p.InUse
}

type runKey struct {
	kind string
	id   string
}

// groupRunKey splits the slice into contiguous runs. A family change starts
// a new run even when the display label or profile id matches. Untagged rows
// still group by a non-empty GroupLabel. A row with neither stays alone.
func groupRunKey(p ProviderLimits, index int) runKey {
	if p.Family != "" {
		return runKey{kind: "family", id: p.Family}
	}
	if p.GroupLabel != "" {
		return runKey{kind: "legacy", id: p.GroupLabel}
	}
	return runKey{kind: "row", id: strconv.Itoa(index)}
}

// planDisplayGroups builds the ordered group plan. providers is not modified.
// collected selects the InUse filter. Members index the original slice.
// Anchor lookup is family plus id, so an equal id in another family neither
// shadows a same-family anchor nor fences a hidden one.
func planDisplayGroups(providers []ProviderLimits, collected bool) []displayGroup {
	complete := make(map[quotaProvider]struct{}, len(providers))
	visibleKey := make(map[quotaProvider]struct{}, len(providers))
	visible := make([]int, 0, len(providers))
	for i, p := range providers {
		if p.ProviderID != "" {
			complete[quotaProvider{family: p.Family, id: p.ProviderID}] = struct{}{}
		}
		if !shownInDisplay(p, collected) {
			continue
		}
		visible = append(visible, i)
		if p.ProviderID != "" {
			visibleKey[quotaProvider{family: p.Family, id: p.ProviderID}] = struct{}{}
		}
	}
	groups := make([]displayGroup, 0)
	for start := 0; start < len(visible); {
		key := groupRunKey(providers[visible[start]], visible[start])
		end := start + 1
		for end < len(visible) && groupRunKey(providers[visible[end]], visible[end]) == key {
			end++
		}
		first := providers[visible[start]]
		groups = append(groups, displayGroup{
			Family:  first.Family,
			Label:   familyDisplayLabel(first),
			Members: foldMembers(providers, visible[start:end], complete, visibleKey),
		})
		start = end
	}
	return groups
}

// sameFamilyAnchorKey is the earlier row named by SameAccountAs in this
// family. Empty family or id never matches, and the anchor must exist.
func sameFamilyAnchorKey(p ProviderLimits, complete map[quotaProvider]struct{}) (quotaProvider, bool) {
	if p.Family == "" || p.SameAccountAs == "" {
		return quotaProvider{}, false
	}
	key := quotaProvider{family: p.Family, id: p.SameAccountAs}
	_, ok := complete[key]
	return key, ok
}

// foldMembers keeps the first earlier visible anchor in this run. Otherwise
// visible copies fold into the first visible copy only when the same-family
// original is hidden. A visible same-family anchor in another run blocks
// that fallback. Rows with no family, or no existing same-family anchor, stay
// unfolded.
func foldMembers(providers []ProviderLimits, idxs []int, complete, visibleKey map[quotaProvider]struct{}) []displayMember {
	inRun := make(map[quotaProvider]struct{}, len(idxs))
	for _, i := range idxs {
		p := providers[i]
		if p.ProviderID != "" {
			inRun[quotaProvider{family: p.Family, id: p.ProviderID}] = struct{}{}
		}
	}
	kept := make(map[quotaProvider]int, len(idxs))
	members := make([]displayMember, 0, len(idxs))
	for _, i := range idxs {
		p := providers[i]
		anchor, same := sameFamilyAnchorKey(p, complete)
		if same {
			if pos, ok := kept[anchor]; ok {
				recordFold(members, pos, i, p)
				continue
			}
		}
		members = append(members, displayMember{Index: i, AlsoIn: []string{}})
		pos := len(members) - 1
		if p.ProviderID != "" {
			kept[quotaProvider{family: p.Family, id: p.ProviderID}] = pos
		}
		// The original is not in this run and not visible elsewhere, so later
		// copies fold into this first visible row.
		if _, inThisRun := inRun[anchor]; same && !inThisRun {
			if _, shown := visibleKey[anchor]; !shown {
				kept[anchor] = pos
			}
		}
	}
	return members
}

// recordFold appends one folded row. Unlabeled rows stay out of AlsoIn and
// still contribute their original index.
func recordFold(members []displayMember, pos, index int, p ProviderLimits) {
	if label := aliasLabel(p); label != "" {
		members[pos].AlsoIn = append(members[pos].AlsoIn, label)
	}
	members[pos].AlsoInIndices = append(members[pos].AlsoInIndices, index)
}
