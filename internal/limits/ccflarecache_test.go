/**
 * Tests for the better-ccflare cache, lock and failure backoff.
 *
 * The properties under test: the proxy is asked at most once per TTL per
 * machine (a counted injected fetch proves it), a failure replays its own
 * state rather than the old readings, and a cache entry never crosses to a
 * different proxy URL.
 *
 * Every test isolates the cache under t.TempDir(); none touches the real
 * home directory or the network.
 */
package limits

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const ccflareTestURL = "http://ccflare.example.lan:8080"

// ccflareTwoAccountsBody has two accounts that both carry windows, so a
// failure that leaked a reading would be visible.
var ccflareTwoAccountsBody = []byte("[" +
	ccflareAccountJSON(ccflareIDA, "account-a", `{"five_hour":{"utilization":40},"seven_day":{"utilization":26,"utilization_precise":25.6},"limits":[{"kind":"weekly_scoped","group":"weekly","scope":{"model":{"display_name":"Fable"}},"percent":9}]}`) + "," +
	ccflareAccountJSON(ccflareIDB, "account-b", `{"five_hour":null,"seven_day":{"utilization":70}}`) +
	"]")

// ccflareFake is an injected fetch that counts its calls.
type ccflareFake struct {
	calls int
	urls  []string
	body  []byte
	err   error
}

func (f *ccflareFake) fetch(baseURL string) ([]byte, error) {
	f.calls++
	f.urls = append(f.urls, baseURL)
	return f.body, f.err
}

func newCcflareFake() *ccflareFake { return &ccflareFake{body: ccflareTwoAccountsBody} }

func ccflareCachePath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "ccflare-accounts.json")
}

func collectCcflare(fake *ccflareFake, url, cachePath string, nowMs int64) []ProviderLimits {
	return CollectCcflareAccounts(nowMs, CollectCcflareOptions{URL: url, Fetch: fake.fetch, CachePath: cachePath})
}

func ccflareIDs(rows []ProviderLimits) string {
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ProviderID)
	}
	return strings.Join(ids, ",")
}

// assertCcflareFailureRows checks the shape of a failure: identity kept,
// not one window, and the class-bearing note.
func assertCcflareFailureRows(t *testing.T, rows []ProviderLimits, wantNote string, wantFetchedAt int64) {
	t.Helper()
	if len(rows) == 0 {
		t.Fatal("a failure must still produce a row")
	}
	for _, row := range rows {
		if row.HasWindows() || row.NoReadingYet {
			t.Errorf("%s: failure row carries a reading: %+v", row.ProviderID, row)
		}
		if row.Note == nil || *row.Note != wantNote {
			t.Errorf("%s: note = %v, want %q", row.ProviderID, row.Note, wantNote)
		}
		if row.Family != "claude" || !row.Configured || row.Source != "ccflare" {
			t.Errorf("%s: family/configured/source = %q/%v/%q", row.ProviderID, row.Family, row.Configured, row.Source)
		}
		if row.FetchedAtMs != wantFetchedAt {
			t.Errorf("%s: FetchedAtMs = %d, want %d", row.ProviderID, row.FetchedAtMs, wantFetchedAt)
		}
	}
}

func TestCollectCcflareAccounts_EmptyURLDoesNothing(t *testing.T) {
	for _, raw := range []string{"", "   ", "\t\n"} {
		fake, path := newCcflareFake(), ccflareCachePath(t)
		if rows := collectCcflare(fake, raw, path, ccflareNow); rows != nil {
			t.Errorf("url %q: rows = %+v, want nil", raw, rows)
		}
		if fake.calls != 0 {
			t.Errorf("url %q: fetched %d times", raw, fake.calls)
		}
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("url %q: a disabled source wrote a cache file (stat err %v)", raw, err)
		}
	}
}

func TestCollectCcflareAccounts_InvalidURLFailsWithoutRequest(t *testing.T) {
	for _, raw := range []string{"ftp://ccflare.example.lan", "ccflare.example.lan:8080", "http://", "not a url"} {
		t.Run(raw, func(t *testing.T) {
			fake, path := newCcflareFake(), ccflareCachePath(t)
			rows := collectCcflare(fake, raw, path, ccflareNow)
			if fake.calls != 0 {
				t.Fatalf("an invalid url made %d requests", fake.calls)
			}
			if len(rows) != 1 || rows[0].ProviderID != "claude-ccflare" {
				t.Fatalf("rows = %+v, want the single claude-ccflare row", rows)
			}
			if rows[0].Note == nil || *rows[0].Note != "[ccflare] url is invalid" {
				t.Errorf("note = %v", rows[0].Note)
			}
			if rows[0].HasWindows() || rows[0].Family != "claude" || !rows[0].Configured {
				t.Errorf("row = %+v", rows[0])
			}
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("an invalid url wrote a cache file (stat err %v)", err)
			}
		})
	}
}

