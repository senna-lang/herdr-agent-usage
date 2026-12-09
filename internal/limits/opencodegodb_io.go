/**
 * Reads opencode-go cost events from opencode.db without scanning it whole.
 *
 * Message rows are found through message_session_time_created_id_idx, so a
 * refresh decodes only messages created since openCodeGoScanSinceMs, and
 * step-finish parts are looked up through part_message_id_id_idx, so only
 * parts of those messages are read. The month anchor needs every message
 * once; it is established on the first refresh of a database and stored, as
 * is the last read, which answers while the database files are unchanged (see
 * opencodegostate.go).
 */
package limits

import (
	"database/sql"
	"errors"
	"math"

	_ "modernc.org/sqlite"
)

// openCodeGoMessageAndPartCostsSQL lists the opencode-go cost events of
// messages created at or after ?1. A message that carries a numeric cost is
// one event; a message without one contributes the cost of each of its
// step-finish parts instead.
//
// time_created is the second column of message_session_time_created_id_idx,
// so a range condition on it cannot seek. Listing rowids from that covering
// index reads the small index instead of every message, and only the listed
// rows are decoded.
//
// go_message is MATERIALIZED and joined with CROSS JOIN on purpose. Inlined,
// the CTE is evaluated once per UNION ALL branch and every message is decoded
// twice. Materialized but joined plainly, SQLite prefers scanning the whole
// part table over looking parts up by message id. CROSS JOIN fixes go_message
// as the outer loop, so part is only read through part_message_id_id_idx.
const openCodeGoMessageAndPartCostsSQL = `
WITH go_message AS MATERIALIZED (
  SELECT
    message.id AS message_id,
    message.time_created AS row_created_ms,
    CAST(COALESCE(json_extract(message.data, '$.time.created'), message.time_created) AS INTEGER) AS created_ms,
    COALESCE(json_type(message.data, '$.cost') IN ('integer', 'real'), 0) AS has_cost,
    CAST(json_extract(message.data, '$.cost') AS REAL) AS cost
  FROM message
  WHERE message.rowid IN (SELECT rowid FROM message WHERE time_created >= ?1)
    AND json_valid(message.data)
    AND json_extract(message.data, '$.providerID') = 'opencode-go'
    AND json_extract(message.data, '$.role') = 'assistant'
)
SELECT message_id, created_ms, cost FROM go_message WHERE has_cost
UNION ALL
SELECT
  go_message.message_id,
  CAST(COALESCE(json_extract(part.data, '$.time.created'), part.time_created, go_message.row_created_ms) AS INTEGER),
  CAST(json_extract(part.data, '$.cost') AS REAL)
FROM go_message
CROSS JOIN part ON part.message_id = go_message.message_id
WHERE NOT go_message.has_cost
  AND json_valid(part.data)
  AND json_extract(part.data, '$.type') = 'step-finish'
  AND json_type(part.data, '$.cost') IN ('integer', 'real')`

// openCodeGoMessageCostsSQL is the message-only query for databases without
// a part table; CostEventsFromMessageDataJSONs decodes the costs.
const openCodeGoMessageCostsSQL = `
SELECT id, data, CAST(COALESCE(json_extract(data, '$.time.created'), time_created) AS INTEGER)
FROM message
WHERE rowid IN (SELECT rowid FROM message WHERE time_created >= ?1)
  AND json_valid(data)
  AND json_extract(data, '$.providerID') = 'opencode-go'
  AND json_extract(data, '$.role') = 'assistant'`

// openCodeGoUnboundedSinceMs makes a cost query read every message.
const openCodeGoUnboundedSinceMs = math.MinInt64

// loadOpenCodeGoCosts returns the opencode-go cost events the windows at
// nowMs can need, and the month anchor: the earliest event the database has
// ever held, nil when it never held one. The database is only opened when
// the stored read cannot answer (see openCodeGoScanReusable).
func loadOpenCodeGoCosts(dbPath string, nowMs int64) ([]CostEvent, *int64, error) {
	// Taken before reading, so a write that lands during the read changes
	// the fingerprint afterwards and the next refresh reads again.
	fingerprint, err := statOpenCodeDBFingerprint(dbPath)
	if err != nil {
		return nil, nil, err
	}
	state, stored := loadOpenCodeGoState(dbPath)
	if stored && openCodeGoScanReusable(state.Scan, fingerprint, nowMs) {
		return state.Scan.costEvents(), state.Anchor.CreatedMs, nil
	}

	var storedAnchor *openCodeGoAnchor
	if stored {
		storedAnchor = &state.Anchor
	}
	costs, anchor, err := readOpenCodeGoCosts(dbPath, storedAnchor, nowMs)
	if err != nil {
		return nil, nil, err
	}
	scan := newOpenCodeGoScan(fingerprint, nowMs, costs)
	saveOpenCodeGoState(dbPath, openCodeGoState{Anchor: anchor, Scan: &scan})
	return costEventsOf(costs), anchor.CreatedMs, nil
}

