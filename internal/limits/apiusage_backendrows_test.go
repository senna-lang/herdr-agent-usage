/**
 * OpenCode's shared backend scan against the legacy per-backend reader.
 */
package limits

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// legacyBackendRowsSQL is the original per-backend full-scan query, verbatim.
const legacyBackendRowsSQL = `SELECT data, CAST(COALESCE(json_extract(data, '$.time.created'), time_created) AS INTEGER) AS created
		 FROM message
		 WHERE json_valid(data)
		   AND json_extract(data, '$.role') = 'assistant'
		   AND json_extract(data, '$.providerID') = ?
		   AND CAST(COALESCE(json_extract(data, '$.time.created'), time_created) AS INTEGER) BETWEEN ? AND ?`

// legacyDecodeBackendRows is the original decoder, verbatim apart from its
// name and the query living in a const.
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

func newBackendRowsDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "opencode.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open fixture opencode.db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	for _, stmt := range backendRowsSchema {
		execBackendRowsFixture(t, db, stmt)
	}
	return db, dbPath
}

func execBackendRowsFixture(t *testing.T, db *sql.DB, stmt string, args ...any) {
	t.Helper()
	if _, err := db.Exec(stmt, args...); err != nil {
		t.Fatalf("execute fixture SQL: %v", err)
	}
}

// backendRowsNowMs is the fixed "now" of the equivalence fixture.
const backendRowsNowMs int64 = 1_800_000_000_000
const secondaryFixtureBackend = `custom-"gateway"`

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
		{"ses_b", assistant(secondaryFixtureBackend, "small", now-6*hour, 32, 0.008), now - 6*hour},
		{"ses_a", assistant("deepseek", "chat", now-3*hour, 71.1, 0.0099), now - 3*hour},
		{"ses_b", assistant("deepseek", "chat", now-2*hour, 12.9, 0.0001), now - 2*hour},
		// Window edges. The 30-day edge is inclusive; one millisecond earlier
		// is out. The 24-hour edge is the same pair for the short window.
		{"ses_a", assistant("deepseek", "chat", start30, 9.5, 0.001), start30},
		{"ses_b", assistant("deepseek", "chat", start30-1, 9.5, 0.001), start30 - 1},
		{"ses_a", assistant(secondaryFixtureBackend, "large", now-2*hour, 26, 0.016), now - 2*hour},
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
		{"ses_b", `{"role":"assistant","providerID":"deepseek","time":{"created":"not-a-time"}}`, now - hour},
		{"ses_a", assistant("deepseek", "chat", now-10*hour, 33.3, 0.0007), now - 10*hour},
		{"ses_b", assistant("deepseek", "reasoner", now-30*hour, 21.1, 0.0005), now - 30*hour},
	}
	for i, r := range rows {
		// Ids sort against insertion order, so neither the rowid order nor
		// the id tiebreak of the index agrees with the other.
		id := fmt.Sprintf("msg_%03d", len(rows)-i)
		execBackendRowsFixture(t, db,
			`INSERT INTO message (id, session_id, time_created, time_updated, data) VALUES (?, ?, ?, ?, ?)`,
			id, r.session, r.column, r.column, r.data)
	}
}

func TestDecodeBackendRows_MatchesPerBackendFullScanReader(t *testing.T) {
	db, _ := newBackendRowsDB(t)
	seedBackendRows(t, db)
	backendIDs := []string{secondaryFixtureBackend, "deepseek"}
	shareStart := WindowStartMs(backendRowsNowMs, APIShareWindowMinutes)

	for _, window := range []struct {
		name    string
		minutes int
	}{
		{"30 days", APIUsageWindowMinutes[2]},
		{"24 hours", APIShareWindowMinutes},
	} {
		t.Run(window.name, func(t *testing.T) {
			start := WindowStartMs(backendRowsNowMs, window.minutes)
			got := decodeBackendRows(db, backendIDs, start, backendRowsNowMs)
			if len(got) != len(backendIDs) {
				t.Fatalf("decoded backends = %v; want only %q", got, backendIDs)
			}
			for _, backendID := range backendIDs {
				want := legacyDecodeBackendRows(db, backendID, start, backendRowsNowMs)
				if len(want) == 0 {
					t.Fatalf("legacy reader found no fixture rows for %q", backendID)
				}
				// Compare rowid sequence exactly: summing floats is order-sensitive.
				usage := got[backendID]
				if !slices.Equal(usage.rows, want) {
					t.Errorf("%s rows = %+v; want %+v", backendID, usage.rows, want)
				}
				var wantShareTokens float64
				for _, r := range legacyDecodeBackendRows(db, backendID, shareStart, backendRowsNowMs) {
					wantShareTokens += r.Tokens
				}
				if usage.shareTokens != wantShareTokens {
					t.Errorf("%s share tokens = %v; want %v", backendID, usage.shareTokens, wantShareTokens)
				}
			}
		})
	}
}

