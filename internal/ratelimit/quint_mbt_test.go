package ratelimit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/fsutil"
	quintconnect "github.com/senna-lang/quint-connect-go"
)

const (
	quintReplayInput  = `{"rate_limits":{"five_hour":{"used_percentage":78,"resets_at":1800000000}}}`
	quintReplayNow    = 1_700_000_000_000
	quintReplayReset  = 1_800_000_000
	quintReplayBucket = 30
)

var quintReplayFixtures = map[string][]string{
	"both_saves_fail.itf.json":            {"replayInit", "acquire", "saveFailed", "acquire", "saveFailed"},
	"crash_after_save.itf.json":           {"replayInit", "acquire", "save", "crashAfterSave", "acquire", "skipRecorded"},
	"deduplicates.itf.json":               {"replayInit", "acquire", "save", "showToast", "release", "acquire", "skipRecorded"},
	"save_failure_then_recovery.itf.json": {"replayInit", "acquire", "saveFailed", "acquire", "save", "showToast", "release"},
}

func TestQuintSaveFirstReplay(t *testing.T) {
	replayQuintCorpus(t, "testdata/quint-save-first", true, quintReplayReports{})
}

func TestQuintSaveFirstKitReplay(t *testing.T) {
	dir, ok := os.LookupEnv("QUINT_MBT_KIT_TRACES")
	if !ok {
		t.Skip("QUINT_MBT_KIT_TRACES is not set")
	}
	if dir == "" {
		t.Fatal("QUINT_MBT_KIT_TRACES is empty")
	}
	replayQuintCorpus(t, dir, false, quintReplayReports{
		failures:  os.Getenv("QUINT_MBT_KIT_FAILURES"),
		completed: os.Getenv("QUINT_MBT_KIT_COMPLETED"),
	})
}

type quintReplayReports struct {
	failures  string
	completed string
}

type quintReplayFailure struct {
	Trace string `json:"trace"`
	Check string `json:"check"`
	Step  int    `json:"step"`
}

func replayQuintCorpus(t *testing.T, dir string, offline bool, reports quintReplayReports) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read replay corpus %q: %v", dir, err)
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".itf.json") {
			names = append(names, entry.Name())
		}
	}
	if len(names) == 0 {
		t.Fatalf("replay corpus %q has no *.itf.json traces", dir)
	}
	if offline || reports.completed != "" {
		for name := range quintReplayFixtures {
			if !offline {
				name = "regression_" + name
			}
			if !slices.Contains(names, name) {
				t.Errorf("replay corpus %q is missing %q", dir, name)
			}
		}
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name)
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read replay trace %q: %v", path, err)
			}
			var requiredActions []string
			switch {
			case offline:
				requiredActions = quintReplayFixtures[name]
			case reports.completed != "":
				// Kit singleton diagnostics may replay prefixes of these fixtures.
				if basename, ok := strings.CutPrefix(name, "regression_"); ok {
					requiredActions = quintReplayFixtures[basename]
				}
			}
			driver, err := replayQuintTrace(t, raw, requiredActions)
			if err != nil {
				failure, err := quintReplayOutcome(name, driver, err)
				if reports.failures != "" && failure != nil {
					if reportErr := appendQuintReplayFailure(reports.failures, *failure); reportErr != nil {
						t.Errorf("report replay failure for %q: %v", name, reportErr)
					}
				}
				t.Fatalf("replay trace %q: %v", path, err)
			}
			if reports.completed != "" {
				if err := appendQuintReplayLine(reports.completed, []byte(name+"\n")); err != nil {
					t.Fatalf("report completed replay for %q: %v", name, err)
				}
			}
		})
	}
}

func replayQuintTrace(t *testing.T, raw []byte, requiredActions []string) (*quintReplayDriver, error) {
	var driver *quintReplayDriver
	defer func() {
		if driver != nil && driver.child != nil {
			driver.child.stop()
		}
	}()
	err := quintconnect.Replay([][]byte{raw}, func() quintconnect.Driver {
		driver = &quintReplayDriver{ctx: t.Context(), dir: t.TempDir(), step: -1, requiredActions: requiredActions}
		return driver
	}, quintconnect.Config{
		StatePath: []string{"state"},
		Observe:   []string{"recorded", "toastCount"},
	})
	if err == nil {
		next := driver.step + 1
		if next < len(requiredActions) {
			err = fmt.Errorf("missing required action %q at step %d", requiredActions[next], next)
		}
	}
	return driver, err
}

