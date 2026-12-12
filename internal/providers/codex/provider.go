/**
 * UsageProvider for Codex.
 *
 * Uses herdr's agent_session (kind=id) to find rollout-*-{id}.jsonl under
 * ~/.codex/sessions. Falls back to the most recent rollout whose session_meta.cwd
 * matches the pane's cwd when the ID drifts.
 */
package codex

import (
	"path/filepath"
	"regexp"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/provider"
)

// Provider is the Codex UsageProvider.
var Provider = paneProfileProvider{provider.FuncOpenTranscriptProvider{
	FuncProvider:       provider.FuncProvider{ID: "codex", Func: resolveCodexUsage},
	OpenTranscriptFunc: resolveOpenTranscriptUsage,
}}

var openRolloutPath = regexp.MustCompile(`/(sessions/[0-9]{4}/[0-9]{2}/[0-9]{2}|archived_sessions)/rollout-([^/]*-)?[[:xdigit:]]{8}-[[:xdigit:]]{4}-[[:xdigit:]]{4}-[[:xdigit:]]{4}-[[:xdigit:]]{12}\.jsonl$`)

func resolveOpenTranscriptUsage(paths []string) *core.ContextUsage {
	path := provider.UniqueOpenTranscript(paths, func(path string) bool {
		return openRolloutPath.MatchString(filepath.ToSlash(path))
	})
	return toContextUsage(resolveUsageForPath(path))
}

func resolveCodexUsage(input provider.UsageResolveInput) *core.ContextUsage {
	return toContextUsage(ResolveUsageForCodex(provider.SessionID(input), input.Cwd))
}

func toContextUsage(usage *TokenUsage) *core.ContextUsage {
	if usage == nil {
		return nil
	}
	return &core.ContextUsage{
		ContextTokens: usage.ContextTokens,
		WindowTokens:  usage.WindowTokens,
		Cache:         usage.Cache,
	}
}
