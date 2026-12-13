/**
 * Tests for Claude OAuth credential loading, account identity hashing, and
 * credential/cache path helpers.
 *
 * `.credentials.json` holds a bearer secret, so these tests pin the safety
 * invariants: missing, malformed, or blank credential files yield no login,
 * and OAuthCredentialID never embeds raw tokens or raw account/org UUIDs.
 */
package claude

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeClaudeCredentials(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".credentials.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadOAuthCredentials_Valid(t *testing.T) {
	path := writeClaudeCredentials(t, `{
		"claudeAiOauth": {
			"accessToken": "  sk-ant-oat01-secret-token  ",
			"expiresAt": 1797204519439,
			"accountUuid": " acct-1234-uuid ",
			"organizationUuid": "\torg-5678-uuid\n"
		}
	}`)

	creds := LoadOAuthCredentials(path)
	if creds == nil {
		t.Fatal("expected OAuth credentials")
	}
	if creds.AccessToken != "sk-ant-oat01-secret-token" {
		t.Fatalf("AccessToken = %q", creds.AccessToken)
	}
	if creds.ExpiresAtMs != 1797204519439 {
		t.Fatalf("ExpiresAtMs = %d", creds.ExpiresAtMs)
	}
	if creds.AccountUUID != "acct-1234-uuid" {
		t.Fatalf("AccountUUID = %q", creds.AccountUUID)
	}
	if creds.OrganizationUUID != "org-5678-uuid" {
		t.Fatalf("OrganizationUUID = %q", creds.OrganizationUUID)
	}
}

func TestLoadOAuthCredentials_NoUsableLogin(t *testing.T) {
	cases := []struct {
		name string
		path string
	}{
		{
			name: "empty path",
			path: "",
		},
		{
			name: "missing file",
			path: filepath.Join(t.TempDir(), "absent.json"),
		},
		{
			name: "malformed json",
			path: writeClaudeCredentials(t, `{"claudeAiOauth": {not-json}`),
		},
		{
			name: "missing claudeAiOauth",
			path: writeClaudeCredentials(t, `{"otherKey": {"accessToken": "tok"}}`),
		},
		{
			name: "null claudeAiOauth",
			path: writeClaudeCredentials(t, `{"claudeAiOauth": null}`),
		},
		{
			name: "empty accessToken",
			path: writeClaudeCredentials(t, `{"claudeAiOauth": {"accessToken": ""}}`),
		},
		{
			name: "whitespace accessToken",
			path: writeClaudeCredentials(t, `{"claudeAiOauth": {"accessToken": "   \t\n  "}}`),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := LoadOAuthCredentials(tc.path); got != nil {
				t.Fatalf("expected nil credentials for %s, got %+v", tc.name, got)
			}
		})
	}
}

func TestOAuthCredentialID_EmptyWhenUnusable(t *testing.T) {
	if got := OAuthCredentialID(nil); got != "" {
		t.Fatalf("nil creds should yield empty id, got %q", got)
	}
	if got := OAuthCredentialID(&OAuthCredentials{
		AccountUUID:      "acct-1",
		OrganizationUUID: "org-1",
	}); got != "" {
		t.Fatalf("empty access token should yield empty id, got %q", got)
	}
}