func quintReplayOutcome(name string, driver *quintReplayDriver, err error) (*quintReplayFailure, error) {
	var model *quintconnect.MismatchError
	var native *quintNativeMismatch
	switch {
	case errors.As(err, &model):
		return &quintReplayFailure{Trace: name, Check: driver.action + "." + model.Field, Step: model.Step}, fmt.Errorf("%s: %w", driver.action, err)
	case errors.As(err, &native):
		return &quintReplayFailure{Trace: name, Check: driver.action + "." + native.field, Step: driver.step}, err
	default:
		return nil, err
	}
}

func appendQuintReplayFailure(path string, failure quintReplayFailure) error {
	raw, err := json.Marshal(failure)
	if err != nil {
		return err
	}
	return appendQuintReplayLine(path, append(raw, '\n'))
}

func appendQuintReplayLine(path string, line []byte) error {
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = file.Write(line)
	return errors.Join(err, file.Close())
}

type quintNativeMismatch struct {
	field    string
	actual   any
	expected any
}

func (m *quintNativeMismatch) Error() string {
	return fmt.Sprintf("%s = %v, want %v", m.field, m.actual, m.expected)
}

type quintReplayPhase string

const (
	quintReplayIdle   quintReplayPhase = "idle"
	quintReplayLocked quintReplayPhase = "locked"
	quintReplaySaved  quintReplayPhase = "saved"
	quintReplayShown  quintReplayPhase = "shown"
)

type quintReplayDriver struct {
	ctx             context.Context
	dir             string
	step            int
	action          string
	requiredActions []string
	active          int64
	used            [2]bool
	phase           quintReplayPhase
	child           *quintReplayChild
	toastCount      int64
}

func (d *quintReplayDriver) Step(action string, picks map[string]quintconnect.Value) error {
	d.step++
	d.action = action
	if len(d.requiredActions) > 0 {
		if d.step >= len(d.requiredActions) {
			return fmt.Errorf("unexpected fixture action %q after final required action", action)
		}
		if want := d.requiredActions[d.step]; action != want {
			return fmt.Errorf("fixture action %q, want %q", action, want)
		}
	}
	if err := d.apply(action, picks); err != nil {
		return fmt.Errorf("%s: %w", action, err)
	}
	return nil
}

func (d *quintReplayDriver) apply(action string, picks map[string]quintconnect.Value) error {
	if d.step == 0 {
		if action != "replayInit" || len(picks) != 0 {
			return fmt.Errorf("expected replayInit with no picks, got %s with %v", action, picks)
		}
		d.phase = quintReplayIdle
		return nil
	}
	pick, ok := picks["who"]
	if !ok || len(picks) != 1 {
		return fmt.Errorf("expected only the recorded who pick, got %v", picks)
	}
	who, err := pick.AsInt64()
	if err != nil || who < 0 || who >= int64(len(d.used)) {
		return fmt.Errorf("expected who to be 0 or 1, got %s", pick)
	}

	var before, after quintReplayPhase
	var run func() error
	switch action {
	case "acquire":
		before, after, run = quintReplayIdle, quintReplayLocked, d.acquire
	case "save":
		before, after, run = quintReplayLocked, quintReplaySaved, d.save
	case "saveFailed":
		before, after, run = quintReplayLocked, quintReplayIdle, d.saveFailed
	case "skipRecorded":
		before, after, run = quintReplayLocked, quintReplayIdle, d.skipRecorded
	case "showToast":
		before, after, run = quintReplaySaved, quintReplayShown, d.showToast
	case "release":
		before, after, run = quintReplayShown, quintReplayIdle, d.release
	case "crashAfterSave":
		before, after, run = quintReplaySaved, quintReplayIdle, d.crashAfterSave
	default:
		return fmt.Errorf("unsupported replay action %q", action)
	}
	if d.phase != before {
		return fmt.Errorf("expected invocation phase %s, got %s", before, d.phase)
	}
	if action == "acquire" {
		if d.used[who] {
			return fmt.Errorf("actor %d has already acquired", who)
		}
		d.active, d.used[who] = who, true
	} else if who != d.active {
		return fmt.Errorf("expected active actor %d, got %d", d.active, who)
	}
	if err := run(); err != nil {
		return err
	}
	d.phase = after
	return nil
}

func (d *quintReplayDriver) Observe() (map[string]quintconnect.Value, error) {
	recorded, err := d.recorded()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", d.action, err)
	}
	return map[string]quintconnect.Value{
		"recorded":   quintconnect.Bool(recorded),
		"toastCount": quintconnect.Int64(d.toastCount),
	}, nil
}

