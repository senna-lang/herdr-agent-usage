/**
 * Pure function that decides how a notification's delivery result maps to
 * the confirmed state.
 */
package ratelimit

// ApplyNotifyResult confirms the candidate when delivery succeeds or the retry
// budget is exhausted. A failed delivery keeps the previous state while retries
// remain, except on a forward window rollover, which starts a fresh budget.
// A delayed reading with an earlier reset time is not a rollover and therefore
// does not discard the newer state while retries remain.
func ApplyNotifyResult(previous *WindowState, candidate WindowState, shown bool) *WindowState {
	if shown {
		next := candidate
		next.FailedNotifyAttempts = 0
		return &next
	}

	if previous != nil && candidate.ResetsAt > previous.ResetsAt {
		previous = nil
	}

	attempts := 1
	if previous != nil {
		attempts = previous.FailedNotifyAttempts + 1
	}
	if attempts >= MaxFailedNotifyAttempts {
		next := candidate
		next.FailedNotifyAttempts = 0
		return &next
	}

	if previous == nil {
		return &WindowState{
			ResetsAt:             candidate.ResetsAt,
			NotifiedBucket:       nil,
			FailedNotifyAttempts: attempts,
		}
	}
	next := *previous
	next.FailedNotifyAttempts = attempts
	return &next
}
