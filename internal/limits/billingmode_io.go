/**
 * I/O adapters for billing-mode detection: reads local harness stores
 * (claude.json, codex rollouts, opencode.db, grok auth.json / config.toml)
 * and feeds the pure detectors in billingmode.go.
 */
package limits

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/fsutil"
	providercontract "github.com/senna-lang/herdr-agent-usage/internal/provider"
	"github.com/senna-lang/herdr-agent-usage/internal/providers"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/claude"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/codex"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/grok"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/kilo"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/omp"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/opencode"
	_ "modernc.org/sqlite"
)

// statusLineCacheFreshMs bounds how old a statusLine rate_limits cache may be
// to still count as subscription evidence (7 days — one full weekly window).
const statusLineCacheFreshMs = 7 * 24 * 60 * 60 * 1000

// DefaultBillingDeps returns production billing-mode resolvers. It resolves the
// profile snapshot once and shares it across both mode closures and the id
// list, so a BillingProviderFilter pass agrees on one profile set instead of
// re-resolving config/env per pane.
func DefaultBillingDeps() BillingDeps {
	profiles := ResolvedClaudeProfiles()
	codexProfiles := ResolvedCodexProfiles()
	grokProfiles := ResolvedGrokProfiles()
	openCodeProfiles := ResolvedOpenCodeProfiles()
	return billingDepsForProfiles(profiles, codexProfiles, grokProfiles, openCodeProfiles)
}

func billingDepsForProfiles(profiles []claude.ClaudeProfile, codexProfiles []codex.CodexProfile, grokProfiles []grok.GrokProfile, openCodeProfiles []opencode.OpenCodeProfile) BillingDeps {
	ids := make([]string, len(profiles))
	for i, profile := range profiles {
		ids[i] = profile.ID
	}
	codexIDs := make([]string, len(codexProfiles))
	for i, profile := range codexProfiles {
		codexIDs[i] = profile.ID
	}
	grokIDs := make([]string, len(grokProfiles))
	for i, profile := range grokProfiles {
		grokIDs[i] = profile.ID
	}
	openCodeIDs := make([]string, len(openCodeProfiles))
	for i, profile := range openCodeProfiles {
		openCodeIDs[i] = profile.ID
	}

	deps := BillingDeps{
		PaneMode: func(harnessID string, pane OpenPaneSnapshot) BillingMode {
			providerID := harnessID
			switch harnessID {
			case "claude":
				providerID, _ = BuildClaudePaneProviderResolver(profiles)(pane)
			case "codex":
				providerID, _ = BuildCodexPaneProviderResolver(codexProfiles)(pane)
			case "grok":
				providerID, _ = BuildGrokPaneProviderResolver(grokProfiles)(pane)
			case "opencode":
				providerID, _ = BuildOpenCodePaneProviderResolver(openCodeProfiles)(pane)
			}
			return paneBillingModeWith(profiles, codexProfiles, grokProfiles, openCodeProfiles, providerID, pane)
		},
		AccountMode: func(providerID string) BillingMode {
			return accountBillingModeWith(profiles, grokProfiles, providerID)
		},
		ClaudeProfileIDs:   ids,
		CodexProfileIDs:    codexIDs,
		GrokProfileIDs:     grokIDs,
		OpenCodeProfileIDs: openCodeIDs,
		ResolvePane: func(pane OpenPaneSnapshot) (string, string, bool) {
			return resolveBilledPane(profiles, codexProfiles, grokProfiles, openCodeProfiles, pane)
		},
	}
	deps.quotaResolvePane = func(families map[string]bool, pane OpenPaneSnapshot) (quotaPaneTarget, bool) {
		harness := agentToProvider[strings.ToLower(pane.Agent)]
		pane.Agent = harness
		if harness == openCodeFamily && !families[harness] {
			return quotaPaneTarget{}, false
		}
		id, direct := resolveDirectBilledPane(profiles, codexProfiles, grokProfiles, openCodeProfiles, harness, pane)
		if harness == openCodeFamily {
			if !direct {
				return quotaPaneTarget{}, false
			}
			// OpenCode is a direct profiled owner. Classify its recorded
			// backend without promoting an API pane to another quota owner
			// or borrowing credentials from the ambient auth store.
			var backend string
			if profile, ok := openCodeProfileByIDIn(openCodeProfiles, id); ok && !profile.Implicit {
				backend = opencodePaneBackendIDIn(profile.DataDir, pane)
			} else {
				backend = opencodePaneBackendID(pane)
			}
			return quotaPaneTarget{
				provider:      quotaProvider{harness, id},
				harness:       harness,
				directMode:    OpenCodeBillingModeFromProviderID(&backend),
				hasDirectMode: true,
			}, true
		}
		if source := paneRouteSourceFor(harness); source.backend != nil {
			// A denied destination still resolves to its own family, never
			// activating the source as an unresolved direct profile.
			if route, ok, blocked := quotaRouteForBackend(families, source.backend(pane), source.credential); ok || blocked {
				collectorID := route.CollectorProviderID
				return quotaPaneTarget{provider: quotaProvider{collectorID, collectorID}, harness: harness, routed: true}, true
			}
		}
		if !direct || !families[harness] {
			return quotaPaneTarget{}, false
		}
		return quotaPaneTarget{provider: quotaProvider{harness, id}, harness: harness}, true
	}
	deps.quotaAccountMode = func(provider quotaProvider) BillingMode {
		switch provider.family {
		case claudeFamily:
			return accountBillingModeWith(profiles, nil, provider.id)
		case grokFamily:
			return accountBillingModeWith(nil, grokProfiles, provider.id)
		default:
			return BillingUnknown
		}
	}
	deps.quotaPaneMode = func(target quotaPaneTarget, pane OpenPaneSnapshot) BillingMode {
		if target.routed {
			return BillingSubscription
		}
		if target.hasDirectMode {
			return target.directMode
		}
		pane.Agent = target.harness
		return paneBillingModeForFamily(profiles, codexProfiles, grokProfiles, openCodeProfiles, target.provider.family, target.provider.id, pane)
	}
	return deps
}

