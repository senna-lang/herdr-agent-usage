package updatecheck

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

var quintUpdateEpoch = time.Unix(1_700_000_000, 0).UTC()

func TestQuintUpdateCheckKitReplay(t *testing.T) {
	dir, ok := os.LookupEnv("QUINT_MBT_KIT_TRACES")
	if !ok {
		t.Skip("QUINT_MBT_KIT_TRACES is not set")
	}
	if dir == "" {
		t.Fatal("QUINT_MBT_KIT_TRACES is empty")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read replay corpus %q: %v", dir, err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatalf("locate replay test executable: %v", err)
	}
	failures := os.Getenv("QUINT_MBT_KIT_FAILURES")
	completed := os.Getenv("QUINT_MBT_KIT_COMPLETED")
	count := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".itf.json") {
			continue
		}
		count++
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatalf("read trace: %v", err)
			}
			steps, ids, err := decodeQuintUpdateTrace(raw)
			if err != nil {
				t.Fatalf("harness: decode trace: %v", err)
			}
			if err := replayQuintUpdateTrace(t, binary, t.TempDir(), steps, ids); err != nil {
				var mismatch *quintUpdateMismatch
				if failures != "" && errors.As(err, &mismatch) {
					mismatch.Trace = name
					line, reportErr := json.Marshal(mismatch)
					if reportErr == nil {
						reportErr = appendQuintUpdateLine(failures, append(line, '\n'))
					}
					if reportErr != nil {
						t.Errorf("report replay mismatch: %v", reportErr)
					}
				}
				t.Fatal(err)
			}
			if completed != "" {
				if err := appendQuintUpdateLine(completed, []byte(name+"\n")); err != nil {
					t.Fatalf("report completed replay: %v", err)
				}
			}
		})
	}
	if count == 0 {
		t.Fatalf("replay corpus %q has no *.itf.json traces", dir)
	}
}

func appendQuintUpdateLine(path string, line []byte) error {
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = file.Write(line)
	return errors.Join(err, file.Close())
}

type quintUpdateMismatch struct {
	Trace  string `json:"trace"`
	Check  string `json:"check"`
	Step   int    `json:"step"`
	detail string
}

func (m *quintUpdateMismatch) Error() string {
	return fmt.Sprintf("step %d %s: %s", m.Step, m.Check, m.detail)
}

type quintUpdateStep struct {
	action              string
	pick                int64
	lastSuccessfulStart time.Time
	calls               map[int64]quintUpdateExpectedCall
}

type quintUpdateExpectedCall struct {
	fetchStarted, active bool
	result               quintUpdateResult
}

type quintUpdateObservedCall struct {
	fetchStarted bool
	child        *quintUpdateChild
	result       quintUpdateResult
}

type quintUpdateBigInt struct {
	Text string `json:"#bigint"`
}

func (v quintUpdateBigInt) int64() (int64, error) {
	return strconv.ParseInt(v.Text, 10, 64)
}

type quintUpdateITFStep struct {
	Action string                     `json:"mbt::actionTaken"`
	Picks  map[string]json.RawMessage `json:"mbt::nondetPicks"`
	State  struct {
		Time                quintUpdateBigInt `json:"time"`
		LastSuccessfulStart quintUpdateBigInt `json:"lastSuccessfulStart"`
		Calls               struct {
			Entries [][]json.RawMessage `json:"#map"`
		} `json:"calls"`
	} `json:"state"`
}

func decodeQuintUpdateTrace(raw []byte) ([]quintUpdateStep, []int64, error) {
	var trace struct {
		States []quintUpdateITFStep `json:"states"`
	}
	if err := json.Unmarshal(raw, &trace); err != nil {
		return nil, nil, err
	}
	if len(trace.States) == 0 {
		return nil, nil, errors.New("trace has no states")
	}
	steps := make([]quintUpdateStep, len(trace.States))
	var ids []int64
	var elapsed int64
	for i, state := range trace.States {
		step, err := state.decode(i, elapsed)
		if err != nil {
			return nil, nil, fmt.Errorf("step %d %q: %w", i, state.Action, err)
		}
		if i == 0 {
			ids = slices.Sorted(maps.Keys(step.calls))
		} else {
			if len(step.calls) != len(ids) {
				return nil, nil, fmt.Errorf("step %d: call IDs changed", i)
			}
			for _, id := range ids {
				if _, ok := step.calls[id]; !ok {
					return nil, nil, fmt.Errorf("step %d: missing call ID %d", i, id)
				}
			}
		}
		if step.action == "advanceTime" {
			elapsed = step.pick
		}
		steps[i] = step
	}
	return steps, ids, nil
}

