/**
 * Body of the pane.agent_status_changed event: resolves usage for the
 * target pane and refreshes its sidebar label.
 */
package update

import (
	"os"
	"slices"
	"strings"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/herdrcli"
	"github.com/senna-lang/herdr-agent-usage/internal/limits"
	"github.com/senna-lang/herdr-agent-usage/internal/providers"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/claude"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/codex"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/grok"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/opencode"
)

// findClaudeProfile looks up one resolved profile by provider id.
func findClaudeProfile(profiles []claude.ClaudeProfile, id string) (claude.ClaudeProfile, bool) {
	for _, p := range profiles {
		if p.ID == id {
			return p, true
		}
	}
	return claude.ClaudeProfile{}, false
}

func findCodexProfile(profiles []codex.CodexProfile, id string) (codex.CodexProfile, bool) {
	for _, p := range profiles {
		if p.ID == id {
			return p, true
		}
	}
	return codex.CodexProfile{}, false
}

func findGrokProfile(profiles []grok.GrokProfile, id string) (grok.GrokProfile, bool) {
	for _, profile := range profiles {
		if profile.ID == id {
			return profile, true
		}
	}
	return grok.GrokProfile{}, false
}

func findOpenCodeProfile(profiles []opencode.OpenCodeProfile, id string) (opencode.OpenCodeProfile, bool) {
	for _, profile := range profiles {
		if profile.ID == id {
			return profile, true
		}
	}
	return opencode.OpenCodeProfile{}, false
}

// paneCwdForUpdate chooses the directory used to resolve agent-local session
// files. OMP/Pi may put a language-server process in the foreground, whose
// cwd is inside a virtual environment rather than the agent's project. Their
// session fallback is keyed by the pane's project cwd, so prefer it whenever
// Herdr has not supplied a session path. Other agents preserve the existing
// foreground-cwd preference.
func paneCwdForUpdate(pane herdrcli.PaneInfo) *string {
	return herdrcli.PaneSessionCwd(pane)
}

// resolveSidebarAccountLabel picks the text that identifies profile in the
// sidebar's $limit slot once it has been displaced by the account row: the
// real login email when readable, otherwise the profile's own label (which
// defaults to its id, never empty).
func resolveSidebarAccountLabel(profile claude.ClaudeProfile) string {
	if email, ok := limits.AccountEmailFromJSONPath(profile.JSONPath); ok {
		return email
	}
	return profile.Label
}

// reserveColumnsFor shrinks a MaxColumns budget to leave room for a fixed
// "<prefix> · " segment that combineLimitAndContext will join onto the
// context text, so FormatUsageStatus's own truncation still accounts for it.
func reserveColumnsFor(maxColumns *int, prefix string) *int {
	if maxColumns == nil || prefix == "" {
		return maxColumns
	}
	reserved := core.DisplayWidth(prefix) + 3 // " · "
	adjusted := max(*maxColumns-reserved, 3)
	return &adjusted
}

// combineLimitAndContext joins the account's limit text with its context
// status ("5h 88% · ⛁ 14% (136k)") for the sidebar's $context row, once a
// multi-profile Claude pane has moved account identity into $limit's row and
// this is the only row left to carry the limit percentage.
func combineLimitAndContext(limitText, statusText string) string {
	if limitText == "" {
		return statusText
	}
	if statusText == "" {
		return limitText
	}
	return limitText + " · " + statusText
}

// formatSidebarProvider renders the sidebar's agent line: the backend name on
// a pay-as-you-go pane ("deepseek"), and the harness name as a provisional
// fallback until a subscription route supplies its quota-provider label.
//
// The backend replaces the harness rather than joining it — the sidebar is
// too narrow for both, and on a pay-as-you-go pane the backend is the more
// informative half (the harness is already implied by the pane's agent icon).
// It stands in for Herdr's built-in `agent` token, which is why it must carry
// a fallback name when no more specific label is available.
func formatSidebarProvider(agentName, providerID string, pane limits.OpenPaneSnapshot) string {
	return formatSidebarProviderWith(limits.PaneBackendID, agentName, providerID, pane)
}

