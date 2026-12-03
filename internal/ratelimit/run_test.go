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
