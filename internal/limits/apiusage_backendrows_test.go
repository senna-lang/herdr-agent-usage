/**
 * The windowed pay-as-you-go reader against the full-scan reader it replaced.
 *
 * decodeBackendRows gained a rowid pre-filter so a refresh reads the narrow
 * (session_id, time_created, id) index instead of parsing every message
 * blob. The pre-filter must not change a single returned row, nor its order,
 * and it must keep reading through the index.
 */
package limits

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// legacyBackendRowsSQL is the query decodeBackendRows ran before the rowid
// pre-filter, verbatim: json_extract predicates only, so SQLite scans the
// message table and parses the JSON of every row.
const legacyBackendRowsSQL = `SELECT data, CAST(COALESCE(json_extract(data, '$.time.created'), time_created) AS INTEGER) AS created
		 FROM message
		 WHERE json_valid(data)
		   AND json_extract(data, '$.role') = 'assistant'
		   AND json_extract(data, '$.providerID') = ?
		   AND CAST(COALESCE(json_extract(data, '$.time.created'), time_created) AS INTEGER) BETWEEN ? AND ?`

// legacyDecodeBackendRows is decodeBackendRows before the pre-filter,
// verbatim apart from its name and the query living in a const.
func legacyDecodeBackendRows(db *sql.DB, backendID string, startMs, nowMs int64) []apiUsageRow {
	rows, err := db.Query(legacyBackendRowsSQL, backendID, startMs, nowMs)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var list []OpenCodeTokenRow
	for rows.Next() {
		var data string
		var created int64
		if err := rows.Scan(&data, &created); err != nil {
			continue
		}
		list = append(list, OpenCodeTokenRow{Data: data, TimeCreated: created})
	}
	return DecodeAPIUsageRows(list, backendID)
}

// backendRowsSchema is the message table of a current opencode.db (foreign
// keys left out) with its only secondary index.
var backendRowsSchema = []string{
	`CREATE TABLE message (
		id text PRIMARY KEY, session_id text NOT NULL, time_created integer NOT NULL,
		time_updated integer NOT NULL, data text NOT NULL)`,
	`CREATE INDEX message_session_time_created_id_idx ON message (session_id, time_created, id)`,
}

func newBackendRowsDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "opencode.db"))
	if err != nil {
		t.Fatalf("open fixture opencode.db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	for _, stmt := range backendRowsSchema {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("create fixture schema: %v", err)
		}
	}
	return db
}

// backendRowsNowMs is the fixed "now" of the equivalence fixture.
const backendRowsNowMs int64 = 1_800_000_000_000

// seedBackendRows inserts the fixture rows in an order that differs from the
// (session_id, time_created) index order: the two sessions alternate and
// their times are not monotonic, so a reader that follows the index returns
// them in another order than one that follows rowid.
func seedBackendRows(t *testing.T, db *sql.DB) {
	t.Helper()
	now := backendRowsNowMs
	start30 := WindowStartMs(now, APIUsageWindowMinutes[2])
	start24 := WindowStartMs(now, APIShareWindowMinutes)

	assistant := func(provider, model string, createdMs int64, tokens, cost float64) string {
		return fmt.Sprintf(
			`{"role":"assistant","providerID":%q,"modelID":%q,"cost":%v,"time":{"created":%d},`+
				`"tokens":{"input":%v,"output":%v,"reasoning":0.1,"cache":{"read":3.3,"write":1}}}`,
			provider, model, cost, createdMs, tokens, tokens/3)
	}
	const hour = int64(3_600_000)
	type seed struct {
		session, data string
		column        int64
	}
	rows := []seed{
		{"ses_a", assistant("deepseek", "chat", now-hour, 100.7, 0.0123), now - hour},
		{"ses_b", assistant("deepseek", "reasoner", now-5*hour, 40.3, 0.0456), now - 5*hour},
		{"ses_a", assistant("deepseek", "chat", now-3*hour, 71.1, 0.0099), now - 3*hour},
		{"ses_b", assistant("deepseek", "chat", now-2*hour, 12.9, 0.0001), now - 2*hour},
		// Window edges. The 30-day edge is inclusive; one millisecond earlier
		// is out. The 24-hour edge is the same pair for the short window.
		{"ses_a", assistant("deepseek", "chat", start30, 9.5, 0.001), start30},
		{"ses_b", assistant("deepseek", "chat", start30-1, 9.5, 0.001), start30 - 1},
		{"ses_a", assistant("deepseek", "reasoner", start24, 8.25, 0.002), start24},
		{"ses_b", assistant("deepseek", "reasoner", start24-1, 8.25, 0.002), start24 - 1},
		{"ses_a", assistant("deepseek", "chat", now, 7.75, 0.003), now},
		{"ses_b", assistant("deepseek", "chat", now+1, 7.75, 0.003), now + 1},
		// Rows the backend filter or the decoder must drop.
		{"ses_a", assistant("openai", "gpt", now-hour, 500, 1), now - hour},
		{"ses_b", fmt.Sprintf(`{"role":"user","providerID":"deepseek","time":{"created":%d}}`, now-hour), now - hour},
		{"ses_a", `{"role":"assistant","providerID":"deepseek","time":{"created":`, now - hour},
		{"ses_b", fmt.Sprintf(`{"role":"assistant","modelID":"chat","time":{"created":%d}}`, now-hour), now - hour},
		// No time.created in the JSON: the time_created column stands in, in
		// the window for the first row and before it for the second.
		{"ses_a", `{"role":"assistant","providerID":"deepseek","modelID":"chat","tokens":{"input":5}}`, now - 4*hour},
		{"ses_b", `{"role":"assistant","providerID":"deepseek","modelID":"chat","tokens":{"input":6}}`, start30 - hour},
		{"ses_a", assistant("deepseek", "chat", now-10*hour, 33.3, 0.0007), now - 10*hour},
		{"ses_b", assistant("deepseek", "reasoner", now-30*hour, 21.1, 0.0005), now - 30*hour},
	}
	for i, r := range rows {
		// Ids sort against insertion order, so neither the rowid order nor
		// the id tiebreak of the index agrees with the other.
		id := fmt.Sprintf("msg_%03d", len(rows)-i)
		if _, err := db.Exec(
			`INSERT INTO message (id, session_id, time_created, time_updated, data) VALUES (?, ?, ?, ?, ?)`,
			id, r.session, r.column, r.column, r.data); err != nil {
			t.Fatalf("insert fixture message %d: %v", i, err)
		}
	}
}

