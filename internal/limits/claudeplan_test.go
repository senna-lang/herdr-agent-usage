/**
 * Tests that a Claude statusLine reading keeps the login's plan label.
 */
package limits

import (
	"path/filepath"
	"testing"
)

// claudePlanLogin is a complete Claude Pro login with an older native reading.
func claudePlanLogin(email, org string) map[string]any {
	return map[string]any{
		"oauthAccount": map[string]any{
			"emailAddress":     email,
			"organizationUuid": org,
			"organizationType": "claude_pro",
		},
		"cachedUsageUtilization": map[string]any{
			"fetchedAtMs": review141Now - 30*60_000,
			"utilization": map[string]any{
				"five_hour": map[string]any{"utilization": 40, "resets_at": "2026-07-15T16:00:00.000Z"},
			},
		},
	}
}

// The statusLine payload has no plan. A fresher cache proven to be this login's
// wins on windows and takes the plan from the same login's oauthAccount.
func TestCollectClaudeLimits_ProvenStatusLineKeepsLoginPlan(t *testing.T) {
	const (
		email = "a@x.com"
		org   = "11111111-1111-4111-8111-111111111111"
	)
	for _, name := range []string{"newer-than-native", "oauth-only", "malformed-native", "malformed-tier"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			jsonPath := filepath.Join(dir, ".claude.json")
			cachePath := filepath.Join(dir, "claude-limits-latest.json")
			useAgentDB(t)
			login := claudePlanLogin(" "+email+" ", " "+org+" ")
			wantPlan := "Pro"
			switch name {
			case "oauth-only":
				delete(login, "cachedUsageUtilization")
			case "malformed-native":
				login["cachedUsageUtilization"] = map[string]any{"utilization": "invalid"}
			case "malformed-tier":
				login["oauthAccount"].(map[string]any)["userRateLimitTier"] = 42
				wantPlan = ""
			}
			review141WriteJSON(t, jsonPath, login)
			review141WriteJSON(t, cachePath, review141ProvenanceCache(email, org, 15, review141Now-60_000))

			got := CollectClaudeLimits(review141Now, CollectClaudeLimitsOptions{StatusLineCachePath: cachePath, ClaudeJSONPath: jsonPath})
			if got.Window(SlotPrimary) == nil || got.Window(SlotPrimary).UsedPercentage != 15 || got.Source != "claude statusLine cache" {
				t.Fatalf("Primary = %+v, Source = %q, want the fresher statusLine 15%%", got.Window(SlotPrimary), got.Source)
			}
			if got.Account == "" {
				t.Fatal("a matching statusLine reading must carry the sharing key")
			}
			if wantPlan == "" {
				if got.PlanType != nil {
					t.Fatalf("PlanType = %q, want none for malformed plan fields", *got.PlanType)
				}
			} else if got.PlanType == nil || *got.PlanType != wantPlan {
				t.Fatalf("PlanType = %v, want %q", got.PlanType, wantPlan)
			}
		})
	}
}

// An untagged cache is not proven to be this login's, so it gets no plan.
func TestCollectClaudeLimits_UntaggedStatusLineGetsNoPlan(t *testing.T) {
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, ".claude.json")
	cachePath := filepath.Join(dir, "claude-limits-latest.json")
	useAgentDB(t)
	review141WriteJSON(t, jsonPath, claudePlanLogin("a@x.com", "11111111-1111-4111-8111-111111111111"))
	review141WriteJSON(t, cachePath, review141ProvenanceCache("", "", 15, review141Now-60_000))

	got := CollectClaudeLimits(review141Now, CollectClaudeLimitsOptions{StatusLineCachePath: cachePath, ClaudeJSONPath: jsonPath})
	if got.Window(SlotPrimary) == nil || got.Window(SlotPrimary).UsedPercentage != 15 {
		t.Fatalf("Primary = %+v, want the fresher statusLine 15%%", got.Window(SlotPrimary))
	}
	if got.PlanType != nil {
		t.Fatalf("PlanType = %q, want none for an unproven reading", *got.PlanType)
	}
}

func TestCollectClaudeLimits_OldOrganizationStatusLineFallsBackToNative(t *testing.T) {
	dir := t.TempDir()
	const (
		email  = "a@x.com"
		newOrg = "11111111-1111-4111-8111-111111111111"
		oldOrg = "22222222-2222-4222-8222-222222222222"
	)
	jsonPath := filepath.Join(dir, ".claude.json")
	cachePath := filepath.Join(dir, "claude-limits-latest.json")
	useAgentDB(t)
	review141WriteJSON(t, jsonPath, claudePlanLogin(email, newOrg))
	review141WriteJSON(t, cachePath, review141ProvenanceCache(email, oldOrg, 15, review141Now-60_000))

	got := CollectClaudeLimits(review141Now, CollectClaudeLimitsOptions{StatusLineCachePath: cachePath, ClaudeJSONPath: jsonPath})
	if got.Window(SlotPrimary) == nil || got.Window(SlotPrimary).UsedPercentage != 40 || got.Source != "claude.json cachedUsageUtilization" {
		t.Fatalf("Primary = %+v, Source = %q, want the native 40%%", got.Window(SlotPrimary), got.Source)
	}
	if got.Account != "" {
		t.Fatal("a native reading must not carry the sharing key")
	}
}
