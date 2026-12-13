/**
 * Persists the opencode-go state of each opencode.db next to
 * opencode-go-web.json. Every database gets its own file, named after a hash
 * of its absolute path, because OpenCode profiles each have a database and
 * concurrent refreshes of different profiles must not overwrite each other.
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

// openCodeGoStateDirEnv overrides the state directory (tests).
const openCodeGoStateDirEnv = "USAGEBAR_OPENCODE_GO_STATE_DIR"

// openCodeGoStateKey is the absolute form of dbPath, so relative and absolute
// spellings of one database share a state file.
func openCodeGoStateKey(dbPath string) string {
	if abs, err := filepath.Abs(dbPath); err == nil {
		return abs
	}
	return dbPath
}

func openCodeGoStatePath(dbPath string) string {
	dir := os.Getenv(openCodeGoStateDirEnv)
	if dir == "" {
		dir = historyBaseDir()
	}
	sum := sha256.Sum256([]byte(openCodeGoStateKey(dbPath)))
	return filepath.Join(dir, "opencode-go-db-"+hex.EncodeToString(sum[:8])+".json")
}

// statOpenCodeDBFingerprint stats the main database once, then its -wal file.
// ENOENT of the main file is returned. A missing -wal file is HasWAL false.
// Any other WAL error is returned so the caller skips the cache and still
// tries SQLite.
func statOpenCodeDBFingerprint(dbPath string) (openCodeDBFingerprint, error) {
	db, err := os.Stat(dbPath)
	if err != nil {
		return openCodeDBFingerprint{}, err
	}
	fingerprint := openCodeDBFingerprint{DBSize: db.Size(), DBModNs: db.ModTime().UnixNano()}
	wal, err := os.Stat(dbPath + "-wal")
	if err != nil {
		if os.IsNotExist(err) {
			return fingerprint, nil
		}
		return openCodeDBFingerprint{}, err
	}
	fingerprint.HasWAL = true
	fingerprint.WALSize = wal.Size()
	fingerprint.WALModNs = wal.ModTime().UnixNano()
	return fingerprint, nil
}

// loadOpenCodeGoState returns the stored state of dbPath; ok is false when
// none is stored or the file belongs to another path.
func loadOpenCodeGoState(dbPath string) (state openCodeGoState, ok bool) {
	raw, err := os.ReadFile(openCodeGoStatePath(dbPath))
	if err != nil {
		return openCodeGoState{}, false
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		return openCodeGoState{}, false
	}
	if state.Version != openCodeGoStateVersion || state.DBPath != openCodeGoStateKey(dbPath) || state.Events == nil || !filepath.IsAbs(state.DBPath) {
		return openCodeGoState{}, false
	}
	for _, event := range state.Events {
		if !isFiniteF(event.CostUSD) || event.CostUSD < 0 {
			return openCodeGoState{}, false
		}
	}
	return state, true
}

// saveOpenCodeGoState records the state of dbPath (best-effort: a failed
// write only means the next refresh reads the database again).
func saveOpenCodeGoState(dbPath string, state openCodeGoState) {
	state.Version = openCodeGoStateVersion
	state.DBPath = openCodeGoStateKey(dbPath)
	raw, err := json.Marshal(state)
	if err != nil {
		return
	}
	_ = fsutil.WritePrivateFile(openCodeGoStatePath(dbPath), raw)
}
