package claude

import "github.com/senna-lang/herdr-agent-usage/internal/provider"

type paneProfileProvider struct {
	provider.FuncOpenTranscriptProvider
}

var _ provider.PaneProfileAttributor = paneProfileProvider{}

func (paneProfileProvider) BuildPaneProfileResolver(profiles []provider.PaneProfile) provider.PaneProfileResolver {
	switch len(profiles) {
	case 0:
		return provider.FixedPaneProfileResolver("", provider.PaneProfileMissing)
	case 1:
		return provider.FixedPaneProfileResolver(profiles[0].ID, provider.PaneProfileResolved)
	}
	return provider.PaneProfileResolver{
		DetectsAmbiguity: true,
		Resolve: func(input provider.UsageResolveInput) (string, provider.PaneProfileMatch) {
			sessionID := provider.SessionID(input)
			if sessionID == nil {
				return "", provider.PaneProfileMissing
			}
			return provider.MatchPaneProfile(profiles, true, func(profile provider.PaneProfile) (bool, bool) {
				found := ResolveTranscriptPathForSessionIn(profile.SessionStore, *sessionID) != ""
				return found, found
			})
		},
	}
}
