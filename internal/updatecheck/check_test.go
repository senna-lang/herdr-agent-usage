package updatecheck

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/fsutil"
)

func TestParseVersion(t *testing.T) {
	got, err := ParseVersion("v1.2.3")
	if err != nil || got.String() != "v1.2.3" {
		t.Fatalf("ParseVersion = %#v, %v", got, err)
	}
	for _, raw := range []string{"v1.2", "v01.2.3", "v1.2.3-dev", ""} {
		if _, err := ParseVersion(raw); err == nil {
			t.Fatalf("ParseVersion(%q) succeeded", raw)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	tests := []struct {
		name string
		a    string
		b    string
		want int
	}{
		{name: "older major is smaller even with larger minor and patch", a: "v1.9.9", b: "v2.0.0", want: -1},
		{name: "newer major is greater even with smaller minor and patch", a: "v2.0.0", b: "v1.9.9", want: 1},
		{name: "identical releases are equal", a: "v1.2.3", b: "v1.2.3", want: 0},
		{name: "newer minor is greater even with smaller patch", a: "v1.3.0", b: "v1.2.9", want: 1},
		{name: "older minor is smaller even with larger patch", a: "v1.2.9", b: "v1.3.0", want: -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, err := ParseVersion(tt.a)
			if err != nil {
				t.Fatal(err)
			}
			b, err := ParseVersion(tt.b)
			if err != nil {
				t.Fatal(err)
			}
			if got := CompareVersions(a, b); got != tt.want {
				t.Fatalf("CompareVersions(%s, %s) = %d, want %d", tt.a, tt.b, got, tt.want)
			}
		})
	}
}

func TestRunSkipsFreshAutomaticCheck(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 7, 18, 12, 0, 0, 0, time.UTC)
	if err := writeState(dir, State{LastCheckedAt: now.Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	called := false
	result := Run(Options{CurrentVersion: "0.1.1", StateDir: dir, Now: now, FetchLatest: func(context.Context) (Release, error) {
		called = true
		return Release{}, nil
	}})
	if result.Checked || called || result.Err != nil {
		t.Fatalf("result=%+v called=%v", result, called)
	}
}

func TestRunChecksAutomaticallyAtIntervalBoundary(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 7, 18, 12, 0, 0, 0, time.UTC)
	if err := writeState(dir, State{LastCheckedAt: now.Add(-24 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	notified := false
	result := Run(Options{CurrentVersion: "0.1.1", StateDir: dir, Now: now, FetchLatest: func(context.Context) (Release, error) {
		return Release{TagName: "v0.1.1"}, nil
	}, Notify: func(_, _ string) bool {
		notified = true
		return true
	}})
	if !result.Checked || result.Update || result.Notification || notified || result.Err != nil {
		t.Fatalf("result=%+v notified=%v", result, notified)
	}
	if result.Current != "v0.1.1" || result.Latest != "v0.1.1" {
		t.Fatalf("Current=%q Latest=%q", result.Current, result.Latest)
	}
	if want := "https://github.com/senna-lang/herdr-agent-usage/releases/latest"; result.ReleaseURL != want {
		t.Fatalf("ReleaseURL=%q want %q", result.ReleaseURL, want)
	}
}

func TestRunCoalescesWhileLockIsHeld(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 7, 18, 12, 0, 0, 0, time.UTC)
	path := filepath.Join(dir, "update-check.flock")
	fetches, notifications := 0, 0
	options := Options{CurrentVersion: "0.1.1", StateDir: dir, Now: now, FetchLatest: func(context.Context) (Release, error) {
		fetches++
		return Release{TagName: "v0.2.0"}, nil
	}, Notify: func(_, _ string) bool {
		notifications++
		return true
	}}

	if !t.Run("held", func(t *testing.T) {
		f, err := fsutil.OpenPrivateLock(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := fsutil.LockExclusive(f, false); err != nil {
			t.Fatal(err)
		}

		for _, force := range []bool{false, true} {
			attempt := options
			attempt.Force = force
			result := Run(attempt)
			if result.Checked || result.Err != nil || fetches != 0 || notifications != 0 {
				t.Fatalf("force=%v result=%+v fetches=%d notifications=%d", force, result, fetches, notifications)
			}
			if _, err := os.Stat(statePath(dir)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("force=%v expected no state file, stat error=%v", force, err)
			}
		}
	}) {
		return
	}

	notify := options.Notify
	options.Notify = func(title, body string) bool {
		attempt := options
		attempt.Force = true
		attempt.Notify = nil
		if result := Run(attempt); result.Checked || result.Err != nil {
			t.Fatalf("forced check during notification = %+v", result)
		}
		return notify(title, body)
	}
	result := Run(options)
	if !result.Checked || result.Latest != "v0.2.0" || !result.Notification || result.Err != nil || fetches != 1 || notifications != 1 {
		t.Fatalf("after release: result=%+v fetches=%d notifications=%d", result, fetches, notifications)
	}
	if state := readState(dir); !state.LastCheckedAt.Equal(now) || state.LatestNotifiedVersion != "v0.2.0" {
		t.Fatalf("after release: state=%+v", state)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("lock file did not persist: %v", err)
	}
}

func TestRunIgnoresLegacyLockMarker(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 7, 18, 12, 0, 0, 0, time.UTC)
	path := filepath.Join(dir, "update-check.lock")
	const marker = "legacy marker"
	if err := os.WriteFile(path, []byte(marker), 0o600); err != nil {
		t.Fatal(err)
	}
	result := Run(Options{CurrentVersion: "0.1.1", StateDir: dir, Now: now, FetchLatest: func(context.Context) (Release, error) {
		return Release{TagName: "v0.2.0"}, nil
	}})
	if !result.Checked || result.Latest != "v0.2.0" || result.Err != nil {
		t.Fatalf("result=%+v", result)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != marker {
		t.Fatalf("legacy lock marker changed: contents=%q err=%v", got, err)
	}
}

func TestRunNotifiesOnlyOncePerRelease(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 7, 18, 12, 0, 0, 0, time.UTC)
	fetch := func(context.Context) (Release, error) {
		return Release{TagName: "v0.2.0", HTMLURL: "https://example.test/v0.2.0"}, nil
	}
	notifications := 0
	first := Run(Options{CurrentVersion: "0.1.1", StateDir: dir, Now: now, FetchLatest: fetch, Notify: func(_, _ string) bool { notifications++; return true }})
	if !first.Checked || !first.Update || !first.Notification || notifications != 1 {
		t.Fatalf("first=%+v notifications=%d", first, notifications)
	}
	second := Run(Options{CurrentVersion: "0.1.1", StateDir: dir, Force: true, Now: now.Add(time.Minute), FetchLatest: fetch, Notify: func(_, _ string) bool { notifications++; return true }})
	if !second.Update || second.Notification || notifications != 1 {
		t.Fatalf("second=%+v notifications=%d", second, notifications)
	}
}

func TestRunRetriesNotificationWhenToastIsUnavailable(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 7, 18, 12, 0, 0, 0, time.UTC)
	fetch := func(context.Context) (Release, error) { return Release{TagName: "v0.2.0"}, nil }
	first := Run(Options{CurrentVersion: "0.1.1", StateDir: dir, Now: now, FetchLatest: fetch, Notify: func(_, _ string) bool { return false }})
	if first.Notification {
		t.Fatalf("unexpected notification: %+v", first)
	}
	second := Run(Options{CurrentVersion: "0.1.1", StateDir: dir, Force: true, Now: now.Add(time.Minute), FetchLatest: fetch, Notify: func(_, _ string) bool { return true }})
	if !second.Notification {
		t.Fatalf("notification was not retried: %+v", second)
	}
}

func TestRunDoesNotPersistFailedCheck(t *testing.T) {
	dir := t.TempDir()
	result := Run(Options{CurrentVersion: "0.1.1", StateDir: dir, Now: time.Now(), FetchLatest: func(context.Context) (Release, error) {
		return Release{}, errors.New("offline")
	}})
	if result.Err == nil || !readState(dir).LastCheckedAt.IsZero() {
		t.Fatalf("result=%+v state=%+v", result, readState(dir))
	}
}

func TestStatePathUsesPluginConfigDirectory(t *testing.T) {
	dir := t.TempDir()
	if got, want := statePath(dir), filepath.Join(dir, stateFileName); got != want {
		t.Fatalf("statePath=%q want %q", got, want)
	}
}

func TestFetchLatestRelease(t *testing.T) {
	client := &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		if got := r.Header.Get("Accept"); got != "application/vnd.github+json" {
			t.Fatalf("Accept=%q", got)
		}
		if got := r.Header.Get("User-Agent"); got != "herdr-agent-usage-update-check" {
			t.Fatalf("User-Agent=%q", got)
		}
		return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Body: io.NopCloser(strings.NewReader(`{"tag_name":"v0.2.0","html_url":"https://example.test/v0.2.0"}`)), Header: make(http.Header)}, nil
	})}

	got, err := fetchLatestRelease(context.Background(), client, "https://example.test/latest")
	if err != nil || got.TagName != "v0.2.0" || got.HTMLURL != "https://example.test/v0.2.0" {
		t.Fatalf("fetchLatestRelease = %#v, %v", got, err)
	}
}

func TestFetchLatestReleaseRejectsUnexpectedStatus(t *testing.T) {
	client := &http.Client{Transport: roundTripper(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusForbidden, Status: "403 Forbidden", Body: io.NopCloser(strings.NewReader("forbidden")), Header: make(http.Header)}, nil
	})}
	if _, err := fetchLatestRelease(context.Background(), client, "https://example.test/latest"); err == nil {
		t.Fatal("fetchLatestRelease succeeded")
	}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (fn roundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }
