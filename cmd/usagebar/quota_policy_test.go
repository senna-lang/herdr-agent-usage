package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/limits"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/antigravity"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/claude"
)

func writeQuotaFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeQuotaConfig(t *testing.T, root, providers string) {
	t.Helper()
	writeQuotaFixture(t, filepath.Join(root, "plugin", "config.toml"), "[ui]\nproviders = "+providers+"\n")
}

func readQuotaCollectReport(t *testing.T, got review141Result) limits.CollectReport {
	t.Helper()
	var report limits.CollectReport
	if got.code != 0 {
		t.Fatalf("exit %d, stderr %q", got.code, got.stderr)
	}
	if err := json.Unmarshal([]byte(got.stdout), &report); err != nil {
		t.Fatalf("decode report: %v\n%s", err, got.stdout)
	}
	if report.Version != limits.CollectReportVersion || report.Providers == nil {
		t.Fatalf("not a v1 report with a providers array: %s", got.stdout)
	}
	return report
}

func TestCollectQuotaPolicyAllAndFailedPaneQuery(t *testing.T) {
	for _, tc := range []struct {
		name, providers string
		all, wantClaude bool
		invalidAt       string
	}{
		{name: "all still filters", providers: `["claude"]`, all: true, wantClaude: true},
		{name: "failed pane query still filters", providers: `["claude"]`, wantClaude: true},
		{name: "empty", providers: `[]`, all: true},
		{name: "unknown", providers: `["typo"]`, all: true, invalidAt: "1"},
		{name: "mixed invalid", providers: `["claude", "typo"]`, all: true, invalidAt: "2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := review141Sandbox(t, false)
			writeQuotaConfig(t, root, tc.providers)
			now := time.Now()
			cache := fmt.Sprintf(`{"fetchedAtMs":%d,"fiveHour":{"usedPercentage":55,"resetsAt":%d}}`, now.UnixMilli(), now.Add(time.Hour).Unix())
			writeQuotaFixture(t, filepath.Join(root, "home", ".claude", "herdr-usagebar", "claude-limits-latest.json"), cache)
			args := []string{"collect", "--quotas-only", "--format", "v1"}
			if tc.all {
				args = append(args, "--all")
			}
			got := review141Run(t, root, nil, args...)
			report := readQuotaCollectReport(t, got)
			if tc.wantClaude {
				if len(report.Providers) != 1 || report.Providers[0].ProviderID != "claude" || len(report.Providers[0].Windows) != 1 || report.Providers[0].Windows[0].UsedPercent != 55 {
					t.Fatalf("want only cached Claude quota: %s", got.stdout)
				}
			} else if len(report.Providers) != 0 || !strings.Contains(report.EmptyMessage, "quotas disabled") {
				t.Fatalf("want no quotas and an intentional empty message: %s", got.stdout)
			}
			if tc.invalidAt != "" {
				want := "usagebar collect: [ui] providers has invalid entries at positions " + tc.invalidAt + ";"
				if !strings.Contains(got.stderr, want) || strings.Contains(got.stderr, "typo") || !strings.Contains(report.EmptyMessage, "invalid") {
					t.Fatalf("want a redacted invalid-config diagnostic: stdout %s, stderr %q", got.stdout, got.stderr)
				}
			} else if strings.Contains(got.stderr, "usagebar collect:") {
				t.Fatalf("valid quota policy has diagnostic: %q", got.stderr)
			}
			if queried := fileExists(filepath.Join(root, "herdr-called")); queried == tc.all {
				t.Fatalf("Herdr queried=%v with --all=%v", queried, tc.all)
			}
		})
	}
}