func resolveBilledPane(profiles []claude.ClaudeProfile, codexProfiles []codex.CodexProfile, grokProfiles []grok.GrokProfile, openCodeProfiles []opencode.OpenCodeProfile, pane OpenPaneSnapshot) (providerID, harnessID string, ok bool) {
	harnessID, ok = agentToProvider[strings.ToLower(pane.Agent)]
	if !ok {
		return "", "", false
	}
	if !isProfileQuotaFamily(harnessID) {
		if route, routed := paneSubscriptionRoute(harnessID, pane); routed {
			return route.CollectorProviderID, harnessID, true
		}
	}
	providerID, ok = resolveDirectBilledPane(profiles, codexProfiles, grokProfiles, openCodeProfiles, harnessID, pane)
	return providerID, harnessID, ok
}

func isProfileQuotaFamily(family string) bool {
	return family == claudeFamily || family == codexFamily || family == grokFamily || family == openCodeFamily
}

func resolveDirectBilledPane(profiles []claude.ClaudeProfile, codexProfiles []codex.CodexProfile, grokProfiles []grok.GrokProfile, openCodeProfiles []opencode.OpenCodeProfile, harnessID string, pane OpenPaneSnapshot) (providerID string, ok bool) {
	switch harnessID {
	case "claude":
		providerID, ok = BuildClaudePaneProviderResolver(profiles)(pane)
	case "codex":
		providerID, ok = BuildCodexPaneProviderResolver(codexProfiles)(pane)
	case "grok":
		providerID, ok = BuildGrokPaneProviderResolver(grokProfiles)(pane)
	case "opencode":
		providerID, ok = BuildOpenCodePaneProviderResolver(openCodeProfiles)(pane)
	default:
		return harnessID, true
	}
	return providerID, ok
}

// paneBillingModeWith dispatches by provider id against an explicit profile
// snapshot. Claude-family ids (any configured profile, not just the literal
// "claude") resolve via that profile's own ConfigDir rather than the ambient
// CLAUDE_CONFIG_DIR — the read side (panel/sidebar) never sees that env var, so
// per-profile billing detection must thread the resolved profile's paths.
func paneBillingModeWith(profiles []claude.ClaudeProfile, codexProfiles []codex.CodexProfile, grokProfiles []grok.GrokProfile, openCodeProfiles []opencode.OpenCodeProfile, providerID string, pane OpenPaneSnapshot) BillingMode {
	return paneBillingModeForFamily(profiles, codexProfiles, grokProfiles, openCodeProfiles, "", providerID, pane)
}