func TestDecodeBackendRows_WindowEdgesAreInclusive(t *testing.T) {
	db, _ := newBackendRowsDB(t)
	seedBackendRows(t, db)

	start := WindowStartMs(backendRowsNowMs, APIUsageWindowMinutes[2])
	got := decodeBackendRows(db, []string{"deepseek"}, start, backendRowsNowMs)["deepseek"].rows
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

func newOpenCodePayAsYouGoFixture(t *testing.T) (*sql.DB, OpenPaneSnapshot) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("HERDR_PLUGIN_CONFIG_DIR", home)
	db, dbPath := newBackendRowsDB(t)
	t.Setenv("OPENCODE_DB", dbPath)
	const sessionID = "ses_open"
	writeOpenCodeSession(t, filepath.Dir(dbPath), sessionID, "/project")
	return db, OpenPaneSnapshot{Agent: "opencode", PaneID: "open", Label: "OpenCode", SessionID: new(sessionID)}
}

func assertBackendRowsPaneShares(t *testing.T, activity *ProviderPaneActivity, pane OpenPaneSnapshot) {
	t.Helper()
	want := []PaneActivityShare{
		{PaneID: pane.PaneID, Label: pane.Label, Tokens: 30, SharePercent: 75},
		{PaneID: OtherPaneID, Label: OtherLabel, Tokens: 10, SharePercent: 25},
	}
	if activity == nil || activity.WindowMinutes != APIShareWindowMinutes ||
		activity.TotalTokens != 40 || !slices.Equal(activity.Panes, want) {
		t.Fatalf("24h pane activity = %+v; want 40 tokens and shares %+v", activity, want)
	}
}

