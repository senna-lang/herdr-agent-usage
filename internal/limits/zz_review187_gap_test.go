package limits

import "testing"

func TestReview187FirstCostAfterGap(t *testing.T) {
	isolateOpenCodeGoLocal(t)
	f := newOpenCodeGoFixture(t, openCodeGoSchema, "f")
	f.message("user", "opencode-go", utcMs(2026, 1, 5, 0, 0, 0, 0), nil)

	assertMatchesLegacy(t, f.path, utcMs(2026, 5, 1, 0, 0, 0, 0))
	f.goCost(utcMs(2026, 5, 17, 6, 0, 0, 0), 1)
	touchOpenCodeDB(t, f.path)
	got := assertMatchesLegacy(t, f.path, utcMs(2026, 8, 20, 0, 0, 0, 0))
	if got.Window(SlotTertiary) == nil || got.Window(SlotTertiary).ResetsAt == nil ||
		*got.Window(SlotTertiary).ResetsAt != utcMs(2026, 9, 17, 6, 0, 0, 0)/1000 {
		t.Fatalf("month must stay anchored at the 17th 06:00, got %+v", got.Window(SlotTertiary))
	}
}
