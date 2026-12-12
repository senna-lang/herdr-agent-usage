package provider

// PaneProfile names a configured profile and its provider-specific session store.
type PaneProfile struct {
	ID           string
	SessionStore string
}

// PaneProfileMatch distinguishes unresolved attribution from a duplicated bound ID.
type PaneProfileMatch uint8

const (
	PaneProfileMissing PaneProfileMatch = iota
	PaneProfileResolved
	PaneProfileAmbiguous
)

// PaneProfileResolver attributes panes against one snapshot of configured profiles.
type PaneProfileResolver struct {
	Resolve func(UsageResolveInput) (string, PaneProfileMatch)
	// DetectsAmbiguity means Resolve can distinguish a duplicate bound ID from a missing match.
	DetectsAmbiguity bool
}

// PaneProfileAttributor is implemented by providers with profile-specific session stores.
type PaneProfileAttributor interface {
	UsageProvider
	BuildPaneProfileResolver([]PaneProfile) PaneProfileResolver
}

// FixedPaneProfileResolver returns a result without consulting the pane or session store.
func FixedPaneProfileResolver(id string, match PaneProfileMatch) PaneProfileResolver {
	return PaneProfileResolver{Resolve: func(UsageResolveInput) (string, PaneProfileMatch) {
		return id, match
	}}
}

// MatchPaneProfile resolves a sole candidate. Only multiple exact matches for
// the bound ID are ambiguous; conflicting cwd matches are merely unresolved.
func MatchPaneProfile(profiles []PaneProfile, hasBoundSession bool, matchCandidate func(PaneProfile) (matched, exact bool)) (string, PaneProfileMatch) {
	var match string
	var multiple, exactSeen bool
	for _, profile := range profiles {
		if profile.ID == "" {
			continue
		}
		matched, exact := matchCandidate(profile)
		if !matched {
			continue
		}
		if exact {
			if exactSeen {
				return "", PaneProfileAmbiguous
			}
			exactSeen = true
		}
		if match == "" {
			match = profile.ID
		} else {
			if !hasBoundSession {
				return "", PaneProfileMissing
			}
			// A later candidate can still prove that the bound ID is duplicated.
			multiple = true
		}
	}
	if match == "" || multiple {
		return "", PaneProfileMissing
	}
	return match, PaneProfileResolved
}