func formatSidebarProviderWith(
	backendFor func(string, limits.OpenPaneSnapshot) string,
	agentName, providerID string,
	pane limits.OpenPaneSnapshot,
) string {
	if agentName == "" {
		return ""
	}
	backendID := backendFor(providerID, pane)
	if providerID == "omp" || providerID == "pi" {
		// Without a recorded backend, leaving this blank is more accurate than
		// naming the harness beside an empty or unscoped burn total.
		return backendID
	}
	if backendID != "" {
		return backendID
	}
	return agentName
}

// formatSidebarBillingTokens renders the sidebar's provider/limit pair after
// billing identity and usage have been resolved. Subscription panes name the
// quota provider and show its numerically shortest limit window. Recorded
// session facts keep their backend name and session total even when billing
// classification is unknown. USD appears only when the harness supplied cost.
func formatSidebarBillingTokens(
	billingMode limits.BillingMode,
	fallbackProviderText, displayProviderID string,
	providerLimits *limits.ProviderLimits,
	totalTokens, totalCostUSD float64,
	hasSessionBilling bool,
	nowMs int64,
	percent core.LimitPercent,
) (providerText, limitText string) {
	providerText = fallbackProviderText
	if billingMode != limits.BillingPayAsYouGo && !hasSessionBilling {
		if billingMode == limits.BillingSubscription && displayProviderID != "" {
			providerText = displayProviderID
		}
		if providerLimits != nil {
			limitText = limits.FormatSidebarLimit(*providerLimits, nowMs, percent)
		}
		return providerText, limitText
	}
	if billingMode == limits.BillingPayAsYouGo || hasSessionBilling {
		limitText = limits.FormatSidebarBurn(totalTokens, totalCostUSD)
	}
	return providerText, limitText
}

type metadataTokenWriter struct {
	set   func(paneID, source, name, value string) bool
	clear func(paneID, source, name string) bool
}

var herdrMetadataTokenWriter = metadataTokenWriter{
	set:   herdrcli.SetMetadataToken,
	clear: herdrcli.ClearMetadataToken,
}

// writeMetadataToken applies the pane's metadata write policy before deciding
// whether the current value needs a Herdr update. Live updates retain a
// last-known-good value when collection temporarily yields an empty value.
func writeMetadataToken(current map[string]string, paneID, name, value string, force, retainExistingOnEmpty bool) {
	if retainExistingOnEmpty && value == "" {
		return
	}
	writeMetadataTokenWith(herdrMetadataTokenWriter, current, paneID, name, value, force)
}

func writeMetadataTokenWith(writer metadataTokenWriter, current map[string]string, paneID, name, value string, force bool) {
	if !core.ShouldWriteToken(current, name, value, force) {
		return
	}
	if value == "" {
		writer.clear(paneID, herdrcli.Source, name)
	} else {
		writer.set(paneID, herdrcli.Source, name, value)
	}
}

// writeCacheHitTokens writes the hit-rate string onto exactly one of
// $cache_high / $cache_mid / $cache_low and clears the others. Herdr colors
// those tokens from config.toml. The unstyled $cache token is cleared so a
// leftover layout row cannot keep a previous ANSI value.
func writeCacheHitTokens(current map[string]string, paneID, cacheText string, hit float64, force, retainExistingOnEmpty bool) {
	writeCacheHitTokensWith(herdrMetadataTokenWriter, current, paneID, cacheText, hit, force, retainExistingOnEmpty)
}

func writeCacheHitTokensWith(writer metadataTokenWriter, current map[string]string, paneID, cacheText string, hit float64, force, retainExistingOnEmpty bool) {
	if retainExistingOnEmpty && cacheText == "" {
		return
	}
	active := ""
	if cacheText != "" {
		active = string(core.CacheHitBandFor(hit))
	}
	for _, name := range core.CacheHitTokenNames {
		value := ""
		if name == active {
			value = cacheText
		}
		writeMetadataTokenWith(writer, current, paneID, name, value, force)
	}
	writeMetadataTokenWith(writer, current, paneID, "cache", "", force)
}