func TestDecodeBackendRows_MatchesFullScanReader(t *testing.T) {
	db := newBackendRowsDB(t)
	seedBackendRows(t, db)

	for _, window := range []struct {
		name    string
		minutes int
	}{
		{"30 days", APIUsageWindowMinutes[2]},
		{"24 hours", APIShareWindowMinutes},
	} {
		t.Run(window.name, func(t *testing.T) {
			start := WindowStartMs(backendRowsNowMs, window.minutes)
			want := legacyDecodeBackendRows(db, "deepseek", start, backendRowsNowMs)
			got := decodeBackendRows(db, "deepseek", start, backendRowsNowMs)
			if len(want) == 0 {
				t.Fatal("fixture yields no rows for the full-scan reader; the comparison proves nothing")
			}
			// Exact sequence, no sorting: summing floats is order-sensitive.
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("windowed reader differs from the full-scan reader\n got: %+v\nwant: %+v", got, want)
			}
		})
	}
}

func TestDecodeBackendRows_WindowEdgesAreInclusive(t *testing.T) {
	db := newBackendRowsDB(t)
	seedBackendRows(t, db)

	start := WindowStartMs(backendRowsNowMs, APIUsageWindowMinutes[2])
	got := decodeBackendRows(db, "deepseek", start, backendRowsNowMs)
	var atStart, beforeStart, atNow, afterNow int
	for _, r := range got {
		switch r.CreatedMs {
		case start:
			atStart++
		case start - 1:
			beforeStart++
		case backendRowsNowMs:
			atNow++
		case backendRowsNowMs + 1:
			afterNow++
		}
	}
	if atStart != 1 || beforeStart != 0 || atNow != 1 || afterNow != 0 {
		t.Fatalf("edge rows at start/start-1/now/now+1 = %d/%d/%d/%d, want 1/0/1/0",
			atStart, beforeStart, atNow, afterNow)
	}
}

// planDetails runs EXPLAIN QUERY PLAN for query and returns the detail column
// of every plan line.
func planDetails(t *testing.T, db *sql.DB, query string, args ...any) []string {
	t.Helper()
	rows, err := db.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatalf("explain query plan: %v", err)
	}
	defer rows.Close()
	var details []string
	for rows.Next() {
		var id, parent, notUsed int
		var detail string
		if err := rows.Scan(&id, &parent, &notUsed, &detail); err != nil {
			t.Fatalf("scan plan line: %v", err)
		}
		details = append(details, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read plan: %v", err)
	}
	return details
}

// unexpectedBackendRowsPlanLines returns every plan line that is not part of
// the indexed shape: rows fetched by rowid, fed by a list subquery that reads
// the covering index. An allow-list, so an alias or a new full scan cannot
// slip through the way it would past a "SCAN message" prefix check.
func unexpectedBackendRowsPlanLines(details []string) []string {
	var bad []string
	for _, d := range details {
		switch {
		case d == "SEARCH message USING INTEGER PRIMARY KEY (rowid=?)",
			strings.HasPrefix(d, "LIST SUBQUERY "),
			d == "SCAN message USING COVERING INDEX message_session_time_created_id_idx":
		default:
			bad = append(bad, d)
		}
	}
	return bad
}

func TestOpenCodeBackendRowsSQL_ReadsThroughIndex(t *testing.T) {
	db := newBackendRowsDB(t)
	details := planDetails(t, db, openCodeBackendRowsSQL, "deepseek", int64(0), int64(1))
	if bad := unexpectedBackendRowsPlanLines(details); len(bad) > 0 {
		t.Fatalf("unexpected plan lines %q in:\n%s", bad, strings.Join(details, "\n"))
	}
	// The allow-list alone would pass a plan without the rowid lookup.
	plan := strings.Join(details, "\n")
	for _, want := range []string{
		"SEARCH message USING INTEGER PRIMARY KEY (rowid=?)",
		"SCAN message USING COVERING INDEX message_session_time_created_id_idx",
	} {
		if !strings.Contains(plan, want) {
			t.Fatalf("plan lacks %q:\n%s", want, plan)
		}
	}
}

func TestBackendRowsPlanAllowList_RejectsFullScanReader(t *testing.T) {
	db := newBackendRowsDB(t)
	details := planDetails(t, db, legacyBackendRowsSQL, "deepseek", int64(0), int64(1))
	if bad := unexpectedBackendRowsPlanLines(details); len(bad) == 0 {
		t.Fatalf("the full-scan reader passed the plan allow-list:\n%s", strings.Join(details, "\n"))
	}
}
