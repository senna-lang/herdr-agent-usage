/**
 * Tests for Antigravity limit collection.
 */
package limits

import (
	"path/filepath"
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/providers/antigravity"
)

func TestCollectAntigravityLimits_NoSnapshot(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	got := CollectAntigravityLimits(1000, CollectAntigravityLimitsOptions{SessionsDir: dir})
	if got.ProviderID != "agy" || got.Source != "none" {
		t.Fatalf("got %+v", got)
	}
	if got.Note == nil {
		t.Fatal("expected a note explaining the missing observation")
	}
	if got.Window(SlotPrimary) != nil || got.Window(SlotSecondary) != nil {
		t.Fatalf("got %+v, want no windows", got)
	}
}

func TestCollectAntigravityLimits_ReadsFreshestSnapshot(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	if err := antigravity.WriteSnapshot(dir, antigravity.Snapshot{
		SessionID: "a",
		PlanTier:  "Antigravity Starter Quota",
		Email:     "dev@example.com",
		Quota: map[string]antigravity.QuotaWindow{
			"gemini-weekly": {RemainingFraction: 0.75, ResetTime: "2026-09-22T10:06:55Z"},
			"3p-weekly":     {RemainingFraction: 1, ResetTime: "2026-09-22T10:11:18Z"},
		},
		UpdatedAtMs: 1000,
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	got := CollectAntigravityLimits(1000, CollectAntigravityLimitsOptions{SessionsDir: dir})
	if got.ProviderID != "agy" || got.Label != "Antigravity" {
		t.Fatalf("got %+v", got)
	}
	if got.PlanType == nil || *got.PlanType != "Antigravity Starter Quota" {
		t.Fatalf("PlanType = %v", got.PlanType)
	}
	if got.Identity != "dev@example.com" {
		t.Fatalf("Identity = %q, want the snapshot's email", got.Identity)
	}
	if got.Window(SlotPrimary) == nil || got.Window(SlotPrimary).UsedPercentage != 25 {
		t.Fatalf("Primary (gemini-weekly) = %+v", got.Window(SlotPrimary))
	}
	if got.Window(SlotSecondary) == nil || got.Window(SlotSecondary).UsedPercentage != 0 {
		t.Fatalf("Secondary (3p-weekly) = %+v", got.Window(SlotSecondary))
	}
	assertWindowIDs(t, got.Windows, "gemini-weekly", "3p-weekly")
	for i, want := range []struct {
		scope LimitScope
		used  float64
	}{{LimitScope{ID: "gemini", Label: "Gemini"}, 25}, {LimitScope{ID: "3p", Label: "Third-party"}, 0}} {
		w := got.Windows[i]
		if w.Scope == nil || *w.Scope != want.scope || w.WindowMinutes == nil || *w.WindowMinutes != 10080 || w.UsedPercentage != want.used {
			t.Fatalf("weekly reading %q: window=%+v scope=%+v", want.scope.ID, w, w.Scope)
		}
	}
	wantReset := int64(1790071615) // 2026-09-22T10:06:55Z
	if got.Window(SlotPrimary).ResetsAt == nil || *got.Window(SlotPrimary).ResetsAt != wantReset {
		t.Fatalf("Primary.ResetsAt = %v, want %d", got.Window(SlotPrimary).ResetsAt, wantReset)
	}
}

// Quota is billed per Google account, not per conversation: the freshest
// observation from any session speaks for the whole account, and an older
// session's snapshot must not shadow it.
func TestCollectAntigravityLimits_PicksNewestAcrossSessions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	if err := antigravity.WriteSnapshot(dir, antigravity.Snapshot{
		SessionID:   "old",
		Quota:       map[string]antigravity.QuotaWindow{"gemini-weekly": {RemainingFraction: 0.1, ResetTime: "2026-09-22T10:06:55Z"}},
		UpdatedAtMs: 1,
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := antigravity.WriteSnapshot(dir, antigravity.Snapshot{
		SessionID:   "new",
		Quota:       map[string]antigravity.QuotaWindow{"gemini-weekly": {RemainingFraction: 0.9, ResetTime: "2026-09-22T10:06:55Z"}},
		UpdatedAtMs: 2000,
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	got := CollectAntigravityLimits(2000, CollectAntigravityLimitsOptions{SessionsDir: dir})
	if got.Window(SlotPrimary) == nil {
		t.Fatal("got nil Primary")
	}
	if diff := got.Window(SlotPrimary).UsedPercentage - 10; diff < -1e-9 || diff > 1e-9 {
		t.Fatalf("got %+v, want the newer session's 10%% used", got.Window(SlotPrimary))
	}
}

func TestCollectAntigravityLimits_StaleSnapshotYieldsNone(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	if err := antigravity.WriteSnapshot(dir, antigravity.Snapshot{
		SessionID:   "old",
		Quota:       map[string]antigravity.QuotaWindow{"gemini-weekly": {RemainingFraction: 0.5, ResetTime: "2026-09-22T10:06:55Z"}},
		UpdatedAtMs: 0,
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	got := CollectAntigravityLimits(antigravity.SnapshotFreshnessMs+1000, CollectAntigravityLimitsOptions{SessionsDir: dir})
	if got.Source != "none" || got.Window(SlotPrimary) != nil {
		t.Fatalf("got %+v, want no usable observation", got)
	}
}

// A missing gemini-weekly bucket (a plan without a native quota, for
// example) must not synthesize a fake window.
func TestCollectAntigravityLimits_MissingBucketLeavesWindowNil(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	if err := antigravity.WriteSnapshot(dir, antigravity.Snapshot{
		SessionID:   "a",
		Quota:       map[string]antigravity.QuotaWindow{"3p-weekly": {RemainingFraction: 1, ResetTime: "2026-09-22T10:11:18Z"}},
		UpdatedAtMs: 1000,
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	got := CollectAntigravityLimits(1000, CollectAntigravityLimitsOptions{SessionsDir: dir})
	if got.Window(SlotPrimary) != nil {
		t.Fatalf("Primary = %+v, want nil when gemini-weekly is absent", got.Window(SlotPrimary))
	}
	if got.Window(SlotSecondary) == nil {
		t.Fatal("Secondary = nil, want the present 3p-weekly bucket")
	}
}

func TestCollectAntigravityLimits_FiveHourOnly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	if err := antigravity.WriteSnapshot(dir, antigravity.Snapshot{
		SessionID: "partial", UpdatedAtMs: 1000,
		Quota: map[string]antigravity.QuotaWindow{"3p-5h": {RemainingFraction: 0.25}},
	}); err != nil {
		t.Fatal(err)
	}
	got := CollectAntigravityLimits(1000, CollectAntigravityLimitsOptions{SessionsDir: dir})
	assertWindowIDs(t, got.Windows, "3p-5h")
	if got.Status() != StatusOK || got.Window(SlotPrimary) != nil || got.Window(SlotSecondary) != nil ||
		got.Window(SlotTertiary) != nil || got.Windows[0].ResetsAt != nil {
		t.Fatalf("unexpected legacy slot, status or reset for a single 5h reading: %+v", got)
	}
}
