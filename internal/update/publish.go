/**
 * Fans a collected ProviderLimits snapshot out to open panes' limit row:
 * $limit plus the $limit_high/mid/low bands and per-window colour tokens the
 * recommended layout renders.
 *
 * $limit is account state, so one collect updates every pane that bills the
 * same account. $context stays event-driven except the multi-profile limit
 * prefix that already lives on that row. Empty snapshots do not blank
 * last-known-good tokens except for quota opt-out or confirmed attribution
 * ambiguity. Ambiguity also clears the session context, cache and burn.
 */
package update

import (
	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/herdrcli"
	"github.com/senna-lang/herdr-agent-usage/internal/limits"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/claude"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/codex"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/grok"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/opencode"
)

// LimitPublishPane is one open pane as the publisher sees it.
// Billing and profile identity are resolved by the caller so this type
// stays provider-neutral.
type LimitPublishPane struct {
	PaneID           string
	Resolved         bool
	BillingMode      limits.BillingMode
	LimitsProviderID string
	QuotaFamily      string
	MultiProfile     bool
	AccountLabel     string
	Tokens           map[string]string
}

// LimitPublishTarget is one metadata write. ContextToken is nil when $context
// must not be touched. UpdateBands marks the limit colour-band family (and the
// per-window tokens) as derived from this same snapshot; panes without it keep
// the legacy $limit-only write.
type LimitPublishTarget struct {
	PaneID           string
	LimitToken       string
	ContextToken     *string
	UpdateBands      bool
	RemainingPercent float64
	WindowBands      []limits.SidebarWindowBand
}

// LimitPublishTargets decides $limit (and multi-profile $context prefix)
// writes from one collected snapshot. It does not I/O.
func LimitPublishTargets(providers []limits.ProviderLimits, panes []LimitPublishPane, nowMs int64, percent core.LimitPercent) []LimitPublishTarget {
	type key struct{ family, id string }
	byID := make(map[key]limits.ProviderLimits, len(providers))
	for _, provider := range providers {
		byID[key{provider.Family, provider.ProviderID}] = provider
	}
	var out []LimitPublishTarget
	for _, pane := range panes {
		if !pane.Resolved || pane.BillingMode == limits.BillingPayAsYouGo {
			continue
		}
		provider, ok := byID[key{pane.QuotaFamily, pane.LimitsProviderID}]
		if !ok {
			continue
		}
		limitText := limits.FormatSidebarLimit(provider, nowMs, percent)
		if limitText == "" {
			continue
		}
		target := LimitPublishTarget{
			PaneID:           pane.PaneID,
			LimitToken:       limitText,
			UpdateBands:      true,
			RemainingPercent: limits.MinRemainingPercent(provider),
			WindowBands:      limits.FormatSidebarWindowBands(provider, percent, nowMs),
		}
		if pane.MultiProfile && pane.AccountLabel != "" {
			target.LimitToken = pane.AccountLabel
			ctx := contextWithLimitPrefix(pane.Tokens, limitText)
			target.ContextToken = &ctx
		}
		out = append(out, target)
	}
	return out
}

func tokenValue(tokens map[string]string, name string) string {
	if tokens == nil {
		return ""
	}
	return tokens[name]
}

// contextWithLimitPrefix rebuilds the row from fresh limits and the recorded
// meter only. Missing meters stay absent until an event supplies one; parsing
// the combined row would retain stale windows in all/compact mode.
func contextWithLimitPrefix(tokens map[string]string, limitText string) string {
	return combineLimitAndContext(limitText, tokenValue(tokens, "context_meter"))
}

func hasSidebarWindowTokens(tokens map[string]string) bool {
	for _, tag := range limits.SidebarWindowTags {
		for _, suffix := range []string{"high", "mid", "low", "warning"} {
			if tokens["limit_"+tag+"_"+suffix] != "" {
				return true
			}
		}
	}
	return false
}

func hasStalePaneProviderToken(tokens map[string]string, agent string) bool {
	provider := tokens["provider"]
	return provider != "" && provider != agent
}

func hasPaneAttributionTokens(tokens map[string]string, agent string) bool {
	if len(tokens) == 0 {
		return false
	}
	if hasStalePaneProviderToken(tokens, agent) {
		return true
	}
	if tokens["limit"] != "" || tokens["context"] != "" || tokens["context_meter"] != "" || tokens["cache"] != "" {
		return true
	}
	for _, name := range core.LimitTokenNames {
		if tokens[name] != "" {
			return true
		}
	}
	for _, name := range core.CacheHitTokenNames {
		if tokens[name] != "" {
			return true
		}
	}
	return hasSidebarWindowTokens(tokens)
}