func paneBillingModeForFamily(profiles []claude.ClaudeProfile, codexProfiles []codex.CodexProfile, grokProfiles []grok.GrokProfile, openCodeProfiles []opencode.OpenCodeProfile, family, providerID string, pane OpenPaneSnapshot) BillingMode {
	if session, found := SessionBillingForPane(pane); found {
		// The adapter has already classified its own billing routes, so
		// this layer never interprets a vendor billing string.
		switch session.Class {
		case core.BillingClassPayAsYouGo:
			return BillingPayAsYouGo
		case core.BillingClassSubscription:
			return BillingSubscription
		case core.BillingClassUnknown:
			return BillingUnknown
		}
	}
	canonicalID := providerID
	if family != "" {
		canonicalID = family
	}
	if providers.ProviderHasCapability(canonicalID, providers.CapSubscriptionOnly) {
		// The product offers no per-session backend choice, so every session
		// meters against the account's plan the moment it exists.
		return BillingSubscription
	}
	if profile, ok := profileByIDIn(profiles, providerID); ok && (family == "" || family == claudeFamily) {
		return claudePaneBillingModeIn(profile.ConfigDir, pane)
	}
	if profile, ok := codexProfileByIDIn(codexProfiles, providerID); ok && (family == "" || family == codexFamily) {
		return codexPaneBillingModeIn(profile.Home, pane)
	}
	if profile, ok := grokProfileByIDIn(grokProfiles, providerID); ok && (family == "" || family == grokFamily) {
		if profile.Implicit {
			return grokPaneBillingMode(pane)
		}
		return grokPaneBillingModeIn(profile.Home, pane)
	}
	if profile, ok := openCodeProfileByIDIn(openCodeProfiles, providerID); ok && (family == "" || family == openCodeFamily) {
		if profile.Implicit {
			return opencodePaneBillingMode(pane)
		}
		return opencodePaneBillingModeIn(profile.DataDir, pane)
	}

	switch canonicalID {
	case "opencode":
		if _, ok := paneSubscriptionRoute(providerID, pane); ok {
			return BillingSubscription
		}
		if paneHasOAuthCredential(providerID, pane) {
			// This is a real subscription/login, but its collector is not
			// implemented yet (for example Copilot). Never turn it into a
			// fabricated API spend total merely because the collector is absent.
			return BillingUnknown
		}
		return opencodePaneBillingMode(pane)
	case "kilo":
		if _, ok := paneSubscriptionRoute(providerID, pane); ok {
			// The session records a known subscription gateway. Its quota is
			// owned by that gateway's account, not by the Kilo harness.
			return BillingSubscription
		}
		if paneHasOAuthCredential(providerID, pane) {
			// A real login whose collector is not implemented must not be turned
			// into a fabricated spend total.
			return BillingUnknown
		}
		// Any other Kilo backend draws on a credential Kilo filed itself, so
		// the pane is pay-as-you-go there rather than on a Kilo allowance.
		if backendID := kiloPaneBackendID(pane); backendID != "" && backendID != kilo.GatewayProviderID {
			return BillingPayAsYouGo
		}
		// No backend evidence at all: fail open rather than hide the pane.
		return BillingUnknown
	case "omp", "pi":
		if _, ok := paneSubscriptionRoute(providerID, pane); ok {
			// The session records a known subscription gateway. Its quota is
			// owned by that gateway's account, not by the OMP/Pi harness.
			return BillingSubscription
		}
		if paneHasOAuthCredential(providerID, pane) {
			return BillingUnknown
		}
		// Other OMP / stock Pi sessions have no positive subscription route
		// evidence, so retain the backend-scoped PAYG behavior.
		return BillingPayAsYouGo
	case "grok":
		return grokPaneBillingMode(pane)
	default:
		return BillingUnknown
	}
}

// SubscriptionLimitsProviderID maps a pane's harness provider to the account
// provider that owns its subscription windows. OMP/Pi can run supported
// subscription gateways inside their own harness sessions.
func SubscriptionLimitsProviderID(providerID string, pane OpenPaneSnapshot) string {
	if route, ok := paneSubscriptionRoute(providerID, pane); ok {
		return route.CollectorProviderID
	}
	return providerID
}

// SubscriptionDisplayProviderID returns the provider label that should sit
// beside a subscription limit.  It preserves the gateway's distinct name
// (not the OMP/Pi harness and not the collector's internal id).
func SubscriptionDisplayProviderID(providerID string, pane OpenPaneSnapshot) string {
	if route, ok := paneSubscriptionRoute(providerID, pane); ok {
		return route.DisplayProviderID
	}
	return providerID
}

func accountBillingModeWith(profiles []claude.ClaudeProfile, grokProfiles []grok.GrokProfile, providerID string) BillingMode {
	if profile, ok := profileByIDIn(profiles, providerID); ok {
		return claudeAccountBillingModeIn(profile.JSONPath, profile.LimitsCache, profile.ConfigDir)
	}
	if profile, ok := grokProfileByIDIn(grokProfiles, providerID); ok {
		if profile.Implicit {
			return grokAccountBillingMode()
		}
		return grokAccountBillingModeAt(filepath.Join(profile.Home, "auth.json"))
	}
	switch providerID {
	case "grok":
		return grokAccountBillingMode()
	default:
		return BillingUnknown
	}
}

