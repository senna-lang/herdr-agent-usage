package opencode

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
			if sessionID == nil && (input.Cwd == nil || *input.Cwd == "") {
				return "", provider.PaneProfileMissing
			}
			return provider.MatchPaneProfile(profiles, sessionID != nil, func(profile provider.PaneProfile) (bool, bool) {
				return profileHasPane(profile.SessionStore, sessionID, input.Cwd), sessionID != nil
			})
		},
	}
}

func profileHasPane(dataDir string, sessionID, cwd *string) bool {
	path := ResolveOpenCodeDBPathIn(dataDir)
	if path == "" {
		return false
	}
	db, err := openReadonlyDB(path)
	if err != nil {
		return false
	}
	defer db.Close()

	var found string
	if sessionID != nil {
		return db.QueryRow(`SELECT id FROM session WHERE id = ?`, *sessionID).Scan(&found) == nil
	}
	// Cwd evidence must be exact and unarchived; a bound ID can be archived.
	err = db.QueryRow(
		`SELECT id FROM session WHERE directory = ? AND time_archived IS NULL ORDER BY time_updated DESC LIMIT 1`,
		*cwd,
	).Scan(&found)
	return err == nil && found != ""
}
