/**
 * Reads Claude Code's OAuth credential store and derives cache paths and
 * non-reversible account identifiers.
 *
 * Claude Code writes `.credentials.json` under its config dir containing a
 * `claudeAiOauth` bearer token and account/organization UUIDs. The access
 * token is a bearer secret: it is never logged and never persisted by this
 * plugin — callers that need a cache-scoping handle use OAuthCredentialID,
 * which returns a one-way SHA-256 digest.
 */
package claude

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// OAuthCredentials is the OAuth login Claude Code recorded in `.credentials.json`.
type OAuthCredentials struct {
	// AccessToken is the OAuth bearer secret used for usage requests.
	AccessToken string
	// ExpiresAtMs is the token expiration timestamp in Unix milliseconds.
	ExpiresAtMs int64
	// AccountUUID identifies the Claude account when present in the file.
	AccountUUID string
	// OrganizationUUID identifies the Claude organization when present.
	OrganizationUUID string
}

type credentialsFile struct {
	ClaudeAiOauth *oauthCredentialsEntry `json:"claudeAiOauth"`
}

type oauthCredentialsEntry struct {
	AccessToken      string `json:"accessToken"`
	ExpiresAt        int64  `json:"expiresAt"`
	AccountUUID      string `json:"accountUuid"`
	OrganizationUUID string `json:"organizationUuid"`
}

// LoadOAuthCredentials reads one `.credentials.json` file. A nil result means
// there is no usable OAuth login: the path is empty, the file is absent or
// unreadable, the JSON is malformed, `claudeAiOauth` is missing, or
// `accessToken` is blank.
func LoadOAuthCredentials(path string) *OAuthCredentials {
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var parsed credentialsFile
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil
	}
	if parsed.ClaudeAiOauth == nil {
		return nil
	}
	accessToken := strings.TrimSpace(parsed.ClaudeAiOauth.AccessToken)
	if accessToken == "" {
		return nil
	}
	return &OAuthCredentials{
		AccessToken:      accessToken,
		ExpiresAtMs:      parsed.ClaudeAiOauth.ExpiresAt,
		AccountUUID:      strings.TrimSpace(parsed.ClaudeAiOauth.AccountUUID),
		OrganizationUUID: strings.TrimSpace(parsed.ClaudeAiOauth.OrganizationUUID),
	}
}

// OAuthCredentialID returns a stable, non-reversible identifier for scoping
// cached OAuth usage readings, or "" when creds has no usable access token.
//
// When both AccountUUID and OrganizationUUID are present, the digest is derived
// from the account/organization pair so routine access-token refreshes keep
// the same cache identity. Otherwise it falls back to hashing the access token.
// Raw tokens and raw UUIDs are never returned.
func OAuthCredentialID(creds *OAuthCredentials) string {
	if creds == nil || creds.AccessToken == "" {
		return ""
	}
	var payload string
	if creds.AccountUUID != "" && creds.OrganizationUUID != "" {
		payload = "claude-oauth\000acct\000" + creds.AccountUUID + "\000" + creds.OrganizationUUID
	} else {
		payload = "claude-oauth\000tok\000" + creds.AccessToken
	}
	sum := sha256.Sum256([]byte(payload))
	return "claude-oauth:" + hex.EncodeToString(sum[:])
}

// CredentialsPath returns the `.credentials.json` path under configDir, or ""
// when configDir is empty.
func CredentialsPath(configDir string) string {
	if configDir == "" {
		return ""
	}
	return filepath.Join(configDir, ".credentials.json")
}

// OAuthUsageCachePath returns the OAuth usage cache file path under stateDir,
// or "" when stateDir is empty.
func OAuthUsageCachePath(stateDir string) string {
	if stateDir == "" {
		return ""
	}
	return filepath.Join(stateDir, "claude-oauth-usage.json")
}