// limitBandSource returns the headroom that picks the $limit colour band, or
// -1 when the row is not a subscription percentage (pay-as-you-go burn, or no
// limits collected yet).
func limitBandSource(providerLimits *limits.ProviderLimits, hasSessionBilling bool) float64 {
	if providerLimits == nil || hasSessionBilling {
		return -1
	}
	return limits.MinRemainingPercent(*providerLimits)
}

// writeLimitBandTokens writes limitText onto exactly one of $limit_high /
// $limit_mid / $limit_low and clears the others, the same exclusive shape the
// cache row uses. Herdr colours those tokens from config.toml; a plain $limit
// row stays untouched so existing layouts keep working.
func writeLimitBandTokens(current map[string]string, paneID, limitText string, remainingPercent float64, force, retainExistingOnEmpty bool) {
	writeLimitBandTokensWith(herdrMetadataTokenWriter, current, paneID, limitText, remainingPercent, force, retainExistingOnEmpty)
}

func writeLimitBandTokensWith(writer metadataTokenWriter, current map[string]string, paneID, limitText string, remainingPercent float64, force, retainExistingOnEmpty bool) {
	if retainExistingOnEmpty && limitText == "" {
		return
	}
	active := ""
	if limitText != "" {
		if remainingPercent < 0 {
			// A row that is not a percentage (pay-as-you-go burn, account label)
			// has no headroom to band on. The recommended layout renders only the
			// band tokens, so keep the text visible in the default-coloured band.
			active = string(core.LimitHigh)
		} else {
			active = string(core.LimitBandFor(remainingPercent))
		}
	}
	// Past the retain guard a real replacement row exists, so inactive bands are
	// cleared unconditionally (like the cache-band writer): a working pane
	// moving high→mid must not keep showing both bands.
	for _, name := range core.LimitTokenNames {
		value := ""
		if name == active {
			value = limitText
		}
		writeMetadataTokenWith(writer, current, paneID, name, value, force)
	}
}

// writeWindowBandTokens writes one banded token per window so a layout can
// colour each number separately: $limit_5h_high / _mid / _low, and the same for
// 7d and 30d. Absent windows are cleared rather than left stale.
func writeWindowBandTokens(current map[string]string, paneID string, bands []limits.SidebarWindowBand, retainExistingOnEmpty bool) {
	writeWindowBandTokensWith(herdrMetadataTokenWriter, current, paneID, bands, retainExistingOnEmpty)
}

func writeWindowBandTokensWith(writer metadataTokenWriter, current map[string]string, paneID string, bands []limits.SidebarWindowBand, retainExistingOnEmpty bool) {
	if retainExistingOnEmpty && len(bands) == 0 {
		return
	}
	byTag := make(map[string]limits.SidebarWindowBand, len(bands))
	for _, band := range bands {
		byTag[band.Tag] = band
	}
	for _, tag := range limits.SidebarWindowTags {
		band, present := byTag[tag]
		warning := ""
		if present {
			warning = band.Warning
		}
		writeMetadataTokenWith(writer, current, paneID, "limit_"+tag+"_warning", warning, false)
		for _, suffix := range []string{"high", "mid", "low"} {
			value := ""
			if present && band.Band.Suffix() == suffix {
				value = band.Text
			}
			writeMetadataTokenWith(writer, current, paneID, "limit_"+tag+"_"+suffix, value, false)
		}
	}
}

func clearPaneAttributionTokens(writer metadataTokenWriter, paneID string, tokens map[string]string, force bool) {
	writeMetadataTokenWith(writer, tokens, paneID, "limit", "", force)
	writeLimitBandTokensWith(writer, tokens, paneID, "", -1, force, false)
	writeWindowBandTokensWith(writer, tokens, paneID, nil, false)
	writeMetadataTokenWith(writer, tokens, paneID, "context", "", force)
	writeMetadataTokenWith(writer, tokens, paneID, "context_meter", "", force)
	writeCacheHitTokensWith(writer, tokens, paneID, "", 0, force, false)
}