func TestCcflareCache_FreshSuccessReplaysWithoutFetching(t *testing.T) {
	fake, path := newCcflareFake(), ccflareCachePath(t)
	first := collectCcflare(fake, ccflareTestURL, path, ccflareNow)
	if fake.calls != 1 || len(first) != 2 {
		t.Fatalf("first: calls = %d, rows = %d", fake.calls, len(first))
	}

	replayed := collectCcflare(fake, ccflareTestURL, path, ccflareNow+ccflareCacheSuccessTTLMs-1)
	if fake.calls != 1 {
		t.Fatalf("a fresh entry was refetched: calls = %d", fake.calls)
	}
	// The replay keeps the original fetch time: the reading is that old.
	if !reflect.DeepEqual(first, replayed) {
		t.Fatalf("replay differs from the fetched rows:\nfirst   %+v\nreplay  %+v", first, replayed)
	}
	if replayed[0].FetchedAtMs != ccflareNow {
		t.Errorf("FetchedAtMs = %d, want the entry's %d", replayed[0].FetchedAtMs, ccflareNow)
	}
	assertCcflareWindow(t, "replayed Secondary", replayed[0].Secondary, 25.6, 10080)
	if len(replayed[0].Extra) != 1 || replayed[0].Extra[0].ID != "weekly-scoped-fable" {
		t.Errorf("Extra did not survive the cache round trip: %+v", replayed[0].Extra)
	}
}

func TestCcflareCache_StaleSuccessRefetchesOnce(t *testing.T) {
	fake, path := newCcflareFake(), ccflareCachePath(t)
	collectCcflare(fake, ccflareTestURL, path, ccflareNow)

	later := ccflareNow + ccflareCacheSuccessTTLMs
	rows := collectCcflare(fake, ccflareTestURL, path, later)
	if fake.calls != 2 {
		t.Fatalf("calls = %d, want exactly one refetch at the TTL", fake.calls)
	}
	if rows[0].FetchedAtMs != later {
		t.Errorf("FetchedAtMs = %d, want the new fetch time %d", rows[0].FetchedAtMs, later)
	}
	collectCcflare(fake, ccflareTestURL, path, later+1)
	if fake.calls != 2 {
		t.Fatalf("the refreshed entry was not reused: calls = %d", fake.calls)
	}
}

func TestCcflareCache_EmptyAccountListIsAFreshAnswer(t *testing.T) {
	fake, path := &ccflareFake{body: []byte(`[]`)}, ccflareCachePath(t)
	if rows := collectCcflare(fake, ccflareTestURL, path, ccflareNow); len(rows) != 0 {
		t.Fatalf("rows = %+v", rows)
	}
	if rows := collectCcflare(fake, ccflareTestURL, path, ccflareNow+1); len(rows) != 0 || fake.calls != 1 {
		t.Fatalf("empty list refetched: calls = %d, rows = %+v", fake.calls, rows)
	}
}

func TestCcflareCache_URLChangeIgnoresOldEntry(t *testing.T) {
	fake, path := newCcflareFake(), ccflareCachePath(t)
	collectCcflare(fake, ccflareTestURL, path, ccflareNow)

	fake.body = []byte("[" + ccflareAccountJSON(ccflareIDB, "other-proxy-account", `{"seven_day":{"utilization":5}}`) + "]")
	rows := collectCcflare(fake, "http://other-proxy.example.lan", path, ccflareNow+1)
	if fake.calls != 2 {
		t.Fatalf("calls = %d, a different url must not reuse the entry", fake.calls)
	}
	if len(rows) != 1 || rows[0].AccountLabel != "other-proxy-account" {
		t.Fatalf("rows = %+v, want only the new proxy's account", rows)
	}
}

func TestCcflareCache_TrailingSlashAndSpacesShareOneEntry(t *testing.T) {
	fake, path := newCcflareFake(), ccflareCachePath(t)
	collectCcflare(fake, ccflareTestURL+"/", path, ccflareNow)
	collectCcflare(fake, "  "+ccflareTestURL+" ", path, ccflareNow+1)
	if fake.calls != 1 {
		t.Fatalf("calls = %d, equivalent urls must share the entry", fake.calls)
	}
	if fake.urls[0] != ccflareTestURL {
		t.Errorf("fetched %q, want the normalized %q", fake.urls[0], ccflareTestURL)
	}
}

