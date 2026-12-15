// Package kimi adapts the current Kimi Code CLI session store to UsageProvider.
package kimi

import (
	"os"
	"path/filepath"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/provider"
)

type usageProvider struct{}

// Provider reports context from a Kimi Code CLI session.
var Provider usageProvider

func (usageProvider) AgentID() string { return "kimi" }

func (usageProvider) ResolveUsage(input provider.UsageResolveInput) *core.ContextUsage {
	id := provider.SessionID(input)
	if id == nil {
		return nil
	}
	return resolveUsageIn(ResolveHome(), *id, input.Cwd)
}

// ResolveHome follows Kimi Code's data-root override and default location.
func ResolveHome() string {
	if path := os.Getenv("KIMI_CODE_HOME"); filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".kimi-code")
}

var _ provider.UsageProvider = usageProvider{}

func (usageProvider) DescribeLimitWindow(id string, observedMinutes int) (provider.LimitWindowDescriptor, bool) {
	switch id {
	case "kimi:5h":
		return provider.FixedLimitWindow(id, provider.LimitWindowPrimary, 300, observedMinutes), true
	case "kimi:7d":
		return provider.FixedLimitWindow(id, provider.LimitWindowSecondary, 10080, observedMinutes), true
	case "kimi:month-code":
		return provider.FixedLimitWindow(id, provider.LimitWindowTertiary, 43200, observedMinutes), true
	}
	return provider.LimitWindowDescriptor{}, false
}

var _ provider.LimitWindowDescriber = Provider
