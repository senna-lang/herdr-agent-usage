/**
 * Rules for the persisted opencode-go state: the scan bound, the anchor, and
 * when a stored read may answer instead of the database.
 */
package limits

import (
	"reflect"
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

func TestOpenCodeGoScanReusable(t *testing.T) {
	readAt := utcMs(2026, 7, 15, 12, 0, 0, 0)
	stored := openCodeDBFingerprint{DBSize: 4096, DBModNs: 1, WALSize: 8192, WALModNs: 2}
	walWritten := stored
	walWritten.WALSize, walWritten.WALModNs = 12288, 3
	scan := func(mutate func(*openCodeGoScan)) *openCodeGoScan {
		s := openCodeGoScan{Fingerprint: stored, ReadAtMs: readAt, SinceMs: openCodeGoScanSinceMs(readAt)}
		if mutate != nil {
			mutate(&s)
		}
		return &s
	}
	cases := []struct {
		name    string
		scan    *openCodeGoScan
		current openCodeDBFingerprint
		nowMs   int64
		want    bool
	}{
		{"nothing stored", nil, stored, readAt, false},
		{"empty record", &openCodeGoScan{}, stored, readAt, false},
		{"unchanged, weeks later", scan(nil), stored, readAt + 40*24*3_600_000, true},
		{"changed, just inside the interval", scan(nil), walWritten, readAt + openCodeGoRereadIntervalMs - 1, true},
		{"changed, interval over", scan(nil), walWritten, readAt + openCodeGoRereadIntervalMs, false},
		{"clock went back", scan(nil), stored, readAt - 1, false},
		{"stored with a narrower bound", scan(func(s *openCodeGoScan) { s.SinceMs++ }), stored, readAt, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := openCodeGoScanReusable(tc.scan, tc.current, tc.nowMs); got != tc.want {
				t.Fatalf("reusable = %v, want %v", got, tc.want)
			}
		})
	}
}

// A stored read keeps every cost a later window can need and nothing older.
func TestNewOpenCodeGoScan_KeepsCostsFromTheScanBound(t *testing.T) {
	nowMs := utcMs(2026, 7, 15, 12, 0, 0, 0)
	since := openCodeGoScanSinceMs(nowMs)
	cost := func(createdMs int64, usd float64) openCodeGoCost {
		return openCodeGoCost{MessageID: "msg", Event: CostEvent{CreatedMs: createdMs, CostUSD: usd, ProviderID: "opencode-go"}}
	}
	scan := newOpenCodeGoScan(openCodeDBFingerprint{DBSize: 1}, nowMs,
		[]openCodeGoCost{cost(since-1, 1), cost(since, 2), cost(nowMs+1, 4)})

	want := []CostEvent{
		{CreatedMs: since, CostUSD: 2, ProviderID: "opencode-go"},
		{CreatedMs: nowMs + 1, CostUSD: 4, ProviderID: "opencode-go"},
	}
	if got := scan.costEvents(); !reflect.DeepEqual(got, want) {
		t.Fatalf("costEvents = %+v, want %+v", got, want)
	}
	if scan.ReadAtMs != nowMs || scan.SinceMs != since || scan.Fingerprint.DBSize != 1 {
		t.Fatalf("scan header = %+v", scan)
	}
}