func TestCcflareCache_FileHoldsNoURL(t *testing.T) {
	fake, path := newCcflareFake(), ccflareCachePath(t)
	collectCcflare(fake, "http://secret-host.example.test:8080", path, ccflareNow)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "secret-host") {
		t.Fatalf("the cache file leaks the url: %s", raw)
	}
}

func TestCcflareCache_FailureWithKnownAccountsKeepsIdentitiesWithoutWindows(t *testing.T) {
	fake, path := newCcflareFake(), ccflareCachePath(t)
	good := collectCcflare(fake, ccflareTestURL, path, ccflareNow)

	failedAt := ccflareNow + ccflareCacheSuccessTTLMs
	fake.err = ccflareTimeoutError{}
	rows := collectCcflare(fake, ccflareTestURL, path, failedAt)
	if fake.calls != 2 {
		t.Fatalf("calls = %d", fake.calls)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %+v, want one per known account", rows)
	}
	assertCcflareFailureRows(t, rows, "ccflare unreachable: timeout", failedAt)
	for i, row := range rows {
		want := good[i]
		if row.ProviderID != want.ProviderID || row.Label != want.Label || row.GroupLabel != want.GroupLabel ||
			row.AccountLabel != want.AccountLabel || row.ProfileID != want.ProfileID ||
			row.ProfileLabel != want.ProfileLabel || row.Account != want.Account {
			t.Errorf("row %d lost its identity:\ngot  %+v\nwant %+v", i, row, want)
		}
	}
}

func TestCcflareCache_FreshFailureReplaysItselfWithoutRefetching(t *testing.T) {
	fake, path := newCcflareFake(), ccflareCachePath(t)
	collectCcflare(fake, ccflareTestURL, path, ccflareNow)
	failedAt := ccflareNow + ccflareCacheSuccessTTLMs
	fake.err = &ccflareHTTPStatusError{Code: 503}
	collectCcflare(fake, ccflareTestURL, path, failedAt)

	// Inside the failure TTL: no request, and still the failure — not the
	// readings preserved beside it.
	rows := collectCcflare(fake, ccflareTestURL, path, failedAt+ccflareCacheFailureTTLMs-1)
	if fake.calls != 2 {
		t.Fatalf("a fresh failure was retried: calls = %d", fake.calls)
	}
	assertCcflareFailureRows(t, rows, "ccflare unreachable: HTTP 503", failedAt)

	// At the failure TTL the proxy is asked again, and a recovery shows real
	// windows again.
	fake.err = nil
	recovered := collectCcflare(fake, ccflareTestURL, path, failedAt+ccflareCacheFailureTTLMs)
	if fake.calls != 3 {
		t.Fatalf("calls = %d, want one retry at the failure TTL", fake.calls)
	}
	assertCcflareWindow(t, "recovered Secondary", recovered[0].Secondary, 25.6, 10080)
	if recovered[0].Note != nil {
		t.Errorf("recovered row still carries a note: %v", *recovered[0].Note)
	}
}

func TestCcflareCache_FailureTTLIsLongerThanSuccessTTL(t *testing.T) {
	// A failure that expired as fast as a success would hit a down proxy on
	// every pane event.
	if ccflareCacheFailureTTLMs <= ccflareCacheSuccessTTLMs {
		t.Fatalf("failure TTL %d must exceed success TTL %d", ccflareCacheFailureTTLMs, ccflareCacheSuccessTTLMs)
	}
	if got := time.Duration(ccflareCacheSuccessTTLMs) * time.Millisecond; got != 90*time.Second {
		t.Errorf("success TTL = %v, want 90s", got)
	}
	if got := time.Duration(ccflareCacheFailureTTLMs) * time.Millisecond; got != 300*time.Second {
		t.Errorf("failure TTL = %v, want 300s", got)
	}
}

func TestCcflareCache_RepeatedFailuresKeepTheKnownAccounts(t *testing.T) {
	fake, path := newCcflareFake(), ccflareCachePath(t)
	collectCcflare(fake, ccflareTestURL, path, ccflareNow)
	fake.err = errors.New("boom")

	at := ccflareNow + ccflareCacheSuccessTTLMs
	for range 3 {
		rows := collectCcflare(fake, ccflareTestURL, path, at)
		if got := ccflareIDs(rows); got != "claude-ccflare-"+ccflareIDA+",claude-ccflare-"+ccflareIDB {
			t.Fatalf("ids = %q, a repeated failure forgot the accounts", got)
		}
		assertCcflareFailureRows(t, rows, "ccflare unreachable: connection failed", at)
		at += ccflareCacheFailureTTLMs
	}
}

