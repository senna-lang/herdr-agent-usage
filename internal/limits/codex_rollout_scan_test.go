package limits

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCodexRolloutScanPreservesWindowAcrossLargeToolOutput(t *testing.T) {
	rollout := filepath.Join(t.TempDir(), "rollout.jsonl")
	before := `{"timestamp":"2026-12-14T09:00:00Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":12}}}}`
	tool := `{"type":"response_item","payload":{"output":"` + strings.Repeat("x", 2*1024*1024) + `"}}`
	after := `{"timestamp":"2026-12-14T09:05:00Z","type":"event_msg","payload":{"type":"token_\u0063ount","info":{"total_token_usage":{"total_tokens":37}}}}`
	lines := []string{before, tool, after}
	if err := os.WriteFile(rollout, []byte(strings.Join(lines, "\n")), 0600); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 14, 9, 1, 0, 0, time.UTC).UnixMilli()
	end := time.Date(2026, 12, 14, 9, 6, 0, 0, time.UTC).UnixMilli()
	if got := sumCodexRolloutTokens(rollout, start, end); got != 25 || got != SumCodexTokensInWindow(lines, start, end) {
		t.Fatalf("window total = %v, want 25", got)
	}
}

func TestCodexPAYGUsagePreservesSessionProvider(t *testing.T) {
	sessionID := "019b4ac8-4321-7000-8000-0123456789ab"
	end := time.Date(2026, 12, 14, 9, 6, 0, 0, time.UTC)
	const tokenCount = `{"timestamp":"2026-12-14T09:05:00Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":37}},"rate_limits":{"primary":{"used_percent":0},"plan_type":"apikey"}}}`
	for _, tc := range []struct {
		name, prefix, instructions string
	}{
		{name: "first_session_meta"},
		{name: "oversized_first_session_meta", instructions: strings.Repeat("x", 1<<20)},
		{name: "after_blank_and_malformed_lines", prefix: "\nnot JSON\n"},
		{name: "after_unrelated_event", prefix: `{"type":"response_item","payload":{"type":"reasoning"}}` + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("CODEX_HOME", "")
			t.Setenv("HERDR_PLUGIN_CONFIG_DIR", t.TempDir())

			dir := filepath.Join(home, ".codex", "sessions", "2026", "12", "14")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			rollout := filepath.Join(dir, "rollout-2026-12-14T09-00-00-"+sessionID+".jsonl")
			meta := `{"timestamp":"2026-12-14T09:00:00Z","type":"session_meta","payload":{"id":"` + sessionID +
				`","model_provider":"openai","base_instructions":{"text":"` + tc.instructions + `"}}}`
			if err := os.WriteFile(rollout, []byte(tc.prefix+meta+"\n"+tokenCount+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(rollout, end, end); err != nil {
				t.Fatal(err)
			}

			pane := OpenPaneSnapshot{PaneID: "codex-pane", Agent: "codex", SessionID: &sessionID}
			backend := PaneBackendID("codex", pane)
			blocks := CollectAPIProviderUsage([]OpenPaneSnapshot{pane}, end.UnixMilli())
			if backend != "openai" || len(blocks) != 1 || blocks[0].BackendID != "openai" {
				t.Fatalf("pane backend=%q, blocks=%d (%+v); want pane backend=openai and one openai block", backend, len(blocks), blocks)
			}
		})
	}
}