func TestCollectCodexCurrentLoginV1(t *testing.T) {
	root := review141Sandbox(t, false)
	firstHome := filepath.Join(root, "home", ".codex-first")
	secondHome := filepath.Join(root, "home", ".codex-second")
	const (
		oldEmail      = "old-login@example.test"
		firstEmail    = "new-login@example.test"
		secondEmail   = "second-login@example.test"
		firstAccount  = "new-account"
		secondAccount = "second-account"
		accessToken   = "synthetic-access-token"
		refreshToken  = "synthetic-refresh-token"
	)
	claimsWithEmail := func(email string) string {
		return fmt.Sprintf(`{"sub":"x","email":%q}`, email)
	}
	writeAuth := func(home, account, claims string) string {
		token := "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".sig"
		auth := fmt.Sprintf(`{"tokens":{"account_id":%q,"id_token":%q,"access_token":%q,"refresh_token":%q}}`, account, token, accessToken, refreshToken)
		writeQuotaFixture(t, filepath.Join(home, "auth.json"), auth)
		return token
	}
	observed := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Minute)
	firstObserved, secondObserved := observed, observed.Add(time.Minute)
	writeRollout := func(home string, at time.Time, used int) {
		rollout := fmt.Sprintf(`{"type":"event_msg","timestamp":%q,"payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":%d,"window_minutes":300,"resets_at":%d}}}}`+"\n", at.Format(time.RFC3339), used, at.Add(time.Hour).Unix())
		writeQuotaFixture(t, filepath.Join(home, "sessions", at.Format("2006/01/02"), "rollout-quota.jsonl"), rollout)
	}
	// The first native rollout predates the change of login in that home.
	oldToken := writeAuth(firstHome, "old-account", claimsWithEmail(oldEmail))
	writeRollout(firstHome, firstObserved, 73)
	secondToken := writeAuth(secondHome, secondAccount, claimsWithEmail(secondEmail))
	writeRollout(secondHome, secondObserved, 26)
	profiles := fmt.Sprintf("[[codex.profiles]]\nid = \"first\"\nlabel = \"First\"\ncodex_home = %q\n[[codex.profiles]]\nid = \"second\"\nlabel = \"Second\"\ncodex_home = %q\n", firstHome, secondHome)

	for _, tc := range []struct {
		name, setting, firstClaims, wantFirstEmail, wantSecondEmail string
	}{
		{name: "omitted", firstClaims: claimsWithEmail(firstEmail)},
		{name: "false", setting: "show_email = false\n", firstClaims: claimsWithEmail(firstEmail)},
		{name: "true", setting: "show_email = true\n", firstClaims: claimsWithEmail(firstEmail), wantFirstEmail: firstEmail, wantSecondEmail: secondEmail},
		{name: "missing claim", setting: "show_email = true\n", firstClaims: `{"sub":"x"}`, wantSecondEmail: secondEmail},
		{name: "invalid claim", setting: "show_email = true\n", firstClaims: claimsWithEmail("not-an-email"), wantSecondEmail: secondEmail},
	} {
		t.Run(tc.name, func(t *testing.T) {
			firstToken := writeAuth(firstHome, firstAccount, tc.firstClaims)
			writeQuotaFixture(t, filepath.Join(root, "plugin", "config.toml"), "[ui]\nproviders = [\"codex\"]\n[codex]\n"+tc.setting+profiles)
			got := review141Run(t, root, nil, "collect", "--all", "--quotas-only", "--format", "v1")
			for _, private := range []string{oldToken, firstToken, secondToken, accessToken, refreshToken, oldEmail} {
				if strings.Contains(got.stdout, private) || strings.Contains(got.stderr, private) {
					t.Fatal("collect exposed synthetic auth data other than the current login email")
				}
			}
			if got.code != 0 {
				t.Fatalf("exit %d, stderr %q", got.code, got.stderr)
			}
			// RawMessage distinguishes an omitted login field from an empty or null one.
			var report struct {
				Version   int `json:"version"`
				Providers []struct {
					limits.ProviderReport
					Login json.RawMessage `json:"currentLoginEmail"`
				} `json:"providers"`
			}
			if err := json.Unmarshal([]byte(got.stdout), &report); err != nil {
				t.Fatalf("decode report: %v\n%s", err, got.stdout)
			}
			if report.Version != limits.CollectReportVersion || len(report.Providers) != 2 {
				t.Fatalf("want a v1 report with two distinct Codex rows: %s", got.stdout)
			}
			for _, want := range []struct {
				id, label, home, account, email string
				used                            float64
				at                              time.Time
			}{
				{"first", "First", firstHome, firstAccount, tc.wantFirstEmail, 73, firstObserved},
				{"second", "Second", secondHome, secondAccount, tc.wantSecondEmail, 26, secondObserved},
			} {
				found := false
				for _, row := range report.Providers {
					if row.ProviderID != want.id {
						continue
					}
					found = true
					if row.Family != "codex" || row.Home != want.home || row.Identity != want.home || row.AccountLabel != want.label ||
						row.Account != want.account || row.SameAccountAs != "" {
						t.Errorf("%s: changed home identity, label or account grouping: %+v", want.id, row.ProviderReport)
					}
					if row.FetchedAtMs != want.at.UnixMilli() || len(row.Windows) != 1 || row.Windows[0].Slot != "primary" ||
						row.Windows[0].UsedPercent != want.used || row.Windows[0].ResetsAt == nil || *row.Windows[0].ResetsAt != want.at.Add(time.Hour).Unix() {
						t.Errorf("%s: changed native quota observation: %+v", want.id, row.ProviderReport)
					}
					wantLoginJSON := ""
					if want.email != "" {
						wantLoginJSON = fmt.Sprintf("%q", want.email)
					}
					if string(row.Login) != wantLoginJSON {
						t.Errorf("%s: currentLoginEmail = %s, want %s (blank means omitted)", want.id, row.Login, wantLoginJSON)
					}
				}
				if !found {
					t.Errorf("missing Codex row %q", want.id)
				}
			}
		})
	}
}

