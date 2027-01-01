/**
 * Tests for the better-ccflare cache, refresh lock and failure backoff. Every
 * cache lives under a test directory and the fetch is injected.
 */
package limits

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const ccflareTestURL = "http://ccflare.example.lan:8080"

// ccflareFake is an injected fetch that counts its calls.
type ccflareFake struct {
	calls int
	body  string
	err   error
}

func newCcflareFake() *ccflareFake {
	return &ccflareFake{body: "[" +
		ccflareAccountJSON(ccflareIDA, "account-a", `{"five_hour":{"utilization":40},"seven_day":{"utilization":26},"limits":[{"kind":"weekly_scoped","percent":9,"scope":{"model":{"display_name":"Fable"}}}]}`) + "," +
		ccflareAccountJSON(ccflareIDB, "account-b", `{"seven_day":{"utilization":70}}`) +
		"]"}
}

func (f *ccflareFake) collect(url, path string, nowMs int64) []ProviderLimits {
	return CollectCcflareAccounts(nowMs, CollectCcflareOptions{URL: url, CachePath: path, Fetch: func(string) ([]byte, error) {
		f.calls++
		return []byte(f.body), f.err
	}})
}

func ccflareCachePath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "ccflare-accounts.json")
}

func assertNoCcflareFile(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a cache file was written (stat err %v)", err)
	}
}

// assertCcflareBlank checks rows that name accounts but show no reading.
func assertCcflareBlank(t *testing.T, rows []ProviderLimits, note string, labels ...string) {
	t.Helper()
	var got []string
	for _, row := range rows {
		got = append(got, row.Label)
		if row.HasWindows() || row.NoReadingYet || row.Note == nil || *row.Note != note {
			t.Errorf("%s: want no windows and note %q, got %+v", row.Label, note, row)
		}
		if row.Family != "claude" || row.Source != "better-ccflare" || !row.Configured {
			t.Errorf("%s: identity = %+v", row.Label, row)
		}
	}
	if !reflect.DeepEqual(got, labels) {
		t.Errorf("labels = %v, want %v", got, labels)
	}
}

func TestCcflare_EmptyURLDoesNothing(t *testing.T) {
	fake, path := newCcflareFake(), ccflareCachePath(t)
	if rows := fake.collect("  ", path, ccflareNow); rows != nil || fake.calls != 0 {
		t.Errorf("rows = %+v, calls = %d", rows, fake.calls)
	}
	assertNoCcflareFile(t, path)
	assertNoCcflareFile(t, path+".lock")
}

func TestCcflareCache_SuccessIsReusedFor90Seconds(t *testing.T) {
	fake, path := newCcflareFake(), ccflareCachePath(t)
	first := fake.collect(ccflareTestURL, path, ccflareNow)
	replayed := fake.collect(ccflareTestURL+"/", path, ccflareNow+89_999)
	if fake.calls != 1 || len(first) != 2 || !reflect.DeepEqual(first, replayed) {
		t.Fatalf("calls = %d\nfirst  %+v\nreplay %+v", fake.calls, first, replayed)
	}
	if rows := fake.collect(ccflareTestURL, path, ccflareNow+90_000); fake.calls != 2 || rows[0].FetchedAtMs != ccflareNow+90_000 {
		t.Fatalf("calls = %d, rows = %+v, want one refetch at the TTL", fake.calls, rows)
	}
}

func TestCcflareCache_FailureClearsWindowsAndBacksOffFor300Seconds(t *testing.T) {
	fake, path := newCcflareFake(), ccflareCachePath(t)
	good := fake.collect(ccflareTestURL, path, ccflareNow)

	failedAt := ccflareNow + 90_000
	fake.err = ccflareStatusError(503)
	labels := []string{"ccflare account-a", "ccflare account-b"}
	rows := fake.collect(ccflareTestURL, path, failedAt)
	assertCcflareBlank(t, rows, "ccflare: HTTP 503", labels...)
	for i := range rows {
		if rows[i].ProviderID != good[i].ProviderID || rows[i].Account != good[i].Account {
			t.Errorf("row %d lost its identity: %+v", i, rows[i])
		}
	}

	assertCcflareBlank(t, fake.collect(ccflareTestURL, path, failedAt+299_999), "ccflare: HTTP 503", labels...)
	if fake.calls != 2 {
		t.Fatalf("calls = %d, a fresh failure was retried", fake.calls)
	}
	// A second failure still knows the accounts.
	assertCcflareBlank(t, fake.collect(ccflareTestURL, path, failedAt+300_000), "ccflare: HTTP 503", labels...)
	fake.err = nil
	recovered := fake.collect(ccflareTestURL, path, failedAt+600_000)
	if fake.calls != 4 || len(recovered) != 2 || !recovered[0].HasWindows() || recovered[0].Note != nil {
		t.Fatalf("calls = %d, rows = %+v, want windows again", fake.calls, recovered)
	}
}

