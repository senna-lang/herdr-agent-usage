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

func (usageProvider) LimitWindowSlot(id string) (provider.LimitWindowSlot, int) {
	switch id {
	case "kimi:5h":
		return provider.LimitWindowPrimary, 300
	case "kimi:7d":
		return provider.LimitWindowSecondary, 10080
	case "kimi:month-code":
		return provider.LimitWindowTertiary, 43200
	}
	return provider.LimitWindowNone, 0
}

var _ provider.UsageProvider = usageProvider{}
var _ provider.LimitWindowSlotter = usageProvider{}
