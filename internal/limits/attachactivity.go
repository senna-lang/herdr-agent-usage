/**
 * For each open pane, aggregates the per-provider token activity share
 * over the smallest window. Pure core with injectable deps.
 */
package limits

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/senna-lang/herdr-agent-usage/internal/providers"
)

// OpenPaneSnapshot is one open agent pane used for share aggregation.
type OpenPaneSnapshot struct {
	PaneID    string
	Agent     string
	Label     string
	SessionID *string
	Cwd       *string
}

// agentToProvider maps a herdr pane agent id to ProviderLimits.providerId.
// Derived from providers.Registrations (identity for every registered agent)
// rather than duplicated, so a newly registered provider is picked up here
// automatically. Used as-is for the single-Claude-profile default; when
// multiple Claude profiles are configured, claude resolution instead goes
// through an injected PaneProviderResolver that can tell profiles apart (see
// BuildClaudePaneProviderResolver), since "claude" alone cannot say which
// profile a pane belongs to.
var agentToProvider = buildAgentToProvider()

func buildAgentToProvider() map[string]string {
	m := make(map[string]string, len(providers.All))
	for _, p := range providers.All {
		m[p.AgentID()] = p.AgentID()
	}
	return m
}

// PaneProviderResolver maps an open pane to the provider id its activity
// should be attributed to. ok=false means unresolved (e.g. a Claude pane whose
// session doesn't match any configured profile) — the pane is then excluded
// from every provider's activity rather than guessed into one.
type PaneProviderResolver func(pane OpenPaneSnapshot) (providerID string, ok bool)

// defaultPaneProviderResolver is an exact agent-id match. Used when
// PaneActivityDeps.ResolvePaneProvider is nil, which keeps pre-multi-profile
// callers (and their tests) unchanged.
func defaultPaneProviderResolver(pane OpenPaneSnapshot) (string, bool) {
	id, ok := agentToProvider[pane.Agent]
	return id, ok
}

// PaneActivityDeps injects token collectors for tests and I/O adapters.
type PaneActivityDeps struct {
	TokensForPane func(providerID string, pane OpenPaneSnapshot, windowStartMs, windowEndMs int64) float64
	// TotalTokensForProvider is total tokens across all sessions on disk (open + closed).
	TotalTokensForProvider func(providerID string, windowStartMs, windowEndMs int64) float64
	// ResolvePaneProvider attributes a pane to a provider id. nil defaults to
	// defaultPaneProviderResolver (today's single-Claude-profile behavior).
	ResolvePaneProvider PaneProviderResolver

	quotaResolve func(OpenPaneSnapshot) (quotaProvider, bool)
	quotaTokens  func(quotaProvider, OpenPaneSnapshot, int64, int64) float64
	quotaTotal   func(quotaProvider, int64, int64) float64
}

// AttachPaneActivity attaches paneActivity by combining open panes with each provider's limits.
func AttachPaneActivity(
	providers []ProviderLimits,
	openPanes []OpenPaneSnapshot,
	nowMs int64,
	deps PaneActivityDeps,
) []ProviderLimits {
	if len(providers) == 0 {
		return providers
	}
	resolve := deps.ResolvePaneProvider
	if resolve == nil {
		resolve = defaultPaneProviderResolver
	}
	// Resolve each pane once (not once per provider): a claude-family resolver
	// may scan disk, so this keeps cost O(panes) instead of O(providers*panes).
	paneProvider := make(map[string]quotaProvider, len(openPanes))
	for _, pane := range openPanes {
		if deps.quotaResolve != nil {
			if provider, ok := deps.quotaResolve(pane); ok {
				paneProvider[pane.PaneID] = provider
			}
		} else if id, ok := resolve(pane); ok {
			paneProvider[pane.PaneID] = quotaProvider{id: id}
		}
	}

	out := make([]ProviderLimits, len(providers))
	for i, p := range providers {
		out[i] = p
		provider := quotaProvider{id: p.ProviderID}
		if deps.quotaResolve != nil {
			provider.family = p.Family
		}

		var panesForProvider []OpenPaneSnapshot
		for _, pane := range openPanes {
			if attributed, ok := paneProvider[pane.PaneID]; ok && attributed == provider {
				panesForProvider = append(panesForProvider, pane)
			}
		}
		if len(panesForProvider) == 0 {
			continue
		}

		var primaryWM *int
		if p.Primary != nil {
			primaryWM = p.Primary.WindowMinutes
		}
		windowMinutes := ResolveActivityWindowMinutes(primaryWM)
		startMs := WindowStartMs(nowMs, windowMinutes)
		endMs := nowMs

		rawRows := make([]PaneTokenRow, len(panesForProvider))
		for j, pane := range panesForProvider {
			tokens := 0.0
			if deps.quotaTokens != nil {
				tokens = deps.quotaTokens(provider, pane, startMs, endMs)
			} else if deps.TokensForPane != nil {
				tokens = deps.TokensForPane(p.ProviderID, pane, startMs, endMs)
			}
			rawRows[j] = PaneTokenRow{PaneID: pane.PaneID, Label: pane.Label, Tokens: tokens}
		}
		rows := DisambiguateLabels(rawRows)

		providerTotal := 0.0
		if deps.quotaTotal != nil {
			providerTotal = deps.quotaTotal(provider, startMs, endMs)
		} else if deps.TotalTokensForProvider != nil {
			providerTotal = deps.TotalTokensForProvider(p.ProviderID, startMs, endMs)
		}
		totalTokens, panes := ComputeSharesWithOther(rows, providerTotal)
		if len(panes) == 0 {
			continue
		}
		// Convert float total to activity type - ProviderPaneActivity uses int total in TS
		// PaneActivityShare uses float tokens; TotalTokens stays int for display.
		activity := ProviderPaneActivity{
			WindowMinutes: windowMinutes,
			TotalTokens:   int(totalTokens),
			Panes:         panes,
		}
		out[i].PaneActivity = &activity
	}
	return out
}

// openPaneWire is one caller-supplied open pane (`collect --panes`): the
// caller's own pane list stands in for the herdr pane query, so a host other
// than herdr (herdr-app) can drive the open-panes filter and pane shares.
type openPaneWire struct {
	PaneID    string  `json:"paneId"`
	Agent     string  `json:"agent"`
	Label     string  `json:"label"`
	SessionID *string `json:"sessionId"`
	Cwd       *string `json:"cwd"`
}

// ParseOpenPanesJSON decodes a JSON array of {paneId, agent, label?,
// sessionId?, cwd?}. Entries without an agent are dropped (they are plain
// terminals); a missing label falls back to the agent id, as herdr's does.
// JSON null is not an empty list: a missing list and a confirmed empty list
// are different, and null must not silently mean "no panes".
func ParseOpenPanesJSON(raw []byte) ([]OpenPaneSnapshot, error) {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, errors.New("pane list must be a JSON array, not null")
	}
	var wire []openPaneWire
	if err := json.Unmarshal(raw, &wire); err != nil {
		return nil, err
	}
	snaps := make([]OpenPaneSnapshot, 0, len(wire))
	for _, p := range wire {
		if p.Agent == "" {
			continue
		}
		label := p.Label
		if label == "" {
			label = p.Agent
		}
		snaps = append(snaps, OpenPaneSnapshot{PaneID: p.PaneID, Agent: p.Agent, Label: label, SessionID: p.SessionID, Cwd: p.Cwd})
	}
	return snaps, nil
}
