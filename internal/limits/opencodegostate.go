/**
 * Rules for the persisted opencode-go state of one opencode.db.
 *
 * The local estimate needs two things from the database: the cost events of
 * the windows it shows, which all start within the last month, and the month
 * anchor, which is the earliest opencode-go cost event the database has ever
 * held. Deriving the anchor from a scan of every message on each refresh read
 * the whole message table every time, so the anchor is established once per
 * database and stored, and each refresh reads only recent messages. Database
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

// openCodeGoState is what is persisted per database path.
type openCodeGoState struct {
	// DBPath is the absolute database path the file name was derived from;
	// a mismatch (hash collision, copied file) discards the state.
	DBPath string           `json:"dbPath"`
	Anchor openCodeGoAnchor `json:"anchor"`
}
