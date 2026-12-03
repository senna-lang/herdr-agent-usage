/** OpenCode profile configuration binds one provider id to one data directory. */
package opencode

import (
	"github.com/senna-lang/herdr-agent-usage/internal/fsutil"
)

const (
	// DefaultProfileID identifies the zero-configuration OpenCode account.
	DefaultProfileID = "opencode"
	// DefaultProfileLabel is the default display label.
	DefaultProfileLabel = "OpenCode"
)

// ProfileSpec is one [[opencode.profiles]] configuration entry.
type ProfileSpec struct {
	ID      string
	Label   string
	DataDir string
}

// OpenCodeProfile is a validated profile bound to one data directory.
type OpenCodeProfile struct {
	ID       string
	Label    string
	DataDir  string
	Implicit bool
}

func normalizeProfileDataDir(path, home string) string {
	// CleanHostForm keeps a host-supplied Unix path in Unix form on every
	// OS, so validation and comparison never flip its separators.
	return fsutil.CleanHostForm(path, home)
}

func defaultDataDir(env map[string]string, home string) string {
	if xdg := env["XDG_DATA_HOME"]; xdg != "" {
		return fsutil.JoinHostForm(xdg, "opencode")
	}
	return fsutil.JoinHostForm(home, ".local", "share", "opencode")
}

// ResolveProfiles validates distinct absolute OPENCODE_DATA_DIR entries.
func ResolveProfiles(specs []ProfileSpec, env map[string]string, home string) []OpenCodeProfile {
	defaultProfile := func(implicit bool) OpenCodeProfile {
		return OpenCodeProfile{
			ID:       DefaultProfileID,
			Label:    DefaultProfileLabel,
			DataDir:  defaultDataDir(env, home),
			Implicit: implicit,
		}
	}
	if len(specs) == 0 {
		return []OpenCodeProfile{defaultProfile(true)}
	}

	profiles := make([]OpenCodeProfile, 0, len(specs))
	ids := make(map[string]bool)
	dirs := make(map[string]bool)
	for _, spec := range specs {
		dataDir := normalizeProfileDataDir(spec.DataDir, home)
		if spec.ID == "" || dataDir == "" || !fsutil.IsAbsHostForm(dataDir) || ids[spec.ID] || dirs[dataDir] {
			continue
		}

		label := spec.Label
		if label == "" {
			label = spec.ID
		}
		ids[spec.ID] = true
		dirs[dataDir] = true
		profiles = append(profiles, OpenCodeProfile{
			ID:      spec.ID,
			Label:   label,
			DataDir: dataDir,
		})
	}
	if len(profiles) == 0 {
		return []OpenCodeProfile{defaultProfile(false)}
	}
	return profiles
}

// ValidProfileSpecCount reports how many specs resolve to distinct account
// data directories. Setup uses it to distinguish malformed config from none.
func ValidProfileSpecCount(specs []ProfileSpec, home string) int {
	ids := make(map[string]bool)
	dirs := make(map[string]bool)
	count := 0
	for _, spec := range specs {
		dataDir := normalizeProfileDataDir(spec.DataDir, home)
		if len(spec.ID) == 0 || len(dataDir) == 0 || !fsutil.IsAbsHostForm(dataDir) || ids[spec.ID] || dirs[dataDir] {
			continue
		}
		ids[spec.ID] = true
		dirs[dataDir] = true
		count++
	}
	return count
}
