/**
 * Shared cache and refresh lock of the better-ccflare source.
 *
 * Every display refresh of every process collects, so the proxy is asked at
 * most once per TTL per machine. One owner-only file holds the rows last
 * shown, for successes and failures alike (quotaCache holds only one account).
 * The entry names its proxy by a digest of the URL, and an entry of another
 * proxy is never read.
 */
package limits

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/fsutil"
)

const (
	ccflareCacheSuccessTTLMs = 90_000
	// Failures back off longer, so a broken proxy is not hammered.
	ccflareCacheFailureTTLMs = 300_000
	// The holder's request is bounded by the fetch timeout. A longer wait means
	// the holder is stuck.
	ccflareLockWait = ccflareFetchTimeout + 5*time.Second
)

type ccflareCacheEntry struct {
	FetchedAtMs int64  `json:"fetchedAtMs"`
	URLKey      string `json:"urlKey"`
	Failed      bool   `json:"failed,omitempty"`
	// Rows of a failed attempt carry account names and a note, no windows.
	Rows []ProviderLimits `json:"rows,omitempty"`
}

// fresh reports whether the entry is within its TTL of nowMs on either side:
// collectors take nowMs at process start, so a slower one finds an entry a
// little newer than itself. It is false for the zero entry.
func (e ccflareCacheEntry) fresh(nowMs int64) bool {
	ttl := int64(ccflareCacheSuccessTTLMs)
	if e.Failed {
		ttl = ccflareCacheFailureTTLMs
	}
	age := nowMs - e.FetchedAtMs
	return e.FetchedAtMs > 0 && age > -ttl && age < ttl
}

type ccflareCache struct {
	path   string
	urlKey string
}

// newCcflareCache takes the path from override, then the environment, then the
// plugin state directory.
func newCcflareCache(override, baseURL string) ccflareCache {
	path := override
	if path == "" {
		path = os.Getenv("USAGEBAR_CCFLARE_CACHE_PATH")
	}
	if path == "" {
		path = filepath.Join(historyBaseDir(), "ccflare-accounts.json")
	}
	sum := sha256.Sum256([]byte(baseURL))
	return ccflareCache{path: path, urlKey: hex.EncodeToString(sum[:])}
}

// read returns this proxy's entry, fresh or not: a stale one still names the
// accounts.
func (c ccflareCache) read() ccflareCacheEntry {
	var entry ccflareCacheEntry
	raw, err := os.ReadFile(c.path)
	if err != nil || json.Unmarshal(raw, &entry) != nil || entry.URLKey != c.urlKey {
		return ccflareCacheEntry{}
	}
	return entry
}

// save replaces the cache file with entry under this proxy's key.
func (c ccflareCache) save(entry ccflareCacheEntry) error {
	entry.URLKey = c.urlKey
	raw, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	return fsutil.WritePrivateFile(c.path, raw)
}

// lock takes the cross-process refresh lock and returns its release.
func (c ccflareCache) lock() (release func(), err error) {
	if err := fsutil.MkdirPrivate(filepath.Dir(c.path)); err != nil {
		return nil, err
	}
	f, err := fsutil.OpenPrivateLock(c.path + ".lock")
	if err != nil {
		return nil, err
	}
	if err := fsutil.LockExclusiveFor(f, ccflareLockWait); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() {
		_ = fsutil.Unlock(f)
		_ = f.Close()
	}, nil
}
