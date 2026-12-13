package codex

import "github.com/senna-lang/herdr-agent-usage/internal/provider"

type paneProfileProvider struct {
	provider.FuncOpenTranscriptProvider
}

var _ provider.PaneProfileAttributor = paneProfileProvider{}

func (p paneProfileProvider) BuildPaneProfileResolver(profiles []provider.PaneProfile) provider.PaneProfileResolver {
	switch len(profiles) {
	case 0:
		return provider.FixedPaneProfileResolver(p.AgentID(), provider.PaneProfileResolved)
	case 1:
		return provider.FixedPaneProfileResolver(profiles[0].ID, provider.PaneProfileResolved)
	}
	homes := make(map[string]string, len(profiles))
	for _, profile := range profiles {
		homes[profile.ID] = profile.SessionStore
	}
	// Codex keeps its first match rather than checking for duplicates.
	return provider.PaneProfileResolver{Resolve: func(input provider.UsageResolveInput) (string, provider.PaneProfileMatch) {
		sessionID := provider.SessionID(input)
		if sessionID != nil {
			if id, ok := ResolveProfileForSession(*sessionID, homes); ok {
				return id, provider.PaneProfileResolved
			}
		}
		return "", provider.PaneProfileMissing
	}}
}
