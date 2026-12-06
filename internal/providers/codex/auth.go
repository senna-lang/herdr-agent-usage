/**
 * Reads the local account from Codex's auth.json. The account ID checks
 * borrowed rate-limit windows; the opt-in login email is display metadata
 * only and does not identify the owner of a rollout. No token is returned.
 */
package codex

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// AccountID returns the ChatGPT account id recorded in $CODEX_HOME/auth.json,
// or "" when Codex has never signed in on this machine — in which case there
// is no local identity to check a borrowed observation against.
func AccountID() string {
	return AccountIDIn(codexHome())
}

// AccountIDIn reads auth.json under the given Codex home.
func AccountIDIn(home string) string {
	accountID, _ := LoginIn(home, false)
	return accountID
}

type authAccount struct {
	AccountID *string `json:"account_id"`
}

func (a *authAccount) id() string {
	if a == nil || a.AccountID == nil {
		return ""
	}
	return strings.TrimSpace(*a.AccountID)
}

// LoginIn reads one auth.json under home for the account ID and, only when
// requested, the email claim of the ID token. The token signature is not
// verified: the email describes the local login, not the owner of a reading.
func LoginIn(home string, includeEmail bool) (accountID, email string) {
	if home == "" {
		return "", ""
	}
	raw, err := os.ReadFile(filepath.Join(home, "auth.json"))
	if err != nil {
		return "", ""
	}
	if !includeEmail {
		var parsed struct {
			Tokens *authAccount `json:"tokens"`
		}
		if json.Unmarshal(raw, &parsed) != nil {
			return "", ""
		}
		return parsed.Tokens.id(), ""
	}
	type authEmail struct {
		Email tokenEmail `json:"id_token"`
	}
	var parsed struct {
		Tokens *struct {
			authAccount
			authEmail
		} `json:"tokens"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		if _, ok := err.(*json.UnmarshalTypeError); !ok {
			return "", ""
		}
		// Ignore account_id on this pass, but still require a valid document
		// and tokens object before using the email.
		var emailOnly struct {
			Tokens *authEmail `json:"tokens"`
		}
		if json.Unmarshal(raw, &emailOnly) != nil || emailOnly.Tokens == nil {
			return "", ""
		}
		return "", string(emailOnly.Tokens.Email)
	}
	if parsed.Tokens == nil {
		return "", ""
	}
	return parsed.Tokens.id(), string(parsed.Tokens.Email)
}

// tokenEmail reads only the display claim and ignores invalid tokens without
// invalidating the separately decoded account ID.
type tokenEmail string

func (e *tokenEmail) UnmarshalJSON(raw []byte) error {
	var token string
	if json.Unmarshal(raw, &token) != nil {
		*e = ""
	} else {
		*e = tokenEmail(emailClaim(token))
	}
	return nil
}

func emailClaim(token string) string {
	_, token, ok := strings.Cut(token, ".")
	if !ok {
		return ""
	}
	encoded, signature, ok := strings.Cut(token, ".")
	if !ok || strings.Contains(signature, ".") {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(encoded, "="))
	if err != nil {
		return ""
	}
	var claims struct {
		Email string `json:"email"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return ""
	}
	email := strings.TrimSpace(claims.Email)
	if !strings.Contains(email, "@") {
		return ""
	}
	return email
}
