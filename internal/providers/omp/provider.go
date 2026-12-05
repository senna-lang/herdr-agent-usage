/**
 * UsageProvider for OMP and stock Pi coding agent.
 *
 * Herdr integrations report agent_session.kind="path" pointing at a session
 * jsonl under ~/.omp or ~/.pi. When the path is missing (extension not yet
 * reloaded), we fall back to the newest jsonl for the pane cwd.
 */
package omp

import (
	"path/filepath"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/provider"
)

// Provider is the OMP UsageProvider (Herdr agent id "omp").
var Provider = provider.FuncOpenTranscriptProvider{
	FuncProvider: provider.FuncProvider{ID: "omp", Func: resolveOMPUsage},
	OpenTranscriptFunc: func(paths []string) *core.ContextUsage {
		return ResolveUsageForPath(openTranscriptIn(paths, ompSessionsRoot()))
	},
}

// PiProvider is the stock Pi coding agent UsageProvider (Herdr agent id "pi").
var PiProvider = provider.FuncOpenTranscriptProvider{
	FuncProvider: provider.FuncProvider{ID: "pi", Func: resolvePiUsage},
	OpenTranscriptFunc: func(paths []string) *core.ContextUsage {
		return ResolvePiUsageForPath(openTranscriptIn(paths, piSessionsRoot()))
	},
}

func openTranscriptIn(paths []string, root string) string {
	if !filepath.IsAbs(root) {
		return ""
	}
	root = filepath.Clean(root)
	var realRoot string
	var triedRealRoot bool
	return provider.UniqueOpenTranscript(paths, func(path string) bool {
		if filepath.Ext(path) != ".jsonl" || filepath.Base(path) == ".jsonl" {
			return false
		}
		pathRoot := filepath.Dir(filepath.Dir(path))
		if pathRoot == root {
			return true
		}
		// lsof may report the physical path even when the configured root
		// uses a symlink (for example /tmp on macOS). Keep the path as observed.
		if !triedRealRoot {
			realRoot, _ = filepath.EvalSymlinks(root)
			triedRealRoot = true
		}
		return pathRoot == realRoot
	})
}

func resolveOMPUsage(input provider.UsageResolveInput) *core.ContextUsage {
	path := SessionPathFromInput(input)
	if path != "" {
		if usage := ResolveUsageForPath(path); usage != nil {
			return usage
		}
		if input.Cwd == nil {
			return nil
		}

		// Resumptions can preserve a historical absolute path after OMP moves the
		// transcript into the current cwd's directory. Recover only the exact
		// filename; selecting that cwd's newest transcript could cross panes.
		return ResolveUsageForPath(FindOMPSessionForCwdByFilename(*input.Cwd, path))
	}

	// An ID-only session cannot be associated with an OMP jsonl file. Do not
	// substitute the cwd's newest file: concurrent panes routinely share a cwd.
	if input.Session != nil || input.Cwd == nil {
		return nil
	}
	return ResolveUsageForPath(FindLatestOMPSessionForCwd(*input.Cwd))
}

func resolvePiUsage(input provider.UsageResolveInput) *core.ContextUsage {
	path := SessionPathFromInput(input)
	if path == "" && input.Cwd != nil {
		path = FindLatestPiSessionForCwd(*input.Cwd)
	}
	if path == "" {
		return nil
	}
	return ResolvePiUsageForPath(path)
}
