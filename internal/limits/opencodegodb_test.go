/**
 * The opencode-go collector against the legacy reader it must agree with.
 *
 * Every scenario polls CollectOpenCodeLimits at several moments, in order and
 * with one state directory, and compares each result field by field with what
 * the legacy reader computes from the same database at the same moment.
 * Saved history is reused only when it is the complete event history of the
 * current database; an idle main database and WAL must not hide a stale or
 * partial read.
 */
package limits

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// openCodeGoSchema is the message and part schema of a current opencode.db
// (foreign keys and the session table left out), including its indexes.
var openCodeGoSchema = []string{
	`CREATE TABLE message (
		id text PRIMARY KEY, session_id text NOT NULL, time_created integer NOT NULL,
		time_updated integer NOT NULL, data text NOT NULL)`,
	`CREATE INDEX message_session_time_created_id_idx ON message (session_id, time_created, id)`,
	`CREATE TABLE part (
		id text PRIMARY KEY, message_id text NOT NULL, session_id text NOT NULL,
		time_created integer NOT NULL, time_updated integer NOT NULL, data text NOT NULL)`,
	`CREATE INDEX part_message_id_id_idx ON part (message_id, id)`,
	`CREATE INDEX part_session_idx ON part (session_id)`,
}

// openCodeGoMessageOnlySchema is a database from before the part table.
var openCodeGoMessageOnlySchema = openCodeGoSchema[:2]

// openCodeGoFixture builds an opencode.db message by message.
type openCodeGoFixture struct {
	t      *testing.T
	path   string
	db     *sql.DB
	prefix string
	seq    int
}

// newOpenCodeGoFixture creates a database whose row ids start with prefix:
// real OpenCode ids are unique across databases, and a replaced database
// must not reuse the ids of the one it replaced.
func newOpenCodeGoFixture(t *testing.T, schema []string, prefix string) *openCodeGoFixture {
	t.Helper()
	path := filepath.Join(t.TempDir(), "opencode.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open fixture opencode.db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	for _, stmt := range schema {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("create fixture schema: %v", err)
		}
	}
	return &openCodeGoFixture{t: t, path: path, db: db, prefix: prefix}
}

func (f *openCodeGoFixture) nextID(kind string) string {
	f.seq++
	return fmt.Sprintf("%s_%s_%03d", kind, f.prefix, f.seq)
}

// message inserts one message row created at createdMs. cost nil leaves the
// cost out of the message data. Sessions rotate so the
// (session_id, time_created) index order differs from creation order.
func (f *openCodeGoFixture) message(role, providerID string, createdMs int64, cost any) string {
	f.t.Helper()
	data := map[string]any{"role": role, "providerID": providerID, "time": map[string]any{"created": createdMs}}
	if cost != nil {
		data["cost"] = cost
	}
	id := f.nextID("msg")
	session := fmt.Sprintf("ses_%s_%d", f.prefix, f.seq%3)
	if _, err := f.db.Exec(`INSERT INTO message (id, session_id, time_created, time_updated, data) VALUES (?, ?, ?, ?, ?)`,
		id, session, createdMs, createdMs, mustJSONCost(data)); err != nil {
		f.t.Fatalf("insert fixture message: %v", err)
	}
	return id
}

// goCost inserts an opencode-go assistant message carrying its own cost.
func (f *openCodeGoFixture) goCost(createdMs int64, cost any) string {
	f.t.Helper()
	return f.message("assistant", "opencode-go", createdMs, cost)
}

// part inserts one part of messageID created at createdMs. cost nil leaves
// the cost out; dataCreatedMs, when set, is written as data.time.created.
func (f *openCodeGoFixture) part(messageID, partType string, createdMs int64, cost any, dataCreatedMs *int64) {
	f.t.Helper()
	data := map[string]any{"type": partType}
	if cost != nil {
		data["cost"] = cost
	}
	if dataCreatedMs != nil {
		data["time"] = map[string]any{"created": *dataCreatedMs}
	}
	if _, err := f.db.Exec(`INSERT INTO part (id, message_id, session_id, time_created, time_updated, data) VALUES (?, ?, 'ses_part', ?, ?, ?)`,
		f.nextID("prt"), messageID, createdMs, createdMs, mustJSONCost(data)); err != nil {
		f.t.Fatalf("insert fixture part: %v", err)
	}
}

