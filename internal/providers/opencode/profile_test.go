/**
 * Tests OpenCode profile resolution keeps account data directories distinct.
 */
package opencode

import (
	"github.com/senna-lang/herdr-agent-usage/internal/fsutil"
	"testing"
)

func TestResolveProfiles_DefaultWhenNoSpecs(t *testing.T) {
	home := "/home/u"
	profiles := ResolveProfiles(nil, map[string]string{}, home)

	if len(profiles) != 1 {
		t.Fatalf("profile count = %d, want 1", len(profiles))
	}
	if got := profiles[0]; got.ID != DefaultProfileID || got.Label != DefaultProfileLabel || got.DataDir != fsutil.JoinHostForm(home, ".local", "share", "opencode") || !got.Implicit {
		t.Fatalf("default profile = %+v", got)
	}
}

func TestResolveProfiles_UsesXDGDefaultWhenConfigured(t *testing.T) {
	profiles := ResolveProfiles(nil, map[string]string{"XDG_DATA_HOME": "/data"}, "/home/u")

	if got := profiles[0].DataDir; got != "/data/opencode" {
		t.Fatalf("data dir = %q", got)
	}
}

func TestResolveProfiles_ConfiguredProfilesRemainDistinct(t *testing.T) {
	profiles := ResolveProfiles([]ProfileSpec{
		{ID: "personal", Label: "Personal", DataDir: "/data/personal"},
		{ID: "work", DataDir: "/data/work"},
	}, map[string]string{}, "/home/u")

	if len(profiles) != 2 {
		t.Fatalf("profile count = %d, want 2", len(profiles))
	}
	if got := profiles[0]; got.ID != "personal" || got.Label != "Personal" || got.DataDir != "/data/personal" || got.Implicit {
		t.Fatalf("first profile = %+v", got)
	}
	if got := profiles[1]; got.ID != "work" || got.Label != "work" || got.DataDir != "/data/work" || got.Implicit {
		t.Fatalf("second profile = %+v", got)
	}
}

func TestResolveProfiles_InvalidEntriesCannotCaptureAnotherDataDir(t *testing.T) {
	home := "/home/u"
	profiles := ResolveProfiles([]ProfileSpec{{ID: "work", DataDir: "relative"}}, map[string]string{}, home)

	if len(profiles) != 1 || profiles[0].Implicit {
		t.Fatalf("profiles = %+v, want non-implicit fallback default", profiles)
	}
	if got := profiles[0].DataDir; got != fsutil.JoinHostForm(home, ".local", "share", "opencode") {
		t.Fatalf("fallback data dir = %q", got)
	}
}

func TestResolveProfiles_RejectsDuplicateDataDirsAndIDs(t *testing.T) {
	specs := []ProfileSpec{
		{ID: "personal", DataDir: "/data/personal"},
		{ID: "personal", DataDir: "/data/work"},
		{ID: "work", DataDir: "/data/personal"},
		{ID: "other", DataDir: "/data/other"},
	}
	profiles := ResolveProfiles(specs, map[string]string{}, "/home/u")

	if len(profiles) != 2 || profiles[0].ID != "personal" || profiles[1].ID != "other" {
		t.Fatalf("profiles = %+v", profiles)
	}
	if got := ValidProfileSpecCount(specs, "/home/u"); got != 2 {
		t.Fatalf("valid spec count = %d, want 2", got)
	}
}

func TestResolveProfiles_NormalizesAndSkipsInvalidVariants(t *testing.T) {
	home := "/home/u"
	specs := []ProfileSpec{
		{ID: "tilde", DataDir: "~/data/tilde"},
		{ID: "good", Label: "Good", DataDir: "/data/good"},
		{ID: "", DataDir: "/data/empty-id"},
		{ID: "empty-dir", DataDir: ""},
		{ID: "relative", DataDir: "data/relative"},
		{ID: "tilde", DataDir: "/data/dup-id"},
		{ID: "dup-dir", DataDir: "/home/u/data/tilde/."},
	}

	want := []OpenCodeProfile{
		{ID: "tilde", Label: "tilde", DataDir: "/home/u/data/tilde"},
		{ID: "good", Label: "Good", DataDir: "/data/good"},
	}
	profiles := ResolveProfiles(specs, map[string]string{}, home)
	if len(profiles) != len(want) {
		t.Fatalf("profiles = %+v, want %+v", profiles, want)
	}
	for i := range want {
		if profiles[i] != want[i] {
			t.Fatalf("profile %d = %+v, want %+v", i, profiles[i], want[i])
		}
	}
	if got := ValidProfileSpecCount(specs, home); got != 2 {
		t.Fatalf("valid spec count = %d, want 2", got)
	}
}