func TestOpenCodePayAsYouGo_UsesBodyTimeAfterWriterUpsert(t *testing.T) {
	db, pane := newOpenCodePayAsYouGoFixture(t)
	const insertMessage = `INSERT INTO message (id, session_id, time_created, time_updated, data) VALUES (?, ?, ?, ?, ?)`
	now := backendRowsNowMs
	recent := now - 60_000
	stale := now - 31*24*3_600_000
	assistant := func(created, tokens int64, cost float64) string {
		return fmt.Sprintf(`{"role":"assistant","providerID":"deepseek","modelID":"chat","time":{"created":%d},"tokens":{"input":%d},"cost":%v}`, created, tokens, cost)
	}
	execBackendRowsFixture(t, db, insertMessage,
		"msg_open", *pane.SessionID, recent, recent, assistant(recent, 30, 0.125))
	execBackendRowsFixture(t, db, insertMessage,
		"msg_closed", "ses_closed", stale, stale, assistant(stale, 10, 0.25))
	// The writer's conflict update replaces the body, not the column time.
	execBackendRowsFixture(t, db, insertMessage+` ON CONFLICT (id) DO UPDATE SET data = excluded.data`,
		"msg_closed", "ses_closed", recent, recent, assistant(recent, 10, 0.25))

	const secondSession = "ses_second"
	second := OpenPaneSnapshot{Agent: "opencode", PaneID: "second", Label: "Second", SessionID: new(secondSession)}
	execBackendRowsFixture(t, db, `INSERT INTO session (id, directory, time_updated) VALUES (?, ?, ?)`,
		secondSession, "/second", now)
	execBackendRowsFixture(t, db, insertMessage, "msg_second", secondSession, recent, recent,
		fmt.Sprintf(`{"role":"assistant","providerID":"openai","modelID":"gpt","time":{"created":%d},"tokens":{"input":12},"cost":0.125}`, recent))
	execBackendRowsFixture(t, db, insertMessage, "msg_second_closed", "ses_second_closed", recent, recent,
		fmt.Sprintf(`{"role":"assistant","providerID":"openai","modelID":"gpt","time":{"created":%d},"tokens":{"input":8},"cost":0.125}`, recent))

	blocks := CollectAPIProviderUsage([]OpenPaneSnapshot{pane, second}, now)
	if len(blocks) != 2 || blocks[0].BackendID != "deepseek" || blocks[1].BackendID != "openai" {
		t.Fatalf("OpenCode Usage blocks = %+v; want deepseek then openai", blocks)
	}
	block := blocks[0]
	wantWindows := []APIUsageWindow{
		{WindowMinutes: 24 * 60, Tokens: 40, CostUSD: 0.375},
		{WindowMinutes: 7 * 24 * 60, Tokens: 40, CostUSD: 0.375},
		{WindowMinutes: 30 * 24 * 60, Tokens: 40, CostUSD: 0.375},
	}
	wantModels := []APIModelUsage{{ModelID: "chat", Tokens: 40, CostUSD: 0.375}}
	if !slices.Equal(block.Windows, wantWindows) || !block.HasCost {
		t.Errorf("windows = %+v (HasCost=%v); want %+v with cost", block.Windows, block.HasCost, wantWindows)
	}
	if !slices.Equal(block.Models, wantModels) {
		t.Errorf("models = %+v; want %+v", block.Models, wantModels)
	}
	assertBackendRowsPaneShares(t, block.PaneActivity, pane)

	block = blocks[1]
	for i := range wantWindows {
		wantWindows[i].Tokens = 20
		wantWindows[i].CostUSD = 0.25
	}
	if !slices.Equal(block.Windows, wantWindows) || !slices.Equal(block.Models, []APIModelUsage{{ModelID: "gpt", Tokens: 20, CostUSD: 0.25}}) {
		t.Errorf("second backend reports windows %+v and models %+v; want 20 tokens / $0.25 for GPT", block.Windows, block.Models)
	}
	wantShares := []PaneActivityShare{
		{PaneID: second.PaneID, Label: second.Label, Tokens: 12, SharePercent: 60},
		{PaneID: OtherPaneID, Label: OtherLabel, Tokens: 8, SharePercent: 40},
	}
	if activity := block.PaneActivity; activity == nil || activity.TotalTokens != 20 || !slices.Equal(activity.Panes, wantShares) {
		t.Errorf("second backend pane activity = %+v; want 20 tokens and shares %+v", activity, wantShares)
	}
}

func TestOpenCodePayAsYouGo_SharesUseSingleSnapshot(t *testing.T) {
	db, pane := newOpenCodePayAsYouGoFixture(t)
	execBackendRowsFixture(t, db, `PRAGMA journal_mode = WAL`)
	now := backendRowsNowMs
	execBackendRowsFixture(t, db, `INSERT INTO message (id, session_id, time_created, time_updated, data) VALUES
		('msg_open', ?, ?, ?, '{"role":"assistant","providerID":"deepseek","tokens":{"input":30}}'),
		('msg_closed', 'ses_closed', ?, ?, '{"role":"assistant","providerID":"deepseek","tokens":{"input":10}}')`,
		*pane.SessionID, now, now, now, now)

	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	usage := decodeBackendRows(tx, []string{"deepseek"}, WindowStartMs(now, 30*24*60), now)["deepseek"]
	execBackendRowsFixture(t, db, `UPDATE message SET data=json_set(data, '$.tokens.input', 40) WHERE id='msg_open'`)
	block := buildAPIProviderUsage(tx, "deepseek", []OpenPaneSnapshot{pane}, usage, now)
	if block == nil {
		t.Fatal("missing OpenCode Usage block")
	}
	assertBackendRowsPaneShares(t, block.PaneActivity, pane)
}

