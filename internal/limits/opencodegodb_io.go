/**
 * Reads the complete opencode-go cost history from opencode.db.
 *
 * The database and its optional WAL are fingerprinted before the read. An
 * unchanged fingerprint is answered from the persisted event list. The read
 * is the full message-plus-part history, and a rich query that fails to open
 * falls back to message JSON. Scan-row failures are skipped and not stored;
 * an error after iteration starts fails the reread with no events.
 */
package limits

import (
	"database/sql"
	"errors"
	"os"

	_ "modernc.org/sqlite"
)

// openCodeGoMessageCostsSQL is the message-only query for databases without
// a part table, or whose part query fails to open.
// CostEventsFromMessageDataJSONs decodes the costs.
const openCodeGoMessageCostsSQL = `
SELECT data, CAST(COALESCE(json_extract(data, '$.time.created'), time_created) AS INTEGER) AS timeCreated
FROM message
WHERE json_valid(data)
  AND json_extract(data, '$.providerID') = 'opencode-go'
  AND json_extract(data, '$.role') = 'assistant'`

// openCodeGoMessageAndPartCostsSQL is the full history: message costs, then
// step-finish part costs for messages that did not already carry one.
const openCodeGoMessageAndPartCostsSQL = `
WITH message_costs AS (
  SELECT
    id AS messageID,
    CAST(COALESCE(json_extract(data, '$.time.created'), time_created) AS INTEGER) AS timeCreated,
    CAST(json_extract(data, '$.cost') AS REAL) AS cost
  FROM message
  WHERE json_valid(data)
    AND json_extract(data, '$.providerID') = 'opencode-go'
    AND json_extract(data, '$.role') = 'assistant'
    AND json_type(data, '$.cost') IN ('integer', 'real')
)
SELECT timeCreated, cost FROM message_costs
UNION ALL
SELECT
  CAST(COALESCE(json_extract(p.data, '$.time.created'), p.time_created, m.time_created) AS INTEGER),
  CAST(json_extract(p.data, '$.cost') AS REAL)
FROM part p
JOIN message m ON m.id = p.message_id
WHERE json_valid(p.data)
  AND json_valid(m.data)
  AND json_extract(p.data, '$.type') = 'step-finish'
  AND json_type(p.data, '$.cost') IN ('integer', 'real')
  AND json_extract(m.data, '$.providerID') = 'opencode-go'
  AND json_extract(m.data, '$.role') = 'assistant'
  AND NOT EXISTS (
    SELECT 1 FROM message_costs WHERE message_costs.messageID = p.message_id
  )`

// loadOpenCodeGoCosts returns every opencode-go cost event in scan order.
// The fingerprint is taken before SQLite is opened. Only ENOENT of the main
// file is returned immediately. Any other fingerprint failure skips the
// stored history and still reads. A failed reread returns no events. A
// complete read, including an empty one, is stored when the fingerprint is
// known; a skipped scan row is returned and not stored.
func loadOpenCodeGoCosts(dbPath string) ([]CostEvent, error) {
	fingerprint, statErr := statOpenCodeDBFingerprint(dbPath)
	if statErr != nil && errors.Is(statErr, os.ErrNotExist) {
		return nil, statErr
	}
	if statErr == nil {
		if state, ok := loadOpenCodeGoState(dbPath); ok && state.Fingerprint == fingerprint {
			events := make([]CostEvent, len(state.Events))
			for i, event := range state.Events {
				events[i] = CostEvent{CreatedMs: event.CreatedMs, CostUSD: event.CostUSD, ProviderID: "opencode-go"}
			}
			return events, nil
		}
	}

	db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro")
	if err != nil {
		return nil, err
	}
	defer db.Close()

	events, complete, err := queryOpenCodeGoCosts(db)
	if err != nil {
		return nil, err
	}
	if complete && statErr == nil {
		stored := make([]openCodeGoStoredEvent, len(events))
		for i, event := range events {
			stored[i] = openCodeGoStoredEvent{CreatedMs: event.CreatedMs, CostUSD: event.CostUSD}
		}
		saveOpenCodeGoState(dbPath, openCodeGoState{Fingerprint: fingerprint, Events: stored})
	}
	return events, nil
}

func queryOpenCodeGoCosts(db *sql.DB) ([]CostEvent, bool, error) {
	var hasPart int
	existErr := db.QueryRow(`SELECT 1 FROM sqlite_master WHERE type='table' AND name='part' LIMIT 1`).Scan(&hasPart)
	partAbsent := errors.Is(existErr, sql.ErrNoRows)
	if existErr == nil && hasPart == 1 {
		rows, err := db.Query(openCodeGoMessageAndPartCostsSQL)
		if err == nil {
			return scanOpenCodeGoMessageAndPartCosts(rows)
		}
		// A part table the query does not fit falls back to message costs
		// alone. Errors while reading rows do not: they fail the scan.
	}
	rows, err := db.Query(openCodeGoMessageCostsSQL)
	if err != nil {
		return nil, false, err
	}
	events, complete, err := scanOpenCodeGoMessageCosts(rows)
	if err != nil || partAbsent {
		return events, complete, err
	}
	// Existence check or rich query failed without proving the part table is
	// absent. Return the message-only rows, but never cache an uncertain cost.
	return events, false, nil
}

func scanOpenCodeGoMessageAndPartCosts(rows *sql.Rows) ([]CostEvent, bool, error) {
	defer rows.Close()
	complete := true
	var out []CostEvent
	for rows.Next() {
		var createdMs int64
		var cost float64
		if err := rows.Scan(&createdMs, &cost); err != nil {
			complete = false
			continue
		}
		if !isFiniteF(cost) || cost < 0 {
			continue
		}
		out = append(out, CostEvent{CreatedMs: createdMs, CostUSD: cost, ProviderID: "opencode-go"})
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	return out, complete, nil
}

func scanOpenCodeGoMessageCosts(rows *sql.Rows) ([]CostEvent, bool, error) {
	defer rows.Close()
	complete := true
	var list []OpenCodeTokenRow
	for rows.Next() {
		var data string
		var createdMs int64
		if err := rows.Scan(&data, &createdMs); err != nil {
			complete = false
			continue
		}
		list = append(list, OpenCodeTokenRow{Data: data, TimeCreated: createdMs})
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	return CostEventsFromMessageDataJSONs(list), complete, nil
}
