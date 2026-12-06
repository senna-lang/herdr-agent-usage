package ratelimit

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/fsutil"
)

const (
	quintReplayInput            = `{"rate_limits":{"five_hour":{"used_percentage":78,"resets_at":1800000000}}}`
	quintReplayNow              = 1_700_000_000_000
	quintReplayReset            = 1_800_000_000
	quintReplayBucket           = 30
	quintReplayExitCode         = 42
	quintReplayMismatchExitCode = 43
)

type quintReplayStep struct {
	Action     string `json:"action"`
	Actor      *int   `json:"actor"`
	Recorded   *bool  `json:"recorded"`
	ToastCount *int   `json:"toastCount"`
}

type quintReplayOracle struct {
	*testing.T
	onMismatch func(string, ...any)
}

func (o quintReplayOracle) mismatchf(format string, args ...any) {
	o.Helper()
	if o.onMismatch != nil {
		o.onMismatch(format, args...)
	}
	o.Errorf(format, args...)
}

func (o quintReplayOracle) fatalMismatchf(format string, args ...any) {
	o.Helper()
	o.mismatchf(format, args...)
	o.FailNow()
}

type quintReplayInvocationKind int

const (
	quintReplayAcquireOnly quintReplayInvocationKind = iota
	quintReplaySaveOnly
	quintReplayToast
	quintReplayCrash
	quintReplaySaveFailed
	quintReplaySkipRecorded
)

type quintReplayInvocation struct {
	start, end int
	kind       quintReplayInvocationKind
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
			replayQuintTrace(quintReplayOracle{T: t}, trace.Steps)
		})
	}
}

func TestQuintSaveFirstKitReplay(t *testing.T) {
	dir, ok := os.LookupEnv("QUINT_MBT_KIT_TRACES")
	if !ok {
		t.Skip("QUINT_MBT_KIT_TRACES is not set")
	}
	if dir == "" {
		t.Fatal("QUINT_MBT_KIT_TRACES is empty")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read Kit corpus %q: %v", dir, err)
	}
	failedPath := os.Getenv("QUINT_MBT_KIT_FAILED")
	found := false
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".itf.json") {
			continue
		}
		found = true
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name)
			steps, err := readQuintKitTrace(path)
			if err != nil {
				t.Fatalf("read Kit trace %q: %v", path, err)
			}
			mismatch := false
			if failedPath != "" {
				t.Cleanup(func() {
					if mismatch {
						if err := appendQuintKitFailure(failedPath, name); err != nil {
							t.Errorf("append Kit failure %q to %q: %v", name, failedPath, err)
						}
					}
				})
			}
			replayQuintTrace(quintReplayOracle{T: t, onMismatch: func(string, ...any) { mismatch = true }}, steps)
		})
	}
	if !found {
		t.Fatalf("Kit corpus %q has no *.itf.json traces", dir)
	}
}

func appendQuintKitFailure(path, name string) error {
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(file, name)
	return errors.Join(err, file.Close())
}

func readQuintKitTrace(path string) ([]quintReplayStep, error) {
	type bigint struct {
		Value string `json:"#bigint"`
	}
	var trace struct {
		States []struct {
			Action string `json:"mbt::actionTaken"`
			Picks  struct {
				Who struct {
					Tag   string `json:"tag"`
					Value bigint `json:"value"`
				} `json:"who"`
			} `json:"mbt::nondetPicks"`
			State struct {
				Recorded   *bool  `json:"recorded"`
				ToastCount bigint `json:"toastCount"`
			} `json:"state"`
		} `json:"states"`
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &trace); err != nil {
		return nil, fmt.Errorf("decode ITF: %w", err)
	}
	steps := make([]quintReplayStep, len(trace.States))
	for i, state := range trace.States {
		step := &steps[i]
		step.Action = state.Action
		switch step.Action {
		case "replayInit":
			step.Action = "init"
		case "crashAfterSave":
			step.Action = "crash"
		}
		who := state.Picks.Who
		switch who.Tag {
		case "None":
			if i != 0 {
				return nil, fmt.Errorf("step %d (%s): expected Some actor, got None", i, step.Action)
			}
		case "Some":
			actor, err := strconv.Atoi(who.Value.Value)
			if err != nil {
				return nil, fmt.Errorf("step %d (%s): decode actor #bigint: %w", i, step.Action, err)
			}
			step.Actor = &actor
		default:
			return nil, fmt.Errorf("step %d (%s): invalid actor tag %q", i, step.Action, who.Tag)
		}
		count, err := strconv.Atoi(state.State.ToastCount.Value)
		if err != nil {
			return nil, fmt.Errorf("step %d (%s): decode toastCount #bigint: %w", i, step.Action, err)
		}
		step.Recorded = state.State.Recorded
		step.ToastCount = &count
	}
	return steps, nil
}

