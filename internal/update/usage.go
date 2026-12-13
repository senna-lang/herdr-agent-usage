/**
 * Resolves one safely attributed pane's session usage through provider adapters.
 *
 * Provider/profile differences remain contained here so every caller uses the
 * same ContextUsage result for context and cache presentation.
 */
package update

import (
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

// paneProfiles keeps the resolver, account labels, and usage reads on the
// same configured profiles for a refresh.
type paneProfiles struct {
	claude   []claude.ClaudeProfile
	codex    []codex.CodexProfile
	grok     []grok.GrokProfile
	openCode []opencode.OpenCodeProfile
	resolver limits.HarnessPaneProviderResolver
}

func loadPaneProfiles() paneProfiles {
	p := paneProfiles{
		claude:   limits.ResolvedClaudeProfiles(),
		codex:    limits.ResolvedCodexProfiles(),
		grok:     limits.ResolvedGrokProfiles(),
		openCode: limits.ResolvedOpenCodeProfiles(),
	}
	p.resolver = limits.BuildHarnessPaneProviderResolver(p.claude, p.codex, p.grok, p.openCode)
	return p
}

func (p *paneProfiles) sidebarAccountLabel(agent, providerID string) string {
	if !p.resolver.MultipleProfiles(agent) {
		return ""
	}
	switch agent {
	case "claude":
		if profile, ok := findClaudeProfile(p.claude, providerID); ok {
			return resolveSidebarAccountLabel(profile)
		}
	case "codex":
		if profile, ok := findCodexProfile(p.codex, providerID); ok {
			return profile.Label
		}
	case "grok":
		if profile, ok := findGrokProfile(p.grok, providerID); ok {
			return profile.Label
		}
	case "opencode":
		if profile, ok := findOpenCodeProfile(p.openCode, providerID); ok {
			return profile.Label
		}
	}
	return ""
}

func (p *paneProfiles) usageForPane(paneID string, pane herdrcli.PaneInfo, providerID string) *core.ContextUsage {
	return p.resolvePaneUsage(paneID, pane, providers.FindProvider(*pane.Agent), providerID)
}

func formatPaneContextMeter(paneID string, usage core.ContextUsage, prefix string) string {
	liveWidth := herdrcli.GetSidebarWidthColumns(paneID)
	sidebarW := core.ResolveSidebarWidth(liveWidth, core.ResolveConfigSidebarWidth())
	maxCols := reserveColumnsFor(core.EstimateStatusMaxColumns(&sidebarW), prefix)
	return core.FormatUsageStatus(usage, core.FormatUsageOptions{MaxColumns: maxCols})
}

func (p *paneProfiles) resolvePaneUsage(
	paneID string,
	pane herdrcli.PaneInfo,
	usageProvider provider.UsageProvider,
	providerID string,
) *core.ContextUsage {
	if pane.Agent == nil || usageProvider == nil {
		return nil
	}
	if _, ok := usageProvider.(provider.SessionBillingProvider); ok {
		return usageProvider.ResolveUsage(provider.UsageResolveInput{Session: pane.AgentSession, Cwd: paneCwdForUpdate(pane), PaneID: &paneID})
	}

	cwd := paneCwdForUpdate(pane)
	var sessionID *string
	if pane.AgentSession != nil {
		sessionID = &pane.AgentSession.Value
	}

	switch *pane.Agent {
	case "claude":
		profile, ok := findClaudeProfile(p.claude, providerID)
		if !ok || sessionID == nil {
			return nil
		}
		transcript := claude.ResolveUsageForSessionIn(profile.ProjectsRoot, *sessionID)
		if transcript == nil {
			return nil
		}
		usage := claude.ToContextUsage(*transcript)
		attachClaudePromptCacheTTL(&usage, profile.LimitsCache)
		return &usage
	case "codex":
		profile, ok := findCodexProfile(p.codex, providerID)
		if !ok {
			return nil
		}
		extracted := codex.ResolveUsageForCodexIn(profile.Home, sessionID, cwd)
		if extracted == nil {
			return nil
		}
		usage := core.ContextUsage{ContextTokens: extracted.ContextTokens, Cache: extracted.Cache}
		if extracted.WindowTokens != nil {
			usage.WindowTokens = extracted.WindowTokens
		}
		return &usage
	case "grok":
		profile, ok := findGrokProfile(p.grok, providerID)
		if !ok {
			return nil
		}
		if profile.Implicit {
			return usageProvider.ResolveUsage(provider.UsageResolveInput{Session: pane.AgentSession, Cwd: cwd, PaneID: &paneID})
		}
		return grok.ResolveUsageForGrokIn(profile.Home, sessionID, cwd)
	case "opencode":
		profile, ok := findOpenCodeProfile(p.openCode, providerID)
		if !ok {
			return nil
		}
		if profile.Implicit {
			return usageProvider.ResolveUsage(provider.UsageResolveInput{Session: pane.AgentSession, Cwd: cwd, PaneID: &paneID})
		}
		return opencode.ResolveUsageForOpenCodeIn(profile.DataDir, sessionID, cwd)
	default:
		return usageProvider.ResolveUsage(provider.UsageResolveInput{
			Session: pane.AgentSession,
			Cwd:     cwd,
			PaneID:  &paneID,
		})
	}
}