func (s quintUpdateITFStep) decode(index int, elapsed int64) (quintUpdateStep, error) {
	step := quintUpdateStep{action: s.Action}
	if (index == 0) != (s.Action == "replayInit") {
		return step, errors.New("expected replayInit only at step zero")
	}
	var pick string
	switch s.Action {
	case "replayInit":
	case "advanceTime":
		pick = "t"
	case "submit", "succeed", "failFetch", "crash":
		pick = "id"
	default:
		return step, errors.New("unknown action")
	}
	if pick != "" {
		var chosen struct {
			Tag   string            `json:"tag"`
			Value quintUpdateBigInt `json:"value"`
		}
		if err := json.Unmarshal(s.Picks[pick], &chosen); err != nil {
			return step, fmt.Errorf("read pick %s: %w", pick, err)
		}
		value, err := chosen.Value.int64()
		if chosen.Tag != "Some" || err != nil {
			return step, fmt.Errorf("pick %s must be Some(int64)", pick)
		}
		step.pick = value
	}
	if s.Action == "advanceTime" {
		if step.pick <= elapsed || step.pick > math.MaxInt64/int64(time.Second) {
			return step, fmt.Errorf("invalid clock advance from %d to %d", elapsed, step.pick)
		}
		elapsed = step.pick
	}
	clock, err := s.State.Time.int64()
	if err != nil || clock != elapsed {
		return step, fmt.Errorf("state time %q does not match input clock %d", s.State.Time.Text, elapsed)
	}
	last, err := s.State.LastSuccessfulStart.int64()
	if err != nil || last < -1 || last > elapsed {
		return step, fmt.Errorf("invalid lastSuccessfulStart %q", s.State.LastSuccessfulStart.Text)
	}
	if last != -1 {
		step.lastSuccessfulStart = quintUpdateEpoch.Add(time.Duration(last) * time.Second)
	}
	if len(s.State.Calls.Entries) == 0 {
		return step, errors.New("missing call map entries")
	}
	step.calls = make(map[int64]quintUpdateExpectedCall, len(s.State.Calls.Entries))
	for _, pair := range s.State.Calls.Entries {
		if len(pair) != 2 {
			return step, errors.New("invalid ITF call map entry")
		}
		var idValue quintUpdateBigInt
		if err := json.Unmarshal(pair[0], &idValue); err != nil {
			return step, fmt.Errorf("read call ID: %w", err)
		}
		id, err := idValue.int64()
		if err != nil {
			return step, fmt.Errorf("parse call ID: %w", err)
		}
		if _, ok := step.calls[id]; ok {
			return step, fmt.Errorf("duplicate call ID %d", id)
		}
		call, err := decodeQuintUpdateCall(pair[1])
		if err != nil {
			return step, fmt.Errorf("call %d: %w", id, err)
		}
		step.calls[id] = call
	}
	if pick == "id" {
		if _, ok := step.calls[step.pick]; !ok {
			return step, fmt.Errorf("pick refers to missing call %d", step.pick)
		}
	}
	return step, nil
}

func decodeQuintUpdateCall(raw []byte) (quintUpdateExpectedCall, error) {
	type variant struct {
		Tag string `json:"tag"`
	}
	var call struct {
		Phase   variant `json:"phase"`
		Outcome variant `json:"outcome"`
	}
	if err := json.Unmarshal(raw, &call); err != nil {
		return quintUpdateExpectedCall{}, err
	}
	switch call.Phase.Tag + "/" + call.Outcome.Tag {
	case "Idle/Pending":
		return quintUpdateExpectedCall{}, nil
	case "Fetching/Pending":
		return quintUpdateExpectedCall{fetchStarted: true, active: true}, nil
	case "Crashed/Pending":
		return quintUpdateExpectedCall{fetchStarted: true}, nil
	case "Finished/Skipped":
		return quintUpdateExpectedCall{result: quintUpdateResult{returned: true}}, nil
	case "Finished/Success", "Finished/Failed":
		return quintUpdateExpectedCall{fetchStarted: true, result: quintUpdateResult{returned: true, checked: true, errored: call.Outcome.Tag == "Failed"}}, nil
	default:
		return quintUpdateExpectedCall{}, fmt.Errorf("invalid phase/outcome %q/%q", call.Phase.Tag, call.Outcome.Tag)
	}
}

