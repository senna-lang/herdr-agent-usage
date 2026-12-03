// Tests configured-threshold notification execution from statusline input.
package ratelimit

import (
	"os"
	"path/filepath"
	"testing"
)

// TestRunRateLimitCheckWithThresholdsInUsesConfiguredBuckets ensures the
// statusline execution path does not fall back to the fixed 20% bucket.
func TestRunRateLimitCheckWithThresholdsInUsesConfiguredBuckets(t *testing.T) {
	dir := t.TempDir()
	var notifications []string
	RunRateLimitCheckWithThresholdsIn(
		dir,
		`{"rate_limits":{"five_hour":{"used_percentage":78,"resets_at":1800000000}}}`,
		1_700_000_000_000,
		[]int{30},
		func(title, body string) bool {
			notifications = append(notifications, title+": "+body)
			return true
		},
		"",
	)

	if len(notifications) != 1 || notifications[0] != "Session limit: 30% remaining · resets in 1157d 9h" {
		t.Fatalf("notifications=%v", notifications)
	}
	if _, err := os.Stat(filepath.Join(dir, "rate-limit-state.json")); err != nil {
		t.Fatal(err)
	}
}

// TestRunRateLimitCheckWithThresholdsInNotifiesWeeklyOnly ensures a seven_day-only
// statusline update is delivered without a five_hour window. now is
// 1_700_000_000 s and the weekly reset is 30 minutes later.
func TestRunRateLimitCheckWithThresholdsInNotifiesWeeklyOnly(t *testing.T) {
	dir := t.TempDir()
	var notifications []string
	RunRateLimitCheckWithThresholdsIn(
		dir,
		`{"rate_limits":{"seven_day":{"used_percentage":90,"resets_at":1700001800}}}`,
		1_700_000_000_000,
		nil,
		func(title, body string) bool {
			notifications = append(notifications, title+": "+body)
			return true
		},
		"",
	)

	want := "Weekly limit: 10% remaining · resets in 30m"
	if len(notifications) != 1 || notifications[0] != want {
		t.Fatalf("notifications=%v, want [%s]", notifications, want)
	}
}

func TestRunRateLimitCheckWithThresholdsInStartsFreshRetryBudgetAfterRollover(t *testing.T) {
	const (
		oldWindow   = `{"rate_limits":{"five_hour":{"used_percentage":90,"resets_at":1700001800}}}`
		freshWindow = `{"rate_limits":{"five_hour":{"used_percentage":90,"resets_at":1700019800}}}`
		oldNowMs    = 1_700_000_000_000
		freshNowMs  = 1_700_001_801_000
	)
	newPoll := func(t *testing.T) func(input string, nowMs int64, shown bool, wantCalls int) {
		dir := t.TempDir()
		thresholds := []int{20}
		return func(input string, nowMs int64, shown bool, wantCalls int) {
			t.Helper()
			calls := 0
			RunRateLimitCheckWithThresholdsIn(dir, input, nowMs, thresholds, func(_, _ string) bool {
				calls++
				return shown
			}, "")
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
		poll(freshWindow, freshNowMs, false, 1)
		poll(freshWindow, freshNowMs+1000, true, 1)
		poll(freshWindow, freshNowMs+2000, true, 0)
	})

	t.Run("ExhaustsAfterFiveFailures", func(t *testing.T) {
		poll := newPoll(t)
		for i := range int64(4) {
			poll(oldWindow, oldNowMs+i*1000, false, 1)
		}
		for i := range int64(5) {
			poll(freshWindow, freshNowMs+i*1000, false, 1)
		}
		poll(freshWindow, freshNowMs+5000, true, 0)
	})

	t.Run("DelayedOldFailurePreservesCurrentWarning", func(t *testing.T) {
		poll := newPoll(t)
		poll(freshWindow, freshNowMs, true, 1)
		poll(oldWindow, freshNowMs+1000, false, 1)
		poll(freshWindow, freshNowMs+2000, true, 0)
	})
}
