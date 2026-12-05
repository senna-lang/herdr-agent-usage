/**
 * Tests for the Antigravity statusLine command behaviour.
 */
package antigravity

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRunStatusLineIn_RecordsAndRenders(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	text, err := RunStatusLineIn(dir, []byte(capturedPayload), "w1:p1", now, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if text == "" {
		t.Fatal("rendered no status line text")
	}
	snap, err := ReadSnapshot(dir, "11111111-2222-3333-4444-555555555555")
	if err != nil {
		t.Fatalf("snapshot not recorded: %v", err)
	}
	if snap.ContextTokens != 18558 || snap.PaneID != "w1:p1" {
		t.Fatalf("recorded %+v", snap)
	}
	if snap.PlanTier != "Antigravity Starter Quota" {
		t.Fatalf("plan tier not recorded: %+v", snap)
	}
}

func TestRunStatusLineIn_QuotaDisabledReplacesOnlyContext(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	text, err := RunStatusLineIn(dir, []byte(capturedPayload), "w1:p1", now, true)
	if err != nil {
		t.Fatal(err)
	}
	gotText, err := RunStatusLineIn(dir, []byte(capturedPayload), "w1:p1", now+1, false)
	if err != nil {
		t.Fatal(err)
	}
	if gotText != text || gotText == "" {
		t.Fatalf("disabled quota changed context line from %q to %q", text, gotText)
	}
	snap, err := ReadSnapshot(dir, "11111111-2222-3333-4444-555555555555")
	if err != nil {
		t.Fatal(err)
	}
	if snap.ContextTokens != 18558 || snap.UpdatedAtMs != now+1 || snap.PlanTier != "" || len(snap.Quota) != 0 {
		t.Fatalf("want fresh context without quota: %+v", snap)
	}
}

// The central guarantee: an unusable update must leave the last good snapshot
// exactly as it was, rather than blanking or truncating it.
func TestRunStatusLineIn_BadPayloadPreservesLastGoodSnapshot(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	if _, err := RunStatusLineIn(dir, []byte(capturedPayload), "w1:p1", now, true); err != nil {
		t.Fatalf("seed: %v", err)
	}
	// Compare encoded bytes: Snapshot holds pointer/map fields, so struct
	// equality would compare identity rather than the recorded values.
	before, err := os.ReadFile(filepath.Join(dir, "11111111-2222-3333-4444-555555555555.json"))
	if err != nil {
		t.Fatalf("seed read: %v", err)
	}

	for _, payload := range []string{
		"",
		"   ",
		"garbage",
		`{"conversation_id":"11111111-2222-3333-4444-555555555555","context_window":{`,
		`{"context_window":{"total_input_tokens":123}}`,
		`{"conversation_id":"11111111-2222-3333-4444-555555555555"}`,
	} {
		if _, err := RunStatusLineIn(dir, []byte(payload), "w1:p1", now+1, true); err == nil {
			t.Fatalf("payload %q: expected an error", payload)
		}
		after, err := os.ReadFile(filepath.Join(dir, "11111111-2222-3333-4444-555555555555.json"))
		if err != nil {
			t.Fatalf("payload %q: snapshot became unreadable: %v", payload, err)
		}
		if string(after) != string(before) {
			t.Fatalf("payload %q: snapshot changed from %s to %s", payload, before, after)
		}
	}
}

func TestRunStatusLineIn_PrunesStaleSnapshots(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	stale := Snapshot{SessionID: "old", PaneID: "w1:p1", ContextTokens: 1, UpdatedAtMs: now - SnapshotFreshnessMs - 1}
	recent := Snapshot{SessionID: "recent", PaneID: "w1:p1", ContextTokens: 2, UpdatedAtMs: now - 1000}
	for _, snap := range []Snapshot{stale, recent} {
		if err := WriteSnapshot(dir, snap); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	if _, err := RunStatusLineIn(dir, []byte(capturedPayload), "w1:p1", now, true); err != nil {
		t.Fatalf("run: %v", err)
	}
	if _, err := ReadSnapshot(dir, "old"); err == nil {
		t.Error("stale snapshot was not pruned")
	}
	if _, err := ReadSnapshot(dir, "recent"); err != nil {
		t.Errorf("still-resolvable snapshot was pruned: %v", err)
	}
}

// Antigravity renders stdout as the status line, so the text must describe
// the same usage the herdr $context row does.
func TestStatusLineText_UsesSharedContextFormatting(t *testing.T) {
	text := statusLineText(Snapshot{Model: "Gemini 3.8 Flash (High)", ContextTokens: 18558, WindowTokens: windowOf(1048576)})
	if text != "Gemini 3.8 Flash (High)  ⛁ 2% (19k)" {
		t.Fatalf("got %q", text)
	}
	// Without a model label the line is the context text alone.
	if got := statusLineText(Snapshot{ContextTokens: 900}); got != "⛁ 900" {
		t.Fatalf("got %q", got)
	}
}
