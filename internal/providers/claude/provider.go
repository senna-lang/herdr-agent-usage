/**
 * UsageProvider for Claude Code.
 * Uses the UUID from herdr's agent_session (kind === "id") as the session key.
 */
package claude

import (
	"path/filepath"
	"regexp"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/provider"
)

// Provider is the Claude UsageProvider.
var Provider = paneProfileProvider{provider.FuncOpenTranscriptProvider{
	FuncProvider:       provider.FuncProvider{ID: "claude", Func: resolveClaudeUsage},
	OpenTranscriptFunc: resolveOpenTranscriptUsage,
}}

var openTranscriptName = regexp.MustCompile(`^[[:xdigit:]]{8}-[[:xdigit:]]{4}-[[:xdigit:]]{4}-[[:xdigit:]]{4}-[[:xdigit:]]{12}\.jsonl$`)

func resolveOpenTranscriptUsage(paths []string) *core.ContextUsage {
	path := provider.UniqueOpenTranscript(paths, func(path string) bool {
		return filepath.Base(filepath.Dir(filepath.Dir(path))) == "projects" &&
			openTranscriptName.MatchString(filepath.Base(path))
	})
	return toContextUsage(resolveUsageForPath(path))
}

func resolveClaudeUsage(input provider.UsageResolveInput) *core.ContextUsage {
	session := input.Session
	if session == nil || session.Kind != "id" || session.Value == "" {
		return nil
	}
	return toContextUsage(ResolveUsageForSession(session.Value))
}

func toContextUsage(transcript *TranscriptUsage) *core.ContextUsage {
	if transcript == nil {
		return nil
	}
	usage := ToContextUsage(*transcript)
	return &usage
}

func (paneProfileProvider) DescribeLimitWindow(id string, observedMinutes int) (provider.LimitWindowDescriptor, bool) {
	switch id {
	case "anthropic:5h":
		return provider.FixedLimitWindow(id, provider.LimitWindowPrimary, 300, observedMinutes), true
	case "anthropic:7d":
		return provider.FixedLimitWindow(id, provider.LimitWindowSecondary, 10080, observedMinutes), true
	}
	return provider.LimitWindowDescriptor{}, false
}

var _ provider.LimitWindowDescriber = Provider
