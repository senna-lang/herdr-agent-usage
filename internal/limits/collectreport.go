/**
 * The versioned JSON contract of `usagebar collect --format v1`.
 *
 * The legacy `collect` output uses Go field names. This view is a separate,
 * explicitly tagged document for programs that render the panel themselves
 * (the herdr-app mod): it carries the same facts plus the derived values the
 * text panel computes (window tag, remaining percent, colour band, reset and
 * run-out wording, status), so every renderer shows the same words.
 *
 * Adding a field is compatible; renaming or removing one requires bumping
 * CollectReportVersion.
 */
package limits

import (
	"github.com/senna-lang/herdr-agent-usage/internal/bar"
	"github.com/senna-lang/herdr-agent-usage/internal/core"
)

// CollectReportVersion is the contract version written as "version".
const CollectReportVersion = 1

// CollectFilter names which providers a report was collected for.
type CollectFilter string

const (
	// CollectFilterOpenPanes keeps providers with an open agent pane.
	CollectFilterOpenPanes CollectFilter = "open-panes"
	// CollectFilterAll keeps every configured provider.
	CollectFilterAll CollectFilter = "all"
)

// CollectReport is the top-level v1 document.
type CollectReport struct {
	Version       int                 `json:"version"`
	GeneratedAtMs int64               `json:"generatedAtMs"`
	Filter        CollectFilter       `json:"filter"`
	LimitPercent  core.LimitPercent   `json:"limitPercent"`
	EmptyMessage  string              `json:"emptyMessage"`
	Providers     []ProviderReport    `json:"providers"`
	APIUsage      []APIUsageReport    `json:"apiUsage"`
	LowCachePanes []LowCachePaneEntry `json:"lowCachePanes"`
	// WatchDirs are Codex session trees (see WatchDirs). WatchFiles are the
	// exact Claude statusLine cache paths (see WatchFiles).
	WatchDirs  []string `json:"watchDirs"`
	WatchFiles []string `json:"watchFiles"`
	// DisplayGroups is the ordered presentation plan. Indexes refer to
	// Providers. Raw rows stay in Providers even when a group omits them.
	DisplayGroups []ProviderDisplayGroup `json:"displayGroups"`
}

// ProviderDisplayGroup is one contiguous family (or legacy GroupLabel) run.
type ProviderDisplayGroup struct {
	Family  string                  `json:"family"`
	Label   string                  `json:"label"`
	Members []ProviderDisplayMember `json:"members"`
}

// ProviderDisplayMember is one visible provider. Index is zero-based into
// Providers. AlsoIn lists folded duplicate labels. AlsoInIndices lists the
// original provider indexes of those folded rows, including unlabeled ones,
// and is omitted when the member has no alias.
type ProviderDisplayMember struct {
	Index         int      `json:"index"`
	AlsoIn        []string `json:"alsoIn"`
	AlsoInIndices []int    `json:"alsoInIndices,omitempty"`
}

// ProviderReport is one subscription account.
type ProviderReport struct {
	ProviderID   string `json:"providerId"`
	Family       string `json:"family"`
	Label        string `json:"label"`
	GroupLabel   string `json:"groupLabel"`
	AccountLabel string `json:"accountLabel"`
	ProfileID    string `json:"profileId"`
	ProfileLabel string `json:"profileLabel"`
	Identity     string `json:"identity"`
	// CurrentLoginEmail describes the local login, not the reading's owner.
	CurrentLoginEmail string `json:"currentLoginEmail,omitempty"`
	// Account is the opaque proven join key, not a display login.
	// SameAccountAs is the providerId of the earlier retained entry.
	Account       string `json:"account"`
	SameAccountAs string `json:"sameAccountAs"`
	// Home is the account's config/home dir, where its agent writes readings.
	Home string `json:"home"`
	// InUse is false for a provider with nothing on this machine (no
	// install, no profile, no data); Configured marks an explicit profile.
	InUse        bool    `json:"inUse"`
	Configured   bool    `json:"configured"`
	PlanType     *string `json:"planType"`
	Source       string  `json:"source"`
	FetchedAtMs  int64   `json:"fetchedAtMs"`
	Note         *string `json:"note"`
	Status       Status  `json:"status"`
	StaleMinutes *int    `json:"staleMinutes"`
	Action       string  `json:"action"`
	// Windows are in display order (primary, secondary, tertiary, extras) and hold
	// only the windows the provider reported.
	Windows      []WindowReport      `json:"windows"`
	PaneActivity *PaneActivityReport `json:"paneActivity"`
}

