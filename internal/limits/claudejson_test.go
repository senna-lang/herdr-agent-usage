/**
 * Tests for parsing Claude's cachedUsageUtilization.
 */
package limits

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestWindowFromUtilization(t *testing.T) {
	u := 63.0
	iso := "2026-07-19T20:00:00.000Z"
	got := WindowFromUtilization(&u, &iso, 10080)
	if got == nil || got.UsedPercentage != 63 || got.WindowMinutes == nil || *got.WindowMinutes != 10080 {
		t.Fatalf("got %+v", got)
	}
	wantSec := time.Date(2026, 7, 19, 20, 0, 0, 0, time.UTC).Unix()
	if got.ResetsAt == nil || *got.ResetsAt != wantSec {
		t.Fatalf("resetsAt=%v want %d", got.ResetsAt, wantSec)
	}
	if WindowFromUtilization(nil, nil, 300) != nil {
		t.Fatal("expected nil")
	}
}

func TestProviderLimitsFromClaudeJSON(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{
		"oauthAccount": map[string]any{
			"billingType": "stripe_subscription", "organizationType": "claude_pro",
		},
		"cachedUsageUtilization": map[string]any{
			"fetchedAtMs": 1_700_000_000_000,
			"utilization": map[string]any{
				"five_hour": map[string]any{"utilization": 10, "resets_at": "2026-07-15T16:00:00.000Z"},
				"seven_day": map[string]any{"utilization": 50, "resets_at": "2026-07-20T00:00:00.000Z"},
			},
		},
	})
	result := ProviderLimitsFromClaudeJSON(string(raw), 1_700_000_000_000)
	if result == nil || result.Window(SlotPrimary) == nil || result.Window(SlotPrimary).UsedPercentage != 10 {
		t.Fatalf("primary %+v", result)
	}
	if result.Window(SlotSecondary) == nil || result.Window(SlotSecondary).UsedPercentage != 50 {
		t.Fatalf("secondary %+v", result)
	}
	if result.PlanType == nil || *result.PlanType != "Pro" {
		t.Fatalf("plan %+v", result.PlanType)
	}
	if result.Source == "" || !containsStr(result.Source, "cachedUsageUtilization") {
		t.Fatalf("source %q", result.Source)
	}
	if ProviderLimitsFromClaudeJSON("{}", 0) != nil {
		t.Fatal("expected nil")
	}
}

func TestProviderLimitsFromClaudeJSON_TeamOrg(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{
		"oauthAccount": map[string]any{
			"organizationType": "claude_team",
		},
		"cachedUsageUtilization": map[string]any{
			"fetchedAtMs": 1_700_000_000_000,
			"utilization": map[string]any{
				"five_hour": map[string]any{"utilization": 10, "resets_at": "2026-07-15T16:00:00.000Z"},
			},
		},
	})
	result := ProviderLimitsFromClaudeJSON(string(raw), 1_700_000_000_000)
	if result == nil || result.PlanType == nil || *result.PlanType != "Team" {
		t.Fatalf("plan %+v", result)
	}
}

func TestProviderLimitsFromClaudeJSON_RateLimitTierSingularKey(t *testing.T) {
	// The real ~/.claude.json key is organizationRateLimitTier (singular).
	// organizationType is absent here so the label must come from the tier.
	raw, _ := json.Marshal(map[string]any{
		"oauthAccount": map[string]any{
			"organizationRateLimitTier": "team_tier",
		},
		"cachedUsageUtilization": map[string]any{
			"fetchedAtMs": 1_700_000_000_000,
			"utilization": map[string]any{
				"five_hour": map[string]any{"utilization": 10, "resets_at": "2026-07-15T16:00:00.000Z"},
			},
		},
	})
	result := ProviderLimitsFromClaudeJSON(string(raw), 1_700_000_000_000)
	if result == nil || result.PlanType == nil || *result.PlanType != "Team" {
		t.Fatalf("plan %+v", result)
	}
}

func TestProviderLimitsFromClaudeJSON_UserRateLimitTierFallback(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{
		"oauthAccount": map[string]any{
			"userRateLimitTier": "max_5x",
		},
		"cachedUsageUtilization": map[string]any{
			"fetchedAtMs": 1_700_000_000_000,
			"utilization": map[string]any{
				"five_hour": map[string]any{"utilization": 10, "resets_at": "2026-07-15T16:00:00.000Z"},
			},
		},
	})
	result := ProviderLimitsFromClaudeJSON(string(raw), 1_700_000_000_000)
	if result == nil || result.PlanType == nil || *result.PlanType != "Max 5x" {
		t.Fatalf("plan %+v", result)
	}
}

func containsStr(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 ||
		func() bool {
			for i := 0; i+len(sub) <= len(s); i++ {
				if s[i:i+len(sub)] == sub {
					return true
				}
			}
			return false
		}())
}

