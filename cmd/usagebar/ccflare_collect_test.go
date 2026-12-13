package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/limits"
)

// Placeholder proxy: unroutable, so a cache miss fails fast instead of
// reaching anything real.
const ccflareE2EURL = "http://ccflare.invalid"
const ccflareE2EProviderID = "claude-ccflare-00000000-0000-4000-8000-00000000000a"

// seedCcflareCache writes a FRESH cache file for ccflareE2EURL holding one
// account with a weekly window and one model-scoped extra window, in the
// file format of internal/limits/ccflarecache.go.
func seedCcflareCache(t *testing.T, path string) {
	t.Helper()
	now := time.Now()
	resets := now.Add(24 * time.Hour).Unix()
	weekly, minutes := 10080, 10080
	urlKey := sha256.Sum256([]byte(ccflareE2EURL))
	entry := map[string]any{
		"fetchedAtMs": now.UnixMilli(),
		"urlKey":      hex.EncodeToString(urlKey[:]),
		"outcome":     "fetched",
		"rows": []limits.ProviderLimits{{
			ProviderID:   ccflareE2EProviderID,
			Label:        "ccflare account-a",
			Family:       "claude",
			GroupLabel:   "Claude (ccflare)",
			AccountLabel: "account-a",
			ProfileID:    ccflareE2EProviderID,
			ProfileLabel: "account-a",
			Account:      "00000000-0000-4000-8000-00000000000a",
			Source:       "ccflare",
			Configured:   true,
			FetchedAtMs:  now.UnixMilli(),
			Secondary:    &limits.LimitWindow{UsedPercentage: 26, ResetsAt: &resets, WindowMinutes: &weekly},
			Extra: []limits.NamedWindow{{
				ID:     "weekly-scoped-fable",
				Label:  "Fable 7d",
				Window: limits.LimitWindow{UsedPercentage: 9, ResetsAt: &resets, WindowMinutes: &minutes},
			}},
		}},
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	writeQuotaFixture(t, path, string(raw))
}

func TestCollectAllShowsCcflareAccountsAsClaudeRowsWithExtraWindows(t *testing.T) {
	for _, tc := range []struct {
		name, ui string
		want     bool
	}{
		{"no provider policy", "", true},
		{"claude allowed", "[ui]\nproviders = [\"claude\"]\n", true},
		{"policy excludes claude", "[ui]\nproviders = [\"codex\"]\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := review141Sandbox(t, false)
			cachePath := filepath.Join(root, "history", "ccflare-accounts.json")
			seedCcflareCache(t, cachePath)
			writeQuotaFixture(t, filepath.Join(root, "plugin", "config.toml"),
				tc.ui+"[ccflare]\nurl = \""+ccflareE2EURL+"\"\n")
			env := append(review141Env(root), "USAGEBAR_CCFLARE_CACHE_PATH="+cachePath)

			got := review141RunEnv(t, env, nil, "collect", "--all", "--quotas-only", "--format", "v1", "--panes", "[]")
			report := readQuotaCollectReport(t, got)

			var row *limits.ProviderReport
			for i := range report.Providers {
				if report.Providers[i].ProviderID == ccflareE2EProviderID {
					row = &report.Providers[i]
				}
				if report.Providers[i].Source == "ccflare" && !tc.want {
					t.Fatalf("ccflare row present despite the provider policy: %s", got.stdout)
				}
			}
			if !tc.want {
				return
			}
			if row == nil || row.Family != "claude" || row.Source != "ccflare" {
				t.Fatalf("want one claude-family ccflare row: %s", got.stdout)
			}
			var extra []limits.WindowReport
			for _, w := range row.Windows {
				if w.Slot == "extra" {
					extra = append(extra, w)
				}
			}
			if len(extra) != 1 || extra[0].ID != "weekly-scoped-fable" || extra[0].UsedPercent != 9 {
				t.Fatalf("want one extra window weekly-scoped-fable at 9%%: %s", got.stdout)
			}
		})
	}
}
