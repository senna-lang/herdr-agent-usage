/**
 * Tests for EnrichRunOut — the window-length-aware rate + projection wiring.
 *
 * Short windows (primary) use the recent instantaneous pace from history;
 * long windows (secondary/tertiary) use elapsed-average used%/elapsed
 * (with a min-elapsed floor), not used%/full-window.
 */
package limits

import (
	"github.com/senna-lang/herdr-agent-usage/internal/limitscore"
	"math"
	"reflect"
	"testing"
)

const (
	runMin = int64(60_000)
	runNow = int64(1_700_000_000_000)
	day    = 24 * 60
	week   = 7 * day
)

var runOpts = RunOutOptions{
	History: HistoryOptions{HorizonMs: 90 * runMin, MinGapMs: 0, MaxSamples: 512},
	Rate:    RateOptions{LookbackMs: 20 * runMin, MinSpanMs: 3 * runMin, MinSamples: 3},
}

func testProvider(primary, secondary *LimitWindow) ProviderLimits {
	return ProviderLimits{
		ProviderID:  "p",
		Label:       "P",
		Source:      "test",
		FetchedAtMs: runNow,
		Windows:     limitscore.WindowsFromSlots(identifiedWindow(primary, "session"), secondary, nil),
	}
}

func feedPrimaryRamp(slopePerMin, endUsed float64) ProviderLimits {
	history := UsageHistory{}
	var providers []ProviderLimits
	count := 11
	stepMin := 1.0
	for i := count - 1; i >= 0; i-- {
		t := runNow - int64(float64(i)*stepMin*float64(runMin))
		used := endUsed - slopePerMin*float64(i)*stepMin
		wm := 300
		resetsAt := int64(math.Round(float64(runNow)/1000 + 120*60))
		p := testProvider(&LimitWindow{
			UsedPercentage: used,
			WindowMinutes:  &wm,
			ResetsAt:       &resetsAt,
		}, nil)
		res := EnrichRunOut([]ProviderLimits{p}, history, t, runOpts)
		providers = res.Providers
		history = res.History
	}
	return providers[0]
}

func TestEnrichRunOut_ShortWindow_WarnsOnBurst(t *testing.T) {
	p := feedPrimaryRamp(2, 80)
	if p.Window(SlotPrimary) == nil || p.Window(SlotPrimary).RunOut == nil || !p.Window(SlotPrimary).RunOut.EmptyBeforeReset {
		t.Fatalf("primary runOut=%#v", p.Window(SlotPrimary))
	}
}

func TestEnrichRunOut_ShortWindow_SilentWhenIdle(t *testing.T) {
	p := feedPrimaryRamp(0, 60)
	if p.Window(SlotPrimary) != nil && p.Window(SlotPrimary).RunOut != nil {
		t.Fatalf("expected no runOut, got %#v", p.Window(SlotPrimary).RunOut)
	}
}

func TestEnrichRunOut_ShortWindow_ColdStart(t *testing.T) {
	wm := 300
	resetsAt := int64(math.Round(float64(runNow)/1000 + 120*60))
	p := testProvider(&LimitWindow{
		UsedPercentage: 60,
		WindowMinutes:  &wm,
		ResetsAt:       &resetsAt,
	}, nil)
	res := EnrichRunOut([]ProviderLimits{p}, UsageHistory{}, runNow, runOpts)
	if res.Providers[0].Window(SlotPrimary) != nil && res.Providers[0].Window(SlotPrimary).RunOut != nil {
		t.Fatalf("expected no runOut on cold start")
	}
}

func TestElapsedAverageRatePerMin_FrontLoadedOneDayOfSeven(t *testing.T) {
	// 1 day into a 7d window: 60% used → rate = 60%/day, not 60%/7d.
	wm := week
	resetsAt := int64(math.Round(float64(runNow)/1000 + float64(6*day)*60))
	w := LimitWindow{
		UsedPercentage: 60,
		WindowMinutes:  &wm,
		ResetsAt:       &resetsAt,
	}
	rate := ElapsedAverageRatePerMin(w, runNow, LongWindowMinElapsedMin)
	if rate == nil {
		t.Fatal("expected rate")
	}
	want := 60.0 / float64(day)
	if math.Abs(*rate-want) > 1e-8 {
		t.Fatalf("rate=%v want %v", *rate, want)
	}
}

