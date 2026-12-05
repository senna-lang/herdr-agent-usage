/**
 * Tests for the opt-in Codex login email ([codex] show_email).
 */
package limits

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/providers/codex"
)

func writeCodexHomeWithEmail(t *testing.T, email string) string {
	t.Helper()
	home := t.TempDir()
	claims := `{"sub":"x"}`
	if email != "" {
		claims = `{"email":"` + email + `","sub":"x"}`
	}
	idToken := "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".sig"
	body := `{"tokens":{"id_token":"` + idToken + `","account_id":"acct-1"}}`
	if err := os.WriteFile(filepath.Join(home, "auth.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestApplyCodexProfileGrouping_ShowEmail(t *testing.T) {
	home := writeCodexHomeWithEmail(t, "dev@example.com")
	profile := codex.CodexProfile{ID: "codex", Label: "Codex", Home: home}

	off := applyCodexProfileGrouping(ProviderLimits{ProviderID: "codex"}, profile, false, false)
	if off.Identity != home {
		t.Errorf("default identity = %q, want the Codex home %q", off.Identity, home)
	}
	on := applyCodexProfileGrouping(ProviderLimits{ProviderID: "codex"}, profile, false, true)
	if on.Identity != "dev@example.com" {
		t.Errorf("show_email identity = %q, want the login email", on.Identity)
	}
	if on.Account != "acct-1" {
		t.Errorf("Account = %q, want the account_id join key unchanged", on.Account)
	}

	noEmail := codex.CodexProfile{ID: "codex", Label: "Codex", Home: writeCodexHomeWithEmail(t, "")}
	if got := applyCodexProfileGrouping(ProviderLimits{ProviderID: "codex"}, noEmail, false, true); got.Identity != noEmail.Home {
		t.Errorf("no email claim: identity = %q, want the Codex home", got.Identity)
	}
}
