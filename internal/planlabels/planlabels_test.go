/**
 * Tests for plan label normalization.
 */
package planlabels

import "testing"

func TestClaudePlanLabel_Pro(t *testing.T) {
	got := ClaudePlanLabel(strPtr("claude_pro"), nil)
	if got == nil || *got != "Pro" {
		t.Fatalf("got %#v, want Pro", got)
	}
}

func TestClaudePlanLabel_Max5xFromTier(t *testing.T) {
	got := ClaudePlanLabel(nil, strPtr("default_claude_max_5x"))
	if got == nil || *got != "Max 5x" {
		t.Fatalf("got %#v, want Max 5x", got)
	}
}

func TestGrokPlanLabel_Lite(t *testing.T) {
	got := GrokPlanLabel(strPtr("SUBSCRIPTION_TIER_SUPER_GROK_LITE"))
	if got == nil || *got != "Lite" {
		t.Fatalf("got %#v, want Lite", got)
	}
}

func TestGrokPlanLabel_SuperGrok(t *testing.T) {
	got := GrokPlanLabel(strPtr("SUBSCRIPTION_TIER_SUPER_GROK"))
	if got == nil || *got != "SuperGrok" {
		t.Fatalf("got %#v, want SuperGrok", got)
	}
}

func TestCodexPlanLabel_Plus(t *testing.T) {
	got := CodexPlanLabel(strPtr("plus"))
	if got == nil || *got != "Plus" {
		t.Fatalf("got %#v, want Plus", got)
	}
}

func TestOpencodePlanLabel_Go(t *testing.T) {
	got := OpencodePlanLabel(strPtr("go"))
	if got == nil || *got != "Go" {
		t.Fatalf("got %#v, want Go", got)
	}
}

func TestClaudePlanLabel_EmptyOrganizationWithNilTierIsNil(t *testing.T) {
	got := ClaudePlanLabel(strPtr(""), nil)
	if got != nil {
		t.Fatalf("got %q, want nil", *got)
	}
}

func TestClaudePlanLabel_UnknownOrganizationFallsBackToHumanizedName(t *testing.T) {
	got := ClaudePlanLabel(strPtr("CLAUDE_CUSTOM--TIER"), nil)
	if got == nil {
		t.Fatalf("got nil, want Custom Tier")
	}
	if *got != "Custom Tier" {
		t.Fatalf("got %q, want Custom Tier", *got)
	}
}

func TestGrokPlanLabel_Free(t *testing.T) {
	got := GrokPlanLabel(strPtr("SUBSCRIPTION_TIER_FREE"))
	if got == nil {
		t.Fatalf("got nil, want Free")
	}
	if *got != "Free" {
		t.Fatalf("got %q, want Free", *got)
	}
}

func TestOpencodePlanLabel_UnknownPlanHumanizesUnicodeDigitsAndSeparators(t *testing.T) {
	got := OpencodePlanLabel(strPtr("\u00e9QUIPE__PLUS-2026"))
	want := "\u00c9quipe Plus 2026"
	if got == nil {
		t.Fatalf("got nil, want %q", want)
	}
	if *got != want {
		t.Fatalf("got %q, want %q", *got, want)
	}
}
