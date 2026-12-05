// Tests notification execution from Claude statusline input.
package ratelimit

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/fsutil"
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

func TestQuintStateSaveFailureDoesNotRepeatToast(t *testing.T) {
	dir := t.TempDir()
	path := stateFilePathIn(dir)
	// A file cannot be renamed over this directory, even though the parent
	// directory still allows locking and writing a temporary file.
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatalf("block state save: %v", err)
	}

	var notifications []string
	run := func() {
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
	}
	run()
	if len(notifications) != 0 {
		t.Fatalf("after failed save: got %v, want no notifications", notifications)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("unblock state save: %v", err)
	}

	run()
	want := []string{"Session limit: 30% remaining · resets in 1157d 9h"}
	if !slices.Equal(notifications, want) {
		t.Fatalf("after retry: got %v, want %v", notifications, want)
	}
	state := readClaudeStateIn(dir)
	if state.FiveHour == nil || state.FiveHour.ResetsAt != 1800000000 ||
		state.FiveHour.NotifiedBucket == nil || *state.FiveHour.NotifiedBucket != Bucket("30") {
		t.Fatalf("persisted five-hour state = %+v, want bucket 30 at reset 1800000000", state.FiveHour)
	}

	run()
	if !slices.Equal(notifications, want) {
		t.Fatalf("after reprocessing: got %v, want %v", notifications, want)
	}
}

func TestRunRateLimitCheckWithThresholdsInRecordsBothWindowsBeforeDelivery(t *testing.T) {
	const input = `{"rate_limits":{"five_hour":{"used_percentage":55,"resets_at":1700003600},"seven_day":{"used_percentage":81,"resets_at":1700007200}}}`
	dir := t.TempDir()
	var notifications []string
	notify := func(title, body string) bool {
		lock, err := os.OpenFile(lockFilePathIn(dir), os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = lock.Close() }()
		if err := fsutil.LockExclusive(lock, false); !errors.Is(err, fsutil.ErrLockBusy) {
			t.Fatalf("flock during %q delivery = %v, want lock contention", title, err)
		}

		if len(notifications) == 0 {
			raw, err := os.ReadFile(stateFilePathIn(dir))
			if err != nil {
				t.Fatal(err)
			}
			var onDisk map[string]struct {
				NotifiedBucket Bucket `json:"notifiedBucket"`
			}
			if err := json.Unmarshal(raw, &onDisk); err != nil {
				t.Fatal(err)
			}
			if onDisk["fiveHour"].NotifiedBucket != Bucket50 || onDisk["sevenDay"].NotifiedBucket != Bucket20 {
				t.Fatalf("state before first delivery = %s, want both buckets recorded", raw)
			}
		}
		notifications = append(notifications, title+": "+body)
		return false // Delivery may already have happened.
	}

	RunRateLimitCheckWithThresholdsIn(dir, input, 1_700_000_000_000, nil, notify, "")
	want := []string{
		"Session limit: 50% remaining · resets in 1h 0m",
		"Weekly limit: 20% remaining · resets in 2h 0m",
	}
	if !slices.Equal(notifications, want) {
		t.Fatalf("initial delivery: got %v, want %v in order", notifications, want)
	}
	release, ok := acquireLock(dir)
	if !ok {
		t.Fatal("lock should be released after delivery")
	}
	release()

	// Some statusLine updates omit the weekly window without resetting it.
	RunRateLimitCheckWithThresholdsIn(
		dir,
		`{"rate_limits":{"five_hour":{"used_percentage":55,"resets_at":1700003600}}}`,
		1_700_000_000_000, nil, notify, "",
	)

	RunRateLimitCheckWithThresholdsIn(dir, input, 1_700_000_000_000, nil, notify, "")
	if !slices.Equal(notifications, want) {
		t.Fatalf("after reprocessing: got %v, want %v", notifications, want)
	}
}

func TestRunRateLimitCheckWithThresholdsInNilNotifierDoesNotRecord(t *testing.T) {
	dir := t.TempDir()
	RunRateLimitCheckWithThresholdsIn(
		dir,
		`{"rate_limits":{"five_hour":{"used_percentage":55,"resets_at":1700003600}}}`,
		1_700_000_000_000,
		nil,
		nil,
		"",
	)
	if _, err := os.Stat(stateFilePathIn(dir)); !os.IsNotExist(err) {
		t.Fatalf("stat state with delivery disabled: got %v, want no state file", err)
	}
}