// opencodePaneBillingMode classifies a pane by the backend its session last
// used ("" when it cannot be resolved).
func opencodePaneBillingMode(pane OpenPaneSnapshot) BillingMode {
	backendID := opencodePaneBackendID(pane)
	if backendID == "" {
		return BillingUnknown
	}
	return OpenCodeBillingModeFromProviderID(&backendID)
}

func opencodePaneBillingModeIn(dataDir string, pane OpenPaneSnapshot) BillingMode {
	backendID := opencodePaneBackendIDIn(dataDir, pane)
	if backendID == "" {
		return BillingUnknown
	}
	credentialType := opencode.CredentialType(backendID)
	if _, ok := SubscriptionRouteForProviderAuth(backendID, credentialType); ok {
		return BillingSubscription
	}
	if strings.Contains(credentialType, "oauth") {
		return BillingUnknown
	}
	return OpenCodeBillingModeFromProviderID(&backendID)
}

// PaneBackendID returns the backend a pay-as-you-go pane is running
// ("deepseek", "openai", "anthropic"), or "" when the pane sits on a
// subscription plan or its backend cannot be resolved.
func PaneBackendID(providerID string, pane OpenPaneSnapshot) string {
	if billing, ok := SessionBillingForPane(pane); ok {
		switch billing.Class {
		case core.BillingClassPayAsYouGo, core.BillingClassUnknown:
			return billing.Backend
		case core.BillingClassSubscription:
			return ""
		}
	}
	if PaneBillingMode(providerID, pane, DefaultBillingDeps()) != BillingPayAsYouGo {
		return ""
	}
	return payAsYouGoBackendID(providerID, pane)
}

// SessionBillingForPane returns provider-recorded session facts independently
// of whether the provider can classify those facts as subscription or PAYG.
func SessionBillingForPane(pane OpenPaneSnapshot) (core.SessionBilling, bool) {
	p := providers.FindProvider(pane.Agent)
	if p == nil {
		return core.SessionBilling{}, false
	}
	billing, ok := p.(providercontract.SessionBillingProvider)
	if !ok {
		return core.SessionBilling{}, false
	}
	return billing.ResolveSessionBilling(paneBillingInput(pane))
}

// payAsYouGoBackendID names the backend of an already-classified
// pay-as-you-go pane.
//
// OpenCode / Codex record a per-session provider. Claude uses deployment
// env (settings + process); Grok joins session modelId with config.toml.
func payAsYouGoBackendID(providerID string, pane OpenPaneSnapshot) string {
	if session, found := SessionBillingForPane(pane); found {
		return session.Backend
	}
	if profile, ok := claudeProfileByID(providerID); ok {
		return ResolveClaudeBackendID(loadClaudeEnvIn(profile.ConfigDir, cwdStr(pane)))
	}
	if profile, ok := grokProfileByIDIn(ResolvedGrokProfiles(), providerID); ok {
		if profile.Implicit {
			return resolveGrokBackendForPane(pane)
		}
		return resolveGrokBackendForPaneIn(profile.Home, pane)
	}
	if profile, ok := openCodeProfileByIDIn(ResolvedOpenCodeProfiles(), providerID); ok {
		if profile.Implicit {
			backendID := opencodePaneBackendID(pane)
			if backendID == openCodeGoBackendID {
				return ""
			}
			return backendID
		}
		backendID := opencodePaneBackendIDIn(profile.DataDir, pane)
		if backendID == openCodeGoBackendID {
			return ""
		}
		return backendID
	}

	switch providerID {
	case "opencode":
		backendID := opencodePaneBackendID(pane)
		if backendID == openCodeGoBackendID {
			return ""
		}
		return backendID
	case "omp":
		return ompPaneBackendID(pane)
	case "pi":
		return piPaneBackendID(pane)
	case "kilo":
		backendID := kiloPaneBackendID(pane)
		if backendID == kilo.GatewayProviderID {
			// The Kilo Gateway is a Kilo allowance, not a pay-as-you-go backend.
			return ""
		}
		return backendID
	case "codex":
		return codexPaneBackendID(pane)
	case "grok":
		return resolveGrokBackendForPane(pane)
	default:
		return ""
	}
}

// claudePaneBillingModeIn uses deployment env evidence (Bedrock/Vertex/…) from
// the given profile's ConfigDir (its own settings.json), not the ambient
// CLAUDE_CONFIG_DIR.
func claudePaneBillingModeIn(configDir string, pane OpenPaneSnapshot) BillingMode {
	return ClaudeBillingModeFromEnv(loadClaudeEnvIn(configDir, cwdStr(pane)))
}

