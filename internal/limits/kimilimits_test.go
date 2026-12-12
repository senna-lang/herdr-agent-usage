package limits

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestKimiUsageEndpointAllowlist(t *testing.T) {
	for _, test := range []struct {
		base  string
		valid bool
	}{
		{"https://api.kimi.com/coding/v1", true},
		{"https://api.kimi.ai/coding/v1/", true},
		{"http://api.kimi.com/coding/v1", false},
		{"https://api.kimi.com.evil.test/coding/v1", false},
		{"https://api.kimi.com:8443/coding/v1", false},
		{"https://attacker@api.kimi.com/coding/v1", false},
		{"https://api.kimi.com/coding/v1?redirect=evil", false},
		{"https://api.kimi.com/other", false},
	} {
		_, got := kimiUsageEndpoint(test.base)
		if got != test.valid {
			t.Errorf("%q valid = %v, want %v", test.base, got, test.valid)
		}
	}
}

func TestKimiCredentialName(t *testing.T) {
	if got := kimiCredentialName("https://api.kimi.com/coding/v1"); got != "kimi-code.json" {
		t.Fatal(got)
	}
	if got := kimiCredentialName("https://api.kimi.ai/coding/v1"); got != "kimi-code-env-d44abaad1d85681f.json" {
		t.Fatal(got)
	}
}

