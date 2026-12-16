package limits

import "testing"

func TestQuotaRegressionGrokWebCountdownDoesNotIdentifyMeter(t *testing.T) {
	const boundaryMs int64 = 1_800_000_000_000
	reset := boundaryMs/1000 + 10*86400
	snapshot := GrokWebBillingSnapshot{UsedPercent: 12.5, ResetsAtEpochSeconds: &reset}
	for _, tc := range []struct {
		name    string
		nowMs   int64
		minutes int
	}{
		{"just outside ten days", boundaryMs - 1, 30 * 1440},
		{"exactly ten days", boundaryMs, 7 * 1440},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := LimitWindowFromWebBilling(snapshot, tc.nowMs)
			if w == nil || w.WindowMinutes == nil || *w.WindowMinutes != tc.minutes || w.ResetsAt == nil || *w.ResetsAt != reset || w.UsedPercentage != 12.5 {
				t.Fatalf("lost web reading or duration hint: %+v", w)
			}
			if w.ID != "" {
				t.Errorf("countdown identified an unproven web meter as %q", w.ID)
			}
			report := BuildCollectReport(CollectReportInput{Providers: []ProviderLimits{{Windows: []LimitWindow{w.InSlot(SlotPrimary)}}}, NowMs: tc.nowMs})
			if got := report.Providers[0].Windows; len(got) != 1 || got[0].ID != "" {
				t.Errorf("v1 must show the reading without inventing a meter ID: %+v", got)
			}
		})
	}
}
