package limits

import (
	"modernc.org/sqlite"
	"sync/atomic"
	"testing"
	"time"
)

func TestReview187TransientPartRead(t *testing.T) {
	isolateOpenCodeGoLocal(t)
	f := newOpenCodeGoFixture(t, openCodeGoSchema, "transient")
	now := utcMs(2026, time.July, 15, 12, 0, 0, 0)
	id := f.goCost(now-60000, nil)
	f.part(id, "step-finish", now-60000, 6, nil)
	var deny atomic.Bool
	deny.Store(true)
	dsn := "file:" + f.path + "?mode=ro"
	sqlite.RegisterConnectionHook(func(c sqlite.ExecQuerierContext, path string) error {
		if path != dsn || !deny.Load() {
			return nil
		}
		return c.(sqlite.AuthorizerRegisterer).RegisterAuthorizer(func(a sqlite.AuthorizerActionCode, table, _, _, _ string) sqlite.AuthorizerReturnCode {
			if a == sqlite.AuthRead && table == "part" {
				return sqlite.AuthorizerDeny
			}
			return sqlite.AuthorizerOK
		})
	})
	got := CollectOpenCodeLimits(now, f.path)
	if got.Note == nil {
		t.Fatal("expected a fallback or DB read error")
	}
	t.Logf("first poll: %s", *got.Note)
	deny.Store(false)
	got = CollectOpenCodeLimits(now+1000, f.path)
	if got.Window(SlotPrimary) == nil || got.Window(SlotPrimary).UsedPercentage != 50 {
		t.Fatalf("after recovery: primary=%+v, note=%v; want 50%%", got.Window(SlotPrimary), got.Note)
	}
	t.Logf("recovered at %.1f%%", got.Window(SlotPrimary).UsedPercentage)
}