func replayQuintUpdateTrace(t *testing.T, binary, dir string, steps []quintUpdateStep, ids []int64) (replayErr error) {
	observed := make(map[int64]quintUpdateObservedCall, len(ids))
	defer func() {
		var cleanupErr error
		for _, id := range ids {
			if child := observed[id].child; child != nil {
				if err := child.kill(); err != nil {
					cleanupErr = errors.Join(cleanupErr, fmt.Errorf("call %d: %w", id, err))
				}
			}
		}
		if cleanupErr != nil {
			replayErr = fmt.Errorf("harness: clean up live calls: %w (replay result: %v)", cleanupErr, replayErr)
		}
	}()
	now := quintUpdateEpoch
	for i, step := range steps {
		id := step.pick
		var err error
		switch step.action {
		case "advanceTime":
			now = quintUpdateEpoch.Add(time.Duration(step.pick) * time.Second)
		case "submit":
			if _, exists := observed[id]; exists {
				err = fmt.Errorf("duplicate submit of call %d", id)
				break
			}
			var child *quintUpdateChild
			child, err = startQuintUpdateChild(t.Context(), binary, dir, now)
			if err != nil {
				break
			}
			var result quintUpdateResult
			result, err = child.receive(true)
			if err == nil {
				if result.returned {
					observed[id] = quintUpdateObservedCall{result: result}
				} else {
					observed[id] = quintUpdateObservedCall{fetchStarted: true, child: child}
				}
			}
		case "succeed", "failFetch", "crash":
			call := observed[id]
			if call.child == nil {
				err = fmt.Errorf("call %d is not in FetchLatest", id)
				break
			}
			if step.action == "crash" {
				err = call.child.kill()
			} else {
				instruction := byte(quintUpdateSucceed)
				if step.action == "failFetch" {
					instruction = quintUpdateFailFetch
				}
				call.result, err = call.child.finish(instruction)
			}
			call.child = nil
			observed[id] = call
		}
		if err != nil {
			return fmt.Errorf("harness: step %d %s: %w", i, step.action, err)
		}
		if err := step.compare(i, dir, ids, observed); err != nil {
			return err
		}
	}
	return nil
}

func (s quintUpdateStep) compare(index int, dir string, ids []int64, observed map[int64]quintUpdateObservedCall) error {
	for _, id := range ids {
		want, got := s.calls[id], observed[id]
		for _, check := range [...]struct {
			field          string
			want, observed bool
		}{
			{"fetchStarted", want.fetchStarted, got.fetchStarted},
			{"active", want.active, got.child != nil},
			{"returned", want.result.returned, got.result.returned},
			{"checked", want.result.checked, got.result.checked},
			{"error", want.result.errored, got.result.errored},
		} {
			if check.want != check.observed {
				return &quintUpdateMismatch{Step: index, Check: s.action + "." + check.field,
					detail: fmt.Sprintf("call %d: expected %t, observed %t", id, check.want, check.observed)}
			}
		}
	}

	var persisted State
	raw, err := os.ReadFile(statePath(dir))
	switch {
	case err == nil:
		if err := json.Unmarshal(raw, &persisted); err != nil {
			return &quintUpdateMismatch{Step: index, Check: s.action + ".lastSuccessfulStart",
				detail: fmt.Sprintf("expected %v, observed invalid persisted state: %v", s.lastSuccessfulStart, err)}
		}
	case errors.Is(err, os.ErrNotExist):
		// No successful start has been persisted yet.
	default:
		return fmt.Errorf("harness: step %d %s: read persisted state: %w", index, s.action, err)
	}
	if !persisted.LastCheckedAt.Equal(s.lastSuccessfulStart) {
		return &quintUpdateMismatch{Step: index, Check: s.action + ".lastSuccessfulStart",
			detail: fmt.Sprintf("expected %v, observed %v", s.lastSuccessfulStart, persisted.LastCheckedAt)}
	}
	return nil
}
