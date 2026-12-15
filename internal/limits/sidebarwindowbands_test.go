package limits

import (
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
)

func TestFormatSidebarWindowBands(t *testing.T) {
	five := 300
	seven := 10080
	thirty := 43200
	p := ProviderLimits{
		Windows: []LimitWindow{{Slot: SlotPrimary, UsedPercentage: 4, WindowMinutes: &five},
			{Slot: SlotSecondary, UsedPercentage: 3, WindowMinutes: &seven},
			{Slot: SlotTertiary, UsedPercentage: 63, WindowMinutes: &thirty},
		},
	}

	bands := FormatSidebarWindowBands(p, "", sidebarNowMs)
	want := []SidebarWindowBand{
		{Tag: "5h", Text: "96%", Band: core.LimitHigh},
		{Tag: "7d", Text: "97%", Band: core.LimitHigh},
		{Tag: "30d", Text: "37%", Band: core.LimitMid},
	}
	if len(bands) != len(want) {
		t.Fatalf("got %d bands, want %d: %+v", len(bands), len(want), bands)
	}
	for i := range want {
		if bands[i] != want[i] {
			t.Errorf("band %d = %+v, want %+v", i, bands[i], want[i])
		}
	}
}

func TestFormatSidebarWindowBandsSkipsAbsentAndClamps(t *testing.T) {
	seven := 10080
	p := ProviderLimits{
		Windows: []LimitWindow{{Slot: SlotSecondary, UsedPercentage: 90, WindowMinutes: &seven}},
	}
	bands := FormatSidebarWindowBands(p, core.LimitPercentUsed, sidebarNowMs)
	if len(bands) != 1 {
		t.Fatalf("got %+v, want one band", bands)
	}
	if bands[0].Text != "90%" {
		t.Errorf("text = %q, want %q", bands[0].Text, "90%")
	}
	if bands[0].Band != core.LimitLow {
		t.Errorf("band = %q, want low", bands[0].Band)
	}

	over := ProviderLimits{Windows: []LimitWindow{{Slot: SlotPrimary, UsedPercentage: 140}}}
	bands = FormatSidebarWindowBands(over, "", sidebarNowMs)
	if len(bands) != 1 || bands[0].Text != "0%" || bands[0].Band != core.LimitLow {
		t.Fatalf("over-limit: got %+v, want 0%% low", bands)
	}
}

func TestSidebarBars(t *testing.T) {
	SetSidebarBars(true)
	t.Cleanup(func() { SetSidebarBars(false) })
	five, seven := 300, 10080
	p := ProviderLimits{Windows: []LimitWindow{{Slot: SlotPrimary, UsedPercentage: 25, WindowMinutes: &five}, {Slot: SlotSecondary, UsedPercentage: 75, WindowMinutes: &seven}}}
	bands := FormatSidebarWindowBands(p, core.LimitPercentUsed, sidebarNowMs)
	if bands[0].Text != "5h ██░░░░░░ 25%" || bands[1].Text != "7d ██████░░ 75%" {
		t.Fatalf("used bars: %+v", bands)
	}
	remaining := FormatSidebarWindowBands(p, core.LimitPercentRemaining, sidebarNowMs)
	if remaining[0].Text != "5h ██████░░ 75%" {
		t.Fatalf("remaining bar: %+v", remaining)
	}
	if bands[1].Band != remaining[1].Band {
		t.Fatal("display direction changed warning colour")
	}
	for _, tc := range []struct {
		used float64
		want string
	}{{0, "5h ░░░░░░░░ 0%"}, {100, "5h ████████ 100%"}, {140, "5h ████████ 100%"}, {-10, "5h ░░░░░░░░ 0%"}} {
		got := FormatSidebarWindowBands(ProviderLimits{Windows: []LimitWindow{{Slot: SlotPrimary, UsedPercentage: tc.used, WindowMinutes: &five}}}, core.LimitPercentUsed, sidebarNowMs)
		if len(got) != 1 || got[0].Text != tc.want {
			t.Fatalf("%v: %+v", tc.used, got)
		}
	}
	if got := FormatSidebarWindowBands(ProviderLimits{}, core.LimitPercentUsed, sidebarNowMs); len(got) != 0 {
		t.Fatalf("absent: %+v", got)
	}
}

func TestSidebarPaneColoursAndWarnings(t *testing.T) {
	SetSidebarBars(true)
	t.Cleanup(func() { SetSidebarBars(false) })
	for _, tc := range []struct {
		used    float64
		band    core.LimitBand
		warning string
	}{
		{50, core.LimitHigh, ""}, {80, core.LimitMid, ""},
		{81, core.LimitLow, "⚠ 5h quota nearly used"}, {100, core.LimitLow, "⚠ 5h quota exhausted"},
	} {
		got := FormatSidebarWindowBands(ProviderLimits{Windows: []LimitWindow{{Slot: SlotPrimary, WindowMinutes: intPtr(300), UsedPercentage: tc.used}}}, core.LimitPercentUsed, sidebarNowMs)[0]
		if got.Band != tc.band || got.Warning != tc.warning {
			t.Fatalf("%v: %+v", tc.used, got)
		}
	}
	p := ProviderLimits{Windows: []LimitWindow{{Slot: SlotPrimary, WindowMinutes: intPtr(300), UsedPercentage: 40, RunOut: &RunOutEstimate{MinutesToEmpty: 44, EmptyBeforeReset: true}}}}
	got := FormatSidebarWindowBands(p, core.LimitPercentUsed, sidebarNowMs)[0]
	if got.Warning != "⚠ 5h empty in ~44m" {
		t.Fatal(got.Warning)
	}
	SetSidebarBars(false)
	if got := FormatSidebarWindowBands(p, core.LimitPercentUsed, sidebarNowMs)[0]; got.Warning != "" {
		t.Fatal("disabled bars changed legacy output")
	}
}
func TestSidebarBarsFractionalPaneColourParity(t *testing.T) {
	SetSidebarBars(true)
	t.Cleanup(func() { SetSidebarBars(false) })
	for _, mode := range []core.LimitPercent{core.LimitPercentUsed, core.LimitPercentRemaining} {
		for _, tc := range []struct {
			used float64
			want core.LimitBand
		}{{50.4, core.LimitHigh}, {80.4, core.LimitMid}} {
			got := FormatSidebarWindowBands(ProviderLimits{Windows: []LimitWindow{{Slot: SlotPrimary, WindowMinutes: intPtr(300), UsedPercentage: tc.used}}}, mode, sidebarNowMs)[0]
			if got.Band != tc.want {
				t.Errorf("used=%v mode=%s band=%s, want %s", tc.used, mode, got.Band, tc.want)
			}
		}
	}
}