func TestCollectKimiLimits_FixtureAndExpiry(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "credentials", "kimi-code.json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 20, 0, 0, 0, 0, time.UTC).UnixMilli()
	writeCredential := func(expiry int64) {
		t.Helper()
		if err := os.WriteFile(path, []byte(`{"access_token":"fixture-token","expires_at":`+strconv.FormatInt(expiry, 10)+`}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeCredential(now/1000 + 61)
	fixture, err := os.ReadFile("testdata/kimi_managed_usage.json")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	opts := CollectKimiLimitsOptions{Home: home, BaseURL: "https://api.kimi.com/coding/v1", Fetch: func(endpoint, token string) ([]byte, error) {
		calls++
		if endpoint != "https://api.kimi.com/coding/v1/usages" || token != "fixture-token" {
			t.Fatalf("wrong request: %q %q", endpoint, token)
		}
		return fixture, nil
	}}
	got := CollectKimiLimits(now, opts)
	if got.Primary == nil || got.Primary.UsedPercentage != 25 || got.Secondary == nil || got.Secondary.UsedPercentage != 40 || got.Tertiary == nil || got.Tertiary.UsedPercentage != 50 {
		t.Fatalf("windows: %+v", got)
	}
	writeCredential(now/1000 + 60)
	got = CollectKimiLimits(now, opts)
	if got.Action == "" || calls != 1 {
		t.Fatalf("near-expired token fetched: %+v, calls %d", got, calls)
	}
	writeCredential(now/1000 + 61)
	opts.BaseURL = "https://evil.test/coding/v1"
	got = CollectKimiLimits(now, opts)
	if calls != 1 || got.HasWindows() {
		t.Fatalf("unallowed host fetched: %+v", got)
	}
}

func TestKimiIssue3951ConflictingWeeklyWindow(t *testing.T) {
	fixture, err := os.ReadFile("testdata/kimi_issue_3951.json")
	if err != nil {
		t.Fatal(err)
	}
	response, ok := parseKimiUsage(fixture)
	if !ok {
		t.Fatal("issue response not parsed")
	}
	now := time.Date(2026, 9, 20, 0, 0, 0, 0, time.UTC).UnixMilli()
	if got := kimiWindow(response.Usages["limit_7d"], 10080, now, response); got != nil {
		t.Fatalf("contradictory weekly zero displayed: %+v", got)
	}
	if got := kimiWindow(response.Usages["limit_5h"], 300, now, response); got == nil || got.UsedPercentage != 0 {
		t.Fatalf("corroborated 5h zero hidden: %+v", got)
	}
}

func TestKimiWindowEvidence(t *testing.T) {
	now := time.Date(2026, 9, 20, 0, 0, 0, 0, time.UTC).UnixMilli()
	for _, test := range []struct {
		name string
		body string
		want bool
	}{
		{"zero without counters", `{"usages":{"limit_5h":{"used_ratio":0,"reset_time":"2026-09-21T01:09:06Z"}}}`, false},
		{"nonzero without counters", `{"usages":{"limit_5h":{"used_ratio":0.3,"reset_time":"2026-09-21T01:09:06Z"}}}`, true},
		{"different reset is not corroboration", `{"usages":{"limit_5h":{"used_ratio":0,"reset_time":"2026-09-21T01:09:06Z"}},"limits":[{"window":{"duration":300,"timeUnit":"TIME_UNIT_MINUTE"},"detail":{"used":"0","limit":"100","resetTime":"2026-09-22T01:09:06Z"}}]}`, false},
		{"conflicting counters", `{"usages":{"limit_5h":{"used_ratio":0.3,"reset_time":"2026-09-21T01:09:06Z"}},"limits":[{"window":{"duration":300,"timeUnit":"TIME_UNIT_MINUTE"},"detail":{"used":"20","limit":"100","resetTime":"2026-09-21T01:09:07Z"}}]}`, false},
		{"wrong duration is not evidence", `{"usages":{"limit_5h":{"used_ratio":0,"reset_time":"2026-09-21T01:09:06Z"}},"limits":[{"window":{"duration":10080,"timeUnit":"TIME_UNIT_MINUTE"},"detail":{"used":"0","limit":"100","resetTime":"2026-09-21T01:09:07Z"}}]}`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			response, ok := parseKimiUsage([]byte(test.body))
			if !ok {
				t.Fatal("response not parsed")
			}
			got := kimiWindow(response.Usages["limit_5h"], 300, now, response)
			if (got != nil) != test.want {
				t.Fatalf("window = %+v, want visible %v", got, test.want)
			}
		})
	}
}

func TestKimiConfiguredBaseURL(t *testing.T) {
	home := t.TempDir()
	config := `[providers."managed:kimi-code"]
type = "kimi"
base_url = "https://api.kimi.ai/coding/v1"
[providers.custom]
base_url = "https://evil.test/coding/v1"
`
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	if got := kimiConfiguredBaseURL(home); got != "https://api.kimi.ai/coding/v1" {
		t.Fatal(got)
	}
	t.Setenv("KIMI_CODE_BASE_URL", "")
	credentialPath := filepath.Join(home, "credentials", kimiCredentialName("https://api.kimi.ai/coding/v1"))
	if err := os.MkdirAll(filepath.Dir(credentialPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(credentialPath, []byte(`{"access_token":"fixture-token","expires_at":1893456000}`), 0600); err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("testdata/kimi_managed_usage.json")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	now := time.Date(2026, 9, 20, 0, 0, 0, 0, time.UTC).UnixMilli()
	got := CollectKimiLimits(now, CollectKimiLimitsOptions{Home: home, Fetch: func(endpoint, token string) ([]byte, error) {
		calls++
		if endpoint != "https://api.kimi.ai/coding/v1/usages" || token != "fixture-token" {
			t.Fatalf("wrong configured request: %q %q", endpoint, token)
		}
		return fixture, nil
	}})
	if calls != 1 || got.Primary == nil {
		t.Fatalf("managed config not selected: %+v, calls %d", got, calls)
	}
	config = `[providers."managed:kimi-code"]
base_url = "https://evil.test/coding/v1"
`
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	got = CollectKimiLimits(now, CollectKimiLimitsOptions{Home: home})
	if got.Action != "" || got.Note == nil {
		t.Fatalf("custom host accepted: %+v", got)
	}
}

func TestFetchKimiUsage_DoesNotFollowRedirect(t *testing.T) {
	followed := false
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { followed = true }))
	defer destination.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, destination.URL, http.StatusFound) }))
	defer source.Close()
	if _, err := fetchKimiUsage(source.URL, "secret"); err == nil || followed {
		t.Fatalf("redirect followed: err=%v followed=%v", err, followed)
	}
}
