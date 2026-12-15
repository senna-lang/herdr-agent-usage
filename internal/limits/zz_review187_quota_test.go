package limits

import (
	"testing"
	"time"
)

func TestReview187CorrectEstimate(t *testing.T) {
	at := func(month time.Month, day, hour int) int64 {
		return utcMs(2026, month, day, hour, 0, 0, 0)
	}
	warm := at(time.July, 15, 12)
	poll := at(time.July, 15, 14)
	check := func(t *testing.T, phase string, w *LimitWindow, wantPercent float64, wantResetMs int64) {
		t.Helper()
		wantReset := time.UnixMilli(wantResetMs).UTC()
		if w == nil || w.ResetsAt == nil {
			t.Fatalf("%s: got window %+v without reset; want %.1f%%, reset %s", phase, w, wantPercent, wantReset.Format(time.RFC3339))
		}
		gotReset := time.Unix(*w.ResetsAt, 0).UTC()
		t.Logf("%s: got %.1f%%, reset %s; want %.1f%%, reset %s", phase, w.UsedPercentage, gotReset.Format(time.RFC3339), wantPercent, wantReset.Format(time.RFC3339))
		if w.UsedPercentage != wantPercent || !gotReset.Equal(wantReset) {
			t.Fatalf("%s: incorrect local quota estimate", phase)
		}
	}

	t.Run("late_step", func(t *testing.T) {
		isolateOpenCodeGoLocal(t)
		f := newOpenCodeGoFixture(t, openCodeGoSchema, "late_step")
		f.goCost(at(time.April, 1, 0), 1)
		messageID := f.goCost(at(time.June, 12, 0), nil)
		check(t, "warm 5h", CollectOpenCodeLimits(warm, f.path).Window(SlotPrimary), 0, at(time.July, 15, 17))

		f.part(messageID, "step-finish", at(time.July, 15, 13), 6, nil)
		touchOpenCodeDB(t, f.path)
		check(t, "after late step 5h", CollectOpenCodeLimits(poll, f.path).Window(SlotPrimary), 50, at(time.July, 15, 18))
	})

	t.Run("history_import", func(t *testing.T) {
		isolateOpenCodeGoLocal(t)
		f := newOpenCodeGoFixture(t, openCodeGoSchema, "history_import")
		f.goCost(at(time.May, 10, 0), 1)
		f.goCost(at(time.July, 12, 0), 6)
		check(t, "warm month", CollectOpenCodeLimits(warm, f.path).Window(SlotTertiary), 10, at(time.August, 10, 0))

		f.goCost(at(time.March, 20, 0), 1)
		touchOpenCodeDB(t, f.path)
		check(t, "after history import month", CollectOpenCodeLimits(poll, f.path).Window(SlotTertiary), 10, at(time.July, 20, 0))
	})

	t.Run("edited_anchor", func(t *testing.T) {
		isolateOpenCodeGoLocal(t)
		f := newOpenCodeGoFixture(t, openCodeGoSchema, "edited_anchor")
		f.goCost(at(time.April, 1, 0), nil)
		anchor := at(time.May, 10, 0)
		messageID := f.goCost(anchor, nil)
		f.part(messageID, "step-finish", anchor, 1, nil)
		f.goCost(at(time.June, 20, 0), 1)
		f.goCost(at(time.July, 12, 0), 6)
		check(t, "warm month", CollectOpenCodeLimits(warm, f.path).Window(SlotTertiary), 10, at(time.August, 10, 0))

		result, err := f.db.Exec(`DELETE FROM part WHERE message_id = ?`, messageID)
		if err != nil {
			t.Fatalf("delete anchor part: %v", err)
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			t.Fatalf("deleted %d anchor parts, err=%v; want one", n, err)
		}
		touchOpenCodeDB(t, f.path)
		check(t, "after anchor part deletion month", CollectOpenCodeLimits(poll, f.path).Window(SlotTertiary), 11.7, at(time.July, 20, 0))
	})
}