// A routed collector is keyed by its canonical family. A direct collector is
// keyed by the pane's family, not by its potentially custom profile id.
func sidebarQuotaFamily(agent, providerID, limitsProviderID string) string {
	if limitsProviderID != providerID {
		return limitsProviderID
	}
	return agent
}

func sidebarQuotaOwner(families map[string]bool, providerID string, pane limits.OpenPaneSnapshot) (string, bool) {
	if families != nil && len(families) == 0 {
		return providerID, false
	}
	ownerID := limits.QuotaSubscriptionLimitsProviderID(providerID, pane, families)
	return ownerID, limits.QuotaFamilyAllowed(families, pane.Agent, providerID, ownerID)
}

func unresolvedQuotaDenied(families map[string]bool, agent string) bool {
	return families != nil && providers.ProviderHasCapability(agent, providers.CapOwnsSubscriptionQuota) &&
		!limits.QuotaFamilyAllowed(families, agent, agent, agent)
}

func isSidebarBurn(text string) bool {
	return strings.HasPrefix(text, "Σ ")
}

// Both writers combine a quota (or PAYG) prefix with the raw context meter.
// Without a meter, discard only a quota summary corroborated by the recorded
// subscription bands. A bare percentage must match the band's full text.
func contextWithoutQuota(tokens map[string]string) (string, bool) {
	context := tokens["context"]
	if meter := tokens["context_meter"]; meter != "" {
		prefix, combined := strings.CutSuffix(context, " · "+meter)
		return meter, combined && prefix != "" && !isSidebarBurn(prefix)
	}
	return "", matchesSidebarQuotaSummary(context, tokens)
}

func matchesSidebarQuotaSummary(text string, tokens map[string]string) bool {
	if isSidebarBurn(text) {
		return false
	}
	for part := range strings.SplitSeq(text, " · ") {
		if !matchesSidebarQuotaWindow(part, tokens) {
			return false
		}
	}
	return true
}

func matchesSidebarQuotaWindow(part string, tokens map[string]string) bool {
	partTag, partPercent, tagged := strings.Cut(part, " ")
	for _, tag := range limits.SidebarWindowTags {
		for _, suffix := range []string{"high", "mid", "low"} {
			windowText := tokens["limit_"+tag+"_"+suffix]
			if windowText == "" {
				continue
			}
			displayTag := ""
			first, rest, _ := strings.Cut(windowText, " ")
			if !strings.HasSuffix(first, "%") {
				// Bar mode prepends "<tag> <bar> " to the window text.
				displayTag = first
				_, windowText, _ = strings.Cut(rest, " ")
			}
			percent, _, _ := strings.Cut(windowText, " ")
			if !strings.HasSuffix(percent, "%") {
				continue
			}
			if part == windowText {
				return true
			}
			if !tagged || partPercent != percent {
				continue
			}
			if displayTag != "" {
				if partTag == displayTag {
					return true
				}
				continue
			}
			// Without bars the band records the percentage, not the display
			// tag. A window can use a duration other than its fixed slot name.
			if slices.Contains(limits.SidebarWindowTags, partTag) {
				return true
			}
			if duration, err := time.ParseDuration(partTag); err == nil && duration > 0 {
				return true
			}
		}
	}
	return false
}

// RunUpdate resolves usage for HERDR_PANE_ID and refreshes its sidebar tokens,
// including while the agent is working. force bypasses unchanged-value checks.
func RunUpdate(force bool) {
	RunUpdateForPane(os.Getenv("HERDR_PANE_ID"), force)
}

