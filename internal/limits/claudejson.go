/**
 * Reads rate-limit windows from cachedUsageUtilization in ~/.claude.json.
 */
package limits

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/planlabels"
)

type utilizationWindow struct {
	Utilization *float64 `json:"utilization"`
	ResetsAt    *string  `json:"resets_at"`
}

// ResolveClaudeJSONPath returns CLAUDE_CONFIG_JSON or ~/.claude.json.
func ResolveClaudeJSONPath() string {
	if v := os.Getenv("CLAUDE_CONFIG_JSON"); v != "" {
		return v
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude.json")
}

func parseResetsAtEpochSeconds(iso string) *int64 {
	if iso == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, iso)
	if err != nil {
		t, err = time.Parse(time.RFC3339, iso)
	}
	if err != nil {
		return nil
	}
	sec := t.Unix()
	return &sec
}

// WindowFromUtilization maps utilization (used %) to LimitWindow.
func WindowFromUtilization(utilization *float64, resetsAtISO *string, windowMinutes int) *LimitWindow {
	if utilization == nil || math.IsNaN(*utilization) || math.IsInf(*utilization, 0) {
		return nil
	}
	w := &LimitWindow{UsedPercentage: *utilization, WindowMinutes: &windowMinutes}
	if resetsAtISO != nil {
		if sec := parseResetsAtEpochSeconds(*resetsAtISO); sec != nil {
			w.ResetsAt = sec
		}
	}
	return w
}

// ProviderLimitsFromClaudeJSON builds ProviderLimits from a ~/.claude.json body.
func ProviderLimitsFromClaudeJSON(rawJSON string, nowMs int64) *ProviderLimits {
	limits, _ := limitsAndPlanFromClaudeJSON([]byte(rawJSON), nowMs)
	return limits
}

func limitsAndPlanFromClaudeJSON(rawJSON []byte, nowMs int64) (*ProviderLimits, *string) {
	// Account metadata is valid independently of whether native windows
	// exist or decode. A malformed plan still invalidates the native
	// candidate, as in the original combined decode.
	plan, ok := claudePlanFromJSON(rawJSON)
	if !ok {
		return nil, nil
	}
	var parsed struct {
		CachedUsageUtilization *struct {
			FetchedAtMs *float64 `json:"fetchedAtMs"`
			Utilization *struct {
				FiveHour *utilizationWindow `json:"five_hour"`
				SevenDay *utilizationWindow `json:"seven_day"`
			} `json:"utilization"`
		} `json:"cachedUsageUtilization"`
	}
	if err := json.Unmarshal(rawJSON, &parsed); err != nil {
		return nil, plan
	}
	cache := parsed.CachedUsageUtilization
	if cache == nil || cache.Utilization == nil {
		return nil, plan
	}
	var primary, secondary *LimitWindow
	if cache.Utilization.FiveHour != nil {
		primary = WindowFromUtilization(cache.Utilization.FiveHour.Utilization, cache.Utilization.FiveHour.ResetsAt, 300)
	}
	if cache.Utilization.SevenDay != nil {
		secondary = WindowFromUtilization(cache.Utilization.SevenDay.Utilization, cache.Utilization.SevenDay.ResetsAt, 10080)
	}
	if primary == nil && secondary == nil {
		return nil, plan
	}

	fetchedAtMs := nowMs
	if cache.FetchedAtMs != nil && !math.IsNaN(*cache.FetchedAtMs) {
		fetchedAtMs = int64(*cache.FetchedAtMs)
	}
	ageMin := int(math.Max(0, math.Round(float64(nowMs-fetchedAtMs)/60_000)))
	out := ProviderLimits{
		ProviderID:  "claude",
		Label:       "Claude",
		Primary:     primary,
		Secondary:   secondary,
		PlanType:    plan,
		Source:      "claude.json cachedUsageUtilization",
		FetchedAtMs: fetchedAtMs,
	}
	if ageMin > 120 {
		markStale(&out, ageMin)
	}
	return &out, plan
}