func TestAccountEmailFromJSON_Found(t *testing.T) {
	email, ok := AccountEmailFromJSON(`{
		"oauthAccount": {"emailAddress": "user@example.com", "organizationType": "claude_pro"}
	}`)
	if !ok || email != "user@example.com" {
		t.Fatalf("ok=%v email=%q", ok, email)
	}
}

func TestAccountEmailFromJSON_MissingOAuthAccount(t *testing.T) {
	_, ok := AccountEmailFromJSON(`{"cachedUsageUtilization": {}}`)
	if ok {
		t.Fatal("expected no email without oauthAccount")
	}
}

func TestAccountEmailFromJSON_EmptyEmail(t *testing.T) {
	_, ok := AccountEmailFromJSON(`{"oauthAccount": {"emailAddress": ""}}`)
	if ok {
		t.Fatal("expected no email for empty string")
	}
}

func TestAccountEmailFromJSON_InvalidJSON(t *testing.T) {
	_, ok := AccountEmailFromJSON(`not json`)
	if ok {
		t.Fatal("expected no email for invalid JSON")
	}
}

func TestAccountEmailFromJSONPath_MissingFile(t *testing.T) {
	_, ok := AccountEmailFromJSONPath(filepath.Join(t.TempDir(), "missing.json"))
	if ok {
		t.Fatal("expected no email for missing file")
	}
}

func TestProviderLimitsFromClaudeJSON_WeeklyScopedFable(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{
		"cachedUsageUtilization": map[string]any{
			"fetchedAtMs": 1_700_000_000_000,
			"utilization": map[string]any{
				"five_hour": map[string]any{
					"utilization":         29.0,
					"utilization_precise": 28.9,
					"resets_at":           "2026-12-13T20:20:00.089782+00:00",
				},
				"seven_day": map[string]any{
					"utilization":         50.0,
					"utilization_precise": 49.8,
					"resets_at":           "2026-12-18T12:00:00.000000+00:00",
				},
				"limits": []map[string]any{
					{
						"kind":            "weekly_scoped",
						"group":           "weekly",
						"percent":         86,
						"percent_precise": 85.3,
						"resets_at":       "2026-12-17T11:00:00.089977+00:00",
						"scope": map[string]any{
							"model":   map[string]any{"id": nil, "display_name": "Fable"},
							"surface": nil,
						},
					},
				},
			},
		},
	})

	result := ProviderLimitsFromClaudeJSON(string(raw), 1_700_000_000_000)
	if result == nil || result.Window(SlotTertiary) == nil {
		t.Fatalf("expected Tertiary window, got %+v", result)
	}
	if result.Window(SlotTertiary).Scope.Label != "Fable" {
		t.Fatalf("Tertiary.Label=%q want %q", result.Window(SlotTertiary).Scope.Label, "Fable")
	}
	if result.Window(SlotTertiary).WindowMinutes == nil || *result.Window(SlotTertiary).WindowMinutes != 10080 {
		t.Fatalf("Tertiary.WindowMinutes=%v want 10080", result.Window(SlotTertiary).WindowMinutes)
	}
	if result.Window(SlotTertiary).UsedPercentage != 86 {
		t.Fatalf("Tertiary.UsedPercentage=%v want 86", result.Window(SlotTertiary).UsedPercentage)
	}
	wantReset := time.Date(2026, 12, 17, 11, 0, 0, 0, time.UTC).Unix()
	if result.Window(SlotTertiary).ResetsAt == nil || *result.Window(SlotTertiary).ResetsAt != wantReset {
		t.Fatalf("Tertiary.ResetsAt=%v want %d", result.Window(SlotTertiary).ResetsAt, wantReset)
	}
	if len(result.Windows) != 3 {
		t.Fatalf("expected no Extra windows, got %+v", result.Windows)
	}
}