func TestOpenCodePayAsYouGo_DuplicateBodyTimesUseSQLForShareDenominator(t *testing.T) {
	db, pane := newOpenCodePayAsYouGoFixture(t)
	now := backendRowsNowMs
	start := WindowStartMs(now, APIShareWindowMinutes)
	insert := func(id, session string, first, last, tokens int64) {
		t.Helper()
		data := fmt.Sprintf(`{"role":"assistant","providerID":"deepseek","modelID":"chat","time":{"created":%d,"created":%d},"tokens":{"input":%d}}`, first, last, tokens)
		execBackendRowsFixture(t, db, `INSERT INTO message (id, session_id, time_created, time_updated, data) VALUES (?, ?, ?, ?, ?)`,
			id, session, first, first, data)
	}
	insert("msg_open", *pane.SessionID, now, now, 30)
	// SQLite uses the first key; encoding/json uses the last. Exercise both
	// directions across the inclusive share-window boundary.
	insert("msg_sql_only", "ses_closed", start, start-1, 10)
	insert("msg_go_only", "ses_closed", start-1, start, 20)

	blocks := CollectAPIProviderUsage([]OpenPaneSnapshot{pane}, now)
	if len(blocks) != 1 {
		t.Fatalf("OpenCode Usage blocks = %+v; want one backend", blocks)
	}
	if got := blocks[0].Windows[0].Tokens; got != 50 {
		t.Errorf("24h spend tokens = %v; want 50 using decoded timestamps", got)
	}
	assertBackendRowsPaneShares(t, blocks[0].PaneActivity, pane)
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

func TestOpenCodeBackendRowsSQL_ScansMessageOnceWithoutSorting(t *testing.T) {
	for _, fixture := range []struct {
		name       string
		staleStats bool
		noIndex    bool
	}{
		{name: "no statistics"},
		{name: "stale statistics", staleStats: true},
		{name: "no secondary index", noIndex: true},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			db, _ := newBackendRowsDB(t)
			if fixture.noIndex {
				execBackendRowsFixture(t, db, `DROP INDEX message_session_time_created_id_idx`)
			}

			insertMessages := func(from, through int) {
				t.Helper()
				execBackendRowsFixture(t, db, `WITH RECURSIVE n(i) AS (
				    VALUES (?) UNION ALL SELECT i+1 FROM n WHERE i < ?
				)
				INSERT INTO message (id, session_id, time_created, time_updated, data)
				SELECT 'msg_' || i, 'ses_' || (i % 2), ?, ?,
				       '{"role":"assistant","providerID":"deepseek","tokens":{"input":1}}'
				FROM n`, from, through, backendRowsNowMs, backendRowsNowMs)
			}
			first := 1
			if fixture.staleStats {
				insertMessages(1, 3)
				execBackendRowsFixture(t, db, `ANALYZE`)
				first = 4
			}
			insertMessages(first, 777)

			start := WindowStartMs(backendRowsNowMs, APIUsageWindowMinutes[2])
			details := planDetails(t, db, openCodeBackendRowsSQL, `["deepseek","openai"]`, start, backendRowsNowMs)
			accesses := 0
			for _, detail := range details {
				words := strings.Fields(detail)
				// Count both scan and seek operations, including secondary
				// indexes. The bound JSON list is not a message-tree access.
				if len(words) >= 2 && (words[0] == "SCAN" || words[0] == "SEARCH") && words[1] != "json_each" {
					accesses++
				}
				if strings.Contains(detail, "CORRELATED") ||
					(strings.Contains(detail, "TEMP B-TREE") && strings.Contains(detail, "ORDER BY")) {
					t.Fatalf("plan repeats work or sorts rows:\n%s", strings.Join(details, "\n"))
				}
			}
			if accesses != 1 {
				t.Fatalf("plan has %d message-tree accesses; want 1:\n%s", accesses, strings.Join(details, "\n"))
			}
			usage := decodeBackendRows(db, []string{"deepseek", "openai"}, start, backendRowsNowMs)["deepseek"]
			if got := len(usage.rows); got != 777 {
				t.Errorf("rows returned with this schema and statistics = %d; want 777", got)
			}
		})
	}
}