// grokPaneBillingMode is PayAsYouGo when the pane's model points at a
// non-xAI base_url in config.toml.
func grokPaneBillingMode(pane OpenPaneSnapshot) BillingMode {
	return GrokBillingModeFromBackendID(resolveGrokBackendForPane(pane))
}

func grokPaneBillingModeIn(home string, pane OpenPaneSnapshot) BillingMode {
	return GrokBillingModeFromBackendID(resolveGrokBackendForPaneIn(home, pane))
}

// claudeEnvForPane merges process env, user settings, and project settings
// for the pane cwd (later layers win).
func claudeEnvForPane(pane OpenPaneSnapshot) map[string]string {
	var cwd string
	if pane.Cwd != nil {
		cwd = *pane.Cwd
	}
	return loadClaudeEnv(cwd)
}

func loadClaudeEnv(cwd string) map[string]string {
	return loadClaudeEnvIn("", cwd)
}

// loadClaudeEnvIn is loadClaudeEnv scoped to an explicit profile ConfigDir.
// configDir="" keeps today's env/default lookup (ResolveClaudeUserSettingsPath),
// used by the single-account callers that predate multi-profile support.
func loadClaudeEnvIn(configDir, cwd string) map[string]string {
	return MergeClaudeEnv(
		claudeProcessEnv(),
		claudeSettingsEnv(resolveClaudeUserSettingsPathIn(configDir)),
		claudeSettingsEnv(filepath.Join(cwd, ".claude", "settings.json")),
		claudeSettingsEnv(filepath.Join(cwd, ".claude", "settings.local.json")),
	)
}

// resolveClaudeUserSettingsPathIn returns <configDir>/settings.json, or the
// env/default ResolveClaudeUserSettingsPath() when configDir is empty.
func resolveClaudeUserSettingsPathIn(configDir string) string {
	if configDir != "" {
		return filepath.Join(configDir, "settings.json")
	}
	return ResolveClaudeUserSettingsPath()
}