func clearAmbiguousPaneAttribution(writer metadataTokenWriter, snap limits.OpenPaneSnapshot, tokens map[string]string) {
	clearPaneAttributionTokens(writer, snap.PaneID, tokens, false)
	// Replace a stale label without populating a provider on a cold pane.
	if hasStalePaneProviderToken(tokens, snap.Agent) {
		writeMetadataTokenWith(writer, tokens, snap.PaneID, "provider", snap.Agent, false)
	}
}

// Window bands are subscription-only. In the absence of billing probes,
// their presence identifies a single-profile limit row as subscription too,
// except for burn. A corroborated summary is stale even after the pane's
// current profile configuration would put an account label in $limit.
func clearDisabledQuotaTokens(writer metadataTokenWriter, paneID string, tokens map[string]string, multiProfile, force bool) {
	meter, combined := contextWithoutQuota(tokens)
	if combined {
		writeMetadataTokenWith(writer, tokens, paneID, "context", meter, force)
	}

	if !hasSidebarWindowTokens(tokens) {
		return
	}

	limit := tokens["limit"]
	staleLimit := matchesSidebarQuotaSummary(limit, tokens)
	writeWindowBandTokensWith(writer, tokens, paneID, nil, false)
	if (multiProfile || combined) && limit != "" && !isSidebarBurn(limit) && !staleLimit {
		// The account label is not a quota value, but its old band color was.
		writeLimitBandTokensWith(writer, tokens, paneID, limit, -1, force, false)
		return
	}
	clearNonBurnLimitTokens(writer, paneID, tokens, force)
}

func clearNonBurnLimitTokens(writer metadataTokenWriter, paneID string, tokens map[string]string, force bool) {
	limit := tokens["limit"]
	if !isSidebarBurn(limit) {
		writeMetadataTokenWith(writer, tokens, paneID, "limit", "", force)
	}
	for _, name := range core.LimitTokenNames {
		if !isSidebarBurn(tokens[name]) {
			writeMetadataTokenWith(writer, tokens, paneID, name, "", force)
		}
	}
}

func applyLimitPublishTargets(writer metadataTokenWriter, panes []LimitPublishPane, targets []LimitPublishTarget) {
	tokensByPane := make(map[string]map[string]string, len(panes))
	for _, pane := range panes {
		tokensByPane[pane.PaneID] = pane.Tokens
	}
	for _, target := range targets {
		current := tokensByPane[target.PaneID]
		writeMetadataTokenWith(writer, current, target.PaneID, "limit", target.LimitToken, false)
		if target.UpdateBands {
			// The recommended layout renders the band tokens, not $limit, so a
			// refresh that skipped them would freeze the visible row. Writing the
			// full family also clears bands the new value no longer occupies.
			writeLimitBandTokensWith(writer, current, target.PaneID, target.LimitToken, target.RemainingPercent, false, false)
			writeWindowBandTokensWith(writer, current, target.PaneID, target.WindowBands, false)
		}
		if target.ContextToken != nil {
			writeMetadataTokenWith(writer, current, target.PaneID, "context", *target.ContextToken, false)
		}
	}
}

func sidebarHasMultipleProfiles(
	agent string,
	claudeProfiles []claude.ClaudeProfile,
	codexProfiles []codex.CodexProfile,
	grokProfiles []grok.GrokProfile,
	openCodeProfiles []opencode.OpenCodeProfile,
) bool {
	return (agent == "claude" && len(claudeProfiles) > 1) ||
		(agent == "codex" && len(codexProfiles) > 1) ||
		(agent == "grok" && len(grokProfiles) > 1) ||
		(agent == "opencode" && len(openCodeProfiles) > 1)
}

func sidebarAccountIdentity(
	agent, providerID string,
	claudeProfiles []claude.ClaudeProfile,
	codexProfiles []codex.CodexProfile,
	grokProfiles []grok.GrokProfile,
	openCodeProfiles []opencode.OpenCodeProfile,
) (multi bool, account string) {
	multi = sidebarHasMultipleProfiles(agent, claudeProfiles, codexProfiles, grokProfiles, openCodeProfiles)
	if !multi {
		return false, ""
	}
	switch agent {
	case "claude":
		if profile, ok := findClaudeProfile(claudeProfiles, providerID); ok {
			return true, resolveSidebarAccountLabel(profile)
		}
	case "codex":
		if profile, ok := findCodexProfile(codexProfiles, providerID); ok {
			return true, profile.Label
		}
	case "grok":
		if profile, ok := findGrokProfile(grokProfiles, providerID); ok {
			return true, profile.Label
		}
	case "opencode":
		if profile, ok := findOpenCodeProfile(openCodeProfiles, providerID); ok {
			return true, profile.Label
		}
	}
	return true, ""
}

