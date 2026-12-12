package fsutil

import (
	"errors"
	"os"
	"time"
)

// ErrLockBusy reports that a non-blocking LockExclusive found the lock held.
var ErrLockBusy = errors.New("lock held by another process")

const lockRetryInterval = 20 * time.Millisecond

// LockExclusiveFor tries to acquire an exclusive advisory lock immediately,
// then retries only on contention. It returns ErrLockBusy when wait expires.
// A nonpositive wait allows only the initial attempt.
func LockExclusiveFor(f *os.File, wait time.Duration) error {
	deadline := time.Now().Add(wait)
	for {
		err := LockExclusive(f, false)
		if !errors.Is(err, ErrLockBusy) {
			return err
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return ErrLockBusy
		}
		time.Sleep(min(lockRetryInterval, remaining))
		if !time.Now().Before(deadline) {
			return ErrLockBusy
		}
	}
}