// claudeProcessEnv copies Claude deployment-related keys from the process
// environment (global shell exports apply to every pane).
func claudeProcessEnv() map[string]string {
	keys := []string{
		"CLAUDE_CODE_USE_BEDROCK",
		"CLAUDE_CODE_USE_VERTEX",
		"CLAUDE_CODE_USE_FOUNDRY",
		"CLAUDE_CODE_USE_MANTLE",
		"ANTHROPIC_BASE_URL",
		"ANTHROPIC_BEDROCK_BASE_URL",
		"ANTHROPIC_BEDROCK_MANTLE_BASE_URL",
		"ANTHROPIC_AWS_BASE_URL",
		"ANTHROPIC_VERTEX_BASE_URL",
		"ANTHROPIC_FOUNDRY_BASE_URL",
	}
	out := map[string]string{}
	for _, k := range keys {
		if v := os.Getenv(k); v != "" {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func claudeSettingsEnv(path string) map[string]string {
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return ClaudeEnvFromSettingsJSON(string(raw))
}

// ResolveClaudeUserSettingsPath returns ~/.claude/settings.json.
func ResolveClaudeUserSettingsPath() string {
	if v := os.Getenv("CLAUDE_CONFIG_DIR"); v != "" {
		return filepath.Join(v, "settings.json")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude", "settings.json")
}

// resolveGrokBackendForPane joins the pane session's model id with config.toml.
func resolveGrokBackendForPane(pane OpenPaneSnapshot) string {
	modelID := grokPaneModelID(pane)
	models, base := loadGrokModelConfig()
	return ResolveGrokBackendID(modelID, models, base)
}

func resolveGrokBackendForPaneIn(home string, pane OpenPaneSnapshot) string {
	modelID := grokPaneModelIDIn(home, pane)
	models, base := loadGrokModelConfigIn(home)
	return ResolveGrokBackendID(modelID, models, base)
}

func grokPaneModelIDIn(home string, pane OpenPaneSnapshot) string {
	signals := grok.ResolveSignalsPathIn(home, pane.SessionID, pane.Cwd)
	if signals == "" {
		return ""
	}
	// Prefer summary.json (cheap, authoritative current model).
	summaryPath := strings.Replace(signals, "signals.json", "summary.json", 1)
	if raw, err := os.ReadFile(summaryPath); err == nil {
		if id := GrokModelIDFromSummaryJSON(string(raw)); id != "" {
			return id
		}
	}
	updatesPath := strings.Replace(signals, "signals.json", "updates.jsonl", 1)
	raw, err := os.ReadFile(updatesPath)
	if err != nil {
		return ""
	}
	return GrokModelIDFromLines(strings.Split(string(raw), "\n"))
}

func loadGrokModelConfigIn(home string) (map[string]GrokModelConfig, string) {
	raw, err := os.ReadFile(filepath.Join(home, "config.toml"))
	if err != nil {
		return nil, ""
	}
	body := string(raw)
	return ParseGrokModelConfigs(body), ParseGrokModelsBaseURL(body)
}

func grokPaneModelID(pane OpenPaneSnapshot) string {
	var sid, cwd *string
	if pane.SessionID != nil {
		sid = pane.SessionID
	}
	if pane.Cwd != nil {
		cwd = pane.Cwd
	}
	signals := grok.ResolveSignalsPath(sid, cwd)
	if signals == "" {
		return ""
	}
	// Prefer summary.json (cheap, authoritative current model).
	summaryPath := strings.Replace(signals, "signals.json", "summary.json", 1)
	if raw, err := os.ReadFile(summaryPath); err == nil {
		if id := GrokModelIDFromSummaryJSON(string(raw)); id != "" {
			return id
		}
	}
	updatesPath := strings.Replace(signals, "signals.json", "updates.jsonl", 1)
	raw, err := os.ReadFile(updatesPath)
	if err != nil {
		return ""
	}
	return GrokModelIDFromLines(strings.Split(string(raw), "\n"))
}

type grokConfigCache struct {
	mu     sync.Mutex
	path   string
	mtime  int64
	models map[string]GrokModelConfig
	base   string
}

var globalGrokConfigCache grokConfigCache

// loadGrokModelConfig reads and caches ~/.grok/config.toml model tables.
func loadGrokModelConfig() (map[string]GrokModelConfig, string) {
	path := ResolveGrokConfigPath()
	st, err := os.Stat(path)
	if err != nil {
		return nil, ""
	}
	mtime := st.ModTime().UnixMilli()
	globalGrokConfigCache.mu.Lock()
	defer globalGrokConfigCache.mu.Unlock()
	var models map[string]GrokModelConfig
	var base string
	if globalGrokConfigCache.path == path && globalGrokConfigCache.mtime == mtime {
		models, base = globalGrokConfigCache.models, globalGrokConfigCache.base
	} else {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, ""
		}
		body := string(raw)
		models = ParseGrokModelConfigs(body)
		base = ParseGrokModelsBaseURL(body)
		globalGrokConfigCache.path = path
		globalGrokConfigCache.mtime = mtime
		globalGrokConfigCache.models = models
		globalGrokConfigCache.base = base
	}
	// Env override is applied after the file cache so it can change without
	// a config.toml mtime bump.
	if v := os.Getenv("GROK_MODELS_BASE_URL"); v != "" {
		base = v
	}
	return models, base
}

// ResolveGrokConfigPath returns $GROK_HOME/config.toml or ~/.grok/config.toml.
func ResolveGrokConfigPath() string {
	if home := os.Getenv("GROK_HOME"); home != "" {
		return filepath.Join(home, "config.toml")
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".grok", "config.toml")
}

// AccountClaudeBackendID is the settings/process-derived backend for Claude
// when scanning account-scoped transcripts (no pane cwd).
func AccountClaudeBackendID() string {
	return ResolveClaudeBackendID(loadClaudeEnv(""))
}

// GrokBackendForModelID resolves a model id against the live config.toml.
func GrokBackendForModelID(modelID string) string {
	models, base := loadGrokModelConfig()
	return ResolveGrokBackendID(modelID, models, base)
}

// codexPaneBackendID reads session_meta.model_provider from the pane's rollout.
func codexPaneBackendID(pane OpenPaneSnapshot) string {
	lines := codexPaneRolloutLines(pane)
	if lines == nil {
		return ""
	}
	return CodexProviderFromLines(lines)
}

// codexPaneRolloutLines reads the pane's rollout in full. Unlike the
// rate-limit probe, which tail-scans for the freshest token_count,
// session_meta sits at the head of the file.
func codexPaneRolloutLines(pane OpenPaneSnapshot) []string {
	var sid, cwd *string
	if pane.SessionID != nil {
		sid = pane.SessionID
	}
	if pane.Cwd != nil {
		cwd = pane.Cwd
	}
	path := resolveCodexSessionAcrossHomes(sid, cwd)
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return strings.Split(string(raw), "\n")
}

// opencodePaneBackendID returns the backend providerID of the pane session's
// most recent assistant message (by session id, else newest session in the
// pane cwd). Empty when the DB, session, or message cannot be resolved.
func opencodePaneBackendID(pane OpenPaneSnapshot) string {
	return opencodePaneBackendIDAt(ResolveOpenCodeLimitsDBPath(), pane)
}

// opencodePaneBackendIDIn reads a pane backend from one configured profile's
// data directory and never consults the ambient OpenCode database.
func opencodePaneBackendIDIn(dataDir string, pane OpenPaneSnapshot) string {
	return opencodePaneBackendIDAt(opencode.ResolveOpenCodeDBPathIn(dataDir), pane)
}

func opencodePaneBackendIDAt(dbPath string, pane OpenPaneSnapshot) string {
	if dbPath == "" {
		return ""
	}
	if _, err := os.Stat(dbPath); err != nil {
		return ""
	}
	db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro")
	if err != nil {
		return ""
	}
	defer db.Close()

	sessionID := resolvePaneSessionID(db, pane)
	if sessionID == "" {
		return ""
	}
	var providerID string
	if err := db.QueryRow(
		`SELECT json_extract(data, '$.providerID') FROM message
		 WHERE session_id = ?
		   AND json_valid(data)
		   AND json_extract(data, '$.role') = 'assistant'
		   AND json_extract(data, '$.providerID') IS NOT NULL
		 ORDER BY CAST(COALESCE(json_extract(data, '$.time.created'), time_created) AS INTEGER) DESC
		 LIMIT 1`,
		sessionID,
	).Scan(&providerID); err != nil {
		return ""
	}
	return providerID
}

func codexPaneBillingModeIn(home string, pane OpenPaneSnapshot) BillingMode {
	var sid, cwd *string
	if pane.SessionID != nil {
		sid = pane.SessionID
	}
	if pane.Cwd != nil {
		cwd = pane.Cwd
	}
	path := codex.ResolveSessionFileIn(home, sid, cwd)
	if path == "" {
		return BillingUnknown
	}
	lines, err := fsutil.ReadLastNLines(path, codexTailScanBytes)
	if err != nil {
		return BillingUnknown
	}
	return CodexBillingModeFromLines(lines)
}

// claudeAccountBillingModeIn reads billing evidence from one profile's own
// claude.json / limits cache / ConfigDir, so each configured account's
// evidence comes from only its own files rather than the ambient default.

func claudeAccountBillingModeIn(jsonPath, limitsCachePath, configDir string) BillingMode {
	raw, err := os.ReadFile(jsonPath)
	mode := BillingUnknown
	if err == nil {
		mode = ClaudeBillingModeFromJSON(string(raw))
		if mode == BillingPayAsYouGo {
			// A fresh statusLine rate_limits cache is subscription evidence too
			// (the utilization cache can lag behind a new subscription login).
			nowMs := time.Now().UnixMilli()
			if cached := collectFromStatusLineCache(nowMs, limitsCachePath); cached != nil {
				if nowMs-cached.FetchedAtMs <= statusLineCacheFreshMs {
					mode = BillingSubscription
				}
			}
		}
	}
	// Deployment env (Bedrock/Vertex/…) is account-scoped when set in
	// user settings or the process environment.
	return CombineBillingModes(mode, ClaudeBillingModeFromEnv(loadClaudeEnvIn(configDir, "")))
}

func grokAccountBillingMode() BillingMode {
	return grokAccountBillingModeAt(ResolveGrokAuthPath())
}

func grokAccountBillingModeAt(authPath string) BillingMode {
	raw, err := os.ReadFile(authPath)
	if err != nil {
		return BillingUnknown
	}
	auth := ParseGrokAuthJSON(string(raw))
	if auth == nil {
		return BillingUnknown
	}
	return GrokBillingModeFromAuthMode(auth.AuthMode)
}

// ompPaneBackendID returns the latest assistant provider id from the OMP
// session jsonl path carried on the pane snapshot.
func ompPaneBackendID(pane OpenPaneSnapshot) string {
	path := ompSessionPath(pane)
	if path == "" {
		return ""
	}
	return omp.BackendIDForPath(path)
}

func ompPiPaneBackendID(providerID string, pane OpenPaneSnapshot) string {
	if providerID == "omp" {
		return ompPaneBackendID(pane)
	}
	if providerID == "pi" {
		return piPaneBackendID(pane)
	}
	if providerID == "kilo" {
		return kiloPaneBackendID(pane)
	}
	return ""
}

// kiloPaneBackendID returns the backend Kilo served the pane's session with.
//
// Kilo drives several providers from one CLI, so this is what decides whether a
// pane draws on a Kilo allowance or on someone else's login. The pane's cwd is
// passed through because the session is resolved by the same rules the context
// read uses: a pane whose reported id is gone must be classified by the session
// its context comes from, not by nothing.
func kiloPaneBackendID(pane OpenPaneSnapshot) string {
	return kilo.BackendForKilo(pane.SessionID, pane.Cwd)
}

type paneRouteSource struct {
	backend    func(OpenPaneSnapshot) string
	credential func(string) string
}

func paneRouteSourceFor(providerID string) paneRouteSource {
	switch providerID {
	case "omp":
		return paneRouteSource{ompPaneBackendID, omp.CredentialType}
	case "pi":
		return paneRouteSource{piPaneBackendID, omp.PiCredentialType}
	case "opencode":
		return paneRouteSource{opencodePaneBackendID, opencode.CredentialType}
	case "kilo":
		// Consult only Kilo's credential store for the exact session backend.
		return paneRouteSource{kiloPaneBackendID, kilo.CredentialType}
	default:
		return paneRouteSource{}
	}
}

func paneCredentialType(providerID string, pane OpenPaneSnapshot) string {
	if source := paneRouteSourceFor(providerID); source.backend != nil {
		return source.credential(source.backend(pane))
	}
	return ""
}

func paneHasOAuthCredential(providerID string, pane OpenPaneSnapshot) bool {
	return strings.Contains(paneCredentialType(providerID, pane), "oauth")
}

// paneSubscriptionRoute resolves the subscription owner for harnesses that
// may delegate a turn to another provider account.
func paneSubscriptionRoute(providerID string, pane OpenPaneSnapshot) (SubscriptionRoute, bool) {
	if harness := agentToProvider[strings.ToLower(pane.Agent)]; harness != "" && harness != providerID {
		return SubscriptionRoute{}, false
	}
	if source := paneRouteSourceFor(providerID); source.backend != nil {
		return subscriptionRouteForBackend(source.backend(pane), source.credential)
	}
	return SubscriptionRoute{}, false
}

func subscriptionRouteForBackend(backend string, credential func(string) string) (SubscriptionRoute, bool) {
	if route, ok := SubscriptionRouteForProviderAuth(backend, ""); ok {
		return route, true
	}
	return SubscriptionRouteForProviderAuth(backend, credential(backend))
}

// quotaRouteForBackend classifies explicit gateways without credential IO
// and checks the possible OAuth destination before looking up credentials.
func quotaRouteForBackend(families map[string]bool, backend string, credential func(string) string) (route SubscriptionRoute, ok, blocked bool) {
	if route, ok := SubscriptionRouteForProviderAuth(backend, ""); ok {
		if families[route.CollectorProviderID] {
			return route, true, false
		}
		return route, false, true
	}
	// A profile without credential evidence cannot claim an OAuth route.
	if credential == nil {
		return SubscriptionRoute{}, false, false
	}
	if route, ok := SubscriptionRouteForProviderAuth(backend, "oauth"); ok {
		if !families[route.CollectorProviderID] {
			return route, false, true
		}
		resolved, resolvedOK := SubscriptionRouteForProviderAuth(backend, credential(backend))
		return resolved, resolvedOK, false
	}
	return SubscriptionRoute{}, false, false
}

// ompSessionPath resolves an OMP transcript path without borrowing another
// pane's latest session. An opaque Herdr session ID is not a filesystem key.
func ompSessionPath(pane OpenPaneSnapshot) string {
	if pane.SessionID != nil {
		path := omp.SessionPathFromSnapshotValue(*pane.SessionID)
		if path == "" {
			return ""
		}
		if _, err := os.Stat(path); err == nil {
			return path
		}
		if pane.Cwd != nil {
			return omp.FindOMPSessionForCwdByFilename(*pane.Cwd, path)
		}
		return ""
	}
	if pane.Cwd != nil {
		return omp.FindLatestOMPSessionForCwd(*pane.Cwd)
	}
	return ""
}

// piSessionPath resolves the stock Pi jsonl path from SessionID, else newest cwd session.
func piSessionPath(pane OpenPaneSnapshot) string {
	if pane.SessionID != nil {
		if path := omp.SessionPathFromSnapshotValue(*pane.SessionID); path != "" {
			return path
		}
	}
	if pane.Cwd != nil {
		return omp.FindLatestPiSessionForCwd(*pane.Cwd)
	}
	return ""
}

// piPaneBackendID returns the latest assistant provider id from the Pi
// session jsonl path carried on the pane snapshot.
func piPaneBackendID(pane OpenPaneSnapshot) string {
	path := piSessionPath(pane)
	if path == "" {
		return ""
	}
	return omp.BackendIDForPath(path)
}
