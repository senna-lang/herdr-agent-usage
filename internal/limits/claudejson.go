/**
 * Reads rate-limit windows from cachedUsageUtilization in ~/.claude.json.
 */
package limits

import (
	"encoding/json"
	"github.com/senna-lang/herdr-agent-usage/internal/fsutil"
	"math"
	"os"
	"path/filepath"
	"strings"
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
	home, _ := fsutil.UserHomeDir()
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
	var parsed struct {
		CachedUsageUtilization *struct {
			FetchedAtMs *float64 `json:"fetchedAtMs"`
			Utilization *struct {
				FiveHour *utilizationWindow `json:"five_hour"`
				SevenDay *utilizationWindow `json:"seven_day"`
			} `json:"utilization"`
		} `json:"cachedUsageUtilization"`
		OAuthAccount *struct {
			OrganizationType *string `json:"organizationType"`
			// The real key is singular; the plural stays as a legacy fallback.
			OrganizationRateLimitTier  *string `json:"organizationRateLimitTier"`
			OrganizationRateLimitTiers *string `json:"organizationRateLimitTiers"`
			UserRateLimitTier          *string `json:"userRateLimitTier"`
			SeatTier                   *string `json:"seatTier"`
		} `json:"oauthAccount"`
	}
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		return nil
	}
	cache := parsed.CachedUsageUtilization
	if cache == nil || cache.Utilization == nil {
		return nil
	}
	var primary, secondary *LimitWindow
	if cache.Utilization.FiveHour != nil {
		primary = WindowFromUtilization(cache.Utilization.FiveHour.Utilization, cache.Utilization.FiveHour.ResetsAt, 300)
	}
	if cache.Utilization.SevenDay != nil {
		secondary = WindowFromUtilization(cache.Utilization.SevenDay.Utilization, cache.Utilization.SevenDay.ResetsAt, 10080)
	}
	if primary == nil && secondary == nil {
		return nil
	}

	var org, tier *string
	if parsed.OAuthAccount != nil {
		if parsed.OAuthAccount.OrganizationType != nil {
			org = parsed.OAuthAccount.OrganizationType
		} else {
			org = parsed.OAuthAccount.SeatTier
		}
		// Most specific first: per-user tier, then org tier (singular is the
		// real key), then the legacy plural spelling.
		switch {
		case parsed.OAuthAccount.UserRateLimitTier != nil:
			tier = parsed.OAuthAccount.UserRateLimitTier
		case parsed.OAuthAccount.OrganizationRateLimitTier != nil:
			tier = parsed.OAuthAccount.OrganizationRateLimitTier
		default:
			tier = parsed.OAuthAccount.OrganizationRateLimitTiers
		}
	}
	plan := planlabels.ClaudePlanLabel(org, tier)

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
	return &out
}

// CollectClaudeLimitsFromJSON reads path and parses limits.
func CollectClaudeLimitsFromJSON(nowMs int64, path string) *ProviderLimits {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return ProviderLimitsFromClaudeJSON(string(raw), nowMs)
}

// AccountEmailFromJSON extracts oauthAccount.emailAddress from a
// ~/.claude.json body. Used for display only: distinguishing two configured
// Claude profiles that share no explicit label, by the account actually
// logged into each one.
func AccountEmailFromJSON(rawJSON string) (string, bool) {
	var parsed struct {
		OAuthAccount *struct {
			EmailAddress *string `json:"emailAddress"`
		} `json:"oauthAccount"`
	}
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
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
	return AccountEmailFromJSON(string(raw))
}

// claudeLoginIdentity is a complete Claude login: email and organizationUuid
// both present. Either alone is not an account. The email is returned as
// written; the join key lowercases it.
func claudeLoginIdentity(path string) (email, org string, ok bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", "", false
	}
	var parsed struct {
		OAuthAccount *struct {
			EmailAddress     *string `json:"emailAddress"`
			OrganizationUUID *string `json:"organizationUuid"`
		} `json:"oauthAccount"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil || parsed.OAuthAccount == nil {
		return "", "", false
	}
	if parsed.OAuthAccount.EmailAddress == nil || parsed.OAuthAccount.OrganizationUUID == nil {
		return "", "", false
	}
	email = strings.TrimSpace(*parsed.OAuthAccount.EmailAddress)
	org = strings.TrimSpace(*parsed.OAuthAccount.OrganizationUUID)
	if email == "" || org == "" {
		return "", "", false
	}
	return email, org, true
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