// WindowReport is one limit window with its display values precomputed.
type WindowReport struct {
	ID    string      `json:"id,omitempty"`
	Scope *LimitScope `json:"scope,omitempty"`
	// DurationTag is the duration alone for rendering beneath a scope heading.
	DurationTag string `json:"durationTag,omitempty"`
	// Slot is "primary", "secondary", "tertiary" or "extra".
	Slot          string  `json:"slot"`
	Tag           string  `json:"tag"`
	WindowMinutes *int    `json:"windowMinutes"`
	UsedPercent   float64 `json:"usedPercentage"`
	// RemainingPercent is 0-100, rounded; the colour band follows it even
	// when the user shows used percentages.
	RemainingPercent int `json:"remainingPercent"`
	// DisplayPercent is the number to print under LimitPercent, and BarFill
	// the bar fill fraction (0-1) that goes with it.
	DisplayPercent int          `json:"displayPercent"`
	BarFill        float64      `json:"barFill"`
	Band           bar.BarTone  `json:"band"`
	ResetsAt       *int64       `json:"resetsAt"`
	ResetIn        string       `json:"resetIn"`
	RunOut         *RunOutEntry `json:"runOut"`
}

// RunOutEntry is the run-out projection; Text is set only when it warns.
type RunOutEntry struct {
	MinutesToEmpty   float64 `json:"minutesToEmpty"`
	EmptyBeforeReset bool    `json:"emptyBeforeReset"`
	Text             string  `json:"text"`
}

// PaneActivityReport is per-pane token share over the smallest window.
type PaneActivityReport struct {
	WindowMinutes int              `json:"windowMinutes"`
	Tag           string           `json:"tag"`
	TotalTokens   int              `json:"totalTokens"`
	Panes         []PaneShareEntry `json:"panes"`
}

// PaneShareEntry is one pane's share.
type PaneShareEntry struct {
	PaneID       string  `json:"paneId"`
	Label        string  `json:"label"`
	Tokens       float64 `json:"tokens"`
	SharePercent float64 `json:"sharePercent"`
	// ShareText is the panel's number wording without a percent sign.
	ShareText string `json:"shareText"`
}

// APIUsageReport is one pay-as-you-go backend.
type APIUsageReport struct {
	BackendID    string              `json:"backendId"`
	Label        string              `json:"label"`
	HasCost      bool                `json:"hasCost"`
	Windows      []APIWindowEntry    `json:"windows"`
	Models       []APIModelEntry     `json:"models"`
	PaneActivity *PaneActivityReport `json:"paneActivity"`
}

// APIWindowEntry is one rolling spend window.
type APIWindowEntry struct {
	WindowMinutes int     `json:"windowMinutes"`
	Tag           string  `json:"tag"`
	Tokens        float64 `json:"tokens"`
	CostUSD       float64 `json:"costUsd"`
	TokensText    string  `json:"tokensText"`
	// CostText includes the dollar sign. It is empty when the backend has no cost.
	CostText string `json:"costText"`
}

// APIModelEntry is one model's 24h contribution.
type APIModelEntry struct {
	ModelID    string  `json:"modelId"`
	Tokens     float64 `json:"tokens"`
	CostUSD    float64 `json:"costUsd"`
	TokensText string  `json:"tokensText"`
}

// LowCachePaneEntry is a pane with a red-band prompt-cache hit rate.
type LowCachePaneEntry struct {
	Label      string  `json:"label"`
	HitPercent float64 `json:"hitPercent"`
}

// CollectReportInput is everything one report is built from.
type CollectReportInput struct {
	Providers     []ProviderLimits
	APIUsage      []APIProviderUsage
	LowCachePanes []LowCachePane
	WatchDirs     []string
	WatchFiles    []string
	Filter        CollectFilter
	LimitPercent  core.LimitPercent
	NowMs         int64
	// Collected is set when Providers already ran MarkInUse. Display groups
	// then omit InUse false. A configured no-reading row is already in use.
	// The Providers slice itself is still copied in full.
	Collected bool
}

// BuildCollectReport converts a collected snapshot into the v1 document.
// Slices are never nil so consumers can iterate without null checks.
func BuildCollectReport(in CollectReportInput) CollectReport {
	percent := in.LimitPercent
	if percent == "" {
		percent = core.LimitPercentRemaining
	}
	report := CollectReport{
		Version:       CollectReportVersion,
		GeneratedAtMs: in.NowMs,
		Filter:        in.Filter,
		LimitPercent:  percent,
		EmptyMessage:  emptyMessageFor(in.Filter),
		Providers:     make([]ProviderReport, 0, len(in.Providers)),
		APIUsage:      make([]APIUsageReport, 0, len(in.APIUsage)),
		LowCachePanes: make([]LowCachePaneEntry, 0, len(in.LowCachePanes)),
		WatchDirs:     append([]string{}, in.WatchDirs...),
		WatchFiles:    append([]string{}, in.WatchFiles...),
	}
	for _, p := range in.Providers {
		report.Providers = append(report.Providers, providerReport(p, percent, in.NowMs))
	}
	report.DisplayGroups = displayGroupReports(planDisplayGroups(in.Providers, in.Collected))
	for _, u := range in.APIUsage {
		report.APIUsage = append(report.APIUsage, apiUsageReport(u))
	}
	for _, pane := range in.LowCachePanes {
		report.LowCachePanes = append(report.LowCachePanes, LowCachePaneEntry(pane))
	}
	return report
}

// emptyMessageFor is the text panel's empty-list wording for each filter.
func emptyMessageFor(filter CollectFilter) string {
	if filter == CollectFilterOpenPanes {
		return "(no agent panes open)"
	}
	return "(no usage data yet)"
}

