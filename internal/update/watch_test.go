/**
 * Tests for the idle $limit watcher lock and skip/tick loop.
 */
package update

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/fsutil"
)

func isolateWatch(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("USAGEBAR_STATE_DIR", dir)
	t.Setenv("USAGEBAR_WATCH_LOCK_PATH", filepath.Join(dir, watchLockName))
	t.Setenv("USAGEBAR_PANE_HEARTBEAT_PATH", filepath.Join(dir, heartbeatFileName))
}

func TestTryAcquireWatchLock_SecondInstanceLoses(t *testing.T) {
	isolateWatch(t)
	now := time.UnixMilli(1_700_000_000_000)
	first, ok := tryAcquireWatchLock(now)
	if !ok {
		t.Fatal("first acquire must succeed")
	}
	defer releaseWatchLock(first)
	if _, ok := tryAcquireWatchLock(now.Add(time.Second)); ok {
		t.Fatal("second live watcher must lose")
	}
}

func TestWatchAlreadyRunning(t *testing.T) {
	isolateWatch(t)
	now := time.UnixMilli(1_700_000_000_000)
	if WatchAlreadyRunning(now) {
		t.Fatal("missing lock is not running")
	}
	first, ok := tryAcquireWatchLock(now)
	if !ok {
		t.Fatal("acquire")
	}
	defer releaseWatchLock(first)
	if !WatchAlreadyRunning(now.Add(time.Second)) {
		t.Fatal("live lock must look running")
	}
	if WatchAlreadyRunning(now.Add(watchLockStale + time.Second)) {
		t.Fatal("stale lock must not look running")
	}
}