func TestCcflareCache_FailureWithoutHistoryIsOneGenericRow(t *testing.T) {
	fake, path := newCcflareFake(), ccflareCachePath(t)
	fake.err = &ccflareHTTPStatusError{Code: 500}
	rows := collectCcflare(fake, ccflareTestURL, path, ccflareNow)
	if len(rows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	assertCcflareFailureRows(t, rows, "ccflare unreachable: HTTP 500", ccflareNow)
	if rows[0].ProviderID != "claude-ccflare" || rows[0].Label != "ccflare" {
		t.Errorf("id/label = %q/%q", rows[0].ProviderID, rows[0].Label)
	}

	collectCcflare(fake, ccflareTestURL, path, ccflareNow+ccflareCacheFailureTTLMs-1)
	if fake.calls != 1 {
		t.Fatalf("a fresh failure was retried: calls = %d", fake.calls)
	}
}

func TestCcflareCache_FailureNeverBorrowsAnotherProxysAccounts(t *testing.T) {
	fake, path := newCcflareFake(), ccflareCachePath(t)
	collectCcflare(fake, ccflareTestURL, path, ccflareNow)

	fake.err = ccflareTimeoutError{}
	rows := collectCcflare(fake, "http://other-proxy.example.lan", path, ccflareNow+1)
	if len(rows) != 1 || rows[0].ProviderID != "claude-ccflare" {
		t.Fatalf("rows = %s, want the single generic row of the new proxy", ccflareIDs(rows))
	}
}

func TestCcflareCache_FailureClassesEndToEnd(t *testing.T) {
	leaky := "http://secret-host.example.test:8080/api/accounts"
	tests := []struct {
		name string
		body []byte
		err  error
		want string
	}{
		{"timeout", nil, ccflareTimeoutError{}, "ccflare unreachable: timeout"},
		{"http status", nil, &ccflareHTTPStatusError{Code: 502}, "ccflare unreachable: HTTP 502"},
		{"malformed json", []byte(`<html>502 Bad Gateway</html>`), nil, "ccflare unreachable: invalid response"},
		{"not an array", []byte(`{"error":"secret-body-text"}`), nil, "ccflare unreachable: invalid response"},
		{"refused", nil, errors.New("dial tcp " + leaky + ": connection refused"), "ccflare unreachable: connection failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake, path := &ccflareFake{body: tt.body, err: tt.err}, ccflareCachePath(t)
			rows := collectCcflare(fake, ccflareTestURL, path, ccflareNow)
			assertCcflareFailureRows(t, rows, tt.want, ccflareNow)
			note := *rows[0].Note
			for _, leak := range []string{"secret", "example.test", "<html>", "8080"} {
				if strings.Contains(note, leak) {
					t.Errorf("note %q leaks %q", note, leak)
				}
			}
		})
	}
}

func TestCcflareCache_PathResolution(t *testing.T) {
	envPath := ccflareCachePath(t)
	t.Setenv("USAGEBAR_CCFLARE_CACHE_PATH", envPath)

	fake := newCcflareFake()
	collectCcflare(fake, ccflareTestURL, "", ccflareNow)
	if _, err := os.Stat(envPath); err != nil {
		t.Fatalf("the env override was not used: %v", err)
	}

	explicit := ccflareCachePath(t)
	collectCcflare(fake, ccflareTestURL, explicit, ccflareNow)
	if _, err := os.Stat(explicit); err != nil {
		t.Fatalf("the explicit CachePath was not used: %v", err)
	}
}