func replayQuintTrace(o quintReplayOracle, steps []quintReplayStep) {
	o.Helper()
	// Validate the entire trace before any native assertions can report a mismatch.
	invocations, err := planQuintReplay(steps)
	if err != nil {
		o.Fatalf("invalid replay trace: %v", err)
	}
	dir := o.TempDir()
	count := 0
	assertQuintReplaySnapshot(o, dir, 0, steps[0], count)
	for _, invocation := range invocations {
		replayQuintInvocation(o, dir, invocation.start, steps[invocation.start:invocation.end], invocation.kind, &count)
	}
}

func planQuintReplay(steps []quintReplayStep) ([]quintReplayInvocation, error) {
	if len(steps) == 0 || steps[0].Action != "init" || steps[0].Actor != nil {
		return nil, errors.New("step 0: expected init with no actor")
	}
	for i, step := range steps {
		if step.Recorded == nil || step.ToastCount == nil {
			return nil, fmt.Errorf("step %d (%s): missing recorded or toastCount snapshot", i, step.Action)
		}
	}
	var invocations []quintReplayInvocation
	for start := 1; start < len(steps); {
		end := start + 1
		for end < len(steps) && steps[end].Action != "acquire" {
			end++
		}
		first := steps[start]
		if first.Action != "acquire" || first.Actor == nil {
			return nil, fmt.Errorf("step %d (%s): expected acquire with an actor", start, first.Action)
		}
		for i, step := range steps[start+1 : end] {
			if step.Actor == nil || *step.Actor != *first.Actor {
				return nil, fmt.Errorf("step %d (%s): expected actor %d from step %d (acquire)", start+i+1, step.Action, *first.Actor, start)
			}
		}
		kind, ok := quintReplayKind(steps[start:end], end == len(steps))
		if !ok {
			actions := make([]string, 0, end-start)
			for _, step := range steps[start:end] {
				actions = append(actions, step.Action)
			}
			return nil, fmt.Errorf("steps %d–%d: unsupported invocation %q", start, end-1, actions)
		}
		invocations = append(invocations, quintReplayInvocation{start: start, end: end, kind: kind})
		start = end
	}
	return invocations, nil
}

func quintReplayKind(steps []quintReplayStep, final bool) (quintReplayInvocationKind, bool) {
	switch len(steps) {
	case 1:
		return quintReplayAcquireOnly, final
	case 2:
		switch steps[1].Action {
		case "saveFailed":
			return quintReplaySaveFailed, true
		case "skipRecorded":
			return quintReplaySkipRecorded, true
		case "save":
			return quintReplaySaveOnly, final
		}
	case 3:
		if steps[1].Action == "save" {
			switch steps[2].Action {
			case "crash":
				return quintReplayCrash, true
			case "showToast":
				return quintReplayToast, final
			}
		}
	case 4:
		if steps[1].Action == "save" && steps[2].Action == "showToast" && steps[3].Action == "release" {
			return quintReplayToast, true
		}
	}
	return 0, false
}

