/**
 * Multi-account cache, lock and failure backoff for the better-ccflare source.
 *
 * better-ccflare is load-sensitive, and every pane status change collects,
 * so the rule is at most one request per TTL per machine. One file holds the
 * whole account list (the shared quotaCache is keyed by a single account and
 * cannot hold several), written owner-only. It is keyed by the hash of the
 * proxy URL, so pointing the config at another proxy never replays the
 * previous proxy's accounts.
 *
 * Outcomes are cached under separate TTLs, with the same rule as
 * quotacache.go: a failed attempt replays its own failure state, never the
 * last good readings, which are only preserved beside it to keep the
 * account identities stable. A cross-process lock makes concurrent
 * collectors share one fetch.
 */
package limits

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/senna-lang/herdr-agent-usage/internal/fsutil"
)

const (
	// A success is reused for as long as better-ccflare itself waits between
	// its own polls of Anthropic: asking more often only re-reads the same
	// numbers and loads the proxy.
	ccflareCacheSuccessTTLMs = 90_000
	// A failure is reused for longer, so an unreachable or misbehaving proxy
	// is not hammered on every pane event.
	ccflareCacheFailureTTLMs = 300_000
)

// ccflareCacheEntry is the whole cache file.
type ccflareCacheEntry struct {
	FetchedAtMs int64             `json:"fetchedAtMs"`
	URLKey      string            `json:"urlKey"`
	Outcome     quotaCacheOutcome `json:"outcome"`
	// Rows is the last good account list. A failed attempt leaves it
	// untouched so a later failure can still name the accounts.
	Rows []ProviderLimits `json:"rows,omitempty"`
	// Failure is the failure class ("timeout", "HTTP 503", …) of a failed
	// attempt; the note shown for it is derived from it on replay.
	Failure string `json:"failure,omitempty"`
}

type ccflareCache struct {
	path string
}

// newCcflareCache resolves the cache file: an explicit override first, then
// the environment, then the shared history directory.
func newCcflareCache(override string) ccflareCache {
	if override != "" {
		return ccflareCache{path: override}
	}
	if v := os.Getenv("USAGEBAR_CCFLARE_CACHE_PATH"); v != "" {
		return ccflareCache{path: v}
	}
	return ccflareCache{path: filepath.Join(historyBaseDir(), "ccflare-accounts.json")}
}

// ccflareURLKey identifies the proxy a cache entry was read from.
func ccflareURLKey(normalizedURL string) string {
	sum := sha256.Sum256([]byte(normalizedURL))
	return hex.EncodeToString(sum[:])
}

// fresh requires the entry to describe the same proxy and to be younger than
// its outcome's TTL. A clock that moved backwards makes the entry stale
// rather than eternally fresh, and a failed entry that names no class is
// refused: re-reading costs one request, replaying it would show a note
// without a cause.
func (e ccflareCacheEntry) fresh(urlKey string, nowMs int64) bool {
	if e.FetchedAtMs <= 0 || nowMs < e.FetchedAtMs {
		return false
	}
	if e.URLKey == "" || e.URLKey != urlKey {
		return false
	}
	switch e.Outcome {
	case quotaOutcomeFetched:
		return nowMs-e.FetchedAtMs < ccflareCacheSuccessTTLMs
	case quotaOutcomeFailed:
		return e.Failure != "" && nowMs-e.FetchedAtMs < ccflareCacheFailureTTLMs
	default:
		return false
	}
}

// read returns whatever is on disk, fresh or not: the last good rows of a
// stale entry are still needed to keep identities stable.
func (c ccflareCache) read() (ccflareCacheEntry, bool) {
	raw, err := os.ReadFile(c.path)
	if err != nil {
		return ccflareCacheEntry{}, false
	}
	var entry ccflareCacheEntry
	if err := json.Unmarshal(raw, &entry); err != nil {
		return ccflareCacheEntry{}, false
	}
	return entry, true
}

func (c ccflareCache) save(entry ccflareCacheEntry) {
	raw, err := json.Marshal(entry)
	if err != nil {
		return
	}
	_ = fsutil.WritePrivateFile(c.path, raw)
}

// lock takes the cross-process refresh lock and returns its release. The
// wait is blocking; the holder's fetch is bounded by the HTTP timeout. A lock
// that cannot be taken degrades to fetching unlocked — a possible duplicate
// request is better than showing nothing — and the returned release is then
// a no-op.
func (c ccflareCache) lock() (release func()) {
	noop := func() {}
	if err := fsutil.MkdirPrivate(filepath.Dir(c.path)); err != nil {
		return noop
	}
	f, err := fsutil.OpenPrivateLock(c.path + ".lock")
	if err != nil {
		return noop
	}
	if err := fsutil.LockExclusive(f, true); err != nil {
		_ = f.Close()
		return noop
	}
	return func() {
		_ = fsutil.Unlock(f)
		_ = f.Close()
	}
}
