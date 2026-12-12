package grok

import "github.com/senna-lang/herdr-agent-usage/internal/provider"

type paneProfileProvider struct {
	provider.FuncProvider
}

var _ provider.PaneProfileAttributor = paneProfileProvider{}

func (p paneProfileProvider) BuildPaneProfileResolver(profiles []provider.PaneProfile) provider.PaneProfileResolver {
	switch len(profiles) {
	case 0:
		return provider.FixedPaneProfileResolver(p.AgentID(), provider.PaneProfileResolved)
	case 1:
		return provider.FixedPaneProfileResolver(profiles[0].ID, provider.PaneProfileResolved)
	}
	return provider.PaneProfileResolver{
		DetectsAmbiguity: true,
		Resolve: func(input provider.UsageResolveInput) (string, provider.PaneProfileMatch) {
			sessionID := provider.SessionID(input)
			return provider.MatchPaneProfile(profiles, sessionID != nil, func(profile provider.PaneProfile) (bool, bool) {
				path, exact := ResolveSignalsPathWithMatchIn(profile.SessionStore, sessionID, input.Cwd)
				return path != "", exact
			})
		},
	}
}
