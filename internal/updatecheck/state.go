package updatecheck

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/fsutil"
)

const (
	stateFileName = "update-check-state.json"
	// Use a different name so older versions cannot unlink the locked file.
	lockFileName = "update-check.flock"
)

// CheckInterval is the minimum interval between automatic checks.
const CheckInterval = 24 * time.Hour

// State records when GitHub was last contacted and which release has already
// produced a toast.
type State struct {
	LastCheckedAt         time.Time `json:"lastCheckedAt"`
	LatestNotifiedVersion string    `json:"latestNotifiedVersion,omitempty"`
}

func statePath(dir string) string { return filepath.Join(dir, stateFileName) }

func lockPath(dir string) string { return filepath.Join(dir, lockFileName) }

func readState(dir string) State {
	raw, err := os.ReadFile(statePath(dir))
	if err != nil {
		return State{}
	}
	var state State
	if json.Unmarshal(raw, &state) != nil {
		return State{}
	}
	return state
}

func writeState(dir string, state State) error {
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return fsutil.WritePrivateFile(statePath(dir), raw)
}

// acquireLock coalesces simultaneous checks without waiting. The lock file
// persists so all callers lock the same file; the OS releases the lock on exit.
func acquireLock(dir string) (func(), bool) {
	if err := fsutil.MkdirPrivate(dir); err != nil {
		return nil, false
	}
	f, err := fsutil.OpenPrivateLock(lockPath(dir))
	if err != nil {
		return nil, false
	}
	if err := fsutil.LockExclusive(f, false); err != nil {
		_ = f.Close()
		return nil, false
	}
	return func() {
		_ = fsutil.Unlock(f)
		_ = f.Close()
	}, true
}

func shouldCheck(state State, now time.Time, force bool) bool {
	return force || state.LastCheckedAt.IsZero() || now.Sub(state.LastCheckedAt) >= CheckInterval
}
