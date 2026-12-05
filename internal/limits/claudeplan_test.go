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
	dir := t.TempDir()
	const (
		email = "a@x.com"
		org   = "11111111-1111-4111-8111-111111111111"
	)
	jsonPath := filepath.Join(dir, ".claude.json")
	cachePath := filepath.Join(dir, "claude-limits-latest.json")
	review141WriteJSON(t, jsonPath, claudePlanLogin(email, org))
	review141WriteJSON(t, cachePath, review141ProvenanceCache(email, org, 15, review141Now-60_000))

	got := CollectClaudeLimits(review141Now, CollectClaudeLimitsOptions{StatusLineCachePath: cachePath, ClaudeJSONPath: jsonPath})
	if got.Primary == nil || got.Primary.UsedPercentage != 15 {
		t.Fatalf("Primary = %+v, want the fresher statusLine 15%%", got.Primary)
	}
	if got.PlanType == nil || *got.PlanType != "Pro" {
		t.Fatalf("PlanType = %v, want the login's Pro", got.PlanType)
	}
}

// An untagged cache is not proven to be this login's, so it gets no plan.
func TestCollectClaudeLimits_UntaggedStatusLineGetsNoPlan(t *testing.T) {
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, ".claude.json")
	cachePath := filepath.Join(dir, "claude-limits-latest.json")
	review141WriteJSON(t, jsonPath, claudePlanLogin("a@x.com", "11111111-1111-4111-8111-111111111111"))
	review141WriteJSON(t, cachePath, review141ProvenanceCache("", "", 15, review141Now-60_000))

	got := CollectClaudeLimits(review141Now, CollectClaudeLimitsOptions{StatusLineCachePath: cachePath, ClaudeJSONPath: jsonPath})
	if got.Primary == nil || got.Primary.UsedPercentage != 15 {
		t.Fatalf("Primary = %+v, want the fresher statusLine 15%%", got.Primary)
	}
	if got.PlanType != nil {
		t.Fatalf("PlanType = %q, want none for an unproven reading", *got.PlanType)
	}
}