func TestTryAcquireWatchLock_StaleLockIsReclaimed(t *testing.T) {
	isolateWatch(t)
	now := time.UnixMilli(1_700_000_000_000)
	if err := os.WriteFile(watchLockPath(), []byte("stale\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stale := now.Add(-watchLockStale - time.Second)
	if err := os.Chtimes(watchLockPath(), stale, stale); err != nil {
		t.Fatal(err)
	}
	lock, ok := tryAcquireWatchLock(now)
	if !ok {
		t.Fatal("stale lock must be reclaimed")
	}
	releaseWatchLock(lock)
}

func TestWatchLoop_SecondAcquireDoesNotTick(t *testing.T) {
	ticks := 0
	watchLoop{
		now:   func() time.Time { return time.UnixMilli(1) },
		sleep: func(time.Duration) {},
		stop:  alreadyStopped(),
		tick:  func() { ticks++ },
		acquire: func(time.Time) (*os.File, bool) {
			return nil, false
		},
	}.run()
	if ticks != 0 {
		t.Fatalf("ticks=%d", ticks)
	}
}

func TestWatchLoop_SkipsThenTicks(t *testing.T) {
	now := time.UnixMilli(1_700_000_000_000)
	ticks := 0
	skips := 0
	sleeps := 0
	stop := make(chan struct{})
	watchLoop{
		now: func() time.Time { return now },
		sleep: func(d time.Duration) {
			if d != WatchRefreshInterval {
				t.Fatalf("slept %s", d)
			}
			sleeps++
			now = now.Add(d)
		},
		stop: stop,
		skip: func(time.Time) bool {
			skips++
			return skips == 1
		},
		tick: func() {
			ticks++
			close(stop)
		},
		acquire: func(time.Time) (*os.File, bool) { return nil, true },
		release: func(*os.File) {},
		touch:   func(*os.File, time.Time) {},
	}.run()
	if ticks != 1 || skips != 2 || sleeps != 1 {
		t.Fatalf("ticks=%d skips=%d sleeps=%d", ticks, skips, sleeps)
	}
}

func TestReleaseWatchLock_KeepsReclaimedLock(t *testing.T) {
	isolateWatch(t)
	now := time.UnixMilli(1_700_000_000_000)
	old, ok := tryAcquireWatchLock(now)
	if !ok {
		t.Fatal("first acquire must succeed")
	}
	later := now.Add(watchLockStale + time.Second)
	replacement, ok := tryAcquireWatchLock(later)
	if !ok {
		t.Fatal("stale lock must be reclaimed")
	}
	defer releaseWatchLock(replacement)
	if ownsWatchLock(old) {
		t.Fatal("reclaimed lock must not belong to the old watcher")
	}
	if !ownsWatchLock(replacement) {
		t.Fatal("replacement must own the lock")
	}
	releaseWatchLock(old)
	if !WatchAlreadyRunning(later) {
		t.Fatal("old watcher must not remove the replacement lock")
	}
}

// A displaced watcher's heartbeat must not make its replacement appear fresh.
func TestTouchWatchLock_OnlyTouchesAcquiredInode(t *testing.T) {
	isolateWatch(t)
	now := time.UnixMilli(1_700_000_000_000)
	old, ok := tryAcquireWatchLock(now)
	if !ok {
		t.Fatal("first acquire")
	}
	later := now.Add(watchLockStale + time.Second)
	replacement, ok := tryAcquireWatchLock(later)
	if !ok {
		t.Fatal("stale lock must be reclaimed")
	}
	defer releaseWatchLock(replacement)
	defer releaseWatchLock(old)

	touchWatchLock(old, later.Add(time.Minute))
	current, err := os.Stat(watchLockPath())
	if err != nil {
		t.Fatal(err)
	}
	if !current.ModTime().Equal(later) {
		t.Fatalf("replacement mtime = %s, want %s", current.ModTime(), later)
	}
	held, err := old.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if !held.ModTime().Equal(later.Add(time.Minute)) {
		t.Fatalf("old inode mtime = %s", held.ModTime())
	}
}

// A contender tries to take the guard after release checks ownership, before
// unlink. It must be excluded until release finishes, then acquire a new lock.
func TestReleaseWatchLock_SerializesReclaimAfterOwnershipCheck(t *testing.T) {
	isolateWatch(t)
	now := time.UnixMilli(1_700_000_000_000)
	old, ok := tryAcquireWatchLock(now)
	if !ok {
		t.Fatal("first acquire")
	}
	releaseWatchLockWithHook(old, func() {
		guard, err := os.OpenFile(watchLockPath()+".guard", os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer guard.Close()
		// Nonblocking flock makes this interleaving observable without
		// depending on goroutine scheduling or a timer.
		if err := fsutil.LockExclusive(guard, false); !errors.Is(err, fsutil.ErrLockBusy) {
			t.Fatalf("contender entered between ownership check and unlink: %v", err)
		}
	})
	replacement, ok := tryAcquireWatchLock(now.Add(watchLockStale + time.Second))
	if !ok {
		t.Fatal("contender could not acquire after release")
	}
	defer releaseWatchLock(replacement)
	if !ownsWatchLock(replacement) {
		t.Fatal("replacement lock was lost")
	}
}

func TestWatchLoop_ExitsAfterLockIsReclaimed(t *testing.T) {
	ticks := 0
	owned := true
	watchLoop{
		now:     func() time.Time { return time.UnixMilli(1) },
		sleep:   func(time.Duration) { owned = false },
		tick:    func() { ticks++ },
		acquire: func(time.Time) (*os.File, bool) { return nil, true },
		release: func(*os.File) {},
		touch:   func(*os.File, time.Time) {},
		owns:    func(*os.File) bool { return owned },
	}.run()
	if ticks != 1 {
		t.Fatalf("ticks=%d", ticks)
	}
}

func TestWatchLoop_BeatsOnlyAroundCollect(t *testing.T) {
	beats, stops := 0, 0
	skips := 0
	stop := make(chan struct{})
	watchLoop{
		now:   func() time.Time { return time.UnixMilli(1) },
		sleep: func(time.Duration) {},
		stop:  stop,
		skip: func(time.Time) bool {
			skips++
			return skips == 1
		},
		tick: func() {
			if beats != 1 || stops != 0 {
				t.Fatalf("collect ran outside the heartbeat: beats=%d stops=%d", beats, stops)
			}
			close(stop)
		},
		acquire: func(time.Time) (*os.File, bool) { return nil, true },
		release: func(*os.File) {},
		touch:   func(*os.File, time.Time) {},
		beat: func(*os.File) func() {
			beats++
			return func() { stops++ }
		},
	}.run()
	if beats != 1 || stops != 1 {
		t.Fatalf("beats=%d stops=%d", beats, stops)
	}
}

func alreadyStopped() <-chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}

func TestWatchLoop_LifecycleOrder(t *testing.T) {
	now := time.UnixMilli(1_700_000_000_000)
	lock := new(os.File)
	var events []string
	stop := make(chan struct{})
	skips := 0
	watchLoop{
		now:   func() time.Time { return now },
		sleep: func(time.Duration) { events = append(events, "sleep") },
		stop:  stop,
		acquire: func(time.Time) (*os.File, bool) {
			events = append(events, "acquire")
			return lock, true
		},
		release: func(f *os.File) {
			if f != lock {
				t.Error("released a handle other than the acquired lock")
			}
			events = append(events, "release")
		},
		owns: func(*os.File) bool {
			events = append(events, "owns")
			return true
		},
		touch: func(*os.File, time.Time) { events = append(events, "touch") },
		skip: func(time.Time) bool {
			skips++
			events = append(events, "skip")
			return skips == 1
		},
		beat: func(*os.File) func() {
			events = append(events, "beat")
			return func() { events = append(events, "beat-stop") }
		},
		tick: func() {
			events = append(events, "tick")
			close(stop)
		},
	}.run()
	want := []string{"acquire", "owns", "touch", "skip", "sleep", "owns", "touch", "skip", "beat", "tick", "beat-stop", "release"}
	if !slices.Equal(events, want) {
		t.Fatalf("events = %v, want %v", events, want)
	}
}

// Lock age is inclusive at watchLockStale: exactly that old, the holder still
// counts as running and must not be reclaimed; one second later it is stale.
func TestWatchLock_ExpiryBoundaryIsInclusive(t *testing.T) {
	isolateWatch(t)
	lockedAt := time.UnixMilli(1_700_000_000_000)
	if err := os.WriteFile(watchLockPath(), []byte("held\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(watchLockPath(), lockedAt, lockedAt); err != nil {
		t.Fatal(err)
	}
	atExpiry := lockedAt.Add(watchLockStale)
	if !WatchAlreadyRunning(atExpiry) {
		t.Fatal("lock exactly watchLockStale old must still look running")
	}
	if _, ok := tryAcquireWatchLock(atExpiry); ok {
		t.Fatal("lock exactly watchLockStale old must not be reclaimed")
	}
	info, err := os.Stat(watchLockPath())
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(lockedAt) {
		t.Fatalf("incumbent lock was modified: mtime=%v", info.ModTime())
	}
	pastExpiry := atExpiry.Add(time.Second)
	if WatchAlreadyRunning(pastExpiry) {
		t.Fatal("lock one second past watchLockStale must look stale")
	}
	lock, ok := tryAcquireWatchLock(pastExpiry)
	if !ok {
		t.Fatal("lock one second past watchLockStale must be reclaimed")
	}
	releaseWatchLock(lock)
}

func TestReleaseWatchLock_RemovesOwnedLock(t *testing.T) {
	isolateWatch(t)
	now := time.UnixMilli(1_700_000_000_000)
	lock, ok := tryAcquireWatchLock(now)
	if !ok {
		t.Fatal("acquire")
	}
	releaseWatchLock(lock)
	if _, err := os.Stat(watchLockPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("released lock still on disk: err=%v", err)
	}
	if WatchAlreadyRunning(now) {
		t.Fatal("released lock must not look running")
	}
}

func TestWatchLockPath_DefaultsAndOverrides(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	t.Setenv("USAGEBAR_STATE_DIR", "")
	t.Setenv("USAGEBAR_WATCH_LOCK_PATH", "")
	want := filepath.Join(home, ".claude", "herdr-usagebar", watchLockName)
	if got := watchLockPath(); got != want {
		t.Fatalf("default watchLockPath() = %q, want %q", got, want)
	}
	stateDir := t.TempDir()
	t.Setenv("USAGEBAR_STATE_DIR", stateDir)
	if got, want := watchLockPath(), filepath.Join(stateDir, watchLockName); got != want {
		t.Fatalf("state-dir watchLockPath() = %q, want %q", got, want)
	}
	explicit := filepath.Join(t.TempDir(), "explicit.lock")
	t.Setenv("USAGEBAR_WATCH_LOCK_PATH", explicit)
	if got := watchLockPath(); got != explicit {
		t.Fatalf("explicit watchLockPath() = %q, want %q", got, explicit)
	}
}
