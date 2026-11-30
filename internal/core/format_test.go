/**
 * Tests for formatUsageStatus / displayWidth.
 */
package core

import (
	"testing"
)

func usage(contextTokens int, windowTokens *int) ContextUsage {
	return ContextUsage{ContextTokens: contextTokens, WindowTokens: windowTokens}
}

func intPtr(v int) *int { return &v }

func TestDisplayWidth_ASCII(t *testing.T) {
	if got := DisplayWidth("31% (310k)"); got != 10 {
		t.Fatalf("DisplayWidth = %d, want 10", got)
	}
}

func TestDisplayWidth_DiskIcon(t *testing.T) {
	// ⛁(2) + space(1) + "31% (310k)"(10) = 13
	if got := DisplayWidth("⛁ 31% (310k)"); got != 13 {
		t.Fatalf("DisplayWidth = %d, want 13", got)
	}
}

func TestDisplayWidth_WarningIcon(t *testing.T) {
	// ⚠️(2) + space(1) + "80% (160k)"(10) = 13
	if got := DisplayWidth("⚠️ 80% (160k)"); got != 13 {
		t.Fatalf("DisplayWidth = %d, want 13", got)
	}
}

func TestDisplayWidth_CodePointTable(t *testing.T) {
	tests := []struct {
		r    rune
		want int
	}{
		// zero cells: C0 and C1 controls, combining marks
		{0x001f, 0},
		{0x007f, 0},
		{0x009f, 0},
		{0x0300, 0},
		{0x036f, 0},
		// two cells: Misc Symbols, Dingbats, emoji block start
		{0x2600, 2},
		{0x27bf, 2},
		{0x1f300, 2},
		// one cell: Symbols for Legacy Computing, outside the emoji ranges
		{0x1fb00, 1},
	}
	for _, tc := range tests {
		if got := DisplayWidth(string(tc.r)); got != tc.want {
			t.Fatalf("DisplayWidth(%U) = %d, want %d", tc.r, got, tc.want)
		}
	}
}

func TestUsageStatusCandidates_WithWindow(t *testing.T) {
	got := UsageStatusCandidates(usage(310_000, intPtr(1_000_000)))
	want := []string{"⛁ 31% (310k)", "31% (310k)", "31%"}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d: %#v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("candidates[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestUsageStatusCandidates_WithoutWindow(t *testing.T) {
	got := UsageStatusCandidates(usage(5_000, nil))
	want := []string{"⛁ 5.0k", "5.0k"}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d: %#v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("candidates[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestUsageStatusCandidates_Unavailable(t *testing.T) {
	u := ContextUsage{ContextUnavailable: true, WindowTokens: intPtr(200_000)}
	if got := UsageStatusCandidates(u); len(got) != 0 {
		t.Fatalf("candidates = %#v, want none", got)
	}
	if got := FormatUsageStatus(u, FormatUsageOptions{}); got != "" {
		t.Fatalf("status = %q, want empty", got)
	}
}

func TestFormatUsageStatus_FullWhenNoMax(t *testing.T) {
	got := FormatUsageStatus(usage(310_000, intPtr(1_000_000)), FormatUsageOptions{})
	if got != "⛁ 31% (310k)" {
		t.Fatalf("got %q", got)
	}
}

func TestFormatUsageStatus_DropsIconWhenNarrow(t *testing.T) {
	max := 12
	got := FormatUsageStatus(usage(310_000, intPtr(1_000_000)), FormatUsageOptions{MaxColumns: &max})
	if got != "31% (310k)" {
		t.Fatalf("got %q", got)
	}
}

func TestFormatUsageStatus_PercentOnlyWhenNarrower(t *testing.T) {
	max := 5
	got := FormatUsageStatus(usage(310_000, intPtr(1_000_000)), FormatUsageOptions{MaxColumns: &max})
	if got != "31%" {
		t.Fatalf("got %q", got)
	}
}

func TestFormatUsageStatus_KeepsFullWhenRoom(t *testing.T) {
	max := 20
	got := FormatUsageStatus(usage(310_000, intPtr(1_000_000)), FormatUsageOptions{MaxColumns: &max})
	if got != "⛁ 31% (310k)" {
		t.Fatalf("got %q", got)
	}
}

func TestFormatUsageStatus_NoWindowAbsolute(t *testing.T) {
	got := FormatUsageStatus(usage(5_000, nil), FormatUsageOptions{})
	if got != "⛁ 5.0k" {
		t.Fatalf("got %q", got)
	}
}

func TestFormatUsageStatus_NoWindowNarrow(t *testing.T) {
	max := 5
	got := FormatUsageStatus(usage(5_000, nil), FormatUsageOptions{MaxColumns: &max})
	if got != "5.0k" {
		t.Fatalf("got %q", got)
	}
}

func TestFormatUsageStatus_ClampsOver100WithWarning(t *testing.T) {
	got := FormatUsageStatus(usage(999_999, intPtr(200_000)), FormatUsageOptions{})
	if got != "⚠️ 100% (1000k)" {
		t.Fatalf("got %q", got)
	}
}

func TestFormatUsageStatus_Exactly80Warning(t *testing.T) {
	got := FormatUsageStatus(usage(160_000, intPtr(200_000)), FormatUsageOptions{})
	if got != "⚠️ 80% (160k)" {
		t.Fatalf("got %q", got)
	}
}

func TestFormatUsageStatus_79NormalIcon(t *testing.T) {
	got := FormatUsageStatus(usage(158_000, intPtr(200_000)), FormatUsageOptions{})
	if got != "⛁ 79% (158k)" {
		t.Fatalf("got %q", got)
	}
}

func TestFormatUsageStatus_NoWindowNoWarning(t *testing.T) {
	got := FormatUsageStatus(usage(999_999, nil), FormatUsageOptions{})
	if got != "⛁ 1000k" {
		t.Fatalf("got %q", got)
	}
}

func TestFormatUsageStatus_Below1000NoK(t *testing.T) {
	got := FormatUsageStatus(usage(543, intPtr(200_000)), FormatUsageOptions{})
	if got != "⛁ 0% (543)" {
		t.Fatalf("got %q", got)
	}
}

func TestFormatUsageStatus_Exactly1000OneDecimal(t *testing.T) {
	got := FormatUsageStatus(usage(1000, intPtr(1_000_000)), FormatUsageOptions{})
	if got != "⛁ 0% (1.0k)" {
		t.Fatalf("got %q", got)
	}
}

func TestUsageStatusCandidates_Compacted(t *testing.T) {
	u := usage(13_820, intPtr(200_000))
	u.Compacted = true
	got := UsageStatusCandidates(u)
	want := []string{"⛁ compacted (14k)", "compacted (14k)", "compacted", "14k"}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d: %#v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("candidates[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestFormatUsageStatus_CompactedLabel(t *testing.T) {
	u := usage(13_820, intPtr(200_000))
	u.Compacted = true
	if got := FormatUsageStatus(u, FormatUsageOptions{}); got != "⛁ compacted (14k)" {
		t.Fatalf("got %q", got)
	}
}

func TestFormatUsageStatus_CompactedDegrades(t *testing.T) {
	u := usage(13_820, intPtr(200_000))
	u.Compacted = true
	max := 9
	if got := FormatUsageStatus(u, FormatUsageOptions{MaxColumns: &max}); got != "compacted" {
		t.Fatalf("got %q", got)
	}
	max = 4
	if got := FormatUsageStatus(u, FormatUsageOptions{MaxColumns: &max}); got != "14k" {
		t.Fatalf("got %q", got)
	}
}

func TestFormatUsageStatus_CompactedWithoutWindow(t *testing.T) {
	if got := FormatUsageStatus(ContextUsage{ContextTokens: 13_820, Compacted: true}, FormatUsageOptions{}); got != "⛁ compacted (14k)" {
		t.Fatalf("got %q", got)
	}
}

func TestFormatUsageStatus_NoWindowTenThousandNoDecimal(t *testing.T) {
	got := FormatUsageStatus(usage(10_000, nil), FormatUsageOptions{})
	if got != "⛁ 10k" {
		t.Fatalf("got %q", got)
	}
}

func TestFormatUsageStatus_CompactedWarningWithWindow(t *testing.T) {
	u := usage(900, intPtr(1_000))
	u.Compacted = true
	if got := FormatUsageStatus(u, FormatUsageOptions{}); got != "⚠️ compacted (900)" {
		t.Fatalf("got %q", got)
	}
}

func TestFormatUsageStatus_CompactedZeroWindowNormalIcon(t *testing.T) {
	u := usage(900, intPtr(0))
	u.Compacted = true
	if got := FormatUsageStatus(u, FormatUsageOptions{}); got != "⛁ compacted (900)" {
		t.Fatalf("got %q", got)
	}
}

func TestFormatUsageStatus_PercentFallbackWhenNothingFits(t *testing.T) {
	max := 1
	got := FormatUsageStatus(usage(310_000, intPtr(1_000_000)), FormatUsageOptions{MaxColumns: &max})
	if got != "31%" {
		t.Fatalf("got %q", got)
	}
}
