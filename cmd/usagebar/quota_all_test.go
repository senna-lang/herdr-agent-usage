package main

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestCollectAllQuotaSkipsBillingButKeepsFamilyPolicy(t *testing.T) {
	root := review141Sandbox(t, false)
	now := time.Now()
	resets := now.Add(time.Hour).Unix()
	cache := fmt.Sprintf(`{"fetchedAtMs":%d,"fiveHour":{"usedPercentage":85,"resetsAt":%d}}`, now.UnixMilli(), resets)
	writeQuotaFixture(t, filepath.Join(root, "home", ".claude", "herdr-usagebar", "claude-limits-latest.json"), cache)
	rollout := fmt.Sprintf(`{"type":"event_msg","timestamp":%q,"payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":35,"window_minutes":300,"resets_at":%d}}}}`+"\n", now.UTC().Format(time.RFC3339), resets)
	writeQuotaFixture(t, filepath.Join(root, "home", ".codex", "sessions", now.Format("2006/01/02"), "rollout-quota.jsonl"), rollout)
	env := append(review141Env(root), "CLAUDE_CODE_USE_BEDROCK=1")

	for _, tc := range []struct {
		name, providers string
		all             bool
		want            map[string]float64
	}{
		{"all with a restricted family list", `["claude"]`, true, map[string]float64{"claude": 85}},
		{"all with both families", `["claude", "codex"]`, true, map[string]float64{"claude": 85, "codex": 35}},
		{"active still applies billing", `["claude"]`, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeQuotaConfig(t, root, tc.providers)
			args := []string{"collect", "--quotas-only", "--format", "v1"}
			if tc.all {
				args = append(args, "--all")
			} else {
				args = append(args, "--panes", claudePaneJSON)
			}
			got := review141RunEnv(t, env, nil, args...)
			report := readQuotaCollectReport(t, got)
			if len(report.Providers) != len(tc.want) {
				t.Fatalf("want quotas %v: %s", tc.want, got.stdout)
			}
			for _, row := range report.Providers {
				used, ok := tc.want[row.ProviderID]
				if !ok || len(row.Windows) != 1 || row.Windows[0].UsedPercent != used {
					t.Fatalf("want quotas %v: %s", tc.want, got.stdout)
				}
			}
		})
	}
}