func replayQuintInvocation(o quintReplayOracle, dir string, start int, steps []quintReplayStep, kind quintReplayInvocationKind, count *int) {
	o.Helper()
	last := steps[len(steps)-1]
	lastIndex := start + len(steps) - 1
	switch kind {
	case quintReplayAcquireOnly:
		probeQuintAcquirePrefix(o, dir, start, last, *count)
		return
	case quintReplaySaveOnly:
		// Observe the save without requiring or counting a later notification.
		observedSave := false
		runQuintReplay(dir, func(_, _ string) bool {
			assertQuintReplaySnapshot(o, dir, lastIndex, last, *count)
			observedSave = true
			return true
		})
		if !observedSave {
			assertQuintReplaySnapshot(o, dir, lastIndex, last, *count)
		}
		return
	case quintReplayCrash:
		runQuintCrashChild(o, dir, lastIndex, last.Action)
		assertQuintReplaySnapshot(o, dir, lastIndex, last, *count)
		assertQuintReplayLock(o, dir, lastIndex, false)
		return
	}

	path := stateFilePathIn(dir)
	if kind == quintReplaySaveFailed {
		if err := os.Mkdir(path, 0o700); err != nil {
			o.Fatalf("step %d (%s): block state save: %v", lastIndex, last.Action, err)
		}
	}
	toastPrefix := kind == quintReplayToast && last.Action == "showToast"
	runQuintReplay(dir, func(_, _ string) bool {
		if kind == quintReplayToast {
			assertQuintReplaySnapshot(o, dir, start+1, steps[1], *count)
			assertQuintReplayLock(o, dir, start+2, true)
			(*count)++
			assertQuintReplayCount(o, start+2, steps[2], *count)
		} else {
			(*count)++
			if kind == quintReplaySaveFailed {
				o.mismatchf("step %d (%s): unexpected notification before successful save: toastCount = %d, want %d", lastIndex, last.Action, *count, *last.ToastCount)
			} else {
				o.mismatchf("step %d (%s): unexpected notification: toastCount = %d, want %d", lastIndex, last.Action, *count, *last.ToastCount)
			}
		}
		return true
	})
	if toastPrefix {
		// Check the count even if the callback never ran. Release is not modeled here.
		assertQuintReplayCount(o, lastIndex, last, *count)
		return
	}
	if kind == quintReplaySaveFailed {
		// Only remove the blocker directory; do not erase a file written by Go.
		info, err := os.Stat(path)
		if os.IsNotExist(err) || (err == nil && !info.IsDir()) {
			o.fatalMismatchf("step %d (%s): state save blocker = %v (stat error: %v), want directory", lastIndex, last.Action, info, err)
		}
		if err != nil {
			o.Fatalf("step %d (%s): stat state save blocker: %v", lastIndex, last.Action, err)
		}
		if err := os.Remove(path); err != nil {
			o.Fatalf("step %d (%s): remove state save blocker: %v", lastIndex, last.Action, err)
		}
	}
	assertQuintReplaySnapshot(o, dir, lastIndex, last, *count)
	assertQuintReplayLock(o, dir, lastIndex, false)
}

func probeQuintAcquirePrefix(o quintReplayOracle, dir string, index int, step quintReplayStep, count int) {
	o.Helper()
	release, ok := acquireLock(dir)
	if !ok {
		o.fatalMismatchf("step %d (%s): acquireLock = false, want true", index, step.Action)
	}
	defer release()
	assertQuintReplayLock(o, dir, index, true)
	assertQuintReplaySnapshot(o, dir, index, step, count)
}

func runQuintReplay(dir string, notify ShowNotificationFn) {
	RunRateLimitCheckWithThresholdsIn(dir, quintReplayInput, quintReplayNow, []int{quintReplayBucket}, notify, "")
}