func TestProviderLimitsFromClaudeJSON_MultipleWeeklyScopedAndOnlyScoped(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{
		"cachedUsageUtilization": map[string]any{
			"fetchedAtMs": 1_700_000_000_000,
			"utilization": map[string]any{
				"seven_day_sonnet": map[string]any{"utilization": 99},
				"limits": []map[string]any{
					{
						"kind":            "weekly_scoped",
						"percent":         nil,
						"percent_precise": 115.5, // clamps to 100
						"resets_at":       "2026-12-17T11:00:00Z",
						"scope":           map[string]any{"model": map[string]any{"display_name": "Fable"}},
					},
					{
						"kind":    "weekly_scoped",
						"percent": 40,
						"scope":   map[string]any{"model": map[string]any{"display_name": "   "}}, // skipped
					},
					{
						"kind":      "weekly_scoped",
						"percent":   -5, // clamps to 0
						"resets_at": "2026-12-18T11:00:00Z",
						"scope":     map[string]any{"model": map[string]any{"display_name": "Opus"}},
					},
					{
						"kind":      "weekly_scoped",
						"percent":   32.5,
						"resets_at": "2026-12-19T11:00:00Z",
						"scope":     map[string]any{"model": map[string]any{"display_name": "Sonnet"}},
					},
				},
			},
		},
	})

	result := ProviderLimitsFromClaudeJSON(string(raw), 1_700_000_000_000)
	if result == nil {
		t.Fatal("expected valid ProviderLimits when only scoped weekly windows are present")
	}
	if result.Window(SlotPrimary) != nil || result.Window(SlotSecondary) != nil {
		t.Fatalf("expected nil primary/secondary, got %+v / %+v", result.Window(SlotPrimary), result.Window(SlotSecondary))
	}
	if result.Window(SlotTertiary) == nil || result.Window(SlotTertiary).Scope.Label != "Fable" || result.Window(SlotTertiary).UsedPercentage != 100 {
		t.Fatalf("Tertiary=%+v want Fable 7d 100%%", result.Window(SlotTertiary))
	}
	if len(result.Windows[1:]) != 2 {
		t.Fatalf("len(Extra)=%d want 2 (%+v)", len(result.Windows[1:]), result.Windows[1:])
	}
	if result.Windows[1].Scope.Label != "Opus" || result.Windows[1].UsedPercentage != 0 {
		t.Fatalf("Extra[0]=%+v want Opus 7d 0%%", result.Windows[1])
	}
	if result.Windows[2].Scope.Label != "Sonnet" || result.Windows[2].UsedPercentage != 32.5 {
		t.Fatalf("Extra[1]=%+v want Sonnet 7d 32.5%%", result.Windows[2])
	}
}

func TestProviderLimitsFromClaudeJSON_LegacySevenDayFableFallback(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{
		"cachedUsageUtilization": map[string]any{
			"fetchedAtMs": 1_700_000_000_000,
			"utilization": map[string]any{
				"five_hour":       map[string]any{"utilization": 12, "resets_at": "2026-12-13T20:00:00Z"},
				"seven_day_fable": map[string]any{"utilization": 73, "resets_at": "2026-12-17T11:00:00Z"},
				"seven_day_opus":  map[string]any{"utilization_precise": 41.5, "resets_at": "2026-12-18T11:00:00Z"},
			},
		},
	})

	result := ProviderLimitsFromClaudeJSON(string(raw), 1_700_000_000_000)
	if result == nil || result.Window(SlotTertiary) == nil {
		t.Fatalf("expected Tertiary from seven_day_fable, got %+v", result)
	}
	if result.Window(SlotTertiary).Scope.Label != "Fable" || result.Window(SlotTertiary).UsedPercentage != 73 {
		t.Fatalf("Tertiary=%+v want Fable 7d 73%%", result.Window(SlotTertiary))
	}
	if result.Window(SlotTertiary).WindowMinutes == nil || *result.Window(SlotTertiary).WindowMinutes != 10080 {
		t.Fatalf("Tertiary.WindowMinutes=%v want 10080", result.Window(SlotTertiary).WindowMinutes)
	}
	wantReset := time.Date(2026, 12, 17, 11, 0, 0, 0, time.UTC).Unix()
	if result.Window(SlotTertiary).ResetsAt == nil || *result.Window(SlotTertiary).ResetsAt != wantReset {
		t.Fatalf("Tertiary.ResetsAt=%v want %d", result.Window(SlotTertiary).ResetsAt, wantReset)
	}
	if len(result.Windows[2:]) != 1 || result.Windows[2].Scope.Label != "Opus" || result.Windows[2].UsedPercentage != 41.5 {
		t.Fatalf("Extra=%+v want [Opus 7d 41.5%%]", result.Windows[2:])
	}
}

func TestClaudeWindowsFromUsagePayload_LimitsFallbackForSessionAndWeeklyAll(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{
		"limits": []map[string]any{
			{"kind": "session", "percent": 25, "resets_at": "2026-12-13T20:00:00Z"},
			{"kind": "weekly_all", "percent_precise": 61.2, "resets_at": "2026-12-19T11:00:00Z"},
			{
				"kind":      "weekly_scoped",
				"percent":   80,
				"resets_at": "2026-12-17T11:00:00Z",
				"scope":     map[string]any{"model": map[string]any{"display_name": "Fable"}},
			},
		},
	})

	primary, secondary, tertiary, extra, ok := claudeWindowsFromUsagePayload(raw)
	if !ok {
		t.Fatal("expected ok=true")
	}
	if primary == nil || primary.UsedPercentage != 25 || primary.WindowMinutes == nil || *primary.WindowMinutes != 300 {
		t.Fatalf("primary=%+v", primary)
	}
	if secondary == nil || secondary.UsedPercentage != 61.2 || secondary.WindowMinutes == nil || *secondary.WindowMinutes != 10080 {
		t.Fatalf("secondary=%+v", secondary)
	}
	if tertiary == nil || tertiary.Scope.Label != "Fable" || tertiary.UsedPercentage != 80 {
		t.Fatalf("tertiary=%+v", tertiary)
	}
	if len(extra) != 0 {
		t.Fatalf("extra=%+v", extra)
	}
}
