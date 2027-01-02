/**
 * Body of the pane.agent_status_changed event: resolves usage for the
 * target pane and refreshes its sidebar label.
 */
package update

import (
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/herdrcli"
	"github.com/senna-lang/herdr-agent-usage/internal/limits"
	"github.com/senna-lang/herdr-agent-usage/internal/provider"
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
	writeContextTokensWith(writer, tokens, paneID, "", "", force)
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

// A display label may contain the window separator or duplicate another
// label. Record the exact quota prefix alongside the row that contains it.
func writeContextTokensWith(writer metadataTokenWriter, tokens map[string]string, paneID, context, quota string, force bool) {
	writeMetadataTokenWith(writer, tokens, paneID, "context", context, force)
	writeMetadataTokenWith(writer, tokens, paneID, "context_quota", quota, false)
}

func clearDisabledQuotaContext(writer metadataTokenWriter, paneID string, tokens map[string]string, force bool) bool {
	meter, combined := contextWithoutQuota(tokens)
	if combined {
		writeMetadataTokenWith(writer, tokens, paneID, "context", meter, force)
	}
	writeMetadataTokenWith(writer, tokens, paneID, "context_quota", "", false)
	return combined
}

func contextWithoutQuota(tokens map[string]string) (string, bool) {
	context, meter := tokens["context"], tokens["context_meter"]
	if quota := tokens["context_quota"]; quota != "" {
		if context == quota {
			return "", true
		}
		// A mismatched row has been replaced independently. Never infer
		// that it still belongs to this quota from its displayed text.
		return meter, meter != "" && context == combineLimitAndContext(quota, meter)
	}
	// Without a recorded prefix, require subscription bands even when the
	// meter matches. Once opt-out clears the bands, a later pass must leave
	// independent text ending in the same meter intact.
	if meter != "" {
		prefix, combined := strings.CutSuffix(context, " · "+meter)
		return meter, combined && prefix != "" && !isSidebarBurn(prefix) && hasSidebarWindowTokens(tokens)
	}
	return "", matchesSidebarQuotaSummary(context, tokens)
}

var (
	sidebarQuotaValue    = regexp.MustCompile(`^(100|[1-9]?[0-9])%( [1-9][0-9]*[mhd])?$`)
	sidebarQuotaDuration = regexp.MustCompile(`^[1-9][0-9]*[mhd]$`)
	// Current fractional bars and the older solid/empty style.
	sidebarQuotaBar = regexp.MustCompile(`^([█▏▎▍▌▋▊▉░]{8}|[▰▱]{8})$`)
)

type sidebarQuotaWindow struct {
	tag, value   string
	bar, matched bool
}

// Read the percentage and optional countdown from the right. Everything
// before them is the display tag, except for a bar in a band token.
func parseSidebarQuotaWindow(text string, band bool) (sidebarQuotaWindow, bool) {
	end := strings.LastIndexByte(text, '%')
	if end < 0 {
		return sidebarQuotaWindow{}, false
	}
	space := strings.LastIndexByte(text[:end], ' ')
	w := sidebarQuotaWindow{value: text[space+1:]}
	if !sidebarQuotaValue.MatchString(w.value) {
		return sidebarQuotaWindow{}, false
	}
	if space >= 0 {
		w.tag = text[:space]
		if w.tag == "" || strings.TrimSpace(w.tag) != w.tag {
			return sidebarQuotaWindow{}, false
		}
		if i := strings.LastIndexByte(w.tag, ' '); band && i > 0 && sidebarQuotaBar.MatchString(w.tag[i+1:]) {
			w.tag, w.bar = w.tag[:i], true
		}
	}
	return w, true
}

func (band sidebarQuotaWindow) matches(part sidebarQuotaWindow) bool {
	if part.tag == "" {
		// Compact omits only unscoped tags. Never drop a countdown here.
		return part.value == band.value && (band.tag == "" || band.bar && unscopedSidebarTag(band.tag))
	}
	if band.tag == "" {
		// A fixed slot need not have its nominal duration.
		if !unscopedSidebarTag(part.tag) {
			return false
		}
	} else if part.tag != band.tag {
		return false
	}
	// Shortest and all omit the countdown; compact includes it verbatim.
	percent, _, _ := strings.Cut(band.value, " ")
	return part.value == percent || part.value == band.value
}

func unscopedSidebarTag(tag string) bool {
	return tag == "—" || sidebarQuotaDuration.MatchString(tag)
}

func matchesSidebarQuotaSummary(text string, tokens map[string]string) bool {
	if isSidebarBurn(text) || !strings.Contains(text, "%") {
		return false
	}
	bands := make([]sidebarQuotaWindow, 0, len(limits.SidebarWindowTags))
	for _, tag := range limits.SidebarWindowTags {
		for _, suffix := range []string{"high", "mid", "low"} {
			if band, ok := parseSidebarQuotaWindow(tokens["limit_"+tag+"_"+suffix], true); ok {
				bands = append(bands, band)
			}
		}
	}
	if len(bands) == 0 {
		return false
	}

	matched := 0
	for textPart := range strings.SplitSeq(text, " · ") {
		part, ok := parseSidebarQuotaWindow(textPart, false)
		if !ok {
			return false
		}
		sameTag := false
		found := false
		for i, band := range bands {
			if !band.matched && band.matches(part) {
				bands[i].matched = true
				matched++
				found = true
				break
			}
			sameTag = sameTag || band.tag == part.tag
		}
		if found {
			continue
		}
		// Extras have no fixed token. Require a distinct scope and duration
		// and corroborate the rest of the summary against every fixed band.
		space := strings.LastIndexByte(part.tag, ' ')
		if sameTag || space <= 0 || !sidebarQuotaDuration.MatchString(part.tag[space+1:]) {
			return false
		}
	}
	// Only the shortest-window presentation can omit fixed windows.
	return matched == len(bands) || matched == 1 && !strings.Contains(text, " · ")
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
	retainExistingOnEmpty := !force && paneWorking(pane)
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
		clearPaneAttributionTokens(herdrMetadataTokenWriter, paneID, pane.Tokens, force)
		writeMetadataToken(pane.Tokens, paneID, "provider", *pane.Agent, force, retainExistingOnEmpty)
		return
	}

	nowMs := time.Now().UnixMilli()
	snapshot := paneSnapshot(paneID, pane)
	families := limits.ResolvedProviderFamilies()

	// A multi-profile pane with no unique session-store match is unresolved.
	profiles := loadPaneProfiles()
	providerID, match := profiles.resolver.Resolve(snapshot)
	if match == provider.PaneProfileAmbiguous {
		clearPaneAttributionTokens(herdrMetadataTokenWriter, paneID, pane.Tokens, force)
		writeMetadataToken(pane.Tokens, paneID, "provider", *pane.Agent, force, false)
		return
	}
	if match != provider.PaneProfileResolved {
		if unresolvedQuotaDenied(families, snapshot.Agent) {
			multi := profiles.resolver.MultipleProfiles(snapshot.Agent)
			clearDisabledQuotaTokens(herdrMetadataTokenWriter, paneID, pane.Tokens, multi, force)
			writeMetadataToken(pane.Tokens, paneID, "provider", formatSidebarProvider(*pane.Agent, p.AgentID(), snapshot), force, retainExistingOnEmpty)
			return
		}
		// A missing match can be transient. Keep a working pane's tokens.
		writeMetadataToken(pane.Tokens, paneID, "limit", "", force, retainExistingOnEmpty)
		writeLimitBandTokens(pane.Tokens, paneID, "", -1, force, retainExistingOnEmpty)
		writeWindowBandTokens(pane.Tokens, paneID, nil, retainExistingOnEmpty)
		writeMetadataToken(pane.Tokens, paneID, "provider", formatSidebarProvider(*pane.Agent, p.AgentID(), snapshot), force, retainExistingOnEmpty)
		if !retainExistingOnEmpty {
			writeContextTokensWith(herdrMetadataTokenWriter, pane.Tokens, paneID, "", "", force)
		}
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
		collected := limits.CollectAllProviderLimits(snapshot.Cwd, nowMs, collectOptions)
		if len(collected) > 0 {
			shown := collected[0].ForPane(limitsProviderID != providerID)
			providerLimits = &shown
		}
	}
	fallbackProviderText := formatSidebarProvider(*pane.Agent, p.AgentID(), snapshot)
	providerText, limitText := formatSidebarBillingTokens(
		billingMode, fallbackProviderText, displayProviderID,
		providerLimits, totalTokens, totalCostUSD, hasSessionBilling, nowMs, limits.ResolvedLimitPercent(),
	)

	// When the account occupies $limit, the usage summary moves into $context.
	accountText := profiles.sidebarAccountLabel(snapshot.Agent, providerID)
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

	usage := profiles.resolvePaneUsage(paneID, pane, p, providerID)

	var contextPrefix, contextQuota string
	if accountText != "" {
		contextPrefix = limitText
		if providerLimits != nil && !hasSessionBilling {
			contextQuota = limitText
		}
	}

	if usage != nil && usage.ContextInvalidated {
		writeContextTokensWith(herdrMetadataTokenWriter, pane.Tokens, paneID, contextPrefix, contextQuota, force)
		writeMetadataToken(pane.Tokens, paneID, "context_meter", "", force, false)
		writeCacheHitTokens(pane.Tokens, paneID, "", 0, force, false)
		return
	}

	statusText := ""
	if usage != nil {
		statusText = formatPaneContextMeter(paneID, *usage, contextPrefix)
	}
	marked := pane.Tokens["context_quota"] != ""
	quotaMovedToLimit := marked && accountText == "" && providerLimits != nil && limitText != ""
	quotaOptOut := quotaDenied && (retainExistingOnEmpty || marked)
	if contextPrefix == "" && statusText == "" && (quotaOptOut || quotaMovedToLimit) {
		// Opt-out and profile changes retire the quota prefix, not an
		// independent row or a meter from a previous successful read.
		clearDisabledQuotaContext(herdrMetadataTokenWriter, paneID, pane.Tokens, force)
	} else {
		meter := statusText
		if quotaDenied && retainExistingOnEmpty && meter == "" {
			if retained, combined := contextWithoutQuota(pane.Tokens); combined {
				meter = retained
			}
		}
		context := combineLimitAndContext(contextPrefix, meter)
		if context != "" || !retainExistingOnEmpty {
			writeContextTokensWith(herdrMetadataTokenWriter, pane.Tokens, paneID, context, contextQuota, force)
		}
		writeMetadataToken(pane.Tokens, paneID, "context_meter", statusText, force, retainExistingOnEmpty)
	}
	if usage == nil {
		writeCacheHitTokens(pane.Tokens, paneID, "", 0, force, retainExistingOnEmpty)
		return
	}
	if !limits.ResolvedCacheDisplay() {
		// Explicit opt-out clears prior cache metadata, including working panes.
		writeCacheHitTokens(pane.Tokens, paneID, "", 0, force, false)
		return
	}
	writePaneCacheUsage(herdrMetadataTokenWriter, pane.Tokens, paneID, usage, time.Now().Unix(), force, retainExistingOnEmpty)
}

func attachClaudePromptCacheTTL(usage *core.ContextUsage, limitsCachePath string) {
	if usage == nil || usage.Cache == nil {
		return
	}
	usage.Cache.ExpiresAtUnix = limits.ReadPromptCacheExpiresAt(limitsCachePath)
}
