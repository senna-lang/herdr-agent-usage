/**
 * Rules for the persisted opencode-go state of one opencode.db.
 *
 * The local estimate needs two things from the database: the cost events of
 * the windows it shows, which all start within the last month, and the month
 * anchor, which is the earliest opencode-go cost event the database has ever
 * held. Deriving the anchor from a scan of every message on each refresh read
 * the whole message table every time, so the anchor is established once per
 * database and stored, and each refresh reads only recent messages.
 *
 * The last read is stored as well. It answers every later refresh while the
 * database files stay unchanged, and refreshes within a minute of it while
 * OpenCode keeps writing, so an idle database is not opened at all. Database
 * access lives in opencodegodb_io.go, disk access in opencodegostate_io.go.
 */
package limits

const (
	// openCodeGoMaxMonthMs is the longest anchored month: MonthBoundsMs never
	// starts the current month more than 31 days before now.
	openCodeGoMaxMonthMs = 31 * 24 * 60 * 60 * 1000
	// openCodeGoScanMarginMs widens the scan for costs dated later than the
	// message row that carries them: a message's step-finish parts are written
	// while it runs, after the row's time_created. A step finishing more than
	// a day after its message started would fall outside the scan.
	openCodeGoScanMarginMs = 24 * 60 * 60 * 1000
)

// openCodeGoScanSinceMs is the oldest message creation time a refresh at
// nowMs has to read. Every window the estimate shows (5h, UTC week, anchored
// month) starts after it.
func openCodeGoScanSinceMs(nowMs int64) int64 {
	return nowMs - openCodeGoMaxMonthMs - openCodeGoScanMarginMs
}

// openCodeGoCost is one opencode-go cost event and the message it was read
// from, so a stored anchor can be checked against the database later.
type openCodeGoCost struct {
	MessageID string
	Event     CostEvent
}

// openCodeGoAnchor is the month anchor of one database.
type openCodeGoAnchor struct {
	// DBIdentity is the id of the database's oldest message row. A replaced
	// database starts with a different row, so the anchor no longer applies.
	DBIdentity string `json:"dbIdentity"`
	// CreatedMs is the earliest opencode-go cost event, nil while the
	// database has never held one.
	CreatedMs *int64 `json:"createdMs,omitempty"`
	// MessageID is the message that event came from. Deleting it moves the
	// earliest event, so the anchor is re-established once it is gone.
	MessageID string `json:"messageID,omitempty"`
}

// withEarliestOf returns the anchor moved to the earliest of costs when one
// of them precedes it, and whether it moved. An unbounded scan establishes
// the anchor this way; a recent scan moves it only when the database held no
// opencode-go cost before.
func (a openCodeGoAnchor) withEarliestOf(costs []openCodeGoCost) (openCodeGoAnchor, bool) {
	moved := false
	for _, cost := range costs {
		if a.CreatedMs != nil && cost.Event.CreatedMs >= *a.CreatedMs {
			continue
		}
		created := cost.Event.CreatedMs
		a.CreatedMs = &created
		a.MessageID = cost.MessageID
		moved = true
	}
	return a, moved
}

// costEventsOf drops the message ids that only the anchor bookkeeping needs.
func costEventsOf(costs []openCodeGoCost) []CostEvent {
	events := make([]CostEvent, 0, len(costs))
	for _, cost := range costs {
		events = append(events, cost.Event)
	}
	return events
}

// openCodeGoRereadIntervalMs is the shortest gap between two reads while the
// database keeps changing. OpenCode writes on every step of a running
// session; without the gap a busy database would be read on every refresh.
const openCodeGoRereadIntervalMs = 60_000

// openCodeDBFingerprint identifies one state of the database files. In WAL
// mode a write lands in the -wal file and reaches the main file only at a
// checkpoint, so both files are part of it.
type openCodeDBFingerprint struct {
	DBSize   int64 `json:"dbSize"`
	DBModNs  int64 `json:"dbModNs"`
	WALSize  int64 `json:"walSize"`
	WALModNs int64 `json:"walModNs"`
}

// openCodeGoStoredEvent is a stored CostEvent; its provider is always
// opencode-go.
type openCodeGoStoredEvent struct {
	CreatedMs int64   `json:"createdMs"`
	CostUSD   float64 `json:"costUSD"`
}

// openCodeGoScan is the last read of the database.
type openCodeGoScan struct {
	// Fingerprint is the state of the files before the read began, so a
	// write that landed during the read leaves a mismatch behind.
	Fingerprint openCodeDBFingerprint `json:"fingerprint"`
	ReadAtMs    int64                 `json:"readAtMs"`
	// SinceMs is the scan bound of that read; Events holds every cost dated
	// at or after it.
	SinceMs int64                   `json:"sinceMs"`
	Events  []openCodeGoStoredEvent `json:"events"`
}

// newOpenCodeGoScan records a read at nowMs. Costs dated before the scan
// bound cannot fall into any later window, so they are not kept; only the
// unbounded read that establishes an anchor returns them.
func newOpenCodeGoScan(fingerprint openCodeDBFingerprint, nowMs int64, costs []openCodeGoCost) openCodeGoScan {
	scan := openCodeGoScan{
		Fingerprint: fingerprint,
		ReadAtMs:    nowMs,
		SinceMs:     openCodeGoScanSinceMs(nowMs),
		Events:      []openCodeGoStoredEvent{},
	}
	for _, cost := range costs {
		if cost.Event.CreatedMs < scan.SinceMs {
			continue
		}
		scan.Events = append(scan.Events, openCodeGoStoredEvent{CreatedMs: cost.Event.CreatedMs, CostUSD: cost.Event.CostUSD})
	}
	return scan
}

// costEvents restores the stored events.
func (s openCodeGoScan) costEvents() []CostEvent {
	events := make([]CostEvent, 0, len(s.Events))
	for _, e := range s.Events {
		events = append(events, CostEvent{CreatedMs: e.CreatedMs, CostUSD: e.CostUSD, ProviderID: "opencode-go"})
	}
	return events
}

// openCodeGoScanReusable reports whether the stored read can answer a
// refresh at nowMs without opening the database: the files are unchanged
// since it, or they keep changing and it is younger than the reread interval.
func openCodeGoScanReusable(scan *openCodeGoScan, current openCodeDBFingerprint, nowMs int64) bool {
	// The stored events must reach back to this refresh's scan bound. A read
	// stored with a narrower bound (an older build) fails this, and so does a
	// read from the future after the clock went back: its bound lies later.
	if scan == nil || scan.SinceMs > openCodeGoScanSinceMs(nowMs) {
		return false
	}
	if scan.Fingerprint == current {
		return true
	}
	return nowMs-scan.ReadAtMs < openCodeGoRereadIntervalMs
}

// openCodeGoState is what is persisted per database path.
type openCodeGoState struct {
	// DBPath is the absolute database path the file name was derived from;
	// a mismatch (hash collision, copied file) discards the state.
	DBPath string           `json:"dbPath"`
	Anchor openCodeGoAnchor `json:"anchor"`
	// Scan is the last read of the database, nil when none is stored.
	Scan *openCodeGoScan `json:"scan,omitempty"`
}
