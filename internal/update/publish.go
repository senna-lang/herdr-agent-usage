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
	"github.com/senna-lang/herdr-agent-usage/internal/provider"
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
	// Routed is true when the pane's quota owner is a provider other than its own
	// harness, so it may show routed-only windows.
	Routed       bool
	MultiProfile bool
	AccountLabel string
	Tokens       map[string]string
}

// LimitPublishTarget is one metadata write. A nil ContextToken leaves $context
// alone except when moving a recorded quota prefix back to $limit. UpdateBands
// marks the limit colour-band family and per-window tokens as derived from this
// snapshot; panes without it keep the legacy $limit-only write.
type LimitPublishTarget struct {
	PaneID           string
	LimitToken       string
	ContextToken     *string
	contextQuota     string
	UpdateBands      bool
	RemainingPercent float64
	WindowBands      []limits.SidebarWindowBand
}

// LimitPublishTargets decides $limit (and multi-profile $context prefix)
// writes from one collected snapshot. It does not I/O.
func LimitPublishTargets(providers []limits.ProviderLimits, panes []LimitPublishPane, nowMs int64, percent core.LimitPercent) []LimitPublishTarget {
	byID := indexPublishedLimits(providers)
	var out []LimitPublishTarget
	for _, pane := range panes {
		if row, ok := byID[limitPublishKey{pane.QuotaFamily, pane.LimitsProviderID}]; ok {
			if target, ok := limitPublishTarget(row, pane, nowMs, percent); ok {
				out = append(out, target)
			}
		}
	}
	return out
}

type limitPublishKey struct{ family, id string }

func indexPublishedLimits(providers []limits.ProviderLimits) map[limitPublishKey]limits.ProviderLimits {
	if len(providers) == 0 {
		return nil
	}
	byID := make(map[limitPublishKey]limits.ProviderLimits, len(providers))
	for _, row := range providers {
		byID[limitPublishKey{row.Family, row.ProviderID}] = row
	}
	return byID
}

func limitPublishTarget(row limits.ProviderLimits, pane LimitPublishPane, nowMs int64, percent core.LimitPercent) (LimitPublishTarget, bool) {
	if !pane.Resolved || pane.BillingMode == limits.BillingPayAsYouGo {
		return LimitPublishTarget{}, false
	}
	row = row.ForPane(pane.Routed)
	limitText := limits.FormatSidebarLimit(row, nowMs, percent)
	if limitText == "" {
		return LimitPublishTarget{}, false
	}
	target := LimitPublishTarget{
		PaneID:           pane.PaneID,
		LimitToken:       limitText,
		UpdateBands:      true,
		RemainingPercent: limits.MinRemainingPercent(row),
		WindowBands:      limits.FormatSidebarWindowBands(row, percent, nowMs),
	}
	if pane.MultiProfile && pane.AccountLabel != "" {
		target.LimitToken = pane.AccountLabel
		target.contextQuota = limitText
		context := contextWithLimitPrefix(pane.Tokens, limitText)
		target.ContextToken = &context
	}
	return target, true
}