// RunUpdateForPane resolves usage for paneID and refreshes its sidebar tokens.
// force bypasses unchanged-value checks.
func RunUpdateForPane(paneID string, force bool) {
	if paneID == "" {
		return
	}

	pane := herdrcli.GetPaneInfo(paneID)
	if pane.Agent == nil {
		return
	}

	p := providers.FindProvider(*pane.Agent)

	// A working pane can briefly have no fresh limit or context value while its
	// collector or transcript is between complete records. Keep its last-known-
	// good metadata until a positive update arrives; settled and forced updates
	// may still clear stale values.
	retainExistingOnEmpty := !force && pane.AgentStatus != nil && *pane.AgentStatus == "working"
	// Row 1 stands in for Herdr's built-in `tab`/`pane` tokens, which render
	// blank whenever a tab keeps its auto-assigned numeric label and the
	// pane was never renamed. Fall back through the workspace ("space")
	// name so the row is never empty.
	naming := herdrcli.GetPaneNaming(pane)
	title := core.ResolveSidebarTitle(naming.PaneLabel, naming.TabLabel, naming.TabNumber, naming.WorkspaceLabel)
	writeMetadataToken(pane.Tokens, paneID, "title", title, force, retainExistingOnEmpty)

	// usagebar cannot read usage for agents without a provider, but their row
	// still needs $title and $provider in place of Herdr's own tokens. Usage left
	// by an earlier agent in the same pane is cleared, not shown under this one.
	// It is cleared while working too: with no provider, nothing will refill it.
	if p == nil {
		writeMetadataToken(pane.Tokens, paneID, "limit", "", force, false)
		writeLimitBandTokens(pane.Tokens, paneID, "", -1, force, false)
		writeWindowBandTokens(pane.Tokens, paneID, nil, false)
		writeMetadataToken(pane.Tokens, paneID, "provider", *pane.Agent, force, retainExistingOnEmpty)
		writeMetadataToken(pane.Tokens, paneID, "context", "", force, false)
		writeMetadataToken(pane.Tokens, paneID, "context_meter", "", force, false)
		writeCacheHitTokens(pane.Tokens, paneID, "", 0, force, false)
		return
	}

	cwd := paneCwdForUpdate(pane)
	nowMs := time.Now().UnixMilli()
	// Subscription limits only apply when the pane's session is billed against
	// a subscription plan; a pay-as-you-go backend (API key, custom base_url)
	// has no plan window to report against, so the row shows the pane's
	// whole-session token/cost total instead.
	var sid *string
	if pane.AgentSession != nil {
		sid = &pane.AgentSession.Value
	}
	snapshot := limits.OpenPaneSnapshot{PaneID: paneID, Agent: *pane.Agent, SessionID: sid, Cwd: cwd}
	families := limits.ResolvedProviderFamilies()

	// Resolve which specific provider this pane belongs to. A multi-profile
	// pane with no unique session-store match is intentionally left unresolved.
	claudeProfiles := limits.ResolvedClaudeProfiles()
	codexProfiles := limits.ResolvedCodexProfiles()
	grokProfiles := limits.ResolvedGrokProfiles()
	openCodeProfiles := limits.ResolvedOpenCodeProfiles()
	providerID, match := limits.BuildHarnessPaneProviderResolver(
		claudeProfiles, codexProfiles, grokProfiles, openCodeProfiles,
	)(snapshot)
	if match == limits.PaneProviderAmbiguous {
		clearPaneAttributionTokens(herdrMetadataTokenWriter, paneID, pane.Tokens, force)
		writeMetadataToken(pane.Tokens, paneID, "provider", *pane.Agent, force, false)
		return
	}
	if match != limits.PaneProviderResolved {
		if unresolvedQuotaDenied(families, snapshot.Agent) {
			multi := sidebarHasMultipleProfiles(snapshot.Agent, claudeProfiles, codexProfiles, grokProfiles, openCodeProfiles)
			clearDisabledQuotaTokens(herdrMetadataTokenWriter, paneID, pane.Tokens, multi, force)
			writeMetadataToken(pane.Tokens, paneID, "provider", formatSidebarProvider(*pane.Agent, p.AgentID(), snapshot), force, retainExistingOnEmpty)
			return
		}
		// A missing match can be transient. Keep a working pane's tokens.
		writeMetadataToken(pane.Tokens, paneID, "limit", "", force, retainExistingOnEmpty)
		writeLimitBandTokens(pane.Tokens, paneID, "", -1, force, retainExistingOnEmpty)
		writeWindowBandTokens(pane.Tokens, paneID, nil, retainExistingOnEmpty)
		writeMetadataToken(pane.Tokens, paneID, "provider", formatSidebarProvider(*pane.Agent, p.AgentID(), snapshot), force, retainExistingOnEmpty)
		writeMetadataToken(pane.Tokens, paneID, "context", "", force, retainExistingOnEmpty)
		writeMetadataToken(pane.Tokens, paneID, "context_meter", "", force, retainExistingOnEmpty)
		writeCacheHitTokens(pane.Tokens, paneID, "", 0, force, retainExistingOnEmpty)
		return
	}

	billingMode := limits.PaneBillingMode(providerID, snapshot, limits.DefaultBillingDeps())
	limitsProviderID, quotaAllowed := sidebarQuotaOwner(families, providerID, snapshot)
	quotaDenied := families != nil && !quotaAllowed
	var displayProviderID string
	if quotaAllowed && billingMode == limits.BillingSubscription {
		displayProviderID = limits.SubscriptionDisplayProviderID(providerID, snapshot)
	}
	var providerLimits *limits.ProviderLimits
	var totalTokens, totalCostUSD float64
	hasSessionBilling := false
	switch billingMode {
	case limits.BillingPayAsYouGo:
		totalTokens, totalCostUSD = limits.PaneTotalUsage(providerID, snapshot, nowMs)
		hasSessionBilling = true
	case limits.BillingUnknown:
		if billing, ok := limits.SessionBillingForPane(snapshot); ok {
			totalTokens, totalCostUSD = float64(billing.Tokens), billing.CostUSD
			hasSessionBilling = true
		}
	}
	// BillingUnknown may fall back to quota only if the pane's owner permits
	// subscription collection. Session billing and context are independent.
	if quotaAllowed && billingMode != limits.BillingPayAsYouGo && !hasSessionBilling {
		// Sidebar refresh deliberately collects only this pane's provider and leaves
		// Attach nil, avoiding the heavier cross-pane activity aggregation path.
		// Profile ids need not be unique across families.
		collectOptions := limits.DefaultCollectOptionsWithFamilies(map[string]bool{
			sidebarQuotaFamily(snapshot.Agent, providerID, limitsProviderID): true,
		})
		collectOptions.Only = map[string]bool{limitsProviderID: true}
		collected := limits.CollectAllProviderLimits(cwd, nowMs, collectOptions)
		if len(collected) > 0 {
			providerLimits = &collected[0]
		}
	}
	fallbackProviderText := formatSidebarProvider(*pane.Agent, p.AgentID(), snapshot)
	providerText, limitText := formatSidebarBillingTokens(
		billingMode, fallbackProviderText, displayProviderID,
		providerLimits, totalTokens, totalCostUSD, hasSessionBilling, nowMs, limits.ResolvedLimitPercent(),
	)

	// When the account occupies $limit, the usage summary moves into $context.
	_, accountText := sidebarAccountIdentity(snapshot.Agent, providerID, claudeProfiles, codexProfiles, grokProfiles, openCodeProfiles)
	limitToken := limitText
	if accountText != "" {
		limitToken = accountText
	}
	// Working panes keep last-known burn when the session read is incomplete,
	// but quota opt-out must take effect without waiting for the pane to idle.
	if quotaDenied && retainExistingOnEmpty && limitToken == "" {
		clearNonBurnLimitTokens(herdrMetadataTokenWriter, paneID, pane.Tokens, force)
	} else {
		writeMetadataToken(pane.Tokens, paneID, "limit", limitToken, force, retainExistingOnEmpty)
		writeLimitBandTokens(pane.Tokens, paneID, limitToken, limitBandSource(providerLimits, hasSessionBilling), force, retainExistingOnEmpty)
	}
	// Per-window bands: each number carries its own colour, so a 37% month is
	// red while a comfortable 5h stays default. Cleared for pay-as-you-go rows.
	var windowBands []limits.SidebarWindowBand
	if providerLimits != nil && !hasSessionBilling {
		windowBands = limits.FormatSidebarWindowBands(*providerLimits, limits.ResolvedLimitPercent(), nowMs)
	}
	writeWindowBandTokens(pane.Tokens, paneID, windowBands, retainExistingOnEmpty && !quotaDenied)

	// Stands in for Herdr's `agent` token so a pay-as-you-go pane names the
	// backend it is actually billing ("deepseek") instead of the harness.
	writeMetadataToken(pane.Tokens, paneID, "provider", providerText, force, retainExistingOnEmpty)

	// Context tokens: claude is read from its resolved profile's own transcript
	// root (bypassing the registry's default-root lookup) so a non-default
	// account's context display doesn't fall back to ~/.claude/projects.
	usage := resolvePaneUsage(
		paneID,
		pane,
		p,
		providerID,
		claudeProfiles,
		codexProfiles,
		grokProfiles,
		openCodeProfiles,
	)

	contextPrefix := ""
	if accountText != "" {
		contextPrefix = limitText
	}

	var retainedContext string
	var staleQuotaContext bool
	if quotaDenied {
		retainedContext, staleQuotaContext = contextWithoutQuota(pane.Tokens)
	}
	contextText := func(statusText string) string {
		if statusText == "" && retainExistingOnEmpty && staleQuotaContext {
			statusText = retainedContext
		}
		return combineLimitAndContext(contextPrefix, statusText)
	}

	if usage == nil {
		writeMetadataToken(pane.Tokens, paneID, "context", contextText(""), force, retainExistingOnEmpty && !staleQuotaContext)
		// No meter this pass: keep the internal token's policy aligned with
		// $context so the periodic publisher never rebuilds on a stale meter.
		writeMetadataToken(pane.Tokens, paneID, "context_meter", "", force, retainExistingOnEmpty)
		writeCacheHitTokens(pane.Tokens, paneID, "", 0, force, retainExistingOnEmpty)
		return
	}

	liveWidth := herdrcli.GetSidebarWidthColumns(paneID)
	sidebarW := core.ResolveSidebarWidth(liveWidth, core.ResolveConfigSidebarWidth())
	maxCols := core.EstimateStatusMaxColumns(&sidebarW)
	maxCols = reserveColumnsFor(maxCols, contextPrefix)
	statusText := core.FormatUsageStatus(*usage, core.FormatUsageOptions{MaxColumns: maxCols})
	writeMetadataToken(pane.Tokens, paneID, "context", contextText(statusText), force, retainExistingOnEmpty && !staleQuotaContext)
	// The multi-profile periodic publisher rewrites only the limit prefix of
	// $context. Publishing the raw meter here saves that consumer from parsing
	// the row, whose first " · " is no longer the prefix boundary once
	// multi-window limit text carries its own separators.
	writeMetadataToken(pane.Tokens, paneID, "context_meter", statusText, force, retainExistingOnEmpty)
	if !limits.ResolvedCacheDisplay() {
		// Explicit opt-out clears prior cache metadata, including working panes.
		writeCacheHitTokens(pane.Tokens, paneID, "", 0, force, false)
		return
	}
	cacheText := ""
	hit := 0.0
	if cache := core.SidebarCache(*usage); cache != nil {
		cacheText = core.FormatCacheStatus(*cache, time.Now().Unix())
		hit = cache.HitPercent
	}
	writeCacheHitTokens(pane.Tokens, paneID, cacheText, hit, force, retainExistingOnEmpty)
}

func attachClaudePromptCacheTTL(usage *core.ContextUsage, limitsCachePath string) {
	if usage == nil || usage.Cache == nil {
		return
	}
	usage.Cache.ExpiresAtUnix = limits.ReadPromptCacheExpiresAt(limitsCachePath)
}