func TestElapsedAverageRatePerMin_ClampsUpToMinElapsed(t *testing.T) {
	// Only 30 minutes into the window — without a floor, rate would explode.
	wm := week
	resetsAt := int64(math.Round(float64(runNow)/1000 + float64(week-30)*60))
	w := LimitWindow{
		UsedPercentage: 10,
		WindowMinutes:  &wm,
		ResetsAt:       &resetsAt,
	}
	rate := ElapsedAverageRatePerMin(w, runNow, LongWindowMinElapsedMin)
	if rate == nil {
		t.Fatal("expected rate")
	}
	want := 10.0 / float64(LongWindowMinElapsedMin)
	if math.Abs(*rate-want) > 1e-8 {
		t.Fatalf("rate=%v want %v", *rate, want)
	}
}

func TestElapsedAverageRatePerMin_ClampsDownToWindowWhenPastReset(t *testing.T) {
	wm := week
	resetsAt := int64(math.Round(float64(runNow)/1000 - 60)) // already past
	w := LimitWindow{
		UsedPercentage: 40,
		WindowMinutes:  &wm,
		ResetsAt:       &resetsAt,
	}
	rate := ElapsedAverageRatePerMin(w, runNow, LongWindowMinElapsedMin)
	if rate == nil {
		t.Fatal("expected rate")
	}
	want := 40.0 / float64(week)
	if math.Abs(*rate-want) > 1e-8 {
		t.Fatalf("rate=%v want %v", *rate, want)
	}
}

func TestElapsedAverageRatePerMin_FallbackWithoutResetsAt(t *testing.T) {
	wm := week
	w := LimitWindow{
		UsedPercentage: 50,
		WindowMinutes:  &wm,
	}
	rate := ElapsedAverageRatePerMin(w, runNow, LongWindowMinElapsedMin)
	if rate == nil {
		t.Fatal("expected rate")
	}
	want := 50.0 / float64(week)
	if math.Abs(*rate-want) > 1e-8 {
		t.Fatalf("rate=%v want %v", *rate, want)
	}
}

func TestElapsedAverageRatePerMin_NullWhenUsedZeroOrInvalidWindow(t *testing.T) {
	wm := week
	resetsAt := int64(math.Round(float64(runNow)/1000 + float64(week)*60))
	if ElapsedAverageRatePerMin(LimitWindow{
		UsedPercentage: 0,
		WindowMinutes:  &wm,
		ResetsAt:       &resetsAt,
	}, runNow, LongWindowMinElapsedMin) != nil {
		t.Fatal("expected nil for used=0")
	}
	zero := 0
	if ElapsedAverageRatePerMin(LimitWindow{
		UsedPercentage: 10,
		WindowMinutes:  &zero,
	}, runNow, LongWindowMinElapsedMin) != nil {
		t.Fatal("expected nil for invalid window")
	}
}

func TestEnrichRunOut_LongWindow_FrontLoadedWarnsAboutPointSevenDay(t *testing.T) {
	// Grok-style: heavy day early in a 7d credit cycle → ~0.7d empty, not ~4d.
	wm := week
	resetsAt := int64(math.Round(float64(runNow)/1000 + float64(6*day)*60))
	p := testProvider(nil, &LimitWindow{
		UsedPercentage: 60,
		WindowMinutes:  &wm,
		ResetsAt:       &resetsAt,
	})
	res := EnrichRunOut([]ProviderLimits{p}, UsageHistory{}, runNow, runOpts)
	run := res.Providers[0].Window(SlotSecondary).RunOut
	if run == nil || !run.EmptyBeforeReset {
		t.Fatalf("runOut=%#v", run)
	}
	// remaining 40% at 60%/day → (40/60)*DAY minutes
	want := (40.0 / 60.0) * float64(day)
	if math.Abs(run.MinutesToEmpty-want) > 1 {
		t.Fatalf("minutesToEmpty=%v want ~%v", run.MinutesToEmpty, want)
	}
}

