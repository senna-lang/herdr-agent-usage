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