func TestCcflareCache_DefaultPathLivesInTheHistoryDirectory(t *testing.T) {
	t.Setenv("USAGEBAR_CCFLARE_CACHE_PATH", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	want := filepath.Join(historyBaseDir(), "ccflare-accounts.json")
	if got := newCcflareCache("").path; got != want {
		t.Fatalf("default path = %q, want %q", got, want)
	}
}

func TestCcflareCache_CorruptFileIsRefetchedAndRepaired(t *testing.T) {
	fake, path := newCcflareFake(), ccflareCachePath(t)
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	rows := collectCcflare(fake, ccflareTestURL, path, ccflareNow)
	if fake.calls != 1 || len(rows) != 2 {
		t.Fatalf("calls = %d, rows = %d", fake.calls, len(rows))
	}
	collectCcflare(fake, ccflareTestURL, path, ccflareNow+1)
	if fake.calls != 1 {
		t.Fatalf("the repaired entry was not reused: calls = %d", fake.calls)
	}
}

func TestCcflareCacheEntryFresh(t *testing.T) {
	const key = "key"
	tests := []struct {
		name  string
		entry ccflareCacheEntry
		now   int64
		want  bool
	}{
		{"success inside TTL", ccflareCacheEntry{FetchedAtMs: 1000, URLKey: key, Outcome: quotaOutcomeFetched}, 1000 + ccflareCacheSuccessTTLMs - 1, true},
		{"success at TTL", ccflareCacheEntry{FetchedAtMs: 1000, URLKey: key, Outcome: quotaOutcomeFetched}, 1000 + ccflareCacheSuccessTTLMs, false},
		{"failure inside TTL", ccflareCacheEntry{FetchedAtMs: 1000, URLKey: key, Outcome: quotaOutcomeFailed, Failure: "timeout"}, 1000 + ccflareCacheFailureTTLMs - 1, true},
		{"failure at TTL", ccflareCacheEntry{FetchedAtMs: 1000, URLKey: key, Outcome: quotaOutcomeFailed, Failure: "timeout"}, 1000 + ccflareCacheFailureTTLMs, false},
		{"failure without a class", ccflareCacheEntry{FetchedAtMs: 1000, URLKey: key, Outcome: quotaOutcomeFailed}, 1001, false},
		{"other url", ccflareCacheEntry{FetchedAtMs: 1000, URLKey: "other", Outcome: quotaOutcomeFetched}, 1001, false},
		{"no url key", ccflareCacheEntry{FetchedAtMs: 1000, Outcome: quotaOutcomeFetched}, 1001, false},
		{"no outcome", ccflareCacheEntry{FetchedAtMs: 1000, URLKey: key}, 1001, false},
		{"unknown outcome", ccflareCacheEntry{FetchedAtMs: 1000, URLKey: key, Outcome: "weird"}, 1001, false},
		{"zero entry", ccflareCacheEntry{}, 1001, false},
		{"clock moved backwards", ccflareCacheEntry{FetchedAtMs: 1000, URLKey: key, Outcome: quotaOutcomeFetched}, 999, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.entry.fresh(key, tt.now); got != tt.want {
				t.Fatalf("fresh = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCcflareLock_SequentialCollectorsFetchOnce(t *testing.T) {
	fake, path := newCcflareFake(), ccflareCachePath(t)
	// Two separate collections, as two panes' collectors would run them.
	first := collectCcflare(fake, ccflareTestURL, path, ccflareNow)
	second := collectCcflare(fake, ccflareTestURL, path, ccflareNow+1_000)
	if fake.calls != 1 {
		t.Fatalf("calls = %d, want one fetch for two collectors inside the TTL", fake.calls)
	}
	if ccflareIDs(first) != ccflareIDs(second) {
		t.Errorf("collectors disagree: %s vs %s", ccflareIDs(first), ccflareIDs(second))
	}
}

func TestCcflareLock_ConcurrentCollectorsShareOneFetch(t *testing.T) {
	path := ccflareCachePath(t)
	var calls atomic.Int32
	fetch := func(string) ([]byte, error) {
		calls.Add(1)
		// Long enough for every other collector to reach the lock while the
		// holder is still fetching.
		time.Sleep(100 * time.Millisecond)
		return ccflareTwoAccountsBody, nil
	}
	const collectors = 6
	results := make([][]ProviderLimits, collectors)
	var wg sync.WaitGroup
	for i := range collectors {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = CollectCcflareAccounts(ccflareNow, CollectCcflareOptions{URL: ccflareTestURL, Fetch: fetch, CachePath: path})
		}()
	}
	wg.Wait()
	if got := calls.Load(); got != 1 {
		t.Fatalf("fetches = %d, concurrent collectors must share one request", got)
	}
	for i, rows := range results {
		if len(rows) != 2 || !rows[0].HasWindows() {
			t.Errorf("collector %d got %+v", i, rows)
		}
	}
}

func TestCcflareLock_UnusableLockDegradesToUnlockedFetch(t *testing.T) {
	fake, path := newCcflareFake(), ccflareCachePath(t)
	// A directory where the lock file belongs makes it impossible to open.
	if err := os.Mkdir(path+".lock", 0o700); err != nil {
		t.Fatal(err)
	}
	rows := collectCcflare(fake, ccflareTestURL, path, ccflareNow)
	if fake.calls != 1 || len(rows) != 2 {
		t.Fatalf("calls = %d, rows = %d, want a normal fetch without the lock", fake.calls, len(rows))
	}
}
