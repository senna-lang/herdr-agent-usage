package limits

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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

func TestCollectKimiLimits_FixtureAndExpiry(t *testing.T) {
	unsetKimiOAuthEnv(t)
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
	if got.Window(SlotPrimary) == nil || got.Window(SlotPrimary).UsedPercentage != 25 || got.Window(SlotSecondary) == nil || got.Window(SlotSecondary).UsedPercentage != 40 || got.Window(SlotTertiary) == nil || got.Window(SlotTertiary).UsedPercentage != 50 {
		t.Fatalf("windows: %+v", got)
	}
	assertWindowIDs(t, got.Windows, "kimi:5h", "kimi:7d", "kimi:month-code")
	writeCredential(now/1000 + 60)
	got = CollectKimiLimits(now, opts)
	if got.Status() != StatusUnavailable || got.Action != "" || calls != 1 {
		t.Fatalf("near-expired token: status %q, action %q, calls %d", got.Status(), got.Action, calls)
	}
	writeCredential(now/1000 + 61)
	opts.BaseURL = "https://evil.test/coding/v1"
	got = CollectKimiLimits(now, opts)
	if calls != 1 || got.HasWindows() {
		t.Fatalf("unallowed host fetched: %+v", got)
	}
}

func TestCollectKimiLimits_CredentialStatus(t *testing.T) {
	unsetKimiOAuthEnv(t)
	const (
		renewNote   = "Kimi quota unavailable until Kimi Code renews its access token"
		expiredNote = "Run `/login` — Kimi access token expired"
		unknownNote = "Kimi managed credential has no known access token expiry"
		decodeNote  = "If this persists, run `/login` — could not decode Kimi credential"
	)
	for _, test := range []struct {
		name       string
		credential string
		status     Status
		note       string
	}{
		{"missing", "", StatusNeedsLogin, "no Kimi managed login — run `/login` in Kimi Code"},
		{"revoked", `{"access_token":"","expires_at":0}`, StatusNeedsLogin, "no usable Kimi managed login — run `/login` in Kimi Code"},
		{"expired with refresh token", `{"access_token":"fixture","refresh_token":"fixture-refresh","expires_at":999}`, StatusUnavailable, renewNote},
		{"expired without refresh token", `{"access_token":"fixture","expires_at":999}`, StatusNeedsLogin, expiredNote},
		{"expired with empty refresh token", `{"access_token":"fixture","refresh_token":"","expires_at":999}`, StatusNeedsLogin, expiredNote},
		{"expired with null refresh token", `{"access_token":"fixture","refresh_token":null,"expires_at":999}`, StatusNeedsLogin, expiredNote},
		{"exact expiry without refresh token", `{"access_token":"fixture","expires_at":1000}`, StatusNeedsLogin, expiredNote},
		{"expired with malformed refresh token", `{"access_token":"fixture","refresh_token":123,"expires_at":999}`, StatusUnavailable, decodeNote},
		{"zero expiry", `{"access_token":"fixture","expires_at":0}`, StatusUnavailable, unknownNote},
		{"missing expiry", `{"access_token":"fixture"}`, StatusUnavailable, unknownNote},
		{"malformed", `{"access_token":`, StatusUnavailable, decodeNote},
		{"null", `null`, StatusUnavailable, decodeNote},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := t.TempDir()
			if test.credential != "" {
				dir := filepath.Join(home, "credentials")
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "kimi-code.json"), []byte(test.credential), 0600); err != nil {
					t.Fatal(err)
				}
			}
			got := CollectKimiLimits(1000*1000, CollectKimiLimitsOptions{
				Home:    home,
				BaseURL: "https://api.kimi.com/coding/v1",
				Fetch: func(_, _ string) ([]byte, error) {
					t.Fatal("unusable credential reached the usage endpoint")
					return nil, nil
				},
			})
			wantAction := ""
			if test.status == StatusNeedsLogin {
				wantAction = "run /login in Kimi Code"
			}
			note := ""
			if got.Note != nil {
				note = *got.Note
			}
			if got.Status() != test.status || got.Action != wantAction || note != test.note {
				t.Fatalf("status = %q, action = %q, note = %q, want %q, %q, %q", got.Status(), got.Action, note, test.status, wantAction, test.note)
			}
			if test.note == expiredNote || test.note == decodeNote {
				panel := FormatProviderBlock(got, PanelLayout{Columns: 44}, 1000*1000)
				if !strings.Contains(panel, "`/login`") {
					t.Fatalf("narrow panel hid login guidance:\n%s", panel)
				}
			}
		})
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
		{"quoted 0.25", `{"usages":{"limit_5h":{"used_ratio":"0.25","reset_time":"2027-01-01T00:00:00Z"}}}`, true},
		{"quoted 1e0", `{"usages":{"limit_5h":{"used_ratio":"1e0","reset_time":"2027-01-01T00:00:00Z"}}}`, true},
		{"missing used_ratio", `{"usages":{"limit_5h":{"reset_time":"2027-01-01T00:00:00Z"}}}`, false},
		{"null used_ratio", `{"usages":{"limit_5h":{"used_ratio":null,"reset_time":"2027-01-01T00:00:00Z"}}}`, false},
		{"quoted NaN", `{"usages":{"limit_5h":{"used_ratio":"NaN","reset_time":"2027-01-01T00:00:00Z"}}}`, false},
		{"quoted Infinity", `{"usages":{"limit_5h":{"used_ratio":"Infinity","reset_time":"2027-01-01T00:00:00Z"}}}`, false},
		{"quoted 0x1p-2", `{"usages":{"limit_5h":{"used_ratio":"0x1p-2","reset_time":"2027-01-01T00:00:00Z"}}}`, false},
		{"quoted -0.01", `{"usages":{"limit_5h":{"used_ratio":"-0.01","reset_time":"2027-01-01T00:00:00Z"}}}`, false},
		{"quoted 1.01", `{"usages":{"limit_5h":{"used_ratio":"1.01","reset_time":"2027-01-01T00:00:00Z"}}}`, false},
		{"quoted exact zero", `{"usages":{"limit_5h":{"used_ratio":"0","reset_time":"2027-01-01T00:00:00Z"}},"limits":[{"window":{"duration":300,"timeUnit":"TIME_UNIT_MINUTE"},"detail":{"used":"0","limit":"1000","resetTime":"2027-01-01T00:00:00Z"}}]}`, true},
		{"contradicted zero 5/1000", `{"usages":{"limit_5h":{"used_ratio":0,"reset_time":"2027-01-01T00:00:00Z"}},"limits":[{"window":{"duration":300,"timeUnit":"TIME_UNIT_MINUTE"},"detail":{"used":"5","limit":"1000","resetTime":"2027-01-01T00:00:00Z"}}]}`, false},
		{"zero two counters", `{"usages":{"limit_5h":{"used_ratio":0,"reset_time":"2027-01-01T00:00:00Z"}},"limits":[{"window":{"duration":300,"timeUnit":"TIME_UNIT_MINUTE"},"detail":{"used":"0","limit":"1000","resetTime":"2027-01-01T00:00:00Z"}},{"window":{"duration":300,"timeUnit":"TIME_UNIT_MINUTE"},"detail":{"used":"5","limit":"1000","resetTime":"2027-01-01T00:00:00Z"}}]}`, false},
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

func unsetKimiOAuthEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{"KIMI_CODE_OAUTH_HOST", "KIMI_OAUTH_HOST"} {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatalf("unset %s: %v", name, err)
		}
	}
}

func TestKimiManagedAuth(t *testing.T) {
	const (
		apiCom    = "https://api.kimi.com/coding/v1"
		apiAI     = "https://api.kimi.ai/coding/v1"
		oauthAI   = "https://auth.kimi.ai"
		fileDef   = "kimi-code.json"
		fileAICom = "kimi-code-env-d44abaad1d85681f.json"
		fileAIAI  = "kimi-code-env-0e4f99c69cc27850.json"
		keyGlobal = "oauth/kimi-code-env-0e4f99c69cc27850"
	)
	toml := func(base, storage, key, host string) string {
		s := "[providers.\"managed:kimi-code\"]\n"
		if base != "" {
			s += "base_url = \"" + base + "\"\n"
		}
		if storage != "" || key != "" || host != "" {
			s += "[providers.\"managed:kimi-code\".oauth]\n"
			if storage != "" {
				s += "storage = \"" + storage + "\"\n"
			}
			if key != "" {
				s += "key = \"" + key + "\"\n"
			}
			if host != "" {
				s += "oauth_host = \"" + host + "\"\n"
			}
		}
		return s
	}
	cases := []struct {
		name       string
		toml       string
		creds      map[string]string
		env        map[string]string
		unreadable bool
		endpoint   string
		token      string
	}{
		{
			name:     "default lacking config",
			creds:    map[string]string{fileDef: "tok-default"},
			endpoint: apiCom, token: "tok-default",
		},
		{
			name:     "legacy configured",
			toml:     toml(apiAI, "", "", ""),
			creds:    map[string]string{fileDef: "tok-decoy-default", fileAICom: "tok-legacy"},
			endpoint: apiAI, token: "tok-legacy",
		},
		{
			name: "uppercase provider base canonicalizes to scoped file",
			toml: toml("HTTPS://api.kimi.com/coding/v1", "", "", ""),
			creds: map[string]string{
				fileDef:                               "tok-decoy-default",
				"kimi-code-env-cf803126fb8b1b07.json": "tok-scoped",
			},
			endpoint: apiCom, token: "tok-scoped",
		},
		{
			name:     "Global with stale legacy decoy",
			toml:     toml(apiAI, "file", keyGlobal, oauthAI),
			creds:    map[string]string{fileAICom: "tok-decoy", fileAIAI: "tok-global"},
			endpoint: apiAI, token: "tok-global",
		},
		{
			name:  "Global without its credential",
			toml:  toml(apiAI, "file", keyGlobal, oauthAI),
			creds: map[string]string{fileAICom: "tok-decoy"},
		},
		{
			name:  "Global matching keyring must not read stale file",
			toml:  toml(apiAI, "keyring", keyGlobal, oauthAI),
			creds: map[string]string{fileAIAI: "tok-stale-file"},
		},
		{
			name:     "mismatch ref uses derived file",
			toml:     toml(apiAI, "keyring", "oauth/wrong", ""),
			creds:    map[string]string{fileAICom: "tok-derived", "wrong.json": "tok-wrong"},
			endpoint: apiAI, token: "tok-derived",
		},
		{
			name:  "mismatch without derived file must not read configured key",
			toml:  toml(apiAI, "keyring", "oauth/wrong", ""),
			creds: map[string]string{"wrong.json": "tok-wrong"},
		},
		{
			name:     "host-only override uses configured API and official .ai host even with keyring",
			toml:     toml(apiAI, "keyring", keyGlobal, oauthAI),
			env:      map[string]string{"KIMI_CODE_OAUTH_HOST": oauthAI},
			creds:    map[string]string{fileAIAI: "tok-ai-host"},
			endpoint: apiAI, token: "tok-ai-host",
		},
		{
			name:  "configured custom OAuth host",
			toml:  toml(apiAI, "file", keyGlobal, "https://oauth.example"),
			creds: map[string]string{fileAICom: "tok-decoy", fileAIAI: "tok-official"},
		},
		{
			name: "Code alias must win",
			toml: toml(apiAI, "", "", ""),
			env: map[string]string{
				"KIMI_CODE_OAUTH_HOST": oauthAI,
				"KIMI_OAUTH_HOST":      "https://auth.kimi.com",
			},
			creds:    map[string]string{fileAICom: "tok-com", fileAIAI: "tok-code-alias"},
			endpoint: apiAI, token: "tok-code-alias",
		},
		{
			name: "empty code oauth host masks oauth host and skips fetch",
			toml: toml(apiAI, "file", keyGlobal, oauthAI),
			env: map[string]string{
				"KIMI_CODE_OAUTH_HOST": "",
				"KIMI_OAUTH_HOST":      oauthAI,
			},
			creds: map[string]string{
				fileDef:   "tok-decoy-default",
				fileAICom: "tok-decoy-legacy",
				fileAIAI:  "tok-decoy-global",
			},
		},
		{
			name:     "legacy alias alone",
			toml:     toml(apiAI, "", "", ""),
			env:      map[string]string{"KIMI_OAUTH_HOST": oauthAI},
			creds:    map[string]string{fileAICom: "tok-com", fileAIAI: "tok-legacy-alias"},
			endpoint: apiAI, token: "tok-legacy-alias",
		},
		{
			name:     "base-only override ignores configured host",
			toml:     toml(apiCom, "", "", oauthAI),
			env:      map[string]string{"KIMI_CODE_BASE_URL": apiAI},
			creds:    map[string]string{fileAIAI: "tok-configured-host", fileAICom: "tok-base-only"},
			endpoint: apiAI, token: "tok-base-only",
		},
		{
			name:  "OAuth custom rejected",
			env:   map[string]string{"KIMI_CODE_OAUTH_HOST": "https://auth.evil.example"},
			creds: map[string]string{fileDef: "tok-default"},
		},
		{
			name:  "API custom rejected",
			env:   map[string]string{"KIMI_CODE_BASE_URL": "https://api.evil.example/coding/v1"},
			creds: map[string]string{fileDef: "tok-default"},
		},
		{
			name:  "malformed config",
			toml:  "[\n",
			creds: map[string]string{fileDef: "tok-default"},
		},
		{
			name:       "directory-unreadable config",
			toml:       toml("", "", "", ""),
			creds:      map[string]string{fileDef: "tok-default"},
			unreadable: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("KIMI_CODE_BASE_URL", "")
			unsetKimiOAuthEnv(t)
			for k, v := range c.env {
				t.Setenv(k, v)
			}
			home := t.TempDir()
			for rel, token := range c.creds {
				path := filepath.Join(home, "credentials", rel)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				body := []byte(`{"access_token":"` + token + `","expires_at":4102444800000}`)
				if err := os.WriteFile(path, body, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cfg := filepath.Join(home, "config.toml")
			if c.unreadable {
				if err := os.Mkdir(cfg, 0o700); err != nil {
					t.Fatal(err)
				}
			} else if c.toml != "" {
				if err := os.WriteFile(cfg, []byte(c.toml), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var got []struct{ endpoint, token string }
			limits := CollectKimiLimits(0, CollectKimiLimitsOptions{
				Home: home,
				Fetch: func(endpoint, token string) ([]byte, error) {
					got = append(got, struct{ endpoint, token string }{endpoint, token})
					return []byte(`{"usages":{}}`), nil
				},
			})
			if c.endpoint == "" {
				if len(got) != 0 {
					t.Fatalf("fetch calls: %+v", got)
				}
				if limits.HasWindows() {
					t.Fatal("expected HasWindows false")
				}
				return
			}
			if len(got) != 1 || got[0].endpoint != c.endpoint+"/usages" || got[0].token != c.token {
				t.Fatalf("got %+v want endpoint %s token %s", got, c.endpoint+"/usages", c.token)
			}
		})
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
