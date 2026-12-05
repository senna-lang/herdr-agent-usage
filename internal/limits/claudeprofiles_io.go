/**
 * Resolves configured harness profiles from plugin config for read-side
 * collectors, billing, sidebar context, and activity attribution.
 */
package limits

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/claude"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/codex"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/grok"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/opencode"
	"github.com/senna-lang/herdr-agent-usage/internal/setup"
)

func processEnvMap() map[string]string {
	env := map[string]string{}
	for _, kv := range os.Environ() {
		if i := strings.IndexByte(kv, '='); i >= 0 {
			env[kv[:i]] = kv[i+1:]
		}
	}
	return env
}

// ResolvedClaudeProfiles resolves the configured Claude profiles (synthesizing
// the single implicit default when none are configured) from process env.
func ResolvedClaudeProfiles() []claude.ClaudeProfile {
	return setup.ResolveClaudeProfiles(processEnvMap())
}

// ResolvedLimitPercent is the plugin-config presentation direction for quota
// percentages. Unknown or missing values are remaining.
func ResolvedLimitPercent() core.LimitPercent {
	cfg := setup.LoadPluginConfig(setup.ResolvePluginConfigDir(processEnvMap()))
	return cfg.LimitPercent
}

// ResolvedProviderFamilies is the [ui] providers setting as a family set, or
// nil when unset (every provider).
// An empty non-nil set disables quota collection.
func ResolvedProviderFamilies() map[string]bool {
	return ResolvedQuotaPolicy().Families
}

// ResolvedQuotaPolicy loads the current provider allowlist and its diagnostic.
func ResolvedQuotaPolicy() setup.QuotaPolicy {
	cfg := setup.LoadPluginConfig(setup.ResolvePluginConfigDir(processEnvMap()))
	return cfg.QuotaPolicy
}

// ResolvedCodexShowEmail returns whether Codex rows show the login email
// ([codex] show_email). Off by default.
func ResolvedCodexShowEmail() bool {
	cfg := setup.LoadPluginConfig(setup.ResolvePluginConfigDir(processEnvMap()))
	return cfg.CodexShowEmail
}

// ResolvedCacheDisplay returns whether cache data may be rendered. It keeps the
// sidebar and Agent Usage pane behind one explicit user preference.
func ResolvedCacheDisplay() bool {
	cfg := setup.LoadPluginConfig(setup.ResolvePluginConfigDir(processEnvMap()))
	return cfg.CacheDisplay
}

// profileByIDIn looks up one profile by provider id within an already-resolved
// snapshot, so a caller that resolved the profiles once (e.g. per
// AttachPaneActivity pass) can dispatch without re-reading config/env per hit.
func profileByIDIn(profiles []claude.ClaudeProfile, id string) (claude.ClaudeProfile, bool) {
	for _, p := range profiles {
		if p.ID == id {
			return p, true
		}
	}
	return claude.ClaudeProfile{}, false
}

// claudeProfileByID looks up one resolved profile by provider id, resolving the
// snapshot fresh. Used by non-hot direct callers; hot loops instead capture one
// snapshot and dispatch via profileByIDIn.
func claudeProfileByID(id string) (claude.ClaudeProfile, bool) {
	return profileByIDIn(ResolvedClaudeProfiles(), id)
}

// applyProfileGrouping nests pl under the shared "Claude" heading when
// multiProfile is true, so 2+ configured accounts render as one group instead
// of N separate top-level blocks. AccountLabel carries p's real logged-in
// email so the nested row stays distinguishable even when the profile has no
// explicit label; it falls back to pl.Label when the email can't be read.
func applyProfileGrouping(pl ProviderLimits, p claude.ClaudeProfile, multiProfile bool) ProviderLimits {
	email, hasEmail := AccountEmailFromJSONPath(p.JSONPath)
	identity := p.ConfigDir
	if hasEmail {
		identity = email
	}
	pl = withProfileIdentity(pl, p.ID, p.Label, identity)
	pl.Home = p.ConfigDir
	pl.Configured = !p.Implicit
	pl.Installed = claudeInstallEvidence(p)
	if !multiProfile {
		return pl
	}
	pl.GroupLabel = "Claude"
	if hasEmail {
		pl.AccountLabel = email
	} else {
		pl.AccountLabel = pl.Label
	}
	return pl
}

// withProfileIdentity stamps the configured account behind pl as separate
// fields (see limitscore.ProviderLimits.ProfileID), independent of whether the
// panel groups it. An adapter's own identity (e.g. a borrowed reading's) is
// kept only when the profile supplies none.
func withProfileIdentity(pl ProviderLimits, id, label, identity string) ProviderLimits {
	pl.ProfileID = id
	pl.ProfileLabel = label
	if identity != "" {
		pl.Identity = identity
	}
	return pl
}

// ResolvedCodexProfiles resolves the configured Codex profiles (synthesizing
// the single implicit default when none are configured) from process env.
func ResolvedCodexProfiles() []codex.CodexProfile {
	return setup.ResolveCodexProfiles(processEnvMap())
}

func configuredCodexHomes() []string {
	profiles := ResolvedCodexProfiles()
	homes := make([]string, 0, len(profiles))
	seen := map[string]bool{}
	for _, p := range profiles {
		if p.Home == "" || seen[p.Home] {
			continue
		}
		seen[p.Home] = true
		homes = append(homes, p.Home)
	}
	return homes
}