func TestEnrichRunOut_LongWindow_EvenPaceNearEndHolds(t *testing.T) {
	// 20% used after ~6.5d, 0.5d left — pace far below emptying before reset.
	wm := week
	resetsAt := int64(math.Round(float64(runNow)/1000 + 0.5*float64(day)*60))
	p := testProvider(nil, &LimitWindow{
		UsedPercentage: 20,
		WindowMinutes:  &wm,
		ResetsAt:       &resetsAt,
	})
	res := EnrichRunOut([]ProviderLimits{p}, UsageHistory{}, runNow, runOpts)
	if res.Providers[0].Window(SlotSecondary) != nil && res.Providers[0].Window(SlotSecondary).RunOut != nil {
		t.Fatalf("expected no warning, got %#v", res.Providers[0].Window(SlotSecondary).RunOut)
	}
}

func TestEnrichRunOut_LongWindow_NoHistoryRecorded(t *testing.T) {
	wm := week
	resetsAt := int64(math.Round(float64(runNow)/1000 + float64(6*day)*60))
	p := testProvider(nil, &LimitWindow{
		UsedPercentage: 58,
		WindowMinutes:  &wm,
		ResetsAt:       &resetsAt,
	})
	res := EnrichRunOut([]ProviderLimits{p}, UsageHistory{}, runNow, runOpts)
	if len(res.History) != 0 {
		t.Fatalf("history keys=%v", res.History)
	}
}

// The 360-minute boundary picks recent-pace sampling (recorded in history);
// longer windows take the elapsed-average path and record nothing.
func TestEnrichRunOut_ShortWindowBoundaryRecordsHistory(t *testing.T) {
	cases := []struct {
		name       string
		windowMin  int
		wantRecord bool
	}{
		{"at short max", ShortWindowMaxMin, true},
		{"past short max", ShortWindowMaxMin + 1, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wm := tc.windowMin
			longWM := week
			resetsAt := int64(math.Round(float64(runNow)/1000 + 120*60))
			p := testProvider(
				&LimitWindow{UsedPercentage: 60, WindowMinutes: &wm, ResetsAt: &resetsAt},
				&LimitWindow{UsedPercentage: 10, WindowMinutes: &longWM, ResetsAt: &resetsAt},
			)
			res := EnrichRunOut([]ProviderLimits{p}, UsageHistory{}, runNow, runOpts)
			_, recorded := res.History[historyKey(p, "session")]
			wantKeys := 0
			if tc.wantRecord {
				wantKeys = 1
			}
			if recorded != tc.wantRecord || len(res.History) != wantKeys {
				t.Fatalf("recorded=%v history=%v", recorded, res.History)
			}
		})
	}
}

func TestEnrichRunOut_UnobservedHistoryHorizon(t *testing.T) {
	cutoff := runNow - runOpts.History.HorizonMs
	p := testProvider(nil, nil)
	p.Windows = []LimitWindow{
		{ID: "burst", WindowMinutes: intPtr(300), UsedPercentage: 20},
		{ID: "local", WindowMinutes: intPtr(300), UsedPercentage: 40},
	}
	burst, local := historyKey(p, "burst"), historyKey(p, "local")
	if burst == "" || local == "" || burst == local {
		t.Fatalf("expected distinct meter keys, got %q and %q", burst, local)
	}
	prev := EnrichRunOut([]ProviderLimits{p}, nil, cutoff-1, runOpts).History
	// Only burst has a final sample exactly on the inclusive boundary.
	prev = RecordSample(prev, burst, UsageSample{T: cutoff, Used: 21}, runOpts.History)
	wantPrev := UsageHistory{
		burst: {{T: cutoff - 1, Used: 20}, {T: cutoff, Used: 21}},
		local: {{T: cutoff - 1, Used: 40}},
	}
	if !reflect.DeepEqual(prev, wantPrev) {
		t.Fatalf("initial history = %v, want %v", prev, wantPrev)
	}

	got := EnrichRunOut(nil, prev, runNow, runOpts).History
	want := UsageHistory{burst: wantPrev[burst]}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("unobserved history = %v, want %v", got, want)
	}
	if !reflect.DeepEqual(prev, wantPrev) {
		t.Errorf("input history changed to %v, want %v", prev, wantPrev)
	}
}