func (d *quintReplayDriver) recorded() (bool, error) {
	raw, err := os.ReadFile(stateFilePathIn(d.dir))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read persisted state: %w", err)
	}
	var state struct {
		FiveHour *struct {
			ResetsAt       int64  `json:"resetsAt"`
			NotifiedBucket string `json:"notifiedBucket"`
		} `json:"fiveHour"`
	}
	decodeErr := json.Unmarshal(raw, &state)
	if decodeErr != nil || state.FiveHour == nil || state.FiveHour.ResetsAt != quintReplayReset || state.FiveHour.NotifiedBucket != strconv.Itoa(quintReplayBucket) {
		actual := fmt.Sprintf("%q", raw)
		if decodeErr != nil {
			actual += fmt.Sprintf(" (%v)", decodeErr)
		}
		return false, &quintNativeMismatch{
			field:    "persistedState",
			actual:   actual,
			expected: fmt.Sprintf("fiveHour with resetsAt %d and notifiedBucket %q", quintReplayReset, strconv.Itoa(quintReplayBucket)),
		}
	}
	return true, nil
}

func (d *quintReplayDriver) acquire() error {
	// Probe the actual acquire/release pair, without transferring the lock to
	// the later native invocation or claiming to interleave native runs.
	release, ok := acquireLock(d.dir)
	if !ok {
		return &quintNativeMismatch{field: "acquireLock", actual: false, expected: true}
	}
	defer release()
	return d.checkLock(true)
}

func (d *quintReplayDriver) save() error {
	child, err := startQuintReplayChild(d.ctx, d.dir)
	if err != nil {
		return err
	}
	d.child = child
	paused, err := child.awaitCallback()
	if !paused && err == nil {
		// A clean run without a callback still has a persisted-state comparison
		// now. Only showToast can require a notification request.
		d.child = nil
	}
	return err
}

func (d *quintReplayDriver) showToast() error {
	if d.child == nil {
		return nil
	}
	if err := d.checkLock(true); err != nil {
		return err
	}
	count, err := d.child.show()
	d.toastCount += count
	return err
}

func (d *quintReplayDriver) crashAfterSave() error {
	if d.child == nil {
		return &quintNativeMismatch{field: "callbackPaused", actual: false, expected: true}
	}
	if err := d.checkLock(true); err != nil {
		return err
	}
	err := d.child.crash()
	d.child = nil
	if err != nil {
		return err
	}
	return d.checkLock(false)
}

func (d *quintReplayDriver) saveFailed() error {
	path := stateFilePathIn(d.dir)
	if err := os.Mkdir(path, 0o700); err != nil {
		return fmt.Errorf("block state save: %w", err)
	}
	blocker, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open original state blocker: %w", err)
	}
	// Stat the open handle to capture its identity even on Windows, then
	// close it so the handle cannot affect the native save attempt.
	before, statErr := blocker.Stat()
	if err := errors.Join(statErr, blocker.Close()); err != nil {
		return fmt.Errorf("read original state blocker identity: %w", err)
	}
	d.runCountingNotifications()
	after, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return &quintNativeMismatch{field: "stateBlocker", actual: "missing", expected: "original directory"}
	case err != nil:
		return fmt.Errorf("stat state blocker after save: %w", err)
	case !after.IsDir() || !os.SameFile(before, after):
		return &quintNativeMismatch{field: "stateBlocker", actual: "replaced", expected: "original directory"}
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("remove state blocker: %w", err)
	}
	return d.checkLock(false)
}

func (d *quintReplayDriver) skipRecorded() error {
	d.runCountingNotifications()
	return d.checkLock(false)
}

func (d *quintReplayDriver) runCountingNotifications() {
	runQuintReplay(d.dir, func(_, _ string) bool {
		d.toastCount++
		return true
	})
}

func runQuintReplay(dir string, notify ShowNotificationFn) {
	RunRateLimitCheckWithThresholdsIn(dir, quintReplayInput, quintReplayNow, []int{quintReplayBucket}, notify, "")
}

func (d *quintReplayDriver) release() error {
	if err := d.checkLock(false); err != nil {
		return err
	}
	if d.child == nil {
		return nil
	}
	err := d.child.finish()
	d.child = nil
	return err
}

func (d *quintReplayDriver) checkLock(wantHeld bool) error {
	lock, err := os.OpenFile(lockFilePathIn(d.dir), os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		return &quintNativeMismatch{field: "lockHeld", actual: "lock file missing", expected: wantHeld}
	}
	if err != nil {
		return fmt.Errorf("open replay lock: %w", err)
	}
	probeErr := fsutil.LockExclusive(lock, false)
	if err := lock.Close(); err != nil {
		return fmt.Errorf("close replay lock: %w", errors.Join(probeErr, err))
	}
	held := errors.Is(probeErr, fsutil.ErrLockBusy)
	if probeErr != nil && !held {
		return fmt.Errorf("probe replay lock: %w", probeErr)
	}
	if held != wantHeld {
		return &quintNativeMismatch{field: "lockHeld", actual: held, expected: wantHeld}
	}
	return nil
}