// readOpenCodeGoCosts reads the costs of recent messages and brings the
// anchor up to date. Without a stored anchor that still describes the
// database, it reads every message once to establish one.
func readOpenCodeGoCosts(dbPath string, stored *openCodeGoAnchor, nowMs int64) ([]openCodeGoCost, openCodeGoAnchor, error) {
	db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro")
	if err != nil {
		return nil, openCodeGoAnchor{}, err
	}
	defer db.Close()

	identity, err := openCodeDBIdentity(db)
	if err != nil {
		return nil, openCodeGoAnchor{}, err
	}
	if stored != nil {
		holds, err := openCodeGoAnchorHolds(db, *stored, identity)
		if err != nil {
			return nil, openCodeGoAnchor{}, err
		}
		if !holds {
			stored = nil
		}
	}
	if stored == nil {
		return establishOpenCodeGoAnchor(db, identity)
	}

	costs, err := queryOpenCodeGoCosts(db, openCodeGoScanSinceMs(nowMs))
	if err != nil {
		return nil, openCodeGoAnchor{}, err
	}
	// A database without opencode-go costs gets its anchor from the first
	// one that shows up in a recent scan.
	anchor, _ := stored.withEarliestOf(costs)
	return costs, anchor, nil
}

// establishOpenCodeGoAnchor reads every message once to find the month
// anchor. The unbounded scan also answers the current refresh.
func establishOpenCodeGoAnchor(db *sql.DB, identity string) ([]openCodeGoCost, openCodeGoAnchor, error) {
	costs, err := queryOpenCodeGoCosts(db, openCodeGoUnboundedSinceMs)
	if err != nil {
		return nil, openCodeGoAnchor{}, err
	}
	anchor, _ := openCodeGoAnchor{DBIdentity: identity}.withEarliestOf(costs)
	return costs, anchor, nil
}

// openCodeDBIdentity is the id of the oldest message row ("" while there is
// none): cheap to read through the rowid order, and different in a database
// that replaced the one an anchor was established on.
func openCodeDBIdentity(db *sql.DB) (string, error) {
	var id sql.NullString
	err := db.QueryRow(`SELECT id FROM message ORDER BY rowid LIMIT 1`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id.String, err
}

// openCodeGoAnchorHolds reports whether a stored anchor still describes the
// database: it was established on this database, and the message its
// earliest event came from still exists.
func openCodeGoAnchorHolds(db *sql.DB, anchor openCodeGoAnchor, identity string) (bool, error) {
	if anchor.DBIdentity != identity {
		return false, nil
	}
	if anchor.CreatedMs == nil {
		return true, nil
	}
	var present int
	err := db.QueryRow(`SELECT 1 FROM message WHERE id = ?`, anchor.MessageID).Scan(&present)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// queryOpenCodeGoCosts lists the opencode-go cost events of messages created
// at or after sinceMs.
func queryOpenCodeGoCosts(db *sql.DB, sinceMs int64) ([]openCodeGoCost, error) {
	var hasPart int
	_ = db.QueryRow(`SELECT 1 FROM sqlite_master WHERE type='table' AND name='part' LIMIT 1`).Scan(&hasPart)
	if hasPart == 1 {
		rows, err := db.Query(openCodeGoMessageAndPartCostsSQL, sinceMs)
		if err == nil {
			return scanOpenCodeGoMessageAndPartCosts(rows)
		}
		// A part table the query does not fit falls back to message costs
		// alone, as the unbounded reader always did. Errors while reading
		// rows do not: they fail the scan instead of shrinking it.
	}
	rows, err := db.Query(openCodeGoMessageCostsSQL, sinceMs)
	if err != nil {
		return nil, err
	}
	return scanOpenCodeGoMessageCosts(rows)
}

func scanOpenCodeGoMessageAndPartCosts(rows *sql.Rows) ([]openCodeGoCost, error) {
	defer rows.Close()
	var out []openCodeGoCost
	for rows.Next() {
		var messageID sql.NullString
		var createdMs int64
		var cost float64
		if err := rows.Scan(&messageID, &createdMs, &cost); err != nil {
			continue
		}
		if !isFiniteF(cost) || cost < 0 {
			continue
		}
		out = append(out, openCodeGoCost{
			MessageID: messageID.String,
			Event:     CostEvent{CreatedMs: createdMs, CostUSD: cost, ProviderID: "opencode-go"},
		})
	}
	// A scan cut short must not pass for a complete one: its events, and an
	// anchor derived from them, would be stored.
	return out, rows.Err()
}

func scanOpenCodeGoMessageCosts(rows *sql.Rows) ([]openCodeGoCost, error) {
	defer rows.Close()
	var out []openCodeGoCost
	for rows.Next() {
		var messageID sql.NullString
		var data string
		var createdMs int64
		if err := rows.Scan(&messageID, &data, &createdMs); err != nil {
			continue
		}
		row := []OpenCodeTokenRow{{Data: data, TimeCreated: createdMs}}
		for _, event := range CostEventsFromMessageDataJSONs(row) {
			out = append(out, openCodeGoCost{MessageID: messageID.String, Event: event})
		}
	}
	return out, rows.Err()
}