func TestCcflareCache_FailureWithoutHistoryIsOneRow(t *testing.T) {
	fake, path := newCcflareFake(), ccflareCachePath(t)
	fake.err = ccflareStatusError(500)
	for _, at := range []int64{ccflareNow, ccflareNow + 1, ccflareNow + 300_000} {
		rows := fake.collect(ccflareTestURL, path, at)
		assertCcflareBlank(t, rows, "ccflare: HTTP 500", "ccflare")
		if rows[0].ProviderID != "claude-ccflare" {
			t.Errorf("ProviderID = %q", rows[0].ProviderID)
		}
	}
	if fake.calls != 2 {
		t.Fatalf("calls = %d, want the failure shared until its TTL", fake.calls)
	}
}

func TestCcflareCache_OtherURLIsNeverReused(t *testing.T) {
	const other = "http://other-proxy.example.lan"
	fake, path := newCcflareFake(), ccflareCachePath(t)
	fake.collect(ccflareTestURL, path, ccflareNow)

	fake.err = ccflareTimeoutError{}
	assertCcflareBlank(t, fake.collect(other, path, ccflareNow+1), "ccflare: timeout", "ccflare")

	fake.err, fake.body = nil, "["+ccflareAccountJSON(ccflareIDB, "elsewhere", `null`)+"]"
	rows := fake.collect(ccflareTestURL, path, ccflareNow+2)
	if fake.calls != 3 || len(rows) != 1 || rows[0].Label != "ccflare elsewhere" {
		t.Fatalf("calls = %d, rows = %+v, the other URL's entry was reused", fake.calls, rows)
	}
}

func TestCcflareCache_ClockSetBackByTheTTLRefetches(t *testing.T) {
	for name, tc := range map[string]struct {
		err error
		ttl int64
	}{
		"success": {nil, 90_000},
		"failure": {ccflareStatusError(500), 300_000},
	} {
		fake, path := newCcflareFake(), ccflareCachePath(t)
		fake.err = tc.err
		fake.collect(ccflareTestURL, path, ccflareNow)
		fake.collect(ccflareTestURL, path, ccflareNow-tc.ttl+1)
		if fake.calls != 1 {
			t.Fatalf("%s: calls = %d within the TTL", name, fake.calls)
		}
		fake.collect(ccflareTestURL, path, ccflareNow-tc.ttl)
		if fake.calls != 2 {
			t.Fatalf("%s: calls = %d, want a refetch", name, fake.calls)
		}
	}
}

// nowMs is taken at process start, so the collector that started first can
// reach the cache after one that started later has filled it.
func TestCcflareCache_StaggeredStartTimesFetchOnce(t *testing.T) {
	for name, fetchErr := range map[string]error{"success": nil, "failure": ccflareStatusError(500)} {
		path := ccflareCachePath(t)
		body := newCcflareFake().body
		var calls atomic.Int32
		var early []ProviderLimits
		var wg sync.WaitGroup
		var fetch func(string) ([]byte, error)
		collect := func(nowMs int64) []ProviderLimits {
			return CollectCcflareAccounts(nowMs, CollectCcflareOptions{URL: ccflareTestURL, CachePath: path, Fetch: fetch})
		}
		fetch = func(string) ([]byte, error) {
			if calls.Add(1) == 1 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					early = collect(ccflareNow)
				}()
				// Long enough for it to reach the lock.
				time.Sleep(100 * time.Millisecond)
			}
			return []byte(body), fetchErr
		}
		late := collect(ccflareNow + 2_000)
		wg.Wait()
		// And one that reads the cache only after the lock is free.
		after := collect(ccflareNow + 1)
		if got := calls.Load(); got != 1 {
			t.Errorf("%s: fetches = %d, want 1", name, got)
		}
		if !reflect.DeepEqual(early, late) || !reflect.DeepEqual(after, late) {
			t.Errorf("%s: rows differ:\nlate  %+v\nearly %+v\nafter %+v", name, late, early, after)
		}
	}
}