// PublishCollectedLimits writes $limit for every open subscription pane from
// an already-collected snapshot. A failed pane query is a no-op so a
// transient herdr error cannot blank rows.
func PublishCollectedLimits(providers []limits.ProviderLimits, nowMs int64) {
	PublishCollectedLimitsWith(herdrMetadataTokenWriter, herdrcli.GetPaneInfo, providers, nowMs)
}

func PublishCollectedLimitsWith(
	writer metadataTokenWriter,
	getPane func(string) herdrcli.PaneInfo,
	providers []limits.ProviderLimits,
	nowMs int64,
) {
	snaps, ok := ListOpenPaneSnapshots()
	if !ok {
		return
	}
	families := limits.ResolvedProviderFamilies()
	claudeProfiles := limits.ResolvedClaudeProfiles()
	codexProfiles := limits.ResolvedCodexProfiles()
	grokProfiles := limits.ResolvedGrokProfiles()
	openCodeProfiles := limits.ResolvedOpenCodeProfiles()
	hasMultipleProfiles := func(snap limits.OpenPaneSnapshot) bool {
		return sidebarHasMultipleProfiles(snap.Agent, claudeProfiles, codexProfiles, grokProfiles, openCodeProfiles)
	}
	buildResolver := func() limits.HarnessPaneProviderResolver {
		return limits.BuildHarnessPaneProviderResolver(claudeProfiles, codexProfiles, grokProfiles, openCodeProfiles)
	}
	if families != nil && len(families) == 0 {
		// With no eligible quota owner, resolve only bound sessions whose
		// attribution may invalidate existing sidebar tokens.
		var resolve limits.HarnessPaneProviderResolver
		for _, snap := range snaps {
			tokens := getPane(snap.PaneID).Tokens
			multi := hasMultipleProfiles(snap)
			if multi && snap.SessionID != nil && *snap.SessionID != "" && hasPaneAttributionTokens(tokens, snap.Agent) {
				if resolve == nil {
					resolve = buildResolver()
				}
				if _, match := resolve(snap); match == limits.PaneProviderAmbiguous {
					clearAmbiguousPaneAttribution(writer, snap, tokens)
					continue
				}
			}
			clearDisabledQuotaTokens(writer, snap.PaneID, tokens, multi, false)
		}
		return
	}
	clearQuota := func(snap limits.OpenPaneSnapshot) {
		clearDisabledQuotaTokens(writer, snap.PaneID, getPane(snap.PaneID).Tokens, hasMultipleProfiles(snap), false)
	}
	resolve := buildResolver()
	billing := limits.DefaultBillingDeps()
	panes := make([]LimitPublishPane, 0, len(snaps))
	for _, snap := range snaps {
		providerID, match := resolve(snap)
		if match == limits.PaneProviderAmbiguous {
			clearAmbiguousPaneAttribution(writer, snap, getPane(snap.PaneID).Tokens)
			continue
		}
		if match != limits.PaneProviderResolved {
			if unresolvedQuotaDenied(families, snap.Agent) {
				clearQuota(snap)
			}
			continue
		}
		limitsProviderID, quotaAllowed := sidebarQuotaOwner(families, providerID, snap)
		if !quotaAllowed {
			if families != nil {
				clearQuota(snap)
			}
			continue
		}
		if len(providers) == 0 {
			continue
		}
		multi, account := sidebarAccountIdentity(snap.Agent, providerID, claudeProfiles, codexProfiles, grokProfiles, openCodeProfiles)
		pane := LimitPublishPane{
			PaneID:           snap.PaneID,
			Resolved:         true,
			BillingMode:      limits.PaneBillingMode(providerID, snap, billing),
			LimitsProviderID: limitsProviderID,
			QuotaFamily:      sidebarQuotaFamily(snap.Agent, providerID, limitsProviderID),
			MultiProfile:     multi,
			AccountLabel:     account,
			Tokens:           getPane(snap.PaneID).Tokens,
		}
		panes = append(panes, pane)
	}
	applyLimitPublishTargets(writer, panes, LimitPublishTargets(providers, panes, nowMs, limits.ResolvedLimitPercent()))
}