func TestOAuthCredentialID_AccountScopedStabilityAndIsolation(t *testing.T) {
	initial := &OAuthCredentials{
		AccessToken:      "sk-ant-oat01-token-v1",
		AccountUUID:      "acct-alpha-uuid",
		OrganizationUUID: "org-one-uuid",
	}
	refreshed := &OAuthCredentials{
		AccessToken:      "sk-ant-oat01-token-v2",
		AccountUUID:      "acct-alpha-uuid",
		OrganizationUUID: "org-one-uuid",
	}
	otherOrg := &OAuthCredentials{
		AccessToken:      "sk-ant-oat01-token-v1",
		AccountUUID:      "acct-alpha-uuid",
		OrganizationUUID: "org-two-uuid",
	}
	otherAccount := &OAuthCredentials{
		AccessToken:      "sk-ant-oat01-token-v1",
		AccountUUID:      "acct-beta-uuid",
		OrganizationUUID: "org-one-uuid",
	}

	id1 := OAuthCredentialID(initial)
	id2 := OAuthCredentialID(refreshed)
	if !strings.HasPrefix(id1, "claude-oauth:") {
		t.Fatalf("id should carry provider prefix, got %q", id1)
	}
	if id1 != id2 {
		t.Fatalf("id should remain stable across token refresh: %q vs %q", id1, id2)
	}
	if id1 == OAuthCredentialID(otherOrg) {
		t.Fatal("different organization UUID must produce a distinct id")
	}
	if id1 == OAuthCredentialID(otherAccount) {
		t.Fatal("different account UUID must produce a distinct id")
	}
	for _, forbidden := range []string{
		initial.AccessToken,
		initial.AccountUUID,
		initial.OrganizationUUID,
	} {
		if strings.Contains(id1, forbidden) {
			t.Fatalf("id %q must never contain %q", id1, forbidden)
		}
	}
}

func TestOAuthCredentialID_TokenFallbackWhenUUIDsMissing(t *testing.T) {
	noUUIDsA := &OAuthCredentials{AccessToken: "sk-ant-oat01-secret-a"}
	noUUIDsA2 := &OAuthCredentials{AccessToken: "sk-ant-oat01-secret-a"}
	noUUIDsB := &OAuthCredentials{AccessToken: "sk-ant-oat01-secret-b"}
	onlyAccount := &OAuthCredentials{
		AccessToken: "sk-ant-oat01-secret-a",
		AccountUUID: "acct-only-uuid",
	}
	onlyOrg := &OAuthCredentials{
		AccessToken:      "sk-ant-oat01-secret-a",
		OrganizationUUID: "org-only-uuid",
	}
	bothUUIDs := &OAuthCredentials{
		AccessToken:      "sk-ant-oat01-secret-a",
		AccountUUID:      "acct-only-uuid",
		OrganizationUUID: "org-only-uuid",
	}

	idA := OAuthCredentialID(noUUIDsA)
	if !strings.HasPrefix(idA, "claude-oauth:") {
		t.Fatalf("id should carry provider prefix, got %q", idA)
	}
	if idA != OAuthCredentialID(noUUIDsA2) {
		t.Fatal("fallback token hash must be deterministic")
	}
	if idA == OAuthCredentialID(noUUIDsB) {
		t.Fatal("distinct tokens must produce distinct fallback ids")
	}
	if idA != OAuthCredentialID(onlyAccount) {
		t.Fatal("missing organizationUuid should fall back to token hash")
	}
	if idA != OAuthCredentialID(onlyOrg) {
		t.Fatal("missing accountUuid should fall back to token hash")
	}
	if idA == OAuthCredentialID(bothUUIDs) {
		t.Fatal("account+org hash must be distinct from token fallback hash")
	}
	if strings.Contains(idA, noUUIDsA.AccessToken) {
		t.Fatalf("fallback id %q must never contain raw token", idA)
	}
}

func TestPathHelpers(t *testing.T) {
	if got := CredentialsPath(""); got != "" {
		t.Fatalf("CredentialsPath(\"\") = %q, want empty", got)
	}
	if got := OAuthUsageCachePath(""); got != "" {
		t.Fatalf("OAuthUsageCachePath(\"\") = %q, want empty", got)
	}

	dir := t.TempDir()
	if got, want := CredentialsPath(dir), filepath.Join(dir, ".credentials.json"); got != want {
		t.Fatalf("CredentialsPath(%q) = %q, want %q", dir, got, want)
	}
	if got, want := OAuthUsageCachePath(dir), filepath.Join(dir, "claude-oauth-usage.json"); got != want {
		t.Fatalf("OAuthUsageCachePath(%q) = %q, want %q", dir, got, want)
	}
}
