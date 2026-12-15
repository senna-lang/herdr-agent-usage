/**
 * Reads rate-limit windows from cachedUsageUtilization in ~/.claude.json.
 */
package limits

import (
	"encoding/json"
	"github.com/senna-lang/herdr-agent-usage/internal/limitscore"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/planlabels"
)

const (
	claudeSessionWindowMinutes = 300
	claudeWeeklyWindowMinutes  = 10080
)

type aggregateUtilizationWindow struct {
	Utilization *float64 `json:"utilization"`
	ResetsAt    *string  `json:"resets_at"`
}

type utilizationWindow struct {
	aggregateUtilizationWindow
	UtilizationPrecise *float64 `json:"utilization_precise"`
}

func (u *utilizationWindow) usedPercent() *float64 {
	if u == nil {
		return nil
	}
	if u.Utilization != nil {
		return u.Utilization
	}
	return u.UtilizationPrecise
}

type claudeLimitEntry struct {
	Kind           string            `json:"kind"`
	Group          string            `json:"group"`
	Percent        *float64          `json:"percent"`
	PercentPrecise *float64          `json:"percent_precise"`
	ResetsAt       *string           `json:"resets_at"`
	Scope          *claudeLimitScope `json:"scope"`
}

func (e claudeLimitEntry) usedPercent() *float64 {
	if e.Percent != nil {
		return e.Percent
	}
	return e.PercentPrecise
}

type claudeLimitScope struct {
	Model *claudeLimitModelScope `json:"model"`
}

type claudeLimitModelScope struct {
	ID          *string `json:"id"`
	DisplayName *string `json:"display_name"`
}

// claudeUsagePayload is the JSON shape shared by Anthropic's /api/oauth/usage
// response and ~/.claude.json's cachedUsageUtilization.utilization object.
type claudeUsagePayload struct {
	FiveHour       *utilizationWindow `json:"five_hour"`
	SevenDay       *utilizationWindow `json:"seven_day"`
	SevenDayFable  *utilizationWindow `json:"seven_day_fable"`
	SevenDayOpus   *utilizationWindow `json:"seven_day_opus"`
	SevenDaySonnet *utilizationWindow `json:"seven_day_sonnet"`
	Limits         []claudeLimitEntry `json:"limits"`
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

func clampedLimitWindow(used *float64, resetsAtISO *string, windowMinutes int, scope *LimitScope) *LimitWindow {
	if used == nil || math.IsNaN(*used) || math.IsInf(*used, 0) {
		return nil
	}
	clamped := math.Max(0, math.Min(100, *used))
	wm := windowMinutes
	w := &LimitWindow{
		UsedPercentage: clamped,
		WindowMinutes:  &wm,
		Scope:          scope,
	}
	if scope != nil && scope.ID != "" {
		w.ID = "anthropic:7d:" + scope.ID
	}
	if resetsAtISO != nil {
		if sec := parseResetsAtEpochSeconds(*resetsAtISO); sec != nil {
			w.ResetsAt = sec
		}
	}
	return w
}

func claudeLimitWindowByKind(entries []claudeLimitEntry, kind string, windowMinutes int) *LimitWindow {
	for _, entry := range entries {
		if entry.Kind != kind {
			continue
		}
		if w := clampedLimitWindow(entry.usedPercent(), entry.ResetsAt, windowMinutes, nil); w != nil {
			return w
		}
	}
	return nil
}

// scopedWeeklyWindowsFromClaudePayload extracts model-scoped 7-day windows
// from limits[] ("weekly_scoped" entries with a model display_name), falling
// back to the legacy top-level seven_day_* fields when limits[] yielded none.
func scopedWeeklyWindowsFromClaudePayload(p *claudeUsagePayload) []*LimitWindow {
	if p == nil {
		return nil
	}
	var out []*LimitWindow
	for _, entry := range p.Limits {
		if entry.Kind != "weekly_scoped" {
			continue
		}
		if entry.Scope == nil || entry.Scope.Model == nil || entry.Scope.Model.DisplayName == nil {
			continue
		}
		name := strings.TrimSpace(*entry.Scope.Model.DisplayName)
		if name == "" {
			continue
		}
		scope := &LimitScope{Label: name}
		if id := entry.Scope.Model.ID; id != nil {
			scope.ID = strings.TrimSpace(*id)
		}
		if w := clampedLimitWindow(entry.usedPercent(), entry.ResetsAt, claudeWeeklyWindowMinutes, scope); w != nil {
			out = append(out, w)
		}
	}
	if len(out) > 0 {
		return out
	}

	legacy := []struct {
		win   *utilizationWindow
		scope *LimitScope
	}{
		{p.SevenDayFable, &LimitScope{ID: "fable", Label: "Fable"}},
		{p.SevenDayOpus, &LimitScope{ID: "opus", Label: "Opus"}},
		{p.SevenDaySonnet, &LimitScope{ID: "sonnet", Label: "Sonnet"}},
	}
	for _, item := range legacy {
		if item.win == nil {
			continue
		}
		if w := clampedLimitWindow(item.win.usedPercent(), item.win.ResetsAt, claudeWeeklyWindowMinutes, item.scope); w != nil {
			out = append(out, w)
		}
	}
	return out
}

// claudeWindowsFromUsagePayload parses Anthropic's /api/oauth/usage (and
// ~/.claude.json cachedUsageUtilization.utilization) JSON body into windows:
// primary (5h session), secondary (7d overall), tertiary (first model-scoped
// 7d bucket), and extra (any remaining model-scoped 7d buckets).
func claudeWindowsFromUsagePayload(raw []byte) (primary, secondary, tertiary *LimitWindow, extra []*LimitWindow, ok bool) {
	var payload claudeUsagePayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, nil, nil, nil, false
	}
	return claudeWindowsFromPayload(&payload)
}