func assertQuintReplaySnapshot(o quintReplayOracle, dir string, index int, step quintReplayStep, count int) {
	o.Helper()
	raw, err := os.ReadFile(stateFilePathIn(dir))
	if err != nil && !os.IsNotExist(err) {
		o.Fatalf("step %d (%s): read persisted state: %v", index, step.Action, err)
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
			o.fatalMismatchf("step %d (%s): decode persisted state: %v", index, step.Action, err)
		}
		if state.FiveHour == nil || state.FiveHour.ResetsAt != quintReplayReset || state.FiveHour.NotifiedBucket != "30" {
			o.fatalMismatchf("step %d (%s): persisted fiveHour = %+v, want reset %d and bucket %d", index, step.Action, state.FiveHour, quintReplayReset, quintReplayBucket)
		}
	}
	if recorded != *step.Recorded {
		o.fatalMismatchf("step %d (%s): recorded = %t, want %t", index, step.Action, recorded, *step.Recorded)
	}
	assertQuintReplayCount(o, index, step, count)
}

func assertQuintReplayCount(o quintReplayOracle, index int, step quintReplayStep, count int) {
	o.Helper()
	if count != *step.ToastCount {
		o.fatalMismatchf("step %d (%s): toastCount = %d, want %d", index, step.Action, count, *step.ToastCount)
	}
}

func runQuintCrashChild(o quintReplayOracle, dir string, index int, action string) {
	o.Helper()
	binary, err := os.Executable()
	if err != nil {
		o.Fatalf("step %d (%s): locate test binary: %v", index, action, err)
	}
	cmd := exec.CommandContext(o.Context(), binary, "-test.run=^TestQuintSaveFirstReplayCrashChild$", "--", dir, strconv.Itoa(index))
	output, err := cmd.CombinedOutput()
	if exit, ok := err.(*exec.ExitError); ok {
		switch exit.ExitCode() {
		case quintReplayExitCode:
			return
		case quintReplayMismatchExitCode:
			o.fatalMismatchf("step %d (%s): post-save child mismatch: %s", index, action, output)
		}
	}
	o.Fatalf("step %d (%s): got child result %v, want exit code %d; output: %s", index, action, err, quintReplayExitCode, output)
}

func TestQuintSaveFirstReplayCrashChild(t *testing.T) {
	args := os.Args
	if len(args) != 5 || args[1] != "-test.run=^TestQuintSaveFirstReplayCrashChild$" || args[2] != "--" || args[3] == "" {
		t.Skip("child test needs an explicit replay state directory")
	}
	index, err := strconv.Atoi(args[4])
	if err != nil {
		t.Fatalf("parse child replay step: %v", err)
	}
	o := quintReplayOracle{T: t, onMismatch: func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", args...)
		os.Exit(quintReplayMismatchExitCode)
	}}
	runQuintReplay(args[3], func(_, _ string) bool {
		assertQuintReplayLock(o, args[3], index, true)
		os.Exit(quintReplayExitCode)
		return false // os.Exit does not return.
	})
	o.fatalMismatchf("step %d: child reached no notification callback, want post-save callback before the request", index)
}

func assertQuintReplayLock(o quintReplayOracle, dir string, index int, wantHeld bool) {
	o.Helper()
	lock, err := os.OpenFile(lockFilePathIn(dir), os.O_RDWR, 0)
	if os.IsNotExist(err) {
		o.fatalMismatchf("step %d: replay lock is missing, want lock file with held = %t", index, wantHeld)
	}
	if err != nil {
		o.Fatalf("step %d: open replay lock: %v", index, err)
	}
	probeErr := fsutil.LockExclusive(lock, false)
	if err := lock.Close(); err != nil {
		o.Fatalf("step %d: close replay lock: %v", index, errors.Join(probeErr, err))
	}
	if probeErr != nil && !errors.Is(probeErr, fsutil.ErrLockBusy) {
		o.Fatalf("step %d: probe replay lock: %v", index, probeErr)
	}
	if held := errors.Is(probeErr, fsutil.ErrLockBusy); held != wantHeld {
		o.fatalMismatchf("step %d: flock probe = %v, want held = %t", index, probeErr, wantHeld)
	}
}
