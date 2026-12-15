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
	"strconv"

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

// The wire ordinals can change when a weekly window becomes the only one.
// A measured period identifies its meter independently of the current slot.
func (paneProfileProvider) DescribeLimitWindow(id string, observedMinutes int) (provider.LimitWindowDescriptor, bool) {
	var d provider.LimitWindowDescriptor
	switch id {
	case "openai-codex:primary":
		d.Slot = provider.LimitWindowPrimary
	case "openai-codex:secondary":
		d.Slot = provider.LimitWindowSecondary
	default:
		return d, false
	}
	if observedMinutes > 0 {
		d.WindowMinutes = observedMinutes
		d.ID = "codex:" + strconv.Itoa(observedMinutes) + "m"
	}
	return d, true
}

var _ provider.LimitWindowDescriber = Provider