func claudeWindowsFromPayload(p *claudeUsagePayload) (primary, secondary, tertiary *LimitWindow, extra []*LimitWindow, ok bool) {
	if p == nil {
		return nil, nil, nil, nil, false
	}
	if p.FiveHour != nil {
		primary = clampedLimitWindow(p.FiveHour.usedPercent(), p.FiveHour.ResetsAt, claudeSessionWindowMinutes, nil)
	}
	if primary == nil {
		primary = claudeLimitWindowByKind(p.Limits, "session", claudeSessionWindowMinutes)
	}
	if p.SevenDay != nil {
		secondary = clampedLimitWindow(p.SevenDay.usedPercent(), p.SevenDay.ResetsAt, claudeWeeklyWindowMinutes, nil)
	}
	if secondary == nil {
		secondary = claudeLimitWindowByKind(p.Limits, "weekly_all", claudeWeeklyWindowMinutes)
	}

	scoped := scopedWeeklyWindowsFromClaudePayload(p)
	if len(scoped) > 0 {
		tertiary = scoped[0]
		if len(scoped) > 1 {
			extra = scoped[1:]
		}
	}

	ok = primary != nil || secondary != nil || tertiary != nil || len(extra) > 0
	return primary, secondary, tertiary, extra, ok
}

// Session and account-wide weekly meters have the same identities across
// native, statusLine, OAuth and borrowed readings.
func claudeWindows(primary, secondary, tertiary *LimitWindow, extra []*LimitWindow) []LimitWindow {
	return limitscore.WindowsFromSlots(identifiedWindow(primary, "anthropic:5h"), identifiedWindow(secondary, "anthropic:7d"), tertiary, extra...)
}

// ProviderLimitsFromClaudeJSON parses all windows from a raw ~/.claude.json
// body. CollectClaudeLimits applies the model-limit setting during collection.
func ProviderLimitsFromClaudeJSON(rawJSON string, nowMs int64) *ProviderLimits {
	limits, _ := limitsAndPlanFromClaudeJSON([]byte(rawJSON), nowMs, true)
	return limits
}

type aggregateClaudeUsagePayload struct {
	FiveHour *aggregateUtilizationWindow `json:"five_hour"`
	SevenDay *aggregateUtilizationWindow `json:"seven_day"`
}

type claudeUsageCache[T any] struct {
	FetchedAtMs *float64 `json:"fetchedAtMs"`
	Utilization *T       `json:"utilization"`
}

func decodeClaudeUsageCache[T any](rawJSON []byte) *claudeUsageCache[T] {
	var parsed struct {
		Cache *claudeUsageCache[T] `json:"cachedUsageUtilization"`
	}
	if err := json.Unmarshal(rawJSON, &parsed); err != nil || parsed.Cache == nil || parsed.Cache.Utilization == nil {
		return nil
	}
	return parsed.Cache
}

func limitsAndPlanFromClaudeJSON(rawJSON []byte, nowMs int64, showModelLimits bool) (*ProviderLimits, *string) {
	// Account metadata is valid independently of whether native windows
	// exist or decode. A malformed plan still invalidates the native
	// candidate, as in the original combined decode.
	plan, ok := claudePlanFromJSON(rawJSON)
	if !ok {
		return nil, nil
	}

	var primary, secondary, tertiary *LimitWindow
	var extra []*LimitWindow
	var fetchedAt *float64
	if showModelLimits {
		cache := decodeClaudeUsageCache[claudeUsagePayload](rawJSON)
		if cache == nil {
			return nil, plan
		}
		primary, secondary, tertiary, extra, ok = claudeWindowsFromPayload(cache.Utilization)
		if !ok {
			return nil, plan
		}
		fetchedAt = cache.FetchedAtMs
	} else {
		// Decode only the legacy fields so malformed extensions cannot
		// invalidate otherwise usable aggregate windows.
		cache := decodeClaudeUsageCache[aggregateClaudeUsagePayload](rawJSON)
		if cache == nil {
			return nil, plan
		}
		if w := cache.Utilization.FiveHour; w != nil {
			primary = WindowFromUtilization(w.Utilization, w.ResetsAt, claudeSessionWindowMinutes)
		}
		if w := cache.Utilization.SevenDay; w != nil {
			secondary = WindowFromUtilization(w.Utilization, w.ResetsAt, claudeWeeklyWindowMinutes)
		}
		if primary == nil && secondary == nil {
			return nil, plan
		}
		fetchedAt = cache.FetchedAtMs
	}

	fetchedAtMs := nowMs
	if fetchedAt != nil && !math.IsNaN(*fetchedAt) {
		fetchedAtMs = int64(*fetchedAt)
	}
	ageMin := int(math.Max(0, math.Round(float64(nowMs-fetchedAtMs)/60_000)))
	out := ProviderLimits{
		ProviderID:  "claude",
		Label:       "Claude",
		Windows:     claudeWindows(primary, secondary, tertiary, extra),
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

// CollectClaudeLimitsFromJSON reads path and parses all raw windows.
// CollectClaudeLimits applies the model-limit setting during collection.
func CollectClaudeLimitsFromJSON(nowMs int64, path string) *ProviderLimits {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	limits, _ := limitsAndPlanFromClaudeJSON(raw, nowMs, true)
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