func resolveCodexSessionAcrossHomes(sessionID, cwd *string) string {
	homes := configuredCodexHomes()
	if sessionID != nil && *sessionID != "" {
		for _, home := range homes {
			if path := codex.FindSessionFileIn(home, *sessionID); path != "" {
				return path
			}
			if path := codex.FindSessionFileByMetaIDIn(home, *sessionID); path != "" {
				return path
			}
		}
		return ""
	}
	// Cwd fallback is only safe for a single home: two accounts can share a
	// project directory, so guessing across homes would misattribute the pane.
	if len(homes) == 1 && cwd != nil && *cwd != "" {
		return codex.FindLatestSessionFileForCwdIn(homes[0], *cwd)
	}
	return ""
}

func codexProfileByIDIn(profiles []codex.CodexProfile, id string) (codex.CodexProfile, bool) {
	for _, p := range profiles {
		if p.ID == id {
			return p, true
		}
	}
	return codex.CodexProfile{}, false
}

// applyCodexProfileGrouping nests pl under the shared "Codex" heading when
// multiProfile is true. AccountLabel carries the configured label (or id).
// The identity is the Codex home, or with showEmail ([codex] show_email) the
// login email from auth.json's id_token when it has one, for display only.
func applyCodexProfileGrouping(pl ProviderLimits, p codex.CodexProfile, multiProfile, showEmail bool) ProviderLimits {
	identity := p.Home
	if showEmail {
		if email := codex.EmailIn(p.Home); email != "" {
			identity = email
		}
	}
	pl = withProfileIdentity(pl, p.ID, p.Label, identity)
	pl.Home = p.Home
	pl.Configured = !p.Implicit
	pl.Installed = dirExists(p.Home)
	pl.Account = codex.AccountIDIn(p.Home)
	if !multiProfile {
		return pl
	}
	pl.GroupLabel = "Codex"
	pl.AccountLabel = p.Label
	return pl
}

// applyGrokProfileGrouping nests configured Grok accounts beneath one family
// heading while retaining the configured account label on each row.
func applyGrokProfileGrouping(pl ProviderLimits, profile grok.GrokProfile, multiProfile bool) ProviderLimits {
	pl = withProfileIdentity(pl, profile.ID, profile.Label, profile.Home)
	pl.Home = profile.Home
	pl.Configured = !profile.Implicit
	pl.Installed = dirExists(profile.Home)
	if !multiProfile {
		return pl
	}
	pl.GroupLabel = "Grok"
	pl.AccountLabel = profile.Label
	return pl
}

// applyOpenCodeProfileGrouping nests configured OpenCode accounts beneath one
// family heading while retaining the configured account label on each row.
func applyOpenCodeProfileGrouping(pl ProviderLimits, profile opencode.OpenCodeProfile, multiProfile bool) ProviderLimits {
	pl = withProfileIdentity(pl, profile.ID, profile.Label, profile.DataDir)
	pl.Home = profile.DataDir
	pl.Configured = !profile.Implicit
	pl.Installed = dirExists(profile.DataDir)
	if !multiProfile {
		return pl
	}
	pl.GroupLabel = "OpenCode"
	pl.AccountLabel = profile.Label
	return pl
}

func ResolvedGrokProfiles() []grok.GrokProfile {
	return setup.ResolveGrokProfiles(processEnvMap())
}

func ResolvedOpenCodeProfiles() []opencode.OpenCodeProfile {
	return setup.ResolveOpenCodeProfiles(processEnvMap())
}

func grokProfileByIDIn(profiles []grok.GrokProfile, id string) (grok.GrokProfile, bool) {
	for _, profile := range profiles {
		if profile.ID == id {
			return profile, true
		}
	}
	return grok.GrokProfile{}, false
}

func openCodeProfileByIDIn(profiles []opencode.OpenCodeProfile, id string) (opencode.OpenCodeProfile, bool) {
	for _, profile := range profiles {
		if profile.ID == id {
			return profile, true
		}
	}
	return opencode.OpenCodeProfile{}, false
}

// claudeInstallEvidence is a Claude install this plugin did not create.
// herdr-usagebar under the config dir is not evidence.
func claudeInstallEvidence(p claude.ClaudeProfile) bool {
	if regularFile(p.JSONPath) {
		return true
	}
	if regularFile(filepath.Join(p.ConfigDir, "settings.json")) {
		return true
	}
	return dirHasEntries(p.ProjectsRoot)
}

func regularFile(path string) bool {
	if path == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

func dirHasEntries(path string) bool {
	if path == "" {
		return false
	}
	dir, err := os.Open(path)
	if err != nil {
		return false
	}
	defer dir.Close()
	names, err := dir.Readdirnames(1)
	return err == nil && len(names) > 0
}

// WatchDirs lists Codex session trees whose changes mean fresh limit data.
// Claude statusLine caches are files, not directories: see WatchFiles.
// Folders may not exist yet. The slice is never nil.
func WatchDirs() []string {
	dirs := []string{}
	seen := map[string]bool{}
	for _, home := range configuredCodexHomes() {
		dir := filepath.Join(home, "sessions")
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		dirs = append(dirs, dir)
	}
	return dirs
}

// WatchFiles lists the exact Claude statusLine cache files. A host watches
// the parent folder but refreshes only when one of these paths changes.
// Paths may not exist yet. The slice is never nil.
func WatchFiles() []string {
	files := []string{}
	seen := map[string]bool{}
	for _, p := range ResolvedClaudeProfiles() {
		if p.LimitsCache == "" || seen[p.LimitsCache] {
			continue
		}
		seen[p.LimitsCache] = true
		files = append(files, p.LimitsCache)
	}
	return files
}