func claudePlanFromJSON(rawJSON []byte) (plan *string, ok bool) {
	var parsed struct {
		OAuthAccount *struct {
			OrganizationType *string `json:"organizationType"`
			// The real key is singular; the plural stays as a legacy fallback.
			OrganizationRateLimitTier  *string `json:"organizationRateLimitTier"`
			OrganizationRateLimitTiers *string `json:"organizationRateLimitTiers"`
			UserRateLimitTier          *string `json:"userRateLimitTier"`
			SeatTier                   *string `json:"seatTier"`
		} `json:"oauthAccount"`
	}
	if err := json.Unmarshal(rawJSON, &parsed); err != nil {
		return nil, false
	}
	account := parsed.OAuthAccount
	if account == nil {
		return nil, true
	}

	org := account.OrganizationType
	if org == nil {
		org = account.SeatTier
	}
	// Most specific first: per-user tier, then org tier (singular is the
	// real key), then the legacy plural spelling.
	var tier *string
	switch {
	case account.UserRateLimitTier != nil:
		tier = account.UserRateLimitTier
	case account.OrganizationRateLimitTier != nil:
		tier = account.OrganizationRateLimitTier
	default:
		tier = account.OrganizationRateLimitTiers
	}
	return planlabels.ClaudePlanLabel(org, tier), true
}

// CollectClaudeLimitsFromJSON reads path and parses limits.
func CollectClaudeLimitsFromJSON(nowMs int64, path string) *ProviderLimits {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	limits, _ := limitsAndPlanFromClaudeJSON(raw, nowMs)
	return limits
}

// AccountEmailFromJSON extracts oauthAccount.emailAddress from a
// ~/.claude.json body. Used for display only: distinguishing two configured
// Claude profiles that share no explicit label, by the account actually
// logged into each one.
func AccountEmailFromJSON(rawJSON string) (string, bool) {
	return accountEmailFromJSON([]byte(rawJSON))
}

func accountEmailFromJSON(rawJSON []byte) (string, bool) {
	var parsed struct {
		OAuthAccount *struct {
			EmailAddress *string `json:"emailAddress"`
		} `json:"oauthAccount"`
	}
	if err := json.Unmarshal(rawJSON, &parsed); err != nil {
		return "", false
	}
	if parsed.OAuthAccount == nil || parsed.OAuthAccount.EmailAddress == nil || *parsed.OAuthAccount.EmailAddress == "" {
		return "", false
	}
	return *parsed.OAuthAccount.EmailAddress, true
}

// AccountEmailFromJSONPath reads path and extracts the account email.
func AccountEmailFromJSONPath(path string) (string, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	return accountEmailFromJSON(raw)
}

// claudeLoginFromJSON returns the login fields as written, without depending
// on optional plan fields. A complete identity requires both nonblank values.
func claudeLoginFromJSON(rawJSON []byte) (email, org string) {
	var parsed struct {
		OAuthAccount *struct {
			EmailAddress     *string `json:"emailAddress"`
			OrganizationUUID *string `json:"organizationUuid"`
		} `json:"oauthAccount"`
	}
	if err := json.Unmarshal(rawJSON, &parsed); err != nil {
		// Borrowing only uses email, even if the organization is malformed.
		email, _ = accountEmailFromJSON(rawJSON)
		return email, ""
	}
	if account := parsed.OAuthAccount; account != nil {
		if account.EmailAddress != nil {
			email = *account.EmailAddress
		}
		if account.OrganizationUUID != nil {
			org = *account.OrganizationUUID
		}
	}
	return email, org
}

// markStale records that out's windows were observed ageMin minutes ago,
// past the adapter's freshness bound: the structured StaleMinutes for
// renderers that pick a look from it, and the "stale ~Nm ago" Note the
// text panel prints.
func markStale(out *ProviderLimits, ageMin int) {
	note := "stale ~" + itoa(ageMin) + "m ago"
	out.Note = &note
	age := ageMin
	out.StaleMinutes = &age
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [16]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
