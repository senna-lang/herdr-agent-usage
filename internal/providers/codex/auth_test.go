/**
 * Tests for reading the Codex account identity out of auth.json.
 */
package codex

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

func writeCodexAuth(t *testing.T, body string) string {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "auth.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestAccountID(t *testing.T) {
	// The real shape: the id sits under tokens, beside secrets this must not
	// touch.
	const real = `{
		"last_refresh": "2026-07-25T12:30:49Z",
		"OPENAI_API_KEY": null,
		"tokens": {
			"access_token": "secret-access",
			"account_id": "a1afefbc-024d-46be-beb3-add8311de670",
			"id_token": "secret-id",
			"refresh_token": "secret-refresh"
		}
	}`

	cases := []struct {
		name string
		body string
		want string
	}{
		{"real auth.json", real, "a1afefbc-024d-46be-beb3-add8311de670"},
		{"surrounding whitespace trimmed", `{"tokens":{"account_id":"  abc-123  "}}`, "abc-123"},
		{"api-key login has no account id", `{"OPENAI_API_KEY":"sk-x","tokens":null}`, ""},
		{"tokens without account_id", `{"tokens":{"access_token":"x"}}`, ""},
		{"account_id is null", `{"tokens":{"account_id":null}}`, ""},
		{"numeric account_id", `{"tokens":{"account_id":17}}`, ""},
		{"object account_id", `{"tokens":{"account_id":{"id":"acct"}}}`, ""},
		{"empty object", `{}`, ""},
		{"unparseable json", `{"tokens":`, ""},
		{"empty file", ``, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CODEX_HOME", writeCodexAuth(t, tc.body))
			if got := AccountID(); got != tc.want {
				t.Fatalf("AccountID() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAccountIDWithoutAuthFile(t *testing.T) {
	// Never signed in here: the caller must get "" so a borrowed rate-limit
	// window falls back to the pool's own single-account rule instead of
	// being matched against a fabricated identity.
	t.Setenv("CODEX_HOME", t.TempDir())
	if got := AccountID(); got != "" {
		t.Fatalf("AccountID() = %q, want empty", got)
	}
}

func TestAccountIDNeverReturnsSecrets(t *testing.T) {
	t.Setenv("CODEX_HOME", writeCodexAuth(t, `{
		"tokens": {
			"access_token": "sk-super-secret",
			"id_token": "jwt-secret",
			"refresh_token": "rt-secret",
			"account_id": "acct-1"
		}
	}`))
	got := AccountID()
	if got != "acct-1" {
		t.Fatalf("AccountID() = %q, want %q", got, "acct-1")
	}
	for _, secret := range []string{"sk-super-secret", "jwt-secret", "rt-secret"} {
		if got == secret {
			t.Fatalf("AccountID() leaked %q", secret)
		}
	}
}

func TestCodexLoginIn(t *testing.T) {
	// Header and signature are not checked.
	jwt := func(payload string) string {
		return "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".sig"
	}
	auth := func(idToken string) string {
		return `{"tokens":{"access_token":"secret-access","id_token":"` + idToken + `","account_id":" acct "}}`
	}
	validToken := jwt(`{"email":"dev@example.test"}`)
	cases := []struct {
		name        string
		body        string
		wantAccount string
		wantEmail   string
	}{
		{"email claim", auth(jwt(`{"email":" dev@example.test ","sub":"x"}`)), "acct", "dev@example.test"},
		{"no email claim", auth(jwt(`{"sub":"x"}`)), "acct", ""},
		{"not an email", auth(jwt(`{"email":"nobody"}`)), "acct", ""},
		{"id_token not a JWT", auth("secret-id"), "acct", ""},
		{"bad base64 payload", auth("a.!!!.c"), "acct", ""},
		{"non-string token", `{"tokens":{"id_token":{"email":"dev@example.test"},"account_id":"acct"}}`, "acct", ""},
		{"missing token", `{"tokens":{"account_id":"acct"}}`, "acct", ""},
		{"missing account", `{"tokens":{"id_token":"` + validToken + `"}}`, "", "dev@example.test"},
		{"numeric account ID", `{"tokens":{"account_id":17,"id_token":"` + validToken + `"}}`, "", "dev@example.test"},
		{"object account ID", `{"tokens":{"account_id":{"id":"acct"},"id_token":"` + validToken + `"}}`, "", "dev@example.test"},
		{"malformed account ID followed by a valid ID", `{"tokens":{"account_id":17,"account_id":"acct","id_token":"` + validToken + `"}}`, "", "dev@example.test"},
		{"malformed account ID and tokens object", `{"tokens":{"account_id":17,"id_token":"` + validToken + `"},"tokens":17}`, "", ""},
		{"no tokens", `{"OPENAI_API_KEY":"sk-x"}`, "", ""},
		{"invalid json", auth(validToken) + `}`, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := writeCodexAuth(t, tc.body)
			if id, email := LoginIn(home, true); id != tc.wantAccount || email != tc.wantEmail {
				t.Errorf("LoginIn(includeEmail) = (%q, %q), want (%q, %q)", id, email, tc.wantAccount, tc.wantEmail)
			}
			if id, email := LoginIn(home, false); id != tc.wantAccount || email != "" {
				t.Errorf("LoginIn(no email) = (%q, %q), want (%q, \"\")", id, email, tc.wantAccount)
			}
		})
	}
	for _, home := range []string{"", t.TempDir()} {
		if id, email := LoginIn(home, true); id != "" || email != "" {
			t.Errorf("LoginIn(%q) = (%q, %q), want both empty", home, id, email)
		}
	}
}
