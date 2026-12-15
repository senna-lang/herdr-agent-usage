/**
 * Tests for CheckProviderPrimaryLimits.
 */
package limits

import (
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/claude"
	"github.com/senna-lang/herdr-agent-usage/internal/ratelimit"
)

var defaultClaudeProfiles = []claude.ClaudeProfile{{ID: "claude"}}

const (
	notifyNowMs    int64 = 1_800_000_000_000
	notifyResetsAt       = notifyNowMs/1000 + 2*60*60
)

func notifyTestProvider(overrides func(*ProviderLimits)) ProviderLimits {
	wm := 300
	r := notifyResetsAt
	p := ProviderLimits{
		ProviderID:  "codex",
		Label:       "Codex",
		Windows:     []LimitWindow{{Slot: SlotPrimary, UsedPercentage: 55, ResetsAt: &r, WindowMinutes: &wm}},
		Source:      "test",
		FetchedAtMs: notifyNowMs,
	}
	if overrides != nil {
		overrides(&p)
	}
	return p
}

func TestCheckProviderPrimaryLimits_Notifies(t *testing.T) {
	var notifications []string
	next := CheckProviderPrimaryLimits(
		[]ProviderLimits{notifyTestProvider(nil)},
		ProviderNotifyState{},
		notifyNowMs,
		func(title, body string) bool {
			notifications = append(notifications, title+": "+body)
			return true
		},
		defaultClaudeProfiles,
	)
	if len(notifications) != 1 || notifications[0] != "Codex limit: 50% remaining · resets in 2h 0m" {
		t.Fatalf("notifications=%v", notifications)
	}
	if next["codex"] == nil || next["codex"].NotifiedBucket == nil || *next["codex"].NotifiedBucket != ratelimit.Bucket50 {
		t.Fatalf("next=%+v", next["codex"])
	}
}

func TestCheckProviderPrimaryLimits_NoRenotify(t *testing.T) {
	b := ratelimit.Bucket50
	current := ProviderNotifyState{
		"codex": &ratelimit.WindowState{ResetsAt: notifyResetsAt, NotifiedBucket: &b, FailedNotifyAttempts: 0},
	}
	next := CheckProviderPrimaryLimits(
		[]ProviderLimits{notifyTestProvider(nil)},
		current,
		notifyNowMs,
		func(title, body string) bool {
			t.Fatal("should not notify")
			return false
		},
		defaultClaudeProfiles,
	)
	if next["codex"] == nil || next["codex"].NotifiedBucket == nil || *next["codex"].NotifiedBucket != ratelimit.Bucket50 {
		t.Fatalf("next=%+v", next["codex"])
	}
}

