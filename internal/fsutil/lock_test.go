package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"
)

func openLockFile(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, PrivateFileMode)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

// Two handles on one file stand in for two processes: flock and LockFileEx
// both treat separate opens as separate holders.
func TestLockExclusiveExcludesOtherHolders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.lock")
	first, second := openLockFile(t, path), openLockFile(t, path)

	if err := LockExclusive(first, false); err != nil {
		t.Fatalf("first lock: %v", err)
	}
	if err := LockExclusive(second, false); !errors.Is(err, ErrLockBusy) {
		t.Fatalf("second lock while held = %v, want ErrLockBusy", err)
	}
	if err := Unlock(first); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	if err := LockExclusive(second, false); err != nil {
		t.Fatalf("second lock after unlock: %v", err)
	}
	_ = Unlock(second)
}

func TestLockExclusiveBlockingWaitsForRelease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "guard.lock")
	first, second := openLockFile(t, path), openLockFile(t, path)
	if err := LockExclusive(first, true); err != nil {
		t.Fatalf("first lock: %v", err)
	}
	acquired := make(chan error, 1)
	go func() { acquired <- LockExclusive(second, true) }()
	select {
	case err := <-acquired:
		t.Fatalf("blocking lock returned while held: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if err := Unlock(first); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	select {
	case err := <-acquired:
		if err != nil {
			t.Fatalf("blocking lock after release: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("blocking lock did not return after release")
	}
	_ = Unlock(second)
}

func TestTouchFileSetsModificationTime(t *testing.T) {
	f := openLockFile(t, filepath.Join(t.TempDir(), "watch.lock"))
	want := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := TouchFile(f, want); err != nil {
		t.Fatalf("touch: %v", err)
	}
	st, err := os.Stat(f.Name())
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if got := st.ModTime(); !got.Equal(want) {
		t.Fatalf("mtime = %v, want %v", got, want)
	}
}

func TestOpenPrivateExclusiveRefusesExistingAndAllowsRemoveWhileOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "watch.lock")
	f, err := OpenPrivateExclusive(path)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	defer f.Close()
	if _, err := OpenPrivateExclusive(path); !errors.Is(err, os.ErrExist) {
		t.Fatalf("second create = %v, want os.ErrExist", err)
	}
	// The watcher reclaims a stale lock by removing its path while the old
	// holder may still have it open, then creates a new file there.
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove while open: %v", err)
	}
	g, err := OpenPrivateExclusive(path)
	if err != nil {
		t.Fatalf("recreate after remove: %v", err)
	}
	_ = g.Close()
}

func TestOpenPrivateLockRejectsDanglingSymlink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "state.lock")
	const targetName = "target"
	if err := os.Symlink(targetName, link); err != nil {
		// ERROR_PRIVILEGE_NOT_HELD is only defined by syscall on Windows.
		const privilegeNotHeld = syscall.Errno(1314)
		if runtime.GOOS == "windows" && errors.Is(err, privilegeNotHeld) {
			t.Skipf("creating a symbolic link requires Windows symlink privilege: %v", err)
		}
		t.Fatalf("create dangling symlink: %v", err)
	}

	f, err := OpenPrivateLock(link)
	if f != nil {
		_ = f.Close()
	}
	if err == nil || f != nil {
		t.Errorf("OpenPrivateLock on a dangling symlink = (%v, %v), want nil file and an error", f, err)
	}
	if _, err := os.Lstat(filepath.Join(dir, targetName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("lstat target = %v, want os.ErrNotExist", err)
	}
	if got, err := os.Readlink(link); err != nil || got != targetName {
		t.Errorf("readlink = (%q, %v), want (%q, nil)", got, err, targetName)
	}
}
