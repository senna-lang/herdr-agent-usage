package limits

import (
	"sync/atomic"
	"testing"
	"time"

	"modernc.org/sqlite"
)

func TestReview187IdleDatabase(t *testing.T) {
	isolateOpenCodeGoLocal(t)
	fixture := newOpenCodeGoFixture(t, openCodeGoSchema, "review187idle")
	nowMs := utcMs(2026, time.July, 15, 12, 0, 0, 0)
	for i, provider := range []string{"deepseek", "anthropic", "openai"} {
		createdMs := nowMs - (time.Duration(i+1) * 24 * time.Hour).Milliseconds()
		id := fixture.message("assistant", provider, createdMs, nil)
		partMs := createdMs + time.Second.Milliseconds()
		fixture.part(id, "step-finish", partMs, 0.01, &partMs)
	}
	if err := fixture.db.Close(); err != nil {
		t.Fatalf("close fixture writer: %v", err)
	}

	// The driver hook cannot be removed. Ignore all other DSNs, including
	// the fixture writer and any SQLite access for web or borrowed usage.
	dsn := "file:" + fixture.path + "?mode=ro"
	var opens atomic.Int64
	sqlite.RegisterConnectionHook(func(_ sqlite.ExecQuerierContext, openedDSN string) error {
		if openedDSN == dsn {
			opens.Add(1)
		}
		return nil
	})

	const wantNote = "no opencode-go assistant costs in local db"
	poll := func(label string, atMs, wantOpens int64) {
		t.Helper()
		before := opens.Load()
		got := CollectOpenCodeLimits(atMs, fixture.path)
		if opened := opens.Load() - before; opened != wantOpens {
			t.Errorf("%s: SQLite opens = %d, want %d", label, opened, wantOpens)
		} else {
			t.Logf("%s: SQLite opens = %d", label, opened)
		}
		if got.Source != fixture.path {
			t.Errorf("%s: source = %q, want %q", label, got.Source, fixture.path)
		}
		if got.Note == nil {
			t.Errorf("%s: missing note, want %q", label, wantNote)
		} else if *got.Note != wantNote {
			t.Errorf("%s: note = %q, want %q", label, *got.Note, wantNote)
		}
	}

	poll("warm-up", nowMs, 1)
	idleIntervalMs := (2 * time.Minute).Milliseconds()
	poll("idle poll 1", nowMs+idleIntervalMs, 0)
	poll("idle poll 2", nowMs+2*idleIntervalMs, 0)
}
