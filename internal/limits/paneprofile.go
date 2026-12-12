package limits

import (
	providercontract "github.com/senna-lang/herdr-agent-usage/internal/provider"
	"github.com/senna-lang/herdr-agent-usage/internal/providers"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/claude"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/codex"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/grok"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/opencode"
)

var paneProfileAttributors = registeredPaneProfileAttributors()

func registeredPaneProfileAttributors() map[string]providercontract.PaneProfileAttributor {
	attributors := make(map[string]providercontract.PaneProfileAttributor)
	for _, p := range providers.All {
		if attributor, ok := p.(providercontract.PaneProfileAttributor); ok {
			attributors[p.AgentID()] = attributor
		}
	}
	return attributors
}

func isProfileQuotaFamily(family string) bool {
	_, ok := paneProfileAttributors[family]
	return ok
}

type paneProfileScope struct {
	resolver providercontract.PaneProfileResolver
	multiple bool
}

// HarnessPaneProviderResolver attributes a pane before billing-route resolution.
type HarnessPaneProviderResolver struct {
	scopes map[string]paneProfileScope
}

// Resolve returns the configured profile for a pane, or the registry identity
// for a known agent without profile attribution.
func (r HarnessPaneProviderResolver) Resolve(pane OpenPaneSnapshot) (string, providercontract.PaneProfileMatch) {
	if scope, ok := r.scopes[pane.Agent]; ok {
		return scope.resolver.Resolve(paneBillingInput(pane))
	}
	if id, ok := defaultPaneProviderResolver(pane); ok {
		return id, providercontract.PaneProfileResolved
	}
	return "", providercontract.PaneProfileMissing
}

// ProviderID projects the resolver's result to its ID and whether it resolved.
func (r HarnessPaneProviderResolver) ProviderID(pane OpenPaneSnapshot) (string, bool) {
	id, match := r.Resolve(pane)
	return id, match == providercontract.PaneProfileResolved
}

// MultipleProfiles reports whether the agent has more than one configured profile.
func (r HarnessPaneProviderResolver) MultipleProfiles(agent string) bool {
	return r.scopes[agent].multiple
}

// CanDetectAmbiguity reports whether resolving this pane could prove that its
// bound ID is duplicated. It checks capabilities and input only, without I/O.
func (r HarnessPaneProviderResolver) CanDetectAmbiguity(pane OpenPaneSnapshot) bool {
	scope := r.scopes[pane.Agent]
	return scope.multiple && scope.resolver.DetectsAmbiguity && sessionIDStr(pane) != ""
}

// BuildHarnessPaneProviderResolver converts typed profile configuration to
// session stores and builds the resolvers declared by the provider registry.
func BuildHarnessPaneProviderResolver(profiles []claude.ClaudeProfile, codexProfiles []codex.CodexProfile, grokProfiles []grok.GrokProfile, openCodeProfiles []opencode.OpenCodeProfile) HarnessPaneProviderResolver {
	stores := paneProfileStores(profiles, codexProfiles, grokProfiles, openCodeProfiles)
	scopes := make(map[string]paneProfileScope, len(paneProfileAttributors))
	for id, attributor := range paneProfileAttributors {
		profiles := stores[id]
		scopes[id] = paneProfileScope{resolver: attributor.BuildPaneProfileResolver(profiles), multiple: len(profiles) > 1}
	}
	return HarnessPaneProviderResolver{scopes: scopes}
}

func paneProfileStores(profiles []claude.ClaudeProfile, codexProfiles []codex.CodexProfile, grokProfiles []grok.GrokProfile, openCodeProfiles []opencode.OpenCodeProfile) map[string][]providercontract.PaneProfile {
	return map[string][]providercontract.PaneProfile{
		claudeFamily: normalizePaneProfiles(profiles, func(p claude.ClaudeProfile) providercontract.PaneProfile {
			return providercontract.PaneProfile{ID: p.ID, SessionStore: p.ProjectsRoot}
		}),
		codexFamily: normalizePaneProfiles(codexProfiles, func(p codex.CodexProfile) providercontract.PaneProfile {
			return providercontract.PaneProfile{ID: p.ID, SessionStore: p.Home}
		}),
		grokFamily: normalizePaneProfiles(grokProfiles, func(p grok.GrokProfile) providercontract.PaneProfile {
			return providercontract.PaneProfile{ID: p.ID, SessionStore: p.Home}
		}),
		openCodeFamily: normalizePaneProfiles(openCodeProfiles, func(p opencode.OpenCodeProfile) providercontract.PaneProfile {
			return providercontract.PaneProfile{ID: p.ID, SessionStore: p.DataDir}
		}),
	}
}

func normalizePaneProfiles[P any](profiles []P, normalize func(P) providercontract.PaneProfile) []providercontract.PaneProfile {
	if len(profiles) == 0 {
		return nil
	}
	out := make([]providercontract.PaneProfile, len(profiles))
	for i, profile := range profiles {
		out[i] = normalize(profile)
	}
	return out
}
