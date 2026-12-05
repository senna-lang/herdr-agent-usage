package ratelimit

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/fsutil"
)

const (
	quintReplayInput    = `{"rate_limits":{"five_hour":{"used_percentage":78,"resets_at":1800000000}}}`
	quintReplayNow      = 1_700_000_000_000
	quintReplayReset    = 1_800_000_000
	quintReplayBucket   = 30
	quintReplayExitCode = 42
)

type quintReplayStep struct {
	Action     string `json:"action"`
	Actor      *int   `json:"actor"`
	Recorded   *bool  `json:"recorded"`
	ToastCount *int   `json:"toastCount"`
}

// The fixture records Quint's seed and generator options. Replay observes the
// callback-entry and invocation-end boundaries, not arbitrary crash timing.
func TestQuintSaveFirstReplay(t *testing.T) {
	raw, err := os.ReadFile("testdata/quint_save_first_traces.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Traces []struct {
			Name  string            `json:"name"`
			Steps []quintReplayStep `json:"steps"`
		} `json:"traces"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("decode Quint replay fixture: %v", err)
	}
	if len(fixture.Traces) == 0 {
		t.Fatal("Quint replay fixture has no traces")
	}
	for i, trace := range fixture.Traces {
		if trace.Name == "" {
			t.Fatalf("Quint trace %d has no name", i)
		}
		t.Run(trace.Name, func(t *testing.T) {
			steps := trace.Steps
			if len(steps) == 0 || steps[0].Action != "init" || steps[0].Actor != nil {
				t.Fatal("step 0: expected init with null actor")
			}
			if len(steps) == 1 {
				t.Fatal("step 1: expected an invocation after init")
			}
			for i, step := range steps {
				if step.Recorded == nil || step.ToastCount == nil {
					t.Fatalf("step %d (%s): missing recorded or toastCount snapshot", i, step.Action)
				}
			}

			dir := t.TempDir()
			count := 0
			assertQuintReplaySnapshot(t, dir, 0, steps[0], count)
			for start := 1; start < len(steps); {
				end := start + 1
				for end < len(steps) && steps[end].Action != "acquire" {
					end++
				}
				replayQuintInvocation(t, dir, start, steps[start:end], &count)
				start = end
			}
		})
	}
}

func replayQuintInvocation(t *testing.T, dir string, start int, steps []quintReplayStep, count *int) {
	t.Helper()
	first := steps[0]
	if first.Action != "acquire" || first.Actor == nil {
		t.Fatalf("step %d (%s): expected acquire with an actor", start, first.Action)
	}
	for i, step := range steps[1:] {
		if step.Actor == nil || *step.Actor != *first.Actor {
			t.Fatalf("step %d (%s): expected actor %d from step %d (acquire)", start+i+1, step.Action, *first.Actor, start)
		}
	}

	last := steps[len(steps)-1]
	lastIndex := start + len(steps) - 1
	showToast := len(steps) == 4 && steps[1].Action == "save" && steps[2].Action == "showToast" && last.Action == "release"
	crash := len(steps) == 3 && steps[1].Action == "save" && last.Action == "crash"
	saveFailed := len(steps) == 2 && last.Action == "saveFailed"
	skipRecorded := len(steps) == 2 && last.Action == "skipRecorded"
	if !showToast && !crash && !saveFailed && !skipRecorded {
		actions := make([]string, 0, len(steps))
		for _, step := range steps {
			actions = append(actions, step.Action)
		}
		t.Fatalf("steps %d–%d: unsupported invocation %v", start, lastIndex, actions)
	}

	if crash {
		runQuintCrashChild(t, dir, lastIndex)
		assertQuintReplaySnapshot(t, dir, lastIndex, last, *count)
		assertQuintReplayLock(t, dir, lastIndex, false)
		return
	}

	path := stateFilePathIn(dir)
	if saveFailed {
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatalf("step %d (%s): block state save: %v", lastIndex, last.Action, err)
		}
	}
	runQuintReplay(dir, func(_, _ string) bool {
		if showToast {
			assertQuintReplaySnapshot(t, dir, start+1, steps[1], *count)
			(*count)++
			assertQuintReplayCount(t, start+2, steps[2], *count)
		} else {
			(*count)++
			if saveFailed {
				t.Errorf("step %d (%s): unexpected notification before successful save: toastCount = %d, want %d", lastIndex, last.Action, *count, *last.ToastCount)
			} else {
				t.Errorf("step %d (%s): unexpected notification: toastCount = %d, want %d", lastIndex, last.Action, *count, *last.ToastCount)
			}
		}
		return true
	})
	if saveFailed {
		// Only remove the blocker directory; do not erase a file written by Go.
		if info, err := os.Stat(path); err != nil || !info.IsDir() {
			t.Fatalf("step %d (%s): state save blocker is not a directory: %v", lastIndex, last.Action, err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatalf("step %d (%s): remove state save blocker: %v", lastIndex, last.Action, err)
		}
	}
	assertQuintReplaySnapshot(t, dir, lastIndex, last, *count)
	assertQuintReplayLock(t, dir, lastIndex, false)
}

func runQuintReplay(dir string, notify ShowNotificationFn) {
	RunRateLimitCheckWithThresholdsIn(dir, quintReplayInput, quintReplayNow, []int{quintReplayBucket}, notify, "")
}

func assertQuintReplaySnapshot(t *testing.T, dir string, index int, step quintReplayStep, count int) {
	t.Helper()
	raw, err := os.ReadFile(stateFilePathIn(dir))
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("step %d (%s): read persisted state: %v", index, step.Action, err)
	}
	recorded := err == nil
	if recorded {
		var state struct {
			FiveHour *struct {
				ResetsAt       int64  `json:"resetsAt"`
				NotifiedBucket string `json:"notifiedBucket"`
			} `json:"fiveHour"`
		}
		if err := json.Unmarshal(raw, &state); err != nil {
			t.Fatalf("step %d (%s): decode persisted state: %v", index, step.Action, err)
		}
		if state.FiveHour == nil || state.FiveHour.ResetsAt != quintReplayReset || state.FiveHour.NotifiedBucket != "30" {
			t.Fatalf("step %d (%s): persisted fiveHour = %+v, want reset %d and bucket %d", index, step.Action, state.FiveHour, quintReplayReset, quintReplayBucket)
		}
	}
	if recorded != *step.Recorded {
		t.Fatalf("step %d (%s): recorded = %t, want %t", index, step.Action, recorded, *step.Recorded)
	}
	assertQuintReplayCount(t, index, step, count)
}

func assertQuintReplayCount(t *testing.T, index int, step quintReplayStep, count int) {
	t.Helper()
	if count != *step.ToastCount {
		t.Fatalf("step %d (%s): toastCount = %d, want %d", index, step.Action, count, *step.ToastCount)
	}
}

func runQuintCrashChild(t *testing.T, dir string, index int) {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatalf("step %d (crash): locate test binary: %v", index, err)
	}
	cmd := exec.CommandContext(t.Context(), binary, "-test.run=^TestQuintSaveFirstReplayCrashChild$", "--", dir)
	output, err := cmd.CombinedOutput()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != quintReplayExitCode {
		t.Fatalf("step %d (crash): got child result %v, want exit code %d; output: %s", index, err, quintReplayExitCode, output)
	}
}

func TestQuintSaveFirstReplayCrashChild(t *testing.T) {
	args := os.Args
	if len(args) != 4 || args[1] != "-test.run=^TestQuintSaveFirstReplayCrashChild$" || args[2] != "--" || args[3] == "" {
		t.Skip("child test needs an explicit replay state directory")
	}
	runQuintReplay(args[3], func(_, _ string) bool {
		assertQuintReplayLock(t, args[3], 3, true)
		os.Exit(quintReplayExitCode)
		return false // os.Exit does not return.
	})
	t.Fatal("crash child never reached the notification callback")
}

func assertQuintReplayLock(t *testing.T, dir string, index int, wantHeld bool) {
	t.Helper()
	lock, err := os.OpenFile(lockFilePathIn(dir), os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("step %d: open replay lock: %v", index, err)
	}
	defer lock.Close()
	err = fsutil.LockExclusive(lock, false)
	if (wantHeld && !errors.Is(err, fsutil.ErrLockBusy)) || (!wantHeld && err != nil) {
		t.Fatalf("step %d: flock probe = %v, want held = %t", index, err, wantHeld)
	}
}