// Without a place to keep the result every refresh would hit the proxy.
func TestCcflareCache_UnwritableMeansNoFetch(t *testing.T) {
	const note = "ccflare: cache unavailable"
	refreshes := []int64{ccflareNow + 90_000, ccflareNow + 90_001, ccflareNow + 600_000}

	t.Run("without history", func(t *testing.T) {
		fake, path := newCcflareFake(), ccflareCachePath(t)
		// A directory where the cache file belongs cannot be replaced.
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, at := range refreshes {
			assertCcflareBlank(t, fake.collect(ccflareTestURL, path, at), note, "ccflare")
		}
		if fake.calls != 0 {
			t.Errorf("fetched %d times with an unwritable cache", fake.calls)
		}
	})
	t.Run("with a stale entry", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("needs a directory that refuses new files")
		}
		fake, path := newCcflareFake(), ccflareCachePath(t)
		fake.collect(ccflareTestURL, path, ccflareNow)
		if err := os.Chmod(filepath.Dir(path), 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(filepath.Dir(path), 0o700) })
		for _, at := range refreshes {
			assertCcflareBlank(t, fake.collect(ccflareTestURL, path, at), note, "ccflare account-a", "ccflare account-b")
		}
		if fake.calls != 1 {
			t.Errorf("fetched %d times with an unwritable cache", fake.calls-1)
		}
	})
}

func TestCcflareCache_FileIsPrivateAndHoldsNoURL(t *testing.T) {
	fake, path := newCcflareFake(), filepath.Join(t.TempDir(), "state", "ccflare-accounts.json")
	t.Setenv("USAGEBAR_CCFLARE_CACHE_PATH", path)
	fake.collect("http://secret-host.example.test:8080", "", ccflareNow)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the environment override was not used: %v", err)
	}
	if strings.Contains(string(raw), "secret-host") {
		t.Errorf("the cache file holds the url: %s", raw)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestCcflareCache_DefaultPathIsThePluginStateDirectory(t *testing.T) {
	t.Setenv("USAGEBAR_CCFLARE_CACHE_PATH", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	want := filepath.Join(os.Getenv("HOME"), ".claude", "herdr-usagebar", "ccflare-accounts.json")
	if got := newCcflareCache("", ccflareTestURL).path; got != want {
		t.Fatalf("path = %q, want %q", got, want)
	}
}

// Two collectors that both find the cache stale must share one request, for a
// success and for a failure.
func TestCcflareLock_ConcurrentCollectorsFetchOnce(t *testing.T) {
	for name, fetchErr := range map[string]error{"success": nil, "failure": ccflareStatusError(500)} {
		path := ccflareCachePath(t)
		body := newCcflareFake().body
		var calls atomic.Int32
		fetch := func(string) ([]byte, error) {
			calls.Add(1)
			// Long enough for the others to reach the lock.
			time.Sleep(100 * time.Millisecond)
			return []byte(body), fetchErr
		}
		results := make([][]ProviderLimits, 6)
		var wg sync.WaitGroup
		for i := range results {
			wg.Add(1)
			go func() {
				defer wg.Done()
				results[i] = CollectCcflareAccounts(ccflareNow, CollectCcflareOptions{URL: ccflareTestURL, CachePath: path, Fetch: fetch})
			}()
		}
		wg.Wait()
		if got := calls.Load(); got != 1 {
			t.Errorf("%s: fetches = %d, want 1", name, got)
		}
		for i, rows := range results {
			if !reflect.DeepEqual(rows, results[0]) {
				t.Errorf("%s: collector %d got %+v, collector 0 got %+v", name, i, rows, results[0])
			}
		}
	}
}

func TestCcflareLock_UnavailableMeansNoFetchAndNoWrite(t *testing.T) {
	// A directory where the lock file belongs cannot be opened as a lock.
	block := func(t *testing.T, path string) {
		t.Helper()
		_ = os.Remove(path + ".lock")
		if err := os.Mkdir(path+".lock", 0o700); err != nil {
			t.Fatal(err)
		}
	}
	const note = "ccflare: cache unavailable"

	t.Run("without history", func(t *testing.T) {
		fake, path := newCcflareFake(), ccflareCachePath(t)
		block(t, path)
		assertCcflareBlank(t, fake.collect(ccflareTestURL, path, ccflareNow), note, "ccflare")
		if fake.calls != 0 {
			t.Errorf("fetched %d times without the lock", fake.calls)
		}
		assertNoCcflareFile(t, path)
	})
	t.Run("with a stale entry", func(t *testing.T) {
		fake, path := newCcflareFake(), ccflareCachePath(t)
		fake.collect(ccflareTestURL, path, ccflareNow)
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		block(t, path)
		rows := fake.collect(ccflareTestURL, path, ccflareNow+90_000)
		assertCcflareBlank(t, rows, note, "ccflare account-a", "ccflare account-b")
		after, err := os.ReadFile(path)
		if err != nil || string(after) != string(before) || fake.calls != 1 {
			t.Errorf("calls = %d, err = %v, cache changed = %v", fake.calls, err, string(after) != string(before))
		}
	})
}
