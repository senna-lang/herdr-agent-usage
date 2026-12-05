package fsutil

import "errors"

// ErrLockBusy reports that a non-blocking LockExclusive found the lock held.
var ErrLockBusy = errors.New("lock held by another process")
