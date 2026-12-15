/**
 * Public-contract test for BorrowWindows against a temporary OMP agent.db.
 *
 * The fixture is the minimal usage_history table that
 * internal/providers/omp/usagehistory.go selects from. USAGEBAR_OMP_AGENT_DB
 * points at it, so no real OMP state or configuration is read.
 */
package limitscore

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

const (
	borrowFixtureRecordedAtMs = int64(1785128400000)
	borrowFixtureResetsAtMs   = int64(1785146400000)
)

// writeBorrowFixtureDB writes an agent.db holding one usage_history row: an
// anthropic OAuth account at 25% of its 5h window. It returns the DB path.
func writeBorrowFixtureDB(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agent.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open fixture db: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("close fixture db: %v", err)
		}
	}()
	if _, err := db.Exec(`CREATE TABLE usage_history (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		recorded_at INTEGER NOT NULL,
		provider TEXT NOT NULL,
		account_key TEXT NOT NULL,
		email TEXT,
		account_id TEXT,
		limit_id TEXT NOT NULL,
		label TEXT NOT NULL,
		window_label TEXT,
		used_fraction REAL,
		status TEXT,
		resets_at INTEGER)`); err != nil {
		t.Fatalf("create usage_history: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO usage_history
		(recorded_at, provider, account_key, email, account_id, limit_id,
		 label, window_label, used_fraction, status, resets_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		borrowFixtureRecordedAtMs, "anthropic", "oauth|email:fixture@example.test",
		"fixture@example.test", "account-1", "anthropic:5h",
		"5h", "5h", 0.25, "ok", borrowFixtureResetsAtMs); err != nil {
		t.Fatalf("insert usage_history row: %v", err)
	}
	return path
}

func TestBorrowWindowsReadsSeededOMPUsageHistory(t *testing.T) {
	t.Setenv("USAGEBAR_OMP_AGENT_DB", writeBorrowFixtureDB(t))
	nowMs := borrowFixtureRecordedAtMs + 120_000

	t.Run("matching account borrows the recorded window", func(t *testing.T) {
		got := BorrowWindows("claude", "Claude", "account-1", nowMs)
		if got == nil {
			t.Fatal("BorrowWindows(account-1) = nil, want borrowed limits")
		}
		if got.Window(slotPrimary) == nil {
			t.Fatal("Primary = nil, want the anthropic:5h window")
		}
		if got.Window(slotPrimary).UsedPercentage != 25 {
			t.Errorf("Primary.UsedPercentage = %v, want 25", got.Window(slotPrimary).UsedPercentage)
		}
		if got.Source != "omp usage_history" {
			t.Errorf("Source = %q, want %q", got.Source, "omp usage_history")
		}
	})

	t.Run("other account is refused", func(t *testing.T) {
		if got := BorrowWindows("claude", "Claude", "account-2", nowMs); got != nil {
			t.Errorf("BorrowWindows(account-2) = %+v, want nil", got)
		}
	})
}
