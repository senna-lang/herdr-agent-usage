package limitscore

import (
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/provider"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/omp"
)

func TestQuotaRegressionOMPWeeklyMeterChangesSlots(t *testing.T) {
	const newest int64 = 1_800_000_000_000
	row := func(slot, label string, epoch int64, used float64) omp.UsageWindow {
		return omp.UsageWindow{Provider: "openai-codex", AccountID: "same-account", AccountKey: "same-key", LimitID: "openai-codex:" + slot, WindowLabel: label, RecordedAtMs: epoch, ResetsAtMs: epoch + 3600_000, UsedFraction: used}
	}
	for _, tc := range []struct {
		from, to string
		want     provider.LimitWindowSlot
	}{
		{"secondary", "primary", provider.LimitWindowPrimary},
		{"primary", "secondary", provider.LimitWindowSecondary},
	} {
		t.Run(tc.from+" to "+tc.to, func(t *testing.T) {
			observations := AccountWindowsFromOMP([]omp.UsageWindow{row(tc.to, "7 days", newest, 0.4), row(tc.from, "weekly", newest-60_000, 0.3)})
			if len(observations) != 1 || observations[0].ObservedAtMs != newest || observations[0].AccountID != "same-account" || len(observations[0].Windows) != 1 {
				t.Fatalf("want one latest weekly observation after slot migration: %+v", observations)
			}
			w := observations[0].Windows[0]
			if w.Slot != tc.want || w.ID == "" || w.WindowMinutes == nil || *w.WindowMinutes != 10080 || w.UsedPercentage != 40 || w.ResetsAt == nil || *w.ResetsAt != newest/1000+3600 {
				t.Fatalf("wrong surviving weekly meter: %+v", w)
			}
		})
	}
	t.Run("anonymous readings remain separate", func(t *testing.T) {
		observations := AccountWindowsFromOMP([]omp.UsageWindow{row("secondary", "", newest-60_000, 0.3), row("primary", "", newest, 0.4)})
		if len(observations) != 1 || len(observations[0].Windows) != 2 {
			t.Fatalf("anonymous windows were collapsed: %+v", observations)
		}
		windows := observations[0].Windows
		if windows[0].ID != "" || windows[1].ID != "" || windows[0].Slot != provider.LimitWindowPrimary || windows[1].Slot != provider.LimitWindowSecondary || windows[0].UsedPercentage != 40 || windows[1].UsedPercentage != 30 {
			t.Fatalf("anonymous observations: %+v", windows)
		}
	})
}