func utcMs(year int, month time.Month, day, hour, minute, sec, ms int) int64 {
	return time.Date(year, month, day, hour, minute, sec, ms*1e6, time.UTC).UnixMilli()
}

// legacyLoadCostEventsFromDB is the reader before the scan was bounded,
// verbatim apart from its name: every message and part on every refresh.
func legacyLoadCostEventsFromDB(dbPath string) ([]CostEvent, error) {
	db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro")
	if err != nil {
		return nil, err
	}
	defer db.Close()

	// Prefer the richer message+part query when the `part` table exists.
	var hasPart int
	_ = db.QueryRow(`SELECT 1 FROM sqlite_master WHERE type='table' AND name='part' LIMIT 1`).Scan(&hasPart)
	if hasPart == 1 {
		rows, err := db.Query(`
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
			  )`)
		if err == nil {
			defer rows.Close()
			var out []CostEvent
			for rows.Next() {
				var tc int64
				var cost float64
				if err := rows.Scan(&tc, &cost); err != nil {
					continue
				}
				if !isFiniteF(cost) || cost < 0 {
					continue
				}
				out = append(out, CostEvent{CreatedMs: tc, CostUSD: cost, ProviderID: "opencode-go"})
			}
			return out, nil
		}
	}

	rows, err := db.Query(`
		SELECT data, CAST(COALESCE(json_extract(data, '$.time.created'), time_created) AS INTEGER) AS timeCreated
		FROM message
		WHERE json_valid(data)
		  AND json_extract(data, '$.providerID') = 'opencode-go'
		  AND json_extract(data, '$.role') = 'assistant'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []OpenCodeTokenRow
	for rows.Next() {
		var data string
		var tc int64
		if err := rows.Scan(&data, &tc); err != nil {
			continue
		}
		list = append(list, OpenCodeTokenRow{Data: data, TimeCreated: tc})
	}
	return CostEventsFromMessageDataJSONs(list), nil
}

// legacyOpenCodeGoLimits is the local estimate exactly as CollectOpenCodeLimits
// produced it with the unbounded reader.
func legacyOpenCodeGoLimits(dbPath string, nowMs int64) ProviderLimits {
	events, err := legacyLoadCostEventsFromDB(dbPath)
	if err != nil {
		note := "db read failed: " + err.Error()
		return ProviderLimits{ProviderID: "opencode", Label: "OpenCode", Source: dbPath, FetchedAtMs: nowMs, Note: &note}
	}
	if len(events) == 0 {
		note := "no opencode-go assistant costs in local db"
		return ProviderLimits{ProviderID: "opencode", Label: "OpenCode", Source: dbPath, FetchedAtMs: nowMs, Note: &note}
	}
	return ProviderLimitsFromGoCostEvents(events, nowMs)
}

// isolateOpenCodeGoLocal leaves only the local database to answer: no web
// usage, no borrowed observation, and a private state directory.
func isolateOpenCodeGoLocal(t *testing.T) {
	t.Helper()
	neutralizeOpenCodeWeb(t)
	useAgentDB(t)
	t.Setenv(openCodeGoStateDirEnv, t.TempDir())
}

// assertMatchesLegacy polls the collector at nowMs and compares the result
// with the unbounded reader's.
func assertMatchesLegacy(t *testing.T, dbPath string, nowMs int64) ProviderLimits {
	t.Helper()
	want := legacyOpenCodeGoLimits(dbPath, nowMs)
	got := CollectOpenCodeLimits(nowMs, dbPath)
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.MarshalIndent(got, "", "  ")
		wantJSON, _ := json.MarshalIndent(want, "", "  ")
		t.Fatalf("poll at %s:\n got %s\nwant %s", time.UnixMilli(nowMs).UTC().Format(time.RFC3339Nano), gotJSON, wantJSON)
	}
	return got
}

func TestCollectOpenCodeLimits_FullHistoryParityAgainstLegacyReader(t *testing.T) {
	scenarios := []struct {
		name  string
		build func(t *testing.T) string
		polls []int64
	}{
		{
			// The anchor lies months before the current windows, on day 31 so
			// that shorter months clamp it, and the windows at the July poll
			// straddle the anchored month start, the UTC week start and the
			// 5h start by one millisecond each.
			name: "anchor long before the current windows",
			build: func(t *testing.T) string {
				f := newOpenCodeGoFixture(t, openCodeGoSchema, "a")
				f.message("user", "opencode-go", utcMs(2026, 3, 1, 0, 0, 0, 0), nil)
				f.message("assistant", "deepseek", utcMs(2026, 2, 1, 0, 0, 0, 0), 5)
				f.goCost(utcMs(2026, 3, 31, 8, 30, 0, 250), 0.4)
				f.goCost(utcMs(2026, 6, 30, 8, 30, 0, 249), 1)
				f.goCost(utcMs(2026, 6, 30, 8, 30, 0, 250), 2)
				f.goCost(utcMs(2026, 7, 12, 23, 59, 59, 999), 4)
				f.goCost(utcMs(2026, 7, 13, 0, 0, 0, 0), 8)
				f.goCost(utcMs(2026, 7, 15, 6, 59, 59, 999), 0.5)
				f.goCost(utcMs(2026, 7, 15, 7, 0, 0, 0), 0.25)
				f.goCost(utcMs(2026, 7, 15, 12, 0, 0, 0), 0.125)
				f.goCost(utcMs(2026, 7, 15, 12, 0, 0, 1), 16)
				return f.path
			},
			polls: []int64{
				utcMs(2026, 4, 1, 0, 0, 0, 0),
				utcMs(2026, 7, 15, 12, 0, 0, 0),
				utcMs(2026, 7, 31, 8, 30, 0, 250),
				utcMs(2026, 9, 1, 0, 0, 0, 0),
				utcMs(2027, 3, 1, 0, 0, 0, 0),
			},
		},
		{
			// Messages without their own cost are billed through their
			// step-finish parts; a message with a cost ignores its parts.
			// The month is anchored at 10:01 on the 2nd. The overnight
			// message starts before that month and finishes a billed step
			// inside it. A database with no part table is covered below.
			name: "costs carried by step-finish parts",
			build: func(t *testing.T) string {
				f := newOpenCodeGoFixture(t, openCodeGoSchema, "p")
				early := f.goCost(utcMs(2026, 5, 2, 10, 0, 0, 0), nil)
				f.part(early, "step-finish", utcMs(2026, 5, 2, 10, 1, 0, 0), 0.3, nil)
				overnight := f.goCost(utcMs(2026, 7, 1, 22, 0, 0, 0), nil)
				f.part(overnight, "step-start", utcMs(2026, 7, 1, 22, 0, 1, 0), nil, nil)
				f.part(overnight, "step-finish", utcMs(2026, 7, 2, 10, 30, 0, 0), 0.7, nil)
				f.part(overnight, "step-finish", utcMs(2026, 7, 2, 10, 40, 0, 0), "0.9", nil)
				f.part(overnight, "tool", utcMs(2026, 7, 2, 10, 50, 0, 0), 7, nil)
				dated := utcMs(2026, 7, 2, 9, 0, 0, 0)
				f.part(overnight, "step-finish", utcMs(2026, 7, 2, 11, 0, 0, 0), 1.1, &dated)
				billed := f.goCost(utcMs(2026, 7, 15, 10, 0, 0, 0), 1.5)
				f.part(billed, "step-finish", utcMs(2026, 7, 15, 10, 5, 0, 0), 9, nil)
				other := f.message("assistant", "deepseek", utcMs(2026, 7, 15, 11, 0, 0, 0), nil)
				f.part(other, "step-finish", utcMs(2026, 7, 15, 11, 1, 0, 0), 3, nil)
				return f.path
			},
			polls: []int64{
				utcMs(2026, 7, 15, 12, 0, 0, 0),
				utcMs(2026, 8, 2, 10, 0, 0, 0),
				utcMs(2026, 8, 2, 10, 1, 0, 0),
				utcMs(2026, 8, 20, 0, 0, 0, 0),
			},
		},
		{
			name: "no opencode-go cost at all",
			build: func(t *testing.T) string {
				f := newOpenCodeGoFixture(t, openCodeGoSchema, "n")
				f.message("user", "opencode-go", utcMs(2026, 7, 15, 9, 0, 0, 0), 1)
				f.message("assistant", "deepseek", utcMs(2026, 7, 15, 9, 1, 0, 0), 2)
				f.goCost(utcMs(2026, 7, 15, 9, 2, 0, 0), nil)
				f.goCost(utcMs(2026, 7, 15, 9, 3, 0, 0), "free")
				return f.path
			},
			polls: []int64{utcMs(2026, 7, 15, 12, 0, 0, 0), utcMs(2026, 9, 15, 12, 0, 0, 0)},
		},
		{
			// Costs exist, but none in any current window: the windows read
			// zero instead of the "no costs" note.
			name: "costs only outside the current windows",
			build: func(t *testing.T) string {
				f := newOpenCodeGoFixture(t, openCodeGoSchema, "o")
				f.goCost(utcMs(2026, 1, 20, 18, 0, 0, 0), 3)
				f.goCost(utcMs(2026, 2, 3, 18, 0, 0, 0), 6)
				return f.path
			},
			polls: []int64{utcMs(2026, 7, 15, 12, 0, 0, 0)},
		},
		{
			// A zero cost still anchors the month; negative and non-numeric
			// costs never count.
			name: "database without a part table",
			build: func(t *testing.T) string {
				f := newOpenCodeGoFixture(t, openCodeGoMessageOnlySchema, "m")
				f.goCost(utcMs(2026, 2, 28, 23, 0, 0, 0), 0)
				f.goCost(utcMs(2026, 6, 27, 22, 0, 0, 0), -4)
				f.goCost(utcMs(2026, 6, 28, 22, 59, 59, 999), 2)
				f.goCost(utcMs(2026, 6, 28, 23, 0, 0, 0), 3)
				f.goCost(utcMs(2026, 7, 13, 0, 0, 0, 0), "7")
				f.goCost(utcMs(2026, 7, 14, 8, 0, 0, 0), 5)
				return f.path
			},
			polls: []int64{
				utcMs(2026, 3, 1, 0, 0, 0, 0),
				utcMs(2026, 7, 15, 12, 0, 0, 0),
				utcMs(2026, 10, 1, 0, 0, 0, 0),
			},
		},
		{
			name: "not an opencode database",
			build: func(t *testing.T) string {
				return newOpenCodeGoFixture(t, []string{`CREATE TABLE other (id text)`}, "x").path
			},
			polls: []int64{utcMs(2026, 7, 15, 12, 0, 0, 0)},
		},
	}
	// An unchanged database is answered from the stored complete history after
	// the first poll; a database written before every poll is read in full
	// each time. Both must reproduce the legacy reader.
	modes := []struct {
		name  string
		write bool
	}{
		{"database unchanged", false},
		{"database written before every poll", true},
	}
	for _, sc := range scenarios {
		for _, mode := range modes {
			t.Run(sc.name+"/"+mode.name, func(t *testing.T) {
				isolateOpenCodeGoLocal(t)
				dbPath := sc.build(t)
				for _, nowMs := range sc.polls {
					if mode.write {
						touchOpenCodeDB(t, dbPath)
					}
					assertMatchesLegacy(t, dbPath, nowMs)
				}
			})
		}
	}
}

// touchOpenCodeDB stands in for OpenCode writing to the database: it moves
// the modification time on by a second, so filesystems with coarse
// timestamps cannot hide a change a test made within one tick.
func touchOpenCodeDB(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat database: %v", err)
	}
	next := info.ModTime().Add(time.Second)
	if err := os.Chtimes(path, next, next); err != nil {
		t.Fatalf("touch database: %v", err)
	}
}

// An unchanged database is not opened again: replaced by bytes of the same
// size and modification time, it can only still be answered from the stored
// complete event history.
func TestCollectOpenCodeLimits_UnchangedDatabaseIsNotReopened(t *testing.T) {
	isolateOpenCodeGoLocal(t)
	f := newOpenCodeGoFixture(t, openCodeGoSchema, "u")
	f.goCost(utcMs(2026, 3, 31, 8, 30, 0, 0), 1)
	f.goCost(utcMs(2026, 7, 15, 9, 0, 0, 0), 3)
	f.db.Close()
	nowMs := utcMs(2026, 7, 15, 12, 0, 0, 0)
	laterMs := utcMs(2026, 7, 20, 12, 0, 0, 0)
	assertMatchesLegacy(t, f.path, nowMs)
	want := legacyOpenCodeGoLimits(f.path, laterMs)

	info, err := os.Stat(f.path)
	if err != nil {
		t.Fatalf("stat database: %v", err)
	}
	if err := os.WriteFile(f.path, bytes.Repeat([]byte{0xA5}, int(info.Size())), 0o600); err != nil {
		t.Fatalf("overwrite database: %v", err)
	}
	if err := os.Chtimes(f.path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatalf("restore modification time: %v", err)
	}

	if got := CollectOpenCodeLimits(laterMs, f.path); !reflect.DeepEqual(got, want) {
		t.Fatalf("an unchanged database must be answered from the stored read, got %+v (note %v)", got, got.Note)
	}
}

// OpenCode runs its database in WAL mode: a write lands in opencode.db-wal
// and leaves opencode.db untouched until a checkpoint. The fixture keeps its
// connection open, as OpenCode does, so no checkpoint folds the write in.
func TestCollectOpenCodeLimits_WriteToTheWALIsDetected(t *testing.T) {
	isolateOpenCodeGoLocal(t)
	f := newOpenCodeGoFixture(t, openCodeGoSchema, "w")
	if _, err := f.db.Exec(`PRAGMA journal_mode=WAL`); err != nil {
		t.Fatalf("enable WAL: %v", err)
	}
	f.db.SetMaxOpenConns(1)
	f.goCost(utcMs(2026, 7, 15, 9, 0, 0, 0), 3)
	nowMs := utcMs(2026, 7, 15, 12, 0, 0, 0)
	assertMatchesLegacy(t, f.path, nowMs)
	before, err := os.Stat(f.path)
	if err != nil {
		t.Fatalf("stat database: %v", err)
	}

	f.goCost(nowMs-60_000, 6)
	after, err := os.Stat(f.path)
	if err != nil {
		t.Fatalf("stat database: %v", err)
	}
	if after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		t.Skip("the write reached opencode.db itself; this test needs it confined to the WAL")
	}

	// Thirty seconds later is still inside a minute. The next poll must see
	// the cost that landed in the WAL while the main database stayed put.
	got := assertMatchesLegacy(t, f.path, nowMs+30_000)
	if got.Window(SlotPrimary) == nil || got.Window(SlotPrimary).UsedPercentage != 75 {
		t.Fatalf("the cost written to the WAL ($9 of $12) must count, got %+v", got.Window(SlotPrimary))
	}
}

// A change to the main database is visible on the next poll. That poll is
// thirty seconds after the write, on the synthetic clock, inside a minute.
func TestCollectOpenCodeLimits_ChangedDatabaseIsReadOnNextPoll(t *testing.T) {
	isolateOpenCodeGoLocal(t)
	f := newOpenCodeGoFixture(t, openCodeGoSchema, "c")
	f.goCost(utcMs(2026, 7, 15, 9, 0, 0, 0), 3)
	nowMs := utcMs(2026, 7, 15, 12, 0, 0, 0)
	assertMatchesLegacy(t, f.path, nowMs)

	f.goCost(nowMs-60_000, 6)
	touchOpenCodeDB(t, f.path)

	after := assertMatchesLegacy(t, f.path, nowMs+30_000)
	if after.Window(SlotPrimary) == nil || after.Window(SlotPrimary).UsedPercentage != 75 {
		t.Fatalf("on the next poll the new cost ($9 of $12) counts, got %+v", after.Window(SlotPrimary))
	}
}

// A database that never held an opencode-go cost takes its anchor from the
// first cost, and keeps it once that cost has aged out of the monthly window.
// The later poll is the cost-reset parity check against the legacy reader.
func TestCollectOpenCodeLimits_FirstCostAnchorsALaterMonth(t *testing.T) {
	isolateOpenCodeGoLocal(t)
	f := newOpenCodeGoFixture(t, openCodeGoSchema, "f")
	f.message("user", "opencode-go", utcMs(2026, 1, 5, 0, 0, 0, 0), nil)

	assertMatchesLegacy(t, f.path, utcMs(2026, 5, 1, 0, 0, 0, 0))
	f.goCost(utcMs(2026, 5, 17, 6, 0, 0, 0), 1)
	touchOpenCodeDB(t, f.path)
	assertMatchesLegacy(t, f.path, utcMs(2026, 5, 18, 0, 0, 0, 0))
	got := assertMatchesLegacy(t, f.path, utcMs(2026, 8, 20, 0, 0, 0, 0))
	if got.Window(SlotTertiary) == nil || got.Window(SlotTertiary).ResetsAt == nil ||
		*got.Window(SlotTertiary).ResetsAt != utcMs(2026, 9, 17, 6, 0, 0, 0)/1000 {
		t.Fatalf("month must stay anchored at the 17th 06:00, got %+v", got.Window(SlotTertiary))
	}
}

// Re-derive the anchor when the database is replaced or the oldest cost is deleted.
func TestCollectOpenCodeLimits_AnchorFollowsTheDatabase(t *testing.T) {
	nowMs := utcMs(2026, 7, 15, 12, 0, 0, 0)
	laterMs := utcMs(2026, 7, 16, 12, 0, 0, 0)

	t.Run("replaced database", func(t *testing.T) {
		isolateOpenCodeGoLocal(t)
		first := newOpenCodeGoFixture(t, openCodeGoSchema, "r1")
		first.goCost(utcMs(2026, 3, 31, 8, 30, 0, 0), 1)
		first.goCost(utcMs(2026, 7, 10, 0, 0, 0, 0), 2)
		dbPath := first.path
		assertMatchesLegacy(t, dbPath, nowMs)
		first.db.Close()

		second := newOpenCodeGoFixture(t, openCodeGoSchema, "r2")
		second.goCost(utcMs(2026, 5, 10, 14, 0, 0, 0), 4)
		second.goCost(utcMs(2026, 7, 11, 0, 0, 0, 0), 8)
		second.db.Close()
		renameOver(t, second.path, dbPath)
		touchOpenCodeDB(t, dbPath)

		assertMatchesLegacy(t, dbPath, laterMs)
	})

	t.Run("replaced database that held no cost", func(t *testing.T) {
		isolateOpenCodeGoLocal(t)
		first := newOpenCodeGoFixture(t, openCodeGoSchema, "e1")
		first.message("user", "opencode-go", utcMs(2026, 3, 1, 0, 0, 0, 0), nil)
		dbPath := first.path
		assertMatchesLegacy(t, dbPath, nowMs)
		first.db.Close()

		second := newOpenCodeGoFixture(t, openCodeGoSchema, "e2")
		second.goCost(utcMs(2026, 3, 31, 8, 30, 0, 0), 4)
		second.db.Close()
		renameOver(t, second.path, dbPath)
		touchOpenCodeDB(t, dbPath)

		assertMatchesLegacy(t, dbPath, laterMs)
	})

	t.Run("anchor message deleted", func(t *testing.T) {
		isolateOpenCodeGoLocal(t)
		f := newOpenCodeGoFixture(t, openCodeGoSchema, "d")
		f.message("user", "opencode-go", utcMs(2026, 3, 1, 0, 0, 0, 0), nil)
		anchor := f.goCost(utcMs(2026, 3, 31, 8, 30, 0, 0), 1)
		f.goCost(utcMs(2026, 4, 20, 9, 0, 0, 0), 2)
		f.goCost(utcMs(2026, 7, 10, 0, 0, 0, 0), 4)
		assertMatchesLegacy(t, f.path, nowMs)

		if _, err := f.db.Exec(`DELETE FROM message WHERE id = ?`, anchor); err != nil {
			t.Fatalf("delete anchor message: %v", err)
		}
		touchOpenCodeDB(t, f.path)
		assertMatchesLegacy(t, f.path, laterMs)
	})
}

func renameOver(t *testing.T, from, to string) {
	t.Helper()
	if err := os.Rename(from, to); err != nil {
		t.Fatalf("replace database: %v", err)
	}
}

// The unversioned cache from the previous bounded read stores a partial scan
// (readAtMs, sinceMs, and events) under the same path key. A matching
// fingerprint and an idle database must not revive those events when they
// disagree with the database.
func TestCollectOpenCodeLimits_OldUnversionedCacheIsIgnored(t *testing.T) {
	isolateOpenCodeGoLocal(t)
	f := newOpenCodeGoFixture(t, openCodeGoSchema, "old")
	oldest := f.message("user", "opencode-go", utcMs(2026, 3, 1, 0, 0, 0, 0), nil)
	anchor := f.goCost(utcMs(2026, 3, 31, 8, 30, 0, 0), 1)
	f.goCost(utcMs(2026, 7, 15, 9, 0, 0, 0), 3)
	f.db.Close()

	fp, err := statOpenCodeDBFingerprint(f.path)
	if err != nil {
		t.Fatalf("stat fingerprint: %v", err)
	}
	nowMs := utcMs(2026, 7, 15, 12, 0, 0, 0)
	// sinceMs is the old partial bound, not the start of the history. The
	// events are a full stand-in (9 and 100) that omits the real 1 and 3.
	payload := map[string]any{
		"dbPath": f.path,
		"anchor": map[string]any{
			"dbIdentity": oldest,
			"messageID":  anchor,
			"createdMs":  utcMs(2026, 3, 31, 8, 30, 0, 0),
		},
		"scan": map[string]any{
			"fingerprint": map[string]any{
				"dbSize":   fp.DBSize,
				"dbModNs":  fp.DBModNs,
				"walSize":  fp.WALSize,
				"walModNs": fp.WALModNs,
			},
			"readAtMs": nowMs,
			"sinceMs":  utcMs(2026, 6, 13, 12, 0, 0, 0),
			"events": []map[string]any{
				{"createdMs": utcMs(2026, 7, 15, 9, 0, 0, 0), "costUSD": 9.0},
				{"createdMs": utcMs(2026, 7, 15, 10, 0, 0, 0), "costUSD": 100.0},
			},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("encode old cache: %v", err)
	}
	statePath := openCodeGoStatePath(f.path)
	if err := os.MkdirAll(filepath.Dir(statePath), 0o755); err != nil {
		t.Fatalf("create state directory: %v", err)
	}
	if err := os.WriteFile(statePath, raw, 0o600); err != nil {
		t.Fatalf("write old cache: %v", err)
	}
	current, err := statOpenCodeDBFingerprint(f.path)
	if err != nil {
		t.Fatalf("restat fingerprint: %v", err)
	}
	if current != fp {
		t.Fatal("fingerprint changed before the idle poll")
	}

	assertMatchesLegacy(t, f.path, nowMs)
	assertMatchesLegacy(t, f.path, nowMs+30_000)
}