// contextWithLimitPrefix rebuilds the row from fresh limits and the recorded
// meter only. Parsing the combined row would retain stale windows in
// all/compact mode.
func contextWithLimitPrefix(tokens map[string]string, limitText string) string {
	return combineLimitAndContext(limitText, tokens["context_meter"])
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
	if tokens["limit"] != "" || tokens["context"] != "" || tokens["context_meter"] != "" || tokens["context_quota"] != "" || tokens["cache"] != "" {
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
	// Preserve a recovery marker when discarding attribution, but don't
	// initialize a cold pane just because its bound session is ambiguous.
	if hasPaneAttributionTokens(tokens, snap.Agent) {
		writeMetadataTokenWith(writer, tokens, snap.PaneID, "provider", snap.Agent, false)
	}
	clearPaneAttributionTokens(writer, snap.PaneID, tokens, false)
}

// Window bands are subscription-only. In the absence of billing probes,
// their presence identifies a single-profile limit row as subscription too,
// except for burn. A corroborated summary is stale even after the pane's
// current profile configuration would put an account label in $limit.
func clearDisabledQuotaTokens(writer metadataTokenWriter, paneID string, tokens map[string]string, multiProfile, force bool) {
	marked := tokens["context_quota"] != ""
	combined := clearDisabledQuotaContext(writer, paneID, tokens, force)
	if !hasSidebarWindowTokens(tokens) && !marked {
		return
	}

	limit := tokens["limit"]
	staleLimit := !marked && matchesSidebarQuotaSummary(limit, tokens)
	writeWindowBandTokensWith(writer, tokens, paneID, nil, false)
	if (multiProfile || combined || marked) && limit != "" && !isSidebarBurn(limit) && !staleLimit {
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

func applyLimitPublishTarget(writer metadataTokenWriter, current map[string]string, target LimitPublishTarget) {
	writeMetadataTokenWith(writer, current, target.PaneID, "limit", target.LimitToken, false)
	if target.UpdateBands {
		// A refresh must clear bands that the new value no longer occupies.
		writeLimitBandTokensWith(writer, current, target.PaneID, target.LimitToken, target.RemainingPercent, false, false)
		writeWindowBandTokensWith(writer, current, target.PaneID, target.WindowBands, false)
	}
	if target.ContextToken != nil {
		writeContextTokensWith(writer, current, target.PaneID, *target.ContextToken, target.contextQuota, false)
	} else if target.UpdateBands && current["context_quota"] != "" {
		// The new $limit is a quota, not the account from the prior layout.
		clearDisabledQuotaContext(writer, target.PaneID, current, false)
	}
}

func needsPaneAttributionRecovery(tokens map[string]string, agent string) bool {
	// An account and its quota can recover before the transcript has usage.
	return tokens["provider"] == agent && tokens["context_meter"] == ""
}

func applyPaneAttributionRecovery(
	writer metadataTokenWriter,
	pane herdrcli.PaneInfo,
	paneID, account, meter string,
	usage *core.ContextUsage,
	quotaDenied bool,
	target *LimitPublishTarget,
	nowMs int64,
) {
	if meter != "" {
		writeMetadataTokenWith(writer, pane.Tokens, paneID, "context_meter", meter, false)
	}

	if target == nil {
		if meter != "" {
			writeContextTokensWith(writer, pane.Tokens, paneID, meter, "", false)
		} else if quotaDenied {
			clearDisabledQuotaContext(writer, paneID, pane.Tokens, false)
		}
		writeMetadataTokenWith(writer, pane.Tokens, paneID, "limit", account, false)
		writeLimitBandTokensWith(writer, pane.Tokens, paneID, account, -1, false, false)
		if quotaDenied {
			writeWindowBandTokensWith(writer, pane.Tokens, paneID, nil, false)
		}
	}
	if !limits.ResolvedCacheDisplay() {
		writeCacheHitTokensWith(writer, pane.Tokens, paneID, "", 0, false, false)
	} else if usage != nil {
		writePaneCacheUsage(writer, pane.Tokens, paneID, usage, nowMs/1000, false, meter == "" || paneWorking(pane))
	}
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
	profiles := loadPaneProfiles()
	denyAll := families != nil && len(families) == 0
	var byID map[limitPublishKey]limits.ProviderLimits
	var billing limits.BillingDeps
	var percent core.LimitPercent
	if !denyAll && len(providers) != 0 {
		byID = indexPublishedLimits(providers)
		billing = limits.DefaultBillingDeps()
		percent = limits.ResolvedLimitPercent()
	}
	for _, listed := range snaps {
		pane := getPane(listed.PaneID)
		snap, matches := livePaneSnapshot(listed, pane)
		if !matches {
			continue
		}
		multi := profiles.resolver.MultipleProfiles(snap.Agent)
		canDetectAmbiguity := profiles.resolver.CanDetectAmbiguity(snap)
		recoverAttribution := canDetectAmbiguity && needsPaneAttributionRecovery(pane.Tokens, snap.Agent)
		// Without an eligible quota owner, only inspect sessions that may
		// invalidate or restore previously initialized attribution.
		if denyAll && (!canDetectAmbiguity || (!recoverAttribution && !hasPaneAttributionTokens(pane.Tokens, snap.Agent))) {
			clearDisabledQuotaTokens(writer, snap.PaneID, pane.Tokens, multi, false)
			continue
		}
		providerID, match := profiles.resolver.Resolve(snap)
		if match == provider.PaneProfileAmbiguous {
			fresh := getPane(snap.PaneID)
			if _, matches := livePaneSnapshot(snap, fresh); matches {
				clearAmbiguousPaneAttribution(writer, snap, fresh.Tokens)
			}
			continue
		}
		if match != provider.PaneProfileResolved {
			if denyAll || unresolvedQuotaDenied(families, snap.Agent) {
				clearDisabledQuotaTokens(writer, snap.PaneID, pane.Tokens, multi, false)
			}
			continue
		}

		limitsProviderID, quotaAllowed := sidebarQuotaOwner(families, providerID, snap)
		quotaDenied := families != nil && !quotaAllowed
		if quotaDenied && !recoverAttribution {
			clearDisabledQuotaTokens(writer, snap.PaneID, pane.Tokens, multi, false)
			continue
		}

		row, hasRow := byID[limitPublishKey{sidebarQuotaFamily(snap.Agent, providerID, limitsProviderID), limitsProviderID}]
		if !recoverAttribution && (!quotaAllowed || !hasRow) {
			continue
		}
		account := profiles.sidebarAccountLabel(snap.Agent, providerID)
		var target *LimitPublishTarget
		if quotaAllowed && hasRow {
			if planned, ok := limitPublishTarget(row, LimitPublishPane{
				PaneID:       snap.PaneID,
				Resolved:     true,
				BillingMode:  limits.PaneBillingMode(providerID, snap, billing),
				Routed:       limitsProviderID != providerID,
				MultiProfile: multi,
				AccountLabel: account,
				Tokens:       pane.Tokens,
			}, nowMs, percent); ok {
				target = &planned
			}
		}
		if recoverAttribution {
			usage := profiles.usageForPane(snap.PaneID, pane, providerID)
			meter := ""
			if usage != nil {
				prefix := ""
				if target != nil {
					prefix = target.contextQuota
				}
				meter = formatPaneContextMeter(snap.PaneID, *usage, prefix)
				if target != nil && meter != "" {
					context := combineLimitAndContext(prefix, meter)
					target.ContextToken = &context
				}
			}
			// Reading usage and layout can race with a rebound or pane update.
			pane = getPane(snap.PaneID)
			if _, matches := livePaneSnapshot(snap, pane); !matches || !needsPaneAttributionRecovery(pane.Tokens, snap.Agent) {
				continue
			}
			applyPaneAttributionRecovery(writer, pane, snap.PaneID, account, meter, usage, quotaDenied, target, nowMs)
		}
		if target != nil {
			applyLimitPublishTarget(writer, pane.Tokens, *target)
		}
	}
}