func TestCollectAndLimitsKeepPAYGWhenQuotasDisabled(t *testing.T) {
	root := review141Sandbox(t, false)
	writeQuotaConfig(t, root, `[]`)
	transcript := fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"model":"claude-opus-4-8","usage":{"input_tokens":42}}}`+"\n", time.Now().UTC().Format(time.RFC3339))
	writeQuotaFixture(t, filepath.Join(root, "home", ".claude", "projects", "repo", "session.jsonl"), transcript)
	env := append(review141Env(root), "CLAUDE_CODE_USE_BEDROCK=1")
	got := review141RunEnv(t, env, nil, "collect", "--all", "--format", "v1", "--panes", claudePaneJSON)
	report := readQuotaCollectReport(t, got)
	if len(report.Providers) != 0 || len(report.APIUsage) != 1 || report.APIUsage[0].BackendID != "bedrock" {
		t.Fatalf("want Bedrock spend without subscription limits: %s", got.stdout)
	}
	// The text panel discovers the same PAYG pane through Herdr rather than --panes.
	writeQuotaFixture(t, filepath.Join(root, "herdr"), "#!/bin/sh\nprintf '%s\\n' '{\"result\":{\"panes\":[{\"pane_id\":\"p1\",\"agent\":\"claude\"}]}}'\n")
	got = review141RunEnv(t, env, nil, "limits", "--once", "--all")
	if got.code != 0 || !strings.Contains(got.stdout, "Bedrock") || !strings.Contains(got.stdout, "quotas disabled") {
		t.Fatalf("want PAYG panel with quota notice: %+v", got)
	}
}

func TestNotifyQuotaPolicyDoesNotEmitOrConsumeToasts(t *testing.T) {
	root := review141Sandbox(t, true)
	writeQuotaConfig(t, root, `["codex", "typo"]`)
	now := time.Now()
	rollout := fmt.Sprintf(`{"type":"event_msg","timestamp":%q,"payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":85,"window_minutes":300,"resets_at":%d}}}}`+"\n", now.UTC().Format(time.RFC3339), now.Add(time.Hour).Unix())
	writeQuotaFixture(t, filepath.Join(root, "home", ".codex", "sessions", now.Format("2006/01/02"), "rollout-quota.jsonl"), rollout)
	writeQuotaFixture(t, filepath.Join(root, "herdr"), `#!/bin/sh
if [ "$1" = notification ]; then
  printf '%s\n' "$*" >> "$USAGEBAR_TEST_HERDR_LOG"
  printf '%s\n' '{"result":{"shown":true}}'
  exit 0