func TestEnrichRunOut_ExtraWindows_LongAndShortWithoutMutatingInput(t *testing.T) {
	longWM := week
	longReset := int64(math.Round(float64(runNow)/1000 + float64(6*day)*60))
	longWin := &LimitWindow{
		ID: "opus-weekly", Scope: &LimitScope{ID: "opus", Label: "Opus"},
		UsedPercentage: 60,
		WindowMinutes:  &longWM,
		ResetsAt:       &longReset,
	}

	shortWM := 300
	shortReset := int64(math.Round(float64(runNow)/1000 + 120*60))

	// Feed a ramp for two short Extra windows (one labeled, one unlabeled)
	// alongside a long Extra window.
	history := UsageHistory{}
	var lastRes EnrichRunOutResult
	var lastInputExtra []LimitWindow
	const count = 11
	for i := count - 1; i >= 0; i-- {
		ts := runNow - int64(i)*runMin
		used := 80.0 - 2.0*float64(i)
		labeledShort := &LimitWindow{
			ID: "burst", Scope: &LimitScope{ID: "burst", Label: "Burst"},
			UsedPercentage: used,
			WindowMinutes:  &shortWM,
			ResetsAt:       &shortReset,
		}
		unlabeledShort := &LimitWindow{ID: "local",
			UsedPercentage: used,
			WindowMinutes:  &shortWM,
			ResetsAt:       &shortReset,
		}
		extraSlice := []LimitWindow{*longWin, *labeledShort, *unlabeledShort}
		p := testProvider(nil, nil)
		p.Windows = extraSlice
		lastInputExtra = extraSlice
		lastRes = EnrichRunOut([]ProviderLimits{p}, history, ts, runOpts)
		history = lastRes.History
	}

	gotExtra := lastRes.Providers[0].Windows
	if len(gotExtra) != 3 {
		t.Fatalf("len(Extra)=%d want 3", len(gotExtra))
	}

	// Long window in Extra gets elapsed-average projection without history.
	if gotExtra[0].RunOut == nil || !gotExtra[0].RunOut.EmptyBeforeReset {
		t.Fatalf("long Extra[0] runOut=%#v", gotExtra[0])
	}
	wantLongMin := (40.0 / 60.0) * float64(day)
	if math.Abs(gotExtra[0].RunOut.MinutesToEmpty-wantLongMin) > 1 {
		t.Fatalf("long Extra[0] minutesToEmpty=%v want ~%v", gotExtra[0].RunOut.MinutesToEmpty, wantLongMin)
	}
	if _, ok := history[historyKey(lastRes.Providers[0], "opus-weekly")]; ok {
		t.Fatalf("long Extra window must not record history: %v", history)
	}

	// Short windows in Extra get recent-pace projections with stable keys.
	if gotExtra[1].RunOut == nil || !gotExtra[1].RunOut.EmptyBeforeReset {
		t.Fatalf("labeled short Extra[1] runOut=%#v", gotExtra[1])
	}
	if _, ok := history[historyKey(lastRes.Providers[0], "burst")]; !ok {
		t.Fatalf("missing burst history in %v", history)
	}
	if gotExtra[2].RunOut == nil || !gotExtra[2].RunOut.EmptyBeforeReset {
		t.Fatalf("unlabeled short Extra[2] runOut=%#v", gotExtra[2])
	}
	if _, ok := history[historyKey(lastRes.Providers[0], "local")]; !ok {
		t.Fatalf("missing local history in %v", history)
	}
	if len(history) != 2 {
		t.Fatalf("unexpected history: %v", history)
	}

	// Caller's input slice and window structs must not be mutated.
	if &gotExtra[0] == &lastInputExtra[0] {
		t.Fatal("Extra slice backing array was shared with input")
	}
	for idx, w := range lastInputExtra {
		if w.RunOut != nil {
			t.Fatalf("input Extra[%d] was mutated with RunOut=%#v", idx, w.RunOut)
		}
	}
}