func providerReport(p ProviderLimits, percent core.LimitPercent, nowMs int64) ProviderReport {
	out := ProviderReport{
		ProviderID:        p.ProviderID,
		Family:            p.Family,
		Label:             p.Label,
		GroupLabel:        p.GroupLabel,
		AccountLabel:      p.AccountLabel,
		ProfileID:         p.ProfileID,
		ProfileLabel:      p.ProfileLabel,
		Identity:          p.Identity,
		CurrentLoginEmail: p.CurrentLoginEmail,
		Account:           p.Account,
		Home:              p.Home,
		InUse:             p.InUse,
		Configured:        p.Configured,
		SameAccountAs:     p.SameAccountAs,
		PlanType:          p.PlanType,
		Source:            p.Source,
		FetchedAtMs:       p.FetchedAtMs,
		Note:              p.Note,
		Status:            p.Status(),
		StaleMinutes:      p.StaleMinutes,
		Action:            p.Action,
		Windows:           make([]WindowReport, 0, len(p.Windows)),
	}
	for i := range p.Windows {
		out.Windows = append(out.Windows, windowReport(&p.Windows[i], percent, nowMs))
	}
	if p.PaneActivity != nil {
		out.PaneActivity = paneActivityReport(*p.PaneActivity)
	}
	return out
}

func windowReport(w *LimitWindow, percent core.LimitPercent, nowMs int64) WindowReport {
	view := viewWindow(w, percent, nowMs)
	out := WindowReport{
		ID: w.ID, Scope: w.Scope,
		Tag:              view.tag,
		WindowMinutes:    w.WindowMinutes,
		UsedPercent:      w.UsedPercentage,
		RemainingPercent: view.remain,
		DisplayPercent:   view.display,
		BarFill:          view.barFill,
		Band:             view.band,
		ResetsAt:         w.ResetsAt,
		ResetIn:          view.resetIn,
	}
	switch w.Slot {
	case SlotPrimary:
		out.Slot = "primary"
	case SlotSecondary:
		out.Slot = "secondary"
	case SlotTertiary:
		out.Slot = "tertiary"
	default:
		out.Slot = "extra"
	}
	if w.Scope != nil {
		out.DurationTag = quotaDuration(w)
	}
	if w.RunOut != nil {
		out.RunOut = &RunOutEntry{
			MinutesToEmpty:   w.RunOut.MinutesToEmpty,
			EmptyBeforeReset: w.RunOut.EmptyBeforeReset,
			Text:             view.warnText,
		}
	}
	return out
}

func displayGroupReports(groups []displayGroup) []ProviderDisplayGroup {
	out := make([]ProviderDisplayGroup, 0, len(groups))
	for _, group := range groups {
		members := make([]ProviderDisplayMember, 0, len(group.Members))
		for _, member := range group.Members {
			also := member.AlsoIn
			if also == nil {
				also = []string{}
			}
			members = append(members, ProviderDisplayMember{Index: member.Index, AlsoIn: also, AlsoInIndices: member.AlsoInIndices})
		}
		if members == nil {
			members = []ProviderDisplayMember{}
		}
		out = append(out, ProviderDisplayGroup{Family: group.Family, Label: group.Label, Members: members})
	}
	return out
}

func paneActivityReport(a ProviderPaneActivity) *PaneActivityReport {
	out := &PaneActivityReport{
		WindowMinutes: a.WindowMinutes,
		Tag:           minutesTag(a.WindowMinutes),
		TotalTokens:   a.TotalTokens,
		Panes:         make([]PaneShareEntry, 0, len(a.Panes)),
	}
	for _, pane := range a.Panes {
		entry := PaneShareEntry{
			PaneID:       pane.PaneID,
			Label:        pane.Label,
			Tokens:       pane.Tokens,
			SharePercent: pane.SharePercent,
			ShareText:    shareText(pane.SharePercent),
		}
		out.Panes = append(out.Panes, entry)
	}
	return out
}

func apiUsageReport(u APIProviderUsage) APIUsageReport {
	out := APIUsageReport{
		BackendID: u.BackendID,
		Label:     u.Label,
		HasCost:   u.HasCost,
		Windows:   make([]APIWindowEntry, 0, len(u.Windows)),
		Models:    make([]APIModelEntry, 0, len(u.Models)),
	}
	for _, w := range u.Windows {
		out.Windows = append(out.Windows, APIWindowEntry{
			WindowMinutes: w.WindowMinutes,
			Tag:           minutesTag(w.WindowMinutes),
			Tokens:        w.Tokens,
			CostUSD:       w.CostUSD,
			TokensText:    formatCompactTokens(w.Tokens),
			CostText:      costText(u.HasCost, w.CostUSD),
		})
	}
	for _, m := range u.Models {
		out.Models = append(out.Models, APIModelEntry{
			ModelID:    m.ModelID,
			Tokens:     m.Tokens,
			CostUSD:    m.CostUSD,
			TokensText: formatCompactTokens(m.Tokens),
		})
	}
	if u.PaneActivity != nil {
		out.PaneActivity = paneActivityReport(*u.PaneActivity)
	}
	return out
}
