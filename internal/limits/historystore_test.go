/**
 * Tests for usage-history persistence (historystore.go).
 */
package limits

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSaveLoadUsageHistory_ExplicitPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(t.TempDir(), "nested", "history.json")
	t.Setenv("USAGEBAR_HISTORY_PATH", path)
	want := UsageHistory{"k": {{T: histNow, Used: 42}}}

	SaveUsageHistory(want)

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("explicit path not written: %v", err)
	}
	var fromFile UsageHistory
	if err := json.Unmarshal(raw, &fromFile); err != nil || !reflect.DeepEqual(fromFile, want) {
		t.Fatalf("file=%v err=%v want %v", fromFile, err, want)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude")); !os.IsNotExist(err) {
		t.Fatalf("default location used despite USAGEBAR_HISTORY_PATH: %v", err)
	}
	if got := LoadUsageHistory(); !reflect.DeepEqual(got, want) {
		t.Fatalf("loaded %v want %v", got, want)
	}
}

func TestSaveLoadUsageHistory_DefaultLocation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USAGEBAR_HISTORY_PATH", "")
	want := UsageHistory{"k": {{T: histNow, Used: 7}}}

	SaveUsageHistory(want)

	path := filepath.Join(home, ".claude", "herdr-usagebar", "usage-history.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("default path not written: %v", err)
	}
	var fromFile UsageHistory
	if err := json.Unmarshal(raw, &fromFile); err != nil || !reflect.DeepEqual(fromFile, want) {
		t.Fatalf("file=%v err=%v want %v", fromFile, err, want)
	}
	if got := LoadUsageHistory(); !reflect.DeepEqual(got, want) {
		t.Fatalf("loaded %v want %v", got, want)
	}
}

func TestLoadUsageHistory_MissingOrInvalidIsEmpty(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "history.json")
	t.Setenv("USAGEBAR_HISTORY_PATH", path)
	// A valid save first, so a stale read after overwrite would be visible.
	SaveUsageHistory(UsageHistory{"k": {{T: histNow, Used: 1}}})

	for _, tc := range []struct {
		name string
		body string
	}{
		{"malformed", `{"k": [`},
		{"null", `null`},
		{"wrong shape", `[1,2]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			requireEmptyHistory(t, LoadUsageHistory())
		})
	}
	t.Run("missing", func(t *testing.T) {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		requireEmptyHistory(t, LoadUsageHistory())
	})
}

func requireEmptyHistory(t *testing.T, got UsageHistory) {
	t.Helper()
	if got == nil || len(got) != 0 {
		t.Fatalf("got %#v, want empty non-nil history", got)
	}
}
