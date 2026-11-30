/**
 * Tests that provider notify state persisted by WithLockedProviderState is read
 * back by the next locked call, so deduplication survives across runs.
 */
package ratelimit

import "testing"

const fixtureProviderKey = "fixture-provider"

// assertFixtureEntry checks the fixture entry's persisted fields and fails the
// test if any of them differ from what the first locked call stored.
func assertFixtureEntry(t *testing.T, label string, state ProviderNotifyStateMap, wantReset int64, wantBucket Bucket, wantFailed int) {
	t.Helper()
	if len(state) != 1 {
		t.Fatalf("%s: got %d entries, want 1: %+v", label, len(state), state)
	}
	got := state[fixtureProviderKey]
	if got == nil {
		t.Fatalf("%s: missing entry %q in %+v", label, fixtureProviderKey, state)
	}
	if got.ResetsAt != wantReset {
		t.Fatalf("%s: ResetsAt = %d, want %d", label, got.ResetsAt, wantReset)
	}
	if got.NotifiedBucket == nil || *got.NotifiedBucket != wantBucket {
		t.Fatalf("%s: NotifiedBucket = %v, want %v", label, got.NotifiedBucket, wantBucket)
	}
	if got.FailedNotifyAttempts != wantFailed {
		t.Fatalf("%s: FailedNotifyAttempts = %d, want %d", label, got.FailedNotifyAttempts, wantFailed)
	}
}

func TestWithLockedProviderState_PersistsEntryAcrossCalls(t *testing.T) {
	withTempStateDir(t)
	t.Setenv("USAGEBAR_PROVIDER_NOTIFY_PATH", "")

	const wantReset int64 = 1234567890
	const wantFailed = 2
	wantBucket := Bucket20

	first := WithLockedProviderState(func(current ProviderNotifyStateMap) ProviderNotifyStateMap {
		return ProviderNotifyStateMap{
			fixtureProviderKey: &WindowState{
				ResetsAt:             wantReset,
				NotifiedBucket:       &wantBucket,
				FailedNotifyAttempts: wantFailed,
			},
		}
	})
	assertFixtureEntry(t, "first call result", first, wantReset, wantBucket, wantFailed)

	var seen ProviderNotifyStateMap
	second := WithLockedProviderState(func(current ProviderNotifyStateMap) ProviderNotifyStateMap {
		seen = current
		return current
	})
	assertFixtureEntry(t, "second call input", seen, wantReset, wantBucket, wantFailed)
	assertFixtureEntry(t, "second call result", second, wantReset, wantBucket, wantFailed)
}