func TestCheckProviderPrimaryLimitsStartsFreshRetryBudgetAfterRollover(t *testing.T) {
	const oldNowMs = notifyNowMs - 5*60*60*1000
	oldWindow := []ProviderLimits{notifyTestProvider(func(p *ProviderLimits) {
		*p.Window(SlotPrimary).ResetsAt = notifyResetsAt - 5*60*60
		p.FetchedAtMs = oldNowMs
	})}
	freshWindow := []ProviderLimits{notifyTestProvider(nil)}

	newPoll := func(t *testing.T) func(providers []ProviderLimits, nowMs int64, shown bool, wantCalls int) {
		var current ProviderNotifyState
		return func(providers []ProviderLimits, nowMs int64, shown bool, wantCalls int) {
			t.Helper()
			calls := 0
			current = CheckProviderPrimaryLimits(providers, current, nowMs, func(_, _ string) bool {
				calls++
				return shown
			}, defaultClaudeProfiles)
			if calls != wantCalls {
				t.Fatalf("poll at %d: delivery calls = %d, want %d", nowMs, calls, wantCalls)
			}
		}
	}

	t.Run("RecoversAndDeduplicates", func(t *testing.T) {
		poll := newPoll(t)
		for i := range int64(4) {
			poll(oldWindow, oldNowMs+i*1000, false, 1)
		}
		poll(freshWindow, notifyNowMs, false, 1)
		poll(freshWindow, notifyNowMs+1000, true, 1)
		poll(freshWindow, notifyNowMs+2000, true, 0)
	})

	t.Run("ExhaustsAfterFiveFailures", func(t *testing.T) {
		poll := newPoll(t)
		for i := range int64(4) {
			poll(oldWindow, oldNowMs+i*1000, false, 1)
		}
		for i := range int64(5) {
			poll(freshWindow, notifyNowMs+i*1000, false, 1)
		}
		poll(freshWindow, notifyNowMs+5000, true, 0)
	})

	delayedWindow := []ProviderLimits{notifyTestProvider(func(p *ProviderLimits) {
		*p.Window(SlotPrimary).ResetsAt = notifyResetsAt - 60*60
		p.FetchedAtMs = notifyNowMs - 1000
	})}
	t.Run("DelayedOldFailurePreservesCurrentWarning", func(t *testing.T) {
		poll := newPoll(t)
		poll(freshWindow, notifyNowMs, true, 1)
		poll(delayedWindow, notifyNowMs+1000, false, 1)
		poll(freshWindow, notifyNowMs+2000, true, 0)
	})

	t.Run("DelayedOldFailureDoesNotRestartCurrentBudget", func(t *testing.T) {
		poll := newPoll(t)
		for i := range int64(3) {
			poll(freshWindow, notifyNowMs+i*1000, false, 1)
		}
		poll(delayedWindow, notifyNowMs+3000, false, 1)
		poll(freshWindow, notifyNowMs+4000, false, 1)
		poll(freshWindow, notifyNowMs+5000, true, 0)
	})
}

func TestCheckProviderPrimaryLimits_IgnoresClaudeAndSecondary(t *testing.T) {
	wm := 300
	r := notifyResetsAt
	claudeProvider := notifyTestProvider(func(p *ProviderLimits) {
		p.ProviderID = "claude"
		p.Label = "Claude"
		p.Windows = []LimitWindow{{Slot: SlotPrimary, UsedPercentage: 99, ResetsAt: &r, WindowMinutes: &wm}}
	})
	codexNoPrimary := notifyTestProvider(func(p *ProviderLimits) {

		sec := 10080
		p.Windows = []LimitWindow{{Slot: SlotSecondary, UsedPercentage: 99, ResetsAt: &r, WindowMinutes: &sec}}
	})
	var notifications []string
	next := CheckProviderPrimaryLimits(
		[]ProviderLimits{claudeProvider, codexNoPrimary},
		ProviderNotifyState{},
		notifyNowMs,
		func(title, body string) bool {
			notifications = append(notifications, title)
			return true
		},
		defaultClaudeProfiles,
	)
	if len(notifications) != 0 {
		t.Fatalf("notifications=%v", notifications)
	}
	// codex without primary keeps previous (nil)
	if next["codex"] != nil {
		t.Fatalf("expected nil codex state, got %+v", next["codex"])
	}
}

func TestCheckProviderPrimaryLimits_IgnoresConfiguredSecondaryProfile(t *testing.T) {
	wm := 300
	r := notifyResetsAt
	secondary := notifyTestProvider(func(p *ProviderLimits) {
		p.ProviderID = "claude-secondary"
		p.Label = "Claude (secondary)"
		p.Windows = []LimitWindow{{Slot: SlotPrimary, UsedPercentage: 99, ResetsAt: &r, WindowMinutes: &wm}}
	})
	profiles := []claude.ClaudeProfile{{ID: "claude"}, {ID: "claude-secondary"}}
	var notifications []string
	CheckProviderPrimaryLimits(
		[]ProviderLimits{secondary},
		ProviderNotifyState{},
		notifyNowMs,
		func(title, body string) bool {
			notifications = append(notifications, title)
			return true
		},
		profiles,
	)
	if len(notifications) != 0 {
		t.Fatalf("claude-secondary must not double-notify through the generic loop: %v", notifications)
	}
}

