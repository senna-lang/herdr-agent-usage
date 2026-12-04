package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func newPaneContextCodexDay(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	day := filepath.Join(home, "sessions", "2026", "07", "15")
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	return day
}

func writePaneContextCodexRollout(t *testing.T, day, id, cwd string, tokens int) string {
	t.Helper()
	path := filepath.Join(day, "rollout-2026-07-15T19-55-40-"+id+".jsonl")
	content := fmt.Sprintf("{\"type\":\"session_meta\",\"payload\":{\"id\":%q,\"session_id\":%q,\"cwd\":%q}}\n"+
		`{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":%d},"model_context_window":10000}}}`+"\n", id, id, cwd, tokens)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPaneContextAssociatesUsageByPID(t *testing.T) {
	day := newPaneContextCodexDay(t)
	first := writePaneContextCodexRollout(t, day, "019f656b-0657-78e2-b16f-9ed6b087283a", "/same/project", 2000)
	second := writePaneContextCodexRollout(t, day, "019f656b-0657-78e2-b16f-9ed6b087283b", "/same/project", 6000)
	calls := 0
	lookup := func(pids []int) map[int][]string {
		calls++
		if calls != 1 {
			t.Fatal("looked up foreground PIDs in more than one batch")
		}
		if !slices.Equal(pids, []int{19, 81, 23}) {
			t.Fatalf("looked up PIDs %v, want the unique supported foreground PIDs in input order", pids)
		}
		return map[int][]string{19: {second}, 23: {first}}
	}
	stdin := strings.NewReader(`[
		{"paneId":"window:2/pane:8","agent":"codex","pid":19},
		{"paneId":"window:2/pane:7","agent":"codex","pid":81},
		{"paneId":"window:2/pane:6","agent":"unknown","pid":42},
		{"paneId":"window:2/pane:5","agent":"cursor","pid":43},
		{"paneId":"window:2/pane:4","agent":"codex","pid":23},
		{"paneId":"window:2/pane:3","agent":"codex","pid":19},
		{"paneId":"window:2/pane:2","agent":"codex","pid":0}
	]`)
	var stdout, stderr bytes.Buffer
	if code := runPaneContext([]string{"--panes", "-"}, stdin, &stdout, &stderr, lookup); code != 0 {
		t.Fatalf("exit %d: %s", code, &stderr)
	}
	assertPaneContextJSON(t, &stdout, `{"version":1,"panes":[{"paneId":"window:2/pane:8","context":"⛁ 60% (6.0k)"},{"paneId":"window:2/pane:4","context":"⛁ 20% (2.0k)"},{"paneId":"window:2/pane:3","context":"⛁ 60% (6.0k)"}]}`)
}

func TestPaneContextSkipsDiscoveryWithoutSupportedPanes(t *testing.T) {
	for _, raw := range []string{
		`[]`,
		`[{"paneId":"unknown-pane","agent":"unknown","pid":101},{"paneId":"unsupported-pane","agent":"cursor","pid":102},{"paneId":"no-pid","agent":"codex","pid":-1}]`,
	} {
		var stdout, stderr bytes.Buffer
		lookup := func([]int) map[int][]string {
			t.Fatal("unexpected PID discovery")
			return nil
		}
		if code := runPaneContext([]string{"--panes", raw}, nil, &stdout, &stderr, lookup); code != 0 {
			t.Fatalf("exit %d: %s", code, &stderr)
		}
		assertPaneContextJSON(t, &stdout, `{"version":1,"panes":[]}`)
	}
}

func assertPaneContextJSON(t *testing.T, stdout *bytes.Buffer, wantJSON string) {
	t.Helper()
	var got, want any
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("invalid output %q: %v", stdout, err)
	}
	if err := json.Unmarshal([]byte(wantJSON), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("stdout = %s, want %s", stdout, wantJSON)
	}
}

func TestPaneContextRejectsBrokenBatch(t *testing.T) {
	for name, args := range map[string][]string{
		"absent":       nil,
		"no value":     {"--panes"},
		"null":         {"--panes", "null"},
		"object":       {"--panes", `{}`},
		"malformed":    {"--panes", `[{`},
		"trailing":     {"--panes", `[][]`},
		"missing ID":   {"--panes", `[{"agent":"codex","pid":7}]`},
		"null entry":   {"--panes", `[null]`},
		"duplicate ID": {"--panes", `[{"paneId":"x","agent":"codex","pid":7},{"paneId":"x","agent":"unknown","pid":8}]`},
	} {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			lookup := func([]int) map[int][]string {
				t.Fatal("PID discovery occurred on malformed input")
				return nil
			}
			if code := runPaneContext(args, nil, &stdout, &stderr, lookup); code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "--panes") {
				t.Fatalf("exit=%d stdout=%q stderr=%q", code, &stdout, &stderr)
			}
		})
	}
}

type paneContextClosedWriter struct{}

func (paneContextClosedWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestPaneContextReportsWriteFailure(t *testing.T) {
	var stderr bytes.Buffer
	code := runPaneContext([]string{"--panes", "[]"}, nil, paneContextClosedWriter{}, &stderr, nil)
	if code != 1 || !strings.Contains(stderr.String(), "closed pipe") {
		t.Fatalf("exit=%d stderr=%q", code, &stderr)
	}
}

func TestOpenTranscriptLsofMachineFields(t *testing.T) {
	out := "\np19\x00\n" +
		"f2\x00aw\x00tREG\x00n/tmp/errors.log\x00\n" +
		"f3\x00au\x00tREG\x00n/tmp/has space.jsonl\x00\n" +
		"f4\x00aw\x00tREG\x00n/tmp/has space.jsonl\x00\n" +
		"f5\x00ar\x00tREG\x00n/tmp/readonly.jsonl\x00\n" +
		"f6\x00aw\x00tFIFO\x00n/tmp/pipe.jsonl\x00\n" +
		"fcwd\x00aw\x00tREG\x00n/tmp/not-a-descriptor.jsonl\x00\n" +
		"f7\x00aw\x00tREG\x00nrelative.jsonl\x00\n" +
		"f8\x00aw\x00tREG\x00\n" +
		"f9\x00tREG\x00n/tmp/missing-access.jsonl\x00\n" +
		"p23\x00\n" +
		"f1\x00aw\x00tREG\x00n/tmp/has\nnewline.jsonl\x00\n" +
		"p-7\x00\n" +
		"f4\x00aw\x00tREG\x00n/tmp/invalid-pid.jsonl\x00\n" +
		"p37\x00\n" +
		"f1\x00aw\x00tREG\x00n/tmp/truncated.jsonl"
	want := map[int][]string{19: {"/tmp/errors.log", "/tmp/has space.jsonl"}, 23: {"/tmp/has\nnewline.jsonl"}}
	if got := parseLsofOpenTranscripts([]byte(out)); !reflect.DeepEqual(got, want) {
		t.Fatalf("parsed paths = %v, want %v", got, want)
	}
}
