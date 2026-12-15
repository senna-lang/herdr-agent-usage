/**
 * Tests for cached Claude OAuth usage collection and merging into CollectClaudeLimits.
 */
package limits

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const testOAuthAccessToken = "sk-ant-oat01-super-secret-bearer-token-do-not-persist"

func writeTestCredentialsFile(t *testing.T, path, accessToken string, expiresAtMs int64, accountUUID, orgUUID string) {
	t.Helper()
	payload := map[string]any{
		"claudeAiOauth": map[string]any{
			"accessToken":      accessToken,
			"expiresAt":        expiresAtMs,
			"accountUuid":      accountUUID,
			"organizationUuid": orgUUID,
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func testClaudeOAuthPayloadJSON() []byte {
	raw, _ := json.Marshal(map[string]any{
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
	})
	return raw
}

func sampleOAuthUsage(fiveHourPct, sevenDayPct, fablePct float64, fiveHourReset, sevenDayReset, fableReset int64) *ClaudeOAuthUsage {
	sessionMin := claudeSessionWindowMinutes
	weeklyMin := claudeWeeklyWindowMinutes
	return &ClaudeOAuthUsage{
		Windows: []LimitWindow{{Slot: SlotPrimary, UsedPercentage: fiveHourPct, WindowMinutes: &sessionMin, ResetsAt: &fiveHourReset},
			{Slot: SlotSecondary, UsedPercentage: sevenDayPct, WindowMinutes: &weeklyMin, ResetsAt: &sevenDayReset},
			{Slot: SlotTertiary, UsedPercentage: fablePct, WindowMinutes: &weeklyMin, ResetsAt: &fableReset, Scope: &LimitScope{Label: "Fable"}},
		},
	}
}

func TestParseAndFetchClaudeOAuthUsage_PayloadHeadersAndSecurity(t *testing.T) {
	t.Run("parses real anthropic payload with weekly_scoped Fable", func(t *testing.T) {
		usage, err := parseClaudeOAuthUsage(testClaudeOAuthPayloadJSON())
		if err != nil {
			t.Fatalf("parseClaudeOAuthUsage error: %v", err)
		}
		parsed := ProviderLimits{Windows: usage.Windows}
		if parsed.Window(SlotPrimary) == nil || parsed.Window(SlotPrimary).UsedPercentage != 29 || parsed.Window(SlotPrimary).WindowMinutes == nil || *parsed.Window(SlotPrimary).WindowMinutes != 300 {
			t.Fatalf("primary = %+v", parsed.Window(SlotPrimary))
		}
		if parsed.Window(SlotSecondary) == nil || parsed.Window(SlotSecondary).UsedPercentage != 50 || parsed.Window(SlotSecondary).WindowMinutes == nil || *parsed.Window(SlotSecondary).WindowMinutes != 10080 {
			t.Fatalf("secondary = %+v", parsed.Window(SlotSecondary))
		}
		if parsed.Window(SlotTertiary) == nil || parsed.Window(SlotTertiary).Scope.Label != "Fable" || parsed.Window(SlotTertiary).UsedPercentage != 86 || parsed.Window(SlotTertiary).WindowMinutes == nil || *parsed.Window(SlotTertiary).WindowMinutes != 10080 {
			t.Fatalf("tertiary = %+v", parsed.Window(SlotTertiary))
		}
		wantReset := time.Date(2026, 12, 17, 11, 0, 0, 0, time.UTC).Unix()
		if parsed.Window(SlotTertiary).ResetsAt == nil || *parsed.Window(SlotTertiary).ResetsAt != wantReset {
			t.Fatalf("tertiary resetsAt = %v, want %d", parsed.Window(SlotTertiary).ResetsAt, wantReset)
		}
		if len(usage.Windows) != 3 {
			t.Fatalf("extra = %+v, want empty", usage.Windows)
		}
	})

	t.Run("sends required headers", func(t *testing.T) {
		var gotAuth, gotAccept, gotBeta, gotUA, gotMethod string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotMethod = r.Method
			gotAuth = r.Header.Get("Authorization")
			gotAccept = r.Header.Get("Accept")
			gotBeta = r.Header.Get("anthropic-beta")
			gotUA = r.Header.Get("User-Agent")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(testClaudeOAuthPayloadJSON())
		}))
		defer srv.Close()

		usage, err := fetchClaudeOAuthUsageFrom(claudeOAuthHTTPClient(), srv.URL, testOAuthAccessToken)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if gotMethod != http.MethodGet {
			t.Fatalf("method = %q, want GET", gotMethod)
		}
		if gotAuth != "Bearer "+testOAuthAccessToken {
			t.Fatalf("Authorization = %q", gotAuth)
		}
		if gotAccept != "application/json" {
			t.Fatalf("Accept = %q", gotAccept)
		}
		if gotBeta != "oauth-2025-04-20" {
			t.Fatalf("anthropic-beta = %q", gotBeta)
		}
		if gotUA != "claude-code/2.1.346" {
			t.Fatalf("User-Agent = %q", gotUA)
		}
		parsed := ProviderLimits{Windows: usage.Windows}
		if parsed.Window(SlotTertiary) == nil || parsed.Window(SlotTertiary).Scope.Label != "Fable" {
			t.Fatalf("tertiary = %+v", parsed.Window(SlotTertiary))
		}
	})

	t.Run("refuses redirects and never leaks token on HTTP errors", func(t *testing.T) {
		redirectTargetHits := 0
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			redirectTargetHits++
			w.WriteHeader(http.StatusOK)
		}))
		defer target.Close()

		redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL, http.StatusFound)
		}))
		defer redirectSrv.Close()

		_, err := fetchClaudeOAuthUsageFrom(claudeOAuthHTTPClient(), redirectSrv.URL, testOAuthAccessToken)
		if err == nil {
			t.Fatal("expected error on redirect")
		}
		if redirectTargetHits != 0 {
			t.Fatalf("redirect target hit %d times, want 0", redirectTargetHits)
		}
		if strings.Contains(err.Error(), testOAuthAccessToken) {
			t.Fatalf("error leaked access token: %q", err.Error())
		}

		errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"rate_limited"}`))
		}))
		defer errSrv.Close()

		_, err = fetchClaudeOAuthUsageFrom(claudeOAuthHTTPClient(), errSrv.URL, testOAuthAccessToken)
		if err == nil || !strings.Contains(err.Error(), "429") {
			t.Fatalf("err = %v, want HTTP 429", err)
		}
		if strings.Contains(err.Error(), testOAuthAccessToken) {
			t.Fatalf("error leaked access token: %q", err.Error())
		}
	})
}

func TestCollectClaudeLimits_OAuthOnly_WithProvenanceAndPlan(t *testing.T) {
	const nowMs = int64(1_800_000_000_000)
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "claude.json")
	credsPath := filepath.Join(dir, ".credentials.json")
	oauthCachePath := filepath.Join(dir, "claude-oauth-usage.json")

	writeClaudeJSONFile(t, jsonPath, `{
		"oauthAccount": {
			"emailAddress": "dev@example.com",
			"organizationUuid": "org-uuid-111",
			"organizationRateLimitTier": "max_20x"
		}
	}`)
	writeTestCredentialsFile(t, credsPath, testOAuthAccessToken, nowMs+3_600_000, "acct-uuid-111", "org-uuid-111")

	got := CollectClaudeLimits(nowMs, CollectClaudeLimitsOptions{
		StatusLineCachePath: filepath.Join(dir, "missing-statusline.json"),
		ClaudeJSONPath:      jsonPath,
		ShowModelLimits:     true,
		CredentialsPath:     credsPath,
		OAuthCachePath:      oauthCachePath,
		FetchOAuthUsage: func(accessToken string) (*ClaudeOAuthUsage, error) {
			if accessToken != testOAuthAccessToken {
				t.Fatalf("unexpected token")
			}
			return parseClaudeOAuthUsage(testClaudeOAuthPayloadJSON())
		},
	})

	if got.Source != "claude oauth usage" {
		t.Fatalf("source = %q, want %q", got.Source, "claude oauth usage")
	}
	if got.Window(SlotPrimary) == nil || got.Window(SlotPrimary).UsedPercentage != 29 || got.Window(SlotPrimary).WindowMinutes == nil || *got.Window(SlotPrimary).WindowMinutes != 300 {
		t.Fatalf("primary = %+v", got.Window(SlotPrimary))
	}
	if got.Window(SlotSecondary) == nil || got.Window(SlotSecondary).UsedPercentage != 50 || got.Window(SlotSecondary).WindowMinutes == nil || *got.Window(SlotSecondary).WindowMinutes != 10080 {
		t.Fatalf("secondary = %+v", got.Window(SlotSecondary))
	}
	if got.Window(SlotTertiary) == nil || got.Window(SlotTertiary).Scope.Label != "Fable" || got.Window(SlotTertiary).UsedPercentage != 86 || got.Window(SlotTertiary).WindowMinutes == nil || *got.Window(SlotTertiary).WindowMinutes != 10080 {
		t.Fatalf("tertiary = %+v", got.Window(SlotTertiary))
	}
	if got.PlanType == nil || *got.PlanType != "Max 20x" {
		gotPlan := "<nil>"
		if got.PlanType != nil {
			gotPlan = *got.PlanType
		}
		t.Fatalf("planType = %q, want Max 20x", gotPlan)
	}
	wantAccount := claudeAccountKey("dev@example.com", "org-uuid-111")
	if got.Account != wantAccount {
		t.Fatalf("account = %q, want %q", got.Account, wantAccount)
	}
}

func TestCollectClaudeLimits_StatusLineFresherMergesOAuthScopedWindow(t *testing.T) {
	const t0 = int64(1_800_000_000_000)
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "claude.json")
	statusPath := filepath.Join(dir, "statusline.json")
	credsPath := filepath.Join(dir, ".credentials.json")
	oauthCachePath := filepath.Join(dir, "claude-oauth-usage.json")

	writeClaudeJSONFile(t, jsonPath, `{
		"oauthAccount": {
			"emailAddress": "dev@example.com",
			"organizationUuid": "org-uuid-111",
			"organizationType": "claude_pro"
		}
	}`)
	writeTestCredentialsFile(t, credsPath, testOAuthAccessToken, t0+3_600_000, "acct-uuid-111", "org-uuid-111")

	fetchCalls := 0
	fetchFn := func(string) (*ClaudeOAuthUsage, error) {
		fetchCalls++
		return sampleOAuthUsage(15, 40, 86, t0/1000+7200, t0/1000+86400, t0/1000+172800), nil
	}

	// Populate OAuth cache at t0.
	first := CollectClaudeLimits(t0, CollectClaudeLimitsOptions{
		StatusLineCachePath: statusPath,
		ClaudeJSONPath:      jsonPath,
		ShowModelLimits:     true,
		CredentialsPath:     credsPath,
		OAuthCachePath:      oauthCachePath,
		FetchOAuthUsage:     fetchFn,
	})
	if first.Source != "claude oauth usage" || fetchCalls != 1 {
		t.Fatalf("first = %+v, fetchCalls = %d", first, fetchCalls)
	}

	// Write a fresher statusLine snapshot at t0 + 60s.
	statusAt := t0 + 60_000
	input := RateLimitsInput{
		FiveHour: &struct {
			UsedPercentage float64
			ResetsAt       int64
		}{33, t0/1000 + 7200},
		SevenDay: &struct {
			UsedPercentage float64
			ResetsAt       int64
		}{52, t0/1000 + 86400},
		AccountEmail:     "dev@example.com",
		OrganizationUUID: "org-uuid-111",
	}
	if err := WriteClaudeLimitsCache(input, statusAt, statusPath); err != nil {
		t.Fatal(err)
	}

	// Collect at t0 + 90s (within 3m OAuth TTL): statusLine is fresher than cached OAuth.
	got := CollectClaudeLimits(t0+90_000, CollectClaudeLimitsOptions{
		StatusLineCachePath: statusPath,
		ClaudeJSONPath:      jsonPath,
		ShowModelLimits:     true,
		CredentialsPath:     credsPath,
		OAuthCachePath:      oauthCachePath,
		FetchOAuthUsage:     fetchFn,
	})
	if fetchCalls != 1 {
		t.Fatalf("fetchCalls = %d, want 1 (cached)", fetchCalls)
	}
	if got.Source != "claude statusLine cache" {
		t.Fatalf("source = %q, want statusLine", got.Source)
	}
	if got.FetchedAtMs != statusAt {
		t.Fatalf("fetchedAtMs = %d, want %d", got.FetchedAtMs, statusAt)
	}
	if got.Window(SlotPrimary) == nil || got.Window(SlotPrimary).UsedPercentage != 33 {
		t.Fatalf("primary = %+v, want 33%% from statusLine", got.Window(SlotPrimary))
	}
	if got.Window(SlotSecondary) == nil || got.Window(SlotSecondary).UsedPercentage != 52 {
		t.Fatalf("secondary = %+v, want 52%% from statusLine", got.Window(SlotSecondary))
	}
	if got.Window(SlotTertiary) == nil || got.Window(SlotTertiary).Scope.Label != "Fable" || got.Window(SlotTertiary).UsedPercentage != 86 {
		t.Fatalf("tertiary = %+v, want Fable 7d 86%% merged from OAuth", got.Window(SlotTertiary))
	}
}

func TestCollectClaudeLimits_MergedExpiredOAuthTertiaryResetsToZero(t *testing.T) {
	t0 := time.Date(2026, 12, 13, 16, 40, 0, 0, time.UTC).UnixMilli()
	dir := t.TempDir()
	t.Setenv("USAGEBAR_OMP_AGENT_DB", filepath.Join(dir, "missing-agent.db"))
	jsonPath := filepath.Join(dir, "claude.json")
	statusPath := filepath.Join(dir, "statusline.json")
	credsPath := filepath.Join(dir, ".credentials.json")
	oauthCachePath := filepath.Join(dir, "claude-oauth-usage.json")

	writeClaudeJSONFile(t, jsonPath, `{
		"oauthAccount": {"emailAddress": "dev@example.com", "organizationUuid": "org-uuid-111"}
	}`)
	writeTestCredentialsFile(t, credsPath, testOAuthAccessToken, t0+3_600_000, "acct-uuid-111", "org-uuid-111")

	opts := CollectClaudeLimitsOptions{
		StatusLineCachePath: statusPath,
		ClaudeJSONPath:      jsonPath,
		ShowModelLimits:     true,
		CredentialsPath:     credsPath,
		OAuthCachePath:      oauthCachePath,
		FetchOAuthUsage: func(string) (*ClaudeOAuthUsage, error) {
			return parseClaudeOAuthUsage([]byte(`{
				"five_hour": {"utilization": 15, "resets_at": "2026-12-13T17:40:00Z"},
				"seven_day": {"utilization": 40, "resets_at": "2026-12-18T12:00:00Z"},
				"limits": [
					{"kind": "weekly_scoped", "percent": 86, "resets_at": "2026-12-13T16:40:30Z",
					 "scope": {"model": {"id": "fable", "display_name": "Fable"}}},
					{"kind": "weekly_scoped", "percent": 63, "resets_at": "2026-12-13T16:41:31Z",
					 "scope": {"model": {"id": "opus", "display_name": "Opus"}}}
				]
			}`))
		},
	}
	first := CollectClaudeLimits(t0, opts)
	fable := first.Window(SlotTertiary)
	if first.Source != "claude oauth usage" || fable == nil || fable.UsedPercentage != 86 ||
		fable.ResetsAt == nil || *fable.ResetsAt != t0/1000+30 {
		t.Fatalf("expected a pre-reset OAuth reading, got %+v", first)
	}

	// Fable reset between the OAuth observation and the newer statusLine.
	statusAt := t0 + 60_000
	sessionReset, weeklyReset := t0/1000+7200, t0/1000+86400
	if err := WriteClaudeLimitsCache(RateLimitsInput{
		FiveHour: &struct {
			UsedPercentage float64
			ResetsAt       int64
		}{22, sessionReset},
		SevenDay: &struct {
			UsedPercentage float64
			ResetsAt       int64
		}{45, weeklyReset},
		AccountEmail:     "dev@example.com",
		OrganizationUUID: "org-uuid-111",
	}, statusAt, statusPath); err != nil {
		t.Fatal(err)
	}

	// The OAuth cache is still fresh and Opus has one second left.
	got := CollectClaudeLimits(t0+90_000, opts)
	if got.Source != "claude statusLine cache" || got.FetchedAtMs != statusAt {
		t.Fatalf("source = %q at %d, want statusLine at %d", got.Source, got.FetchedAtMs, statusAt)
	}
	sessionMin, weeklyMin := claudeSessionWindowMinutes, claudeWeeklyWindowMinutes
	opusReset := t0/1000 + 91
	want := []LimitWindow{
		{ID: "anthropic:5h", Slot: SlotPrimary, UsedPercentage: 22, WindowMinutes: &sessionMin, ResetsAt: &sessionReset},
		{ID: "anthropic:7d", Slot: SlotSecondary, UsedPercentage: 45, WindowMinutes: &weeklyMin, ResetsAt: &weeklyReset},
		{ID: "anthropic:7d:fable", Scope: &LimitScope{ID: "fable", Label: "Fable"}, Slot: SlotTertiary, WindowMinutes: &weeklyMin},
		{ID: "anthropic:7d:opus", Scope: &LimitScope{ID: "opus", Label: "Opus"}, UsedPercentage: 63, WindowMinutes: &weeklyMin, ResetsAt: &opusReset},
	}
	if !reflect.DeepEqual(got.Windows, want) {
		gotJSON, _ := json.Marshal(got.Windows)
		wantJSON, _ := json.Marshal(want)
		t.Fatalf("merged windows = %s, want %s", gotJSON, wantJSON)
	}
}

func TestCollectClaudeLimits_OAuthCachingBackoffPreservationAndNoTokenLeak(t *testing.T) {
	const t0 = int64(1_800_000_000_000)
	const minute = int64(60_000)
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "claude.json")
	statusPath := filepath.Join(dir, "statusline.json")
	credsPath := filepath.Join(dir, ".credentials.json")
	oauthCachePath := filepath.Join(dir, "claude-oauth-usage.json")

	writeClaudeJSONFile(t, jsonPath, `{
		"oauthAccount": {"emailAddress": "dev@example.com", "organizationUuid": "org-uuid-111"}
	}`)
	writeTestCredentialsFile(t, credsPath, testOAuthAccessToken, t0+120*minute, "acct-uuid-111", "org-uuid-111")

	fetchCalls := 0
	shouldFail := false
	fablePct := 77.0
	fetchFn := func(string) (*ClaudeOAuthUsage, error) {
		fetchCalls++
		if shouldFail {
			return nil, errors.New("HTTP 429")
		}
		return sampleOAuthUsage(10, 30, fablePct, t0/1000+18000, t0/1000+600000, t0/1000+400000), nil
	}
	opts := CollectClaudeLimitsOptions{
		StatusLineCachePath: statusPath,
		ClaudeJSONPath:      jsonPath,
		ShowModelLimits:     true,
		CredentialsPath:     credsPath,
		OAuthCachePath:      oauthCachePath,
		FetchOAuthUsage:     fetchFn,
	}

	// 1. Initial fetch at t0.
	got1 := CollectClaudeLimits(t0, opts)
	if fetchCalls != 1 || got1.Window(SlotTertiary) == nil || got1.Window(SlotTertiary).UsedPercentage != 77 {
		t.Fatalf("call 1: fetchCalls=%d got=%+v", fetchCalls, got1)
	}

	// Verify disk cache never stores the raw access token.
	cacheBytes, err := os.ReadFile(oauthCachePath)
	if err != nil {
		t.Fatalf("read cache file: %v", err)
	}
	if strings.Contains(string(cacheBytes), testOAuthAccessToken) {
		t.Fatal("OAuth cache file leaked raw access token")
	}

	// 2. Within 3m TTL -> uses cache without refetching.
	_ = CollectClaudeLimits(t0+2*minute, opts)
	if fetchCalls != 1 {
		t.Fatalf("call 2 within 3m: fetchCalls=%d, want 1", fetchCalls)
	}

	// 3. After 3m TTL -> refetches and updates snapshot at t0 + 4m.
	fablePct = 81.0
	got3 := CollectClaudeLimits(t0+4*minute, opts)
	if fetchCalls != 2 || got3.Window(SlotTertiary) == nil || got3.Window(SlotTertiary).UsedPercentage != 81 {
		t.Fatalf("call 3 after 3m: fetchCalls=%d got=%+v", fetchCalls, got3)
	}

	// Write a fresh statusLine snapshot so failed refreshes can merge preserved Fable 7d onto it.
	if err := WriteClaudeLimitsCache(RateLimitsInput{
		FiveHour: &struct {
			UsedPercentage float64
			ResetsAt       int64
		}{25, t0/1000 + 18000},
		SevenDay: &struct {
			UsedPercentage float64
			ResetsAt       int64
		}{42, t0/1000 + 600000},
		AccountEmail:     "dev@example.com",
		OrganizationUUID: "org-uuid-111",
	}, t0+7*minute, statusPath); err != nil {
		t.Fatal(err)
	}

	// 4. Refresh fails at t0 + 8m (past 3m TTL): backs off 10m and still merges preserved Fable 7d.
	shouldFail = true
	got4 := CollectClaudeLimits(t0+8*minute, opts)
	if fetchCalls != 3 {
		t.Fatalf("call 4 failure attempt: fetchCalls=%d, want 3", fetchCalls)
	}
	if got4.Source != "claude statusLine cache" {
		t.Fatalf("call 4 source = %q, want statusLine", got4.Source)
	}
	if got4.Window(SlotTertiary) == nil || got4.Window(SlotTertiary).Scope.Label != "Fable" || got4.Window(SlotTertiary).UsedPercentage != 81 {
		t.Fatalf("call 4 tertiary = %+v, want preserved Fable 7d 81%%", got4.Window(SlotTertiary))
	}

	// 5. Within 10m failure backoff (t0 + 14m): does NOT refetch, still merges preserved Fable 7d.
	got5 := CollectClaudeLimits(t0+14*minute, opts)
	if fetchCalls != 3 {
		t.Fatalf("call 5 during 10m backoff: fetchCalls=%d, want 3", fetchCalls)
	}
	if got5.Window(SlotTertiary) == nil || got5.Window(SlotTertiary).Scope.Label != "Fable" || got5.Window(SlotTertiary).UsedPercentage != 81 {
		t.Fatalf("call 5 tertiary = %+v, want preserved Fable 7d 81%%", got5.Window(SlotTertiary))
	}

	// 6. Past 60m preserved max age (last good fetch was at t0 + 4m; now is t0 + 65m):
	// failure backoff also expired -> retries fetch, still fails, and no longer merges stale preserved Fable 7d.
	got6 := CollectClaudeLimits(t0+65*minute, opts)
	if fetchCalls != 4 {
		t.Fatalf("call 6 after backoff: fetchCalls=%d, want 4", fetchCalls)
	}
	if got6.Window(SlotTertiary) != nil {
		t.Fatalf("call 6 tertiary = %+v, want nil past 60m preservation limit", got6.Window(SlotTertiary))
	}
}

func TestCollectClaudeLimits_OAuthAccountIsolationAndOrgMismatch(t *testing.T) {
	const t0 = int64(1_800_000_000_000)
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "claude.json")
	statusPath := filepath.Join(dir, "missing-statusline.json")
	credsPath := filepath.Join(dir, ".credentials.json")
	oauthCachePath := filepath.Join(dir, "claude-oauth-usage.json")

	// Account A populates cache.
	writeClaudeJSONFile(t, jsonPath, `{
		"oauthAccount": {"emailAddress": "a@example.com", "organizationUuid": "org-A"}
	}`)
	writeTestCredentialsFile(t, credsPath, "token-A", t0+3_600_000, "acct-A", "org-A")

	fetchCalls := 0
	fetchFn := func(tok string) (*ClaudeOAuthUsage, error) {
		fetchCalls++
		if tok == "token-A" {
			return sampleOAuthUsage(10, 20, 30, t0/1000+3600, t0/1000+86400, t0/1000+86400), nil
		}
		return sampleOAuthUsage(60, 70, 80, t0/1000+3600, t0/1000+86400, t0/1000+86400), nil
	}
	opts := CollectClaudeLimitsOptions{
		StatusLineCachePath: statusPath,
		ClaudeJSONPath:      jsonPath,
		ShowModelLimits:     true,
		CredentialsPath:     credsPath,
		OAuthCachePath:      oauthCachePath,
		FetchOAuthUsage:     fetchFn,
	}

	gotA := CollectClaudeLimits(t0, opts)
	if fetchCalls != 1 || gotA.Window(SlotTertiary) == nil || gotA.Window(SlotTertiary).UsedPercentage != 30 {
		t.Fatalf("account A: fetchCalls=%d got=%+v", fetchCalls, gotA)
	}

	// Switch to Account B within Account A's 3m TTL -> must refuse A's cache and refetch.
	writeClaudeJSONFile(t, jsonPath, `{
		"oauthAccount": {"emailAddress": "b@example.com", "organizationUuid": "org-B"}
	}`)
	writeTestCredentialsFile(t, credsPath, "token-B", t0+3_600_000, "acct-B", "org-B")

	gotB := CollectClaudeLimits(t0+30_000, opts)
	if fetchCalls != 2 || gotB.Window(SlotTertiary) == nil || gotB.Window(SlotTertiary).UsedPercentage != 80 {
		t.Fatalf("account B: fetchCalls=%d got=%+v", fetchCalls, gotB)
	}

	// Mismatched organizationUuid between .credentials.json and ~/.claude.json -> ignore OAuth completely.
	writeClaudeJSONFile(t, jsonPath, `{
		"oauthAccount": {"emailAddress": "c@example.com", "organizationUuid": "org-C"}
	}`)
	writeTestCredentialsFile(t, credsPath, "token-B", t0+3_600_000, "acct-B", "org-B")

	gotMismatch := CollectClaudeLimits(t0+60_000, opts)
	if fetchCalls != 2 {
		t.Fatalf("org mismatch should not call fetch, fetchCalls=%d", fetchCalls)
	}
	if gotMismatch.Window(SlotPrimary) != nil || gotMismatch.Window(SlotTertiary) != nil || gotMismatch.Source != "none" {
		t.Fatalf("org mismatch should ignore OAuth completely, got %+v", gotMismatch)
	}
}

func TestCollectClaudeLimits_OAuthRequiresModelLimitsOptIn(t *testing.T) {
	const nowMs = int64(1_800_000_000_000)
	dir := t.TempDir()
	credsPath := filepath.Join(dir, ".credentials.json")
	writeTestCredentialsFile(t, credsPath, testOAuthAccessToken, nowMs+3_600_000, "acct-1", "org-1")

	opts := CollectClaudeLimitsOptions{
		StatusLineCachePath: filepath.Join(dir, "missing-statusline.json"),
		ClaudeJSONPath:      filepath.Join(dir, "missing-claude.json"),
		CredentialsPath:     credsPath,
		OAuthCachePath:      filepath.Join(dir, "claude-oauth-usage.json"),
	}
	noFetch := func(string) (*ClaudeOAuthUsage, error) {
		t.Fatal("unexpected OAuth fetch")
		return nil, nil
	}
	opts.FetchOAuthUsage = noFetch
	if got := CollectClaudeLimits(nowMs, opts); got.Source != "none" || got.Window(SlotTertiary) != nil {
		t.Fatalf("expected no OAuth reading without the model-limit opt-in, got %+v", got)
	}

	opts.ShowModelLimits = true
	opts.FetchOAuthUsage = func(string) (*ClaudeOAuthUsage, error) { return parseClaudeOAuthUsage(testClaudeOAuthPayloadJSON()) }
	if got := CollectClaudeLimits(nowMs, opts); got.Window(SlotTertiary) == nil || got.Window(SlotTertiary).Scope.Label != "Fable" {
		t.Fatalf("expected an OAuth model window to cache, got %+v", got)
	}
	opts.FetchOAuthUsage = noFetch
	if got := CollectClaudeLimits(nowMs+1_000, opts); got.Window(SlotTertiary) == nil || got.Window(SlotTertiary).Scope.Label != "Fable" {
		t.Fatalf("expected a fresh cached OAuth model window, got %+v", got)
	}
	opts.ShowModelLimits = false
	if got := CollectClaudeLimits(nowMs+2_000, opts); got.Source != "none" || got.Window(SlotTertiary) != nil {
		t.Fatalf("expected opt-out to ignore fresh OAuth cache, got %+v", got)
	}
}

func TestCollectClaudeLimits_ExpiredOAuthTokenSkipsNetwork(t *testing.T) {
	const nowMs = int64(1_800_000_000_000)
	dir := t.TempDir()
	credsPath := filepath.Join(dir, ".credentials.json")
	writeTestCredentialsFile(t, credsPath, testOAuthAccessToken, nowMs, "acct-1", "org-1")

	fetchCalls := 0
	got := CollectClaudeLimits(nowMs, CollectClaudeLimitsOptions{
		StatusLineCachePath: filepath.Join(dir, "missing-statusline.json"),
		ClaudeJSONPath:      filepath.Join(dir, "missing-claude.json"),
		ShowModelLimits:     true,
		CredentialsPath:     credsPath,
		OAuthCachePath:      filepath.Join(dir, "claude-oauth-usage.json"),
		FetchOAuthUsage: func(string) (*ClaudeOAuthUsage, error) {
			fetchCalls++
			return parseClaudeOAuthUsage(testClaudeOAuthPayloadJSON())
		},
	})
	if fetchCalls != 0 {
		t.Fatalf("expired token must skip network call, fetchCalls=%d", fetchCalls)
	}
	if got.Window(SlotPrimary) != nil || got.Window(SlotTertiary) != nil {
		t.Fatalf("expected no windows for expired token without cache, got %+v", got)
	}
}

func TestClaudeOAuthFable7d_FormatProviderBlockAndBuildCollectReport(t *testing.T) {
	const nowMs = int64(1_797_180_000_000) // 2026-12-13T16:40:00Z
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "claude.json")
	credsPath := filepath.Join(dir, ".credentials.json")

	writeClaudeJSONFile(t, jsonPath, `{
		"oauthAccount": {
			"emailAddress": "dev@example.com",
			"organizationUuid": "org-uuid-111",
			"organizationType": "claude_max"
		}
	}`)
	writeTestCredentialsFile(t, credsPath, testOAuthAccessToken, nowMs+3_600_000, "acct-uuid-111", "org-uuid-111")

	pl := CollectClaudeLimits(nowMs, CollectClaudeLimitsOptions{
		StatusLineCachePath: filepath.Join(dir, "missing-statusline.json"),
		ClaudeJSONPath:      jsonPath,
		ShowModelLimits:     true,
		CredentialsPath:     credsPath,
		OAuthCachePath:      filepath.Join(dir, "claude-oauth-usage.json"),
		FetchOAuthUsage: func(string) (*ClaudeOAuthUsage, error) {
			return parseClaudeOAuthUsage(testClaudeOAuthPayloadJSON())
		},
	})

	block := FormatProviderBlock(pl, PanelLayout{Columns: 60, Rows: 20, Color: false}, nowMs)
	for _, want := range []string{"5h", "7d", "Fable 7d"} {
		if !strings.Contains(block, want) {
			t.Fatalf("FormatProviderBlock missing %q:\n%s", want, block)
		}
	}

	report := BuildCollectReport(CollectReportInput{
		Providers: []ProviderLimits{pl},
		Filter:    CollectFilterAll,
		NowMs:     nowMs,
	})
	if len(report.Providers) != 1 {
		t.Fatalf("providers = %d, want 1", len(report.Providers))
	}
	windows := report.Providers[0].Windows
	if len(windows) != 3 {
		t.Fatalf("windows = %d, want 3 (%+v)", len(windows), windows)
	}
	wantTags := []string{"5h", "7d", "Fable 7d"}
	for i, wantTag := range wantTags {
		if windows[i].Tag != wantTag {
			t.Fatalf("windows[%d].Tag = %q, want %q", i, windows[i].Tag, wantTag)
		}
	}
}