func TestCheckProviderPrimaryLimitsWithThresholds_UsesConfiguredBuckets(t *testing.T) {
	var notifications []string
	next := CheckProviderPrimaryLimitsWithThresholds(
		[]ProviderLimits{notifyTestProvider(nil)},
		ProviderNotifyState{},
		notifyNowMs,
		[]int{30},
		func(title, body string) bool {
			notifications = append(notifications, title+": "+body)
			return true
		},
		defaultClaudeProfiles,
		"",
	)
	if len(notifications) != 0 {
		t.Fatalf("45%% remaining must not cross a 30%% threshold: %v", notifications)
	}
	if next["codex"] == nil || next["codex"].NotifiedBucket != nil {
		t.Fatalf("next=%+v", next["codex"])
	}

	crossed := notifyTestProvider(func(p *ProviderLimits) {
		p.Window(SlotPrimary).UsedPercentage = 75
	})
	next = CheckProviderPrimaryLimitsWithThresholds(
		[]ProviderLimits{crossed},
		next,
		notifyNowMs,
		[]int{30},
		func(title, body string) bool {
			notifications = append(notifications, title+": "+body)
			return true
		},
		defaultClaudeProfiles,
		"",
	)
	if len(notifications) != 1 || notifications[0] != "Codex limit: 30% remaining · resets in 2h 0m" {
		t.Fatalf("notifications=%v", notifications)
	}
	if next["codex"] == nil || next["codex"].NotifiedBucket == nil || *next["codex"].NotifiedBucket != ratelimit.Bucket("30") {
		t.Fatalf("next=%+v", next["codex"])
	}
}

func TestCheckProviderPrimaryLimitsWithThresholds_UsedInvertsToastBody(t *testing.T) {
	var notifications []string
	p := notifyTestProvider(func(pl *ProviderLimits) {
		pl.Window(SlotPrimary).UsedPercentage = 85
	})
	CheckProviderPrimaryLimitsWithThresholds(
		[]ProviderLimits{p},
		ProviderNotifyState{},
		notifyNowMs,
		[]int{20},
		func(title, body string) bool {
			notifications = append(notifications, title+": "+body)
			return true
		},
		defaultClaudeProfiles,
		core.LimitPercentUsed,
	)
	if len(notifications) != 1 || notifications[0] != "Codex limit: 80% used · resets in 2h 0m" {
		t.Fatalf("notifications=%v", notifications)
	}
}

// Two accounts of one family must never produce identical toasts: a grouped
// entry is titled by its family and names its own account.
func TestCheckProviderPrimaryLimits_GroupedAccountIsNamedInTheTitle(t *testing.T) {
	cases := []struct {
		name      string
		overrides func(*ProviderLimits)
		wantTitle string
	}{
		{"a lone entry keeps its label", nil, "Codex limit"},
		{"a grouped entry names its profile", func(p *ProviderLimits) {
			p.ProviderID, p.Label, p.GroupLabel, p.ProfileLabel = "dev", "product", "Codex", "product"
		}, "Codex limit · product"},
		{"a grouped entry without a profile label falls back to its label", func(p *ProviderLimits) {
			p.ProviderID, p.Label, p.GroupLabel = "dev", "product", "Codex"
		}, "Codex limit · product"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var titles []string
			CheckProviderPrimaryLimits(
				[]ProviderLimits{notifyTestProvider(tc.overrides)},
				ProviderNotifyState{},
				notifyNowMs,
				func(title, _ string) bool { titles = append(titles, title); return true },
				defaultClaudeProfiles,
			)
			if len(titles) != 1 || titles[0] != tc.wantTitle {
				t.Fatalf("titles = %v, want [%s]", titles, tc.wantTitle)
			}
		})
	}
}
