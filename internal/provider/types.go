/**
 * Boundary types for per-agent usage providers.
 */
package provider

import (
	"path/filepath"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
)

// AgentSession carries herdr's pane get agent_session verbatim.
// Interpreting kind/value (UUID vs path, etc.) is the provider's job.
type AgentSession struct {
	Kind  string
	Value string
}

// UsageResolveInput is the resolution input passed to a provider.
// The cwd is also passed for agents whose herdr integration does not
// report agent_session (currently Grok, etc.).
type UsageResolveInput struct {
	Session *AgentSession
	Cwd     *string
	// PaneID is herdr's pane id for the pane being resolved, when known.
	// Provider-neutral: an adapter whose upstream session identity can drift
	// from the agent_session herdr reported at launch resolves by pane instead,
	// which cwd cannot do because two panes may share one directory.
	PaneID *string
}

// UsageProvider resolves usage for a single agent.
// AgentID is matched against herdr's pane.agent (e.g. "claude", "codex", "grok").
type UsageProvider interface {
	AgentID() string
	ResolveUsage(input UsageResolveInput) *core.ContextUsage
}

// OpenTranscriptUsageProvider resolves usage from a foreground agent's open
// file paths without looking up another session.
type OpenTranscriptUsageProvider interface {
	UsageProvider
	ResolveOpenTranscriptUsage(paths []string) *core.ContextUsage
}

// UniqueOpenTranscript returns the sole distinct absolute, clean path accepted
// by matches. No match or ambiguous evidence returns an empty path.
func UniqueOpenTranscript(paths []string, matches func(string) bool) string {
	var selected string
	for _, path := range paths {
		if path == selected || !filepath.IsAbs(path) || filepath.Clean(path) != path || !matches(path) {
			continue
		}
		if selected != "" {
			return ""
		}
		selected = path
	}
	return selected
}

// SessionBillingProvider is implemented by providers whose harness records
// what each session billed. The provider classifies its own vendor billing
// routes into the shared core.BillingClass, so shared layers never interpret
// a vendor string. An unknown class does not invalidate recorded backend,
// token, or cost facts. ok=false means the session has no billing evidence.
type SessionBillingProvider interface {
	UsageProvider
	ResolveSessionBilling(input UsageResolveInput) (billing core.SessionBilling, ok bool)
}

// FuncProvider is a function-backed UsageProvider.
type FuncProvider struct {
	ID   string
	Func func(UsageResolveInput) *core.ContextUsage
}

func (p FuncProvider) AgentID() string { return p.ID }

func (p FuncProvider) ResolveUsage(input UsageResolveInput) *core.ContextUsage {
	return p.Func(input)
}

// FuncOpenTranscriptProvider adds open-transcript resolution to a FuncProvider.
type FuncOpenTranscriptProvider struct {
	FuncProvider
	OpenTranscriptFunc func([]string) *core.ContextUsage
}

func (p FuncOpenTranscriptProvider) ResolveOpenTranscriptUsage(paths []string) *core.ContextUsage {
	return p.OpenTranscriptFunc(paths)
}

// LimitWindowSlot names where a quota window belongs in the shared display
// triple. It is the normalized counterpart of a provider's own limit-id
// vocabulary: shared layers consume this enum, never a provider's id
// strings.
type LimitWindowSlot int

const (
	LimitWindowNone LimitWindowSlot = iota
	LimitWindowPrimary
	LimitWindowSecondary
	LimitWindowTertiary
)

// LimitScope identifies a resource pool within an account. Label is presentation
// only; a missing ID means the adapter cannot prove a grouping.
type LimitScope struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// LimitWindowDescriptor normalizes one supported reading. ID is empty for a
// recognized window whose meter cannot be identified across observations.
type LimitWindowDescriptor struct {
	ID            string
	Scope         *LimitScope
	Slot          LimitWindowSlot
	WindowMinutes int
}

// FixedLimitWindow uses a provider's named period only in the absence of a
// measured duration. Ordinal sources must not invent a period or a meter ID.
func FixedLimitWindow(id string, slot LimitWindowSlot, minutes, observedMinutes int) LimitWindowDescriptor {
	if observedMinutes > 0 {
		minutes = observedMinutes
	}
	return LimitWindowDescriptor{ID: id, Slot: slot, WindowMinutes: minutes}
}

// LimitWindowDescriber is implemented by every subscription quota owner.
// Unknown limit IDs are unsupported (ok=false), even with a measured period.
type LimitWindowDescriber interface {
	UsageProvider
	DescribeLimitWindow(limitID string, observedMinutes int) (descriptor LimitWindowDescriptor, ok bool)
}
