/**
 * Rules for the persisted opencode-go state: the scan bound and the anchor.
 */
package limits

import (
	"testing"
	"time"
)

// The bounded scan is only exact while every window starts after its bound.
// Walk anchors on every day of the month (end-of-month clamping, leap
// February) and polls every six hours for two years, and check each window
// start the estimate uses.
func TestOpenCodeGoScanSinceMs_PrecedesEveryWindow(t *testing.T) {
	anchors := []*int64{nil}
	for day := 1; day <= 31; day++ {
		for _, clock := range []time.Duration{0, 23*time.Hour + 59*time.Minute + 59*time.Second + 999*time.Millisecond} {
			ms := time.Date(2025, time.January, day, 0, 0, 0, 0, time.UTC).Add(clock).UnixMilli()
			anchors = append(anchors, &ms)
		}
	}
	first := time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)
	last := time.Date(2029, time.January, 1, 0, 0, 0, 0, time.UTC)
	for now := first; now.Before(last); now = now.Add(6*time.Hour + 17*time.Minute) {
		nowMs := now.UnixMilli()
		// The margin is for costs dated after their message row; the
		// windows themselves must fit before it.
		bound := openCodeGoScanSinceMs(nowMs) + openCodeGoScanMarginMs
		if start := nowMs - fiveHourMs; start < bound {
			t.Fatalf("now %s: 5h window starts before the scan bound", now)
		}
		if start := StartOfUTCWeekMs(nowMs); start < bound {
			t.Fatalf("now %s: week starts before the scan bound", now)
		}
		for _, anchor := range anchors {
			if start, _ := MonthBoundsMs(nowMs, anchor); start < bound {
				t.Fatalf("now %s, anchor %v: month starts %s, before the scan bound",
					now, anchor, time.UnixMilli(start).UTC())
			}
		}
	}
}

func TestOpenCodeGoAnchor_WithEarliestOf(t *testing.T) {
	cost := func(id string, createdMs int64) openCodeGoCost {
		return openCodeGoCost{MessageID: id, Event: CostEvent{CreatedMs: createdMs, CostUSD: 1, ProviderID: "opencode-go"}}
	}
	at := func(ms int64) *int64 { return &ms }
	cases := []struct {
		name      string
		anchor    openCodeGoAnchor
		costs     []openCodeGoCost
		wantMs    *int64
		wantID    string
		wantMoved bool
	}{
		{"none yet, nothing found", openCodeGoAnchor{}, nil, nil, "", false},
		{"none yet, earliest wins", openCodeGoAnchor{},
			[]openCodeGoCost{cost("b", 20), cost("a", 10), cost("c", 30)}, at(10), "a", true},
		{"equal times keep the first message", openCodeGoAnchor{},
			[]openCodeGoCost{cost("a", 10), cost("b", 10)}, at(10), "a", true},
		{"later costs leave it", openCodeGoAnchor{CreatedMs: at(10), MessageID: "a"},
			[]openCodeGoCost{cost("b", 10), cost("c", 11)}, at(10), "a", false},
		{"an earlier cost moves it", openCodeGoAnchor{CreatedMs: at(10), MessageID: "a"},
			[]openCodeGoCost{cost("b", 9)}, at(9), "b", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.anchor.DBIdentity = "msg_first"
			got, moved := tc.anchor.withEarliestOf(tc.costs)
			if moved != tc.wantMoved {
				t.Fatalf("moved = %v, want %v", moved, tc.wantMoved)
			}
			if (got.CreatedMs == nil) != (tc.wantMs == nil) || (got.CreatedMs != nil && *got.CreatedMs != *tc.wantMs) {
				t.Fatalf("CreatedMs = %v, want %v", got.CreatedMs, tc.wantMs)
			}
			if got.MessageID != tc.wantID || got.DBIdentity != "msg_first" {
				t.Fatalf("anchor = %+v, want message %q on msg_first", got, tc.wantID)
			}
		})
	}
}