fi
exit 1
`)
	logPath := filepath.Join(root, "herdr-called")
	const diagnostic = "usagebar notify: [ui] providers has invalid entries at positions 2;"
	got := review141Run(t, root, nil, "notify")
	if got.code != 0 || got.stdout != "" || !strings.Contains(got.stderr, diagnostic) || strings.Contains(got.stderr, "typo") || fileExists(logPath) {
		t.Fatalf("disabled quota must not toast: %+v", got)
	}
	got = review141Run(t, root, nil, "notify", "--json", "--panes", `[{"paneId":"p1","agent":"codex"}]`)
	report := decodePendingToasts(t, []byte(got.stdout))
	if got.code != 0 || !strings.Contains(got.stderr, diagnostic) || strings.Contains(got.stderr, "typo") || report.Version != limits.CollectReportVersion || report.Toasts == nil || len(report.Toasts) != 0 {
		t.Fatalf("want JSON empty toast array and separate diagnostic: %+v", got)
	}

	// Correcting the config still delivers the crossing: neither blocked path consumed it.
	writeQuotaConfig(t, root, `["codex"]`)
	got = review141Run(t, root, nil, "notify")
	raw, err := os.ReadFile(logPath)
	if got.code != 0 || err != nil || !strings.Contains(string(raw), "notification show") {
		t.Fatalf("allowed Codex toast missing: %+v, log=%q, err=%v", got, raw, err)
	}
}

func TestOpenCodeCheckQuotaPolicySkipsCookieStage(t *testing.T) {
	root := review141Sandbox(t, false)
	writeQuotaConfig(t, root, `["claude"]`)
	env := append(review141Env(root), "OPENCODE_GO_COOKIE=quota-cookie-sentinel", "HTTPS_PROXY=http://127.0.0.1:1")
	got := review141RunEnv(t, env, nil, "opencode-check")
	if got.code != 0 || !strings.Contains(got.stdout, "disabled by [ui] providers") || strings.Contains(got.stdout, "cookie:") || strings.Contains(got.stdout, "fetch:") {
		t.Fatalf("diagnostic did not stop before cookie stage: %+v", got)
	}
}

func TestClaudeStatusLineQuotaDisabledPreservesPromptCache(t *testing.T) {
	root := review141Sandbox(t, true)
	writeQuotaConfig(t, root, `["codex"]`)
	jsonPath := filepath.Join(root, "home", ".claude.json")
	cachePath := filepath.Join(root, "claude-limits.json")
	writeQuotaFixture(t, jsonPath, `{"oauthAccount":{"emailAddress":"current@example.test","organizationUuid":"current-org"}}`)
	env := append(review141Env(root), "CLAUDE_CONFIG_JSON="+jsonPath, "USAGEBAR_CLAUDE_LIMITS_PATH="+cachePath)
	now := time.Now()
	windows := fmt.Sprintf(`"rate_limits":{"five_hour":{"used_percentage":85,"resets_at":%d}}`, now.Add(time.Hour).Unix())
	invoke := func(stdin string) {
		t.Helper()
		got := review141RunEnv(t, env, &stdin, "statusline")
		if got.code != 0 || got.stdout != "" || got.stderr != "" || fileExists(filepath.Join(root, "herdr-called")) {
			t.Fatalf("disabled Claude quota rendered or notified: %+v", got)
		}
	}
	invoke("{" + windows + "}")
	if fileExists(cachePath) {
		t.Fatal("disabled quota payload created a cache without prompt_cache")
	}

	// An observation plus a TTL-only write must not refresh or reattribute quotas.
	fiveReset := now.Add(2 * time.Hour).Unix()
	sevenReset := now.Add(24 * time.Hour).Unix()
	wantQuota := limits.ClaudeLimitsCacheFile{
		FetchedAtMs:      123,
		FiveHour:         &limits.LimitWindow{UsedPercentage: 25, ResetsAt: &fiveReset},
		SevenDay:         &limits.LimitWindow{UsedPercentage: 40, ResetsAt: &sevenReset},
		AccountEmail:     "previous@example.test",
		OrganizationUUID: "previous-org",
	}
	seed, err := json.Marshal(wantQuota)
	if err != nil {
		t.Fatal(err)
	}
	writeQuotaFixture(t, cachePath, string(seed))

	const (
		sessionID = "11111111-2222-4333-8444-555555555555"
		window    = 200_000
	)
	projects := filepath.Join(root, "home", ".claude", "projects")
	writeQuotaFixture(t, filepath.Join(projects, "repo", sessionID+".jsonl"),
		fmt.Sprintf(`{"type":"assistant","sessionId":%q,"timestamp":%q,"message":{"model":"claude-opus-5","usage":{"input_tokens":1000}}}`+"\n",
			sessionID, now.UTC().Format(time.RFC3339Nano)))
	expiry := now.Add(time.Minute).Unix()
	invoke(fmt.Sprintf(`{%s,"session_id":%q,"context_window":{"context_window_size":%d},"prompt_cache":{"expires_at":%d}}`, windows, sessionID, window, expiry))

	transcript := claude.ResolveUsageForSessionIn(projects, sessionID)
	if transcript == nil {
		t.Fatal("Claude transcript was not resolved")
	}
	if got := claude.ToContextUsage(*transcript); got.WindowTokens == nil {
		t.Errorf("resolved Claude context window is absent, want %d", window)
	} else if *got.WindowTokens != window {
		t.Errorf("resolved Claude context window = %d, want observed %d", *got.WindowTokens, window)
	}
	readExpiry := func() *int64 {
		t.Helper()
		raw, err := os.ReadFile(cachePath)
		if err != nil {
			t.Fatal(err)
		}
		var cache limits.ClaudeLimitsCacheFile
		if err := json.Unmarshal(raw, &cache); err != nil {
			t.Fatal(err)
		}
		expiry := cache.PromptCacheExpiresAt
		cache.PromptCacheExpiresAt = nil
		if !reflect.DeepEqual(cache, wantQuota) {
			t.Fatalf("disabled quota changed cached windows or provenance: %s", raw)
		}
		return expiry
	}
	if got := readExpiry(); got == nil || *got != expiry {
		t.Fatal("prompt-cache TTL was not updated")
	}
	invoke(`{"prompt_cache":{"expires_at":null}}`)
	if got := readExpiry(); got != nil {
		t.Fatal("cold prompt cache did not clear the previous TTL")
	}
}

func TestAntigravityStatusLineQuotaPolicyKeepsContext(t *testing.T) {
	root := review141Sandbox(t, false)
	const sid = "11111111-2222-3333-4444-555555555555"
	stdin := `{"conversation_id":"` + sid + `","model":{"display_name":"Gemini"},"context_window":{"total_input_tokens":900},"plan_tier":"starter","quota":{"gemini-weekly":{"remaining_fraction":0.5,"reset_time":"2027-01-01T00:00:00Z"}}}`
	for _, tc := range []struct {
		providers string
		wantQuota bool
	}{
		{`["agy"]`, true},
		{`["claude"]`, false},
	} {
		writeQuotaConfig(t, root, tc.providers)
		got := review141Run(t, root, &stdin, "antigravity-statusline")
		if got.code != 0 || got.stdout != "Gemini  ⛁ 900" || got.stderr != "" {
			t.Fatalf("allowlist %s changed context output: %+v", tc.providers, got)
		}
		snap, err := antigravity.ReadSnapshot(antigravity.SessionsDir(filepath.Join(root, "state")), sid)
		if err != nil {
			t.Fatal(err)
		}
		if snap.ContextTokens != 900 || (len(snap.Quota) != 0) != tc.wantQuota || (snap.PlanTier != "") != tc.wantQuota {
			t.Fatalf("allowlist %s stored unexpected context or quota: %+v", tc.providers, snap)
		}
	}
}

func TestCollectAntigravityIdentityV1(t *testing.T) {
	root := review141Sandbox(t, false)
	writeQuotaConfig(t, root, `["agy"]`)
	sessionsDir := antigravity.SessionsDir(filepath.Join(root, "state"))

	now := time.Now()
	const newestEmail = "newest@example.com"
	newestReset := now.Add(48 * time.Hour)
	// Write the older observation last so write order isn't recency.
	for _, snap := range []antigravity.Snapshot{
		{
			SessionID:   "22222222-2222-4222-8222-222222222222",
			Email:       newestEmail,
			UpdatedAtMs: now.Add(-time.Minute).UnixMilli(),
			Quota: map[string]antigravity.QuotaWindow{
				"gemini-weekly": {RemainingFraction: 0.25, ResetTime: newestReset.UTC().Format(time.RFC3339)},
			},
		},
		{
			SessionID:   "11111111-1111-4111-8111-111111111111",
			Email:       "older@example.com",
			UpdatedAtMs: now.Add(-2 * time.Minute).UnixMilli(),
			Quota: map[string]antigravity.QuotaWindow{
				"gemini-weekly": {RemainingFraction: 0.75, ResetTime: now.Add(24 * time.Hour).UTC().Format(time.RFC3339)},
			},
		},
	} {
		if err := antigravity.WriteSnapshot(sessionsDir, snap); err != nil {
			t.Fatal(err)
		}
	}

	got := review141Run(t, root, nil, "collect", "--format", "v1", "--all", "--quotas-only", "--panes", "[]")
	report := readQuotaCollectReport(t, got)
	if len(report.Providers) != 1 || report.Providers[0].ProviderID != "agy" {
		t.Fatalf("want only the Antigravity provider: %s", got.stdout)
	}
	p := report.Providers[0]
	if p.Identity != newestEmail || len(p.Windows) != 1 || p.Windows[0].UsedPercent != 75 ||
		p.Windows[0].ResetsAt == nil || *p.Windows[0].ResetsAt != newestReset.Unix() {
		t.Fatalf("want the newest Antigravity identity and weekly usage together: %s", got.stdout)
	}
	if p.Account != "" || p.SameAccountAs != "" {
		t.Fatalf("want a display identity without an account join key: %s", got.stdout)
	}
}

func TestCollectAntigravityScopedWindowsV1(t *testing.T) {
	root := review141Sandbox(t, false)
	writeQuotaConfig(t, root, `["agy"]`)
	stdin := `{
        "conversation_id": "11111111-2222-4333-8444-555555555555",
        "context_window": {"total_input_tokens": 900},
        "quota": {
            "3p-5h": {"remaining_fraction": 0, "reset_time": "2030-01-01T03:00:00Z"},
            "gemini-5h": {"remaining_fraction": 0.5, "reset_time": "2030-01-01T02:00:00Z"},
            "3p-weekly": {"remaining_fraction": 1, "reset_time": "2030-01-06T00:00:00Z"},
            "gemini-weekly": {"remaining_fraction": 0.75, "reset_time": "2030-01-05T00:00:00Z"},
            "unknown": {"remaining_fraction": 0.25}
        }
    }`
	if got := review141Run(t, root, &stdin, "antigravity-statusline"); got.code != 0 {
		t.Fatalf("record statusLine: %+v", got)
	}
	result := review141Run(t, root, nil, "collect", "--format", "v1", "--all", "--quotas-only", "--panes", "[]")
	report := readQuotaCollectReport(t, result)
	if len(report.Providers) != 1 || report.Providers[0].ProviderID != "agy" {
		t.Fatalf("expected one Antigravity account: %s", result.stdout)
	}
	windows := report.Providers[0].Windows
	want := []struct {
		id, slot, pool, label, duration string
		minutes                         int
		used                            float64
		reset                           string
	}{
		{"gemini-weekly", "primary", "gemini", "Gemini", "7d", 10080, 25, "2030-01-05T00:00:00Z"},
		{"3p-weekly", "secondary", "3p", "Third-party", "7d", 10080, 0, "2030-01-06T00:00:00Z"},
		{"gemini-5h", "extra", "gemini", "Gemini", "5h", 300, 50, "2030-01-01T02:00:00Z"},
		{"3p-5h", "extra", "3p", "Third-party", "5h", 300, 100, "2030-01-01T03:00:00Z"},
	}
	if len(windows) != len(want) {
		t.Fatalf("unexpected windows: %s", result.stdout)
	}
	for i, expected := range want {
		w := windows[i]
		if w.ID != expected.id || w.Slot != expected.slot || w.Scope == nil ||
			w.Scope.ID != expected.pool || w.Scope.Label != expected.label ||
			w.DurationTag != expected.duration || w.Tag != expected.label+" "+expected.duration ||
			w.WindowMinutes == nil || *w.WindowMinutes != expected.minutes || w.UsedPercent != expected.used ||
			w.ResetsAt == nil || time.Unix(*w.ResetsAt, 0).UTC().Format(time.RFC3339) != expected.reset {
			t.Errorf("window %d: got %+v (scope %+v), want %+v", i, w, w.Scope, expected)
		}
	}
}
