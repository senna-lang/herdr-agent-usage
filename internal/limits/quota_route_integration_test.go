package limits

import (
	"database/sql"
	"maps"
	"path/filepath"
	"testing"
)

func TestQuotaRoute_ExplicitGatewayDoesNotReadCredentials(t *testing.T) {
	route, ok := subscriptionRouteForBackend("openai-codex-oauth", func(backend string) string {
		t.Fatalf("explicit gateway tried to read credentials for %q", backend)
		return ""
	})
	if !ok || route.CollectorProviderID != "codex" || route.DisplayProviderID != "codex" {
		t.Fatalf("explicit gateway did not resolve to Codex: %+v, %v", route, ok)
	}
}

func TestQuotaRoute_OpenCodeKeepsItsOwnBillingOwner(t *testing.T) {
	const session = "session-opencode"
	const crossBackend = "openai-codex-oauth"
	for _, configured := range []bool{false, true} {
		profileID := "opencode"
		if configured {
			profileID = "work"
		}
		t.Run(profileID, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			configDir := t.TempDir()
			t.Setenv("HERDR_PLUGIN_CONFIG_DIR", configDir)
			ambient := t.TempDir()
			dataDir := ambient
			t.Setenv("OPENCODE_DB", filepath.Join(ambient, "opencode.db"))
			if configured {
				// The ambient session claims OpenCode Go; this pane belongs to
				// an explicit profile whose own message supplies the backend.
				writeOpenCodeSession(t, ambient, session, "/project")
				writeOpenCodeUsage(t, ambient, session, 30)
				dataDir = t.TempDir()
				writeFile(t, filepath.Join(configDir, "config.toml"), "[[opencode.profiles]]\nid = \"work\"\ndata_dir = \""+dataDir+"\"\n")
			}
			writeOpenCodeSession(t, dataDir, session, "/project")
			writeOpenCodeUsage(t, dataDir, session, 10)
			db, err := sql.Open("sqlite", filepath.Join(dataDir, "opencode.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			setBackend := func(backend string) {
				t.Helper()
				if _, err := db.Exec(`UPDATE message SET data = json_set(data, '$.providerID', ?)`, backend); err != nil {
					t.Fatal(err)
				}
			}
			setBackend(crossBackend)
			panes := []OpenPaneSnapshot{{Agent: "opencode", PaneID: "p1", SessionID: new(session)}}
			allow := map[string]bool{"opencode": true, "codex": true}
			filter := func(families map[string]bool) map[quotaProvider]bool {
				opts := CollectOptions{Families: families}
				opts.FilterQuotaProviders(panes, true, true)
				return opts.quotaProviders
			}
			if !configured {
				blocks := CollectAPIProviderUsage(panes, 1_000)
				if len(blocks) != 1 || blocks[0].BackendID != crossBackend {
					t.Fatalf("OpenCode API pane did not keep its recorded backend: %+v", blocks)
				}
			}
			if got := filter(allow); len(got) != 0 {
				t.Fatalf("OpenCode API pane activated subscription quota: %v", got)
			}
			if got := filter(map[string]bool{"codex": true}); len(got) != 0 {
				t.Fatalf("OpenCode pane activated a different family's quota: %v", got)
			}
			setBackend("opencode-go")
			if got := filter(allow); !maps.Equal(got, map[quotaProvider]bool{{openCodeFamily, profileID}: true}) {
				t.Fatalf("OpenCode Go pane did not activate its own profile's quota: %v", got)
			}
		})
	}
}
