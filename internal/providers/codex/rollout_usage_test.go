package codex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestModelProviderFromLines_ReadsSessionMeta(t *testing.T) {
	lines := []string{
		`{"type":"session_meta","payload":{"session_id":"x","model_provider":"ollama-launch"}}`,
		`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":10}}}}`,
	}
	if got := ModelProviderFromLines(lines); got != "ollama-launch" {
		t.Fatalf("got %q want %q", got, "ollama-launch")
	}
}

func TestModelProviderFromLines_EmptyWithoutSessionMeta(t *testing.T) {
	lines := []string{`{"type":"event_msg","payload":{"type":"token_count"}}`, "", "junk"}
	if got := ModelProviderFromLines(lines); got != "" {
		t.Fatalf("got %q want empty", got)
	}
}

func TestRolloutModelProviderRetriesEmptyRollout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := RolloutModelProvider(path); got != "" {
		t.Fatalf("empty rollout: RolloutModelProvider = %q, want empty", got)
	}

	const metadata = `{"type":"session_meta","payload":{"model_provider":"openai"}}` + "\n"
	if err := os.WriteFile(path, []byte(metadata), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := RolloutModelProvider(path); got != "openai" {
		t.Fatalf("after metadata write: RolloutModelProvider = %q, want openai", got)
	}
}

func TestRolloutModelProviderSelection(t *testing.T) {
	const openAI = `{"type":"session_meta","payload":{"model_provider":"openai"}}`
	for _, tc := range []struct {
		name    string
		rollout string
		want    string
	}{
		{
			name:    "final record without newline",
			rollout: openAI,
			want:    "openai",
		},
		{
			name:    "empty provider is authoritative",
			rollout: `{"type":"session_meta","payload":{"model_provider":""}}` + "\n" + openAI,
		},
		{
			name:    "omitted provider is authoritative",
			rollout: `{"type":"session_meta","payload":{}}` + "\n" + openAI,
		},
		{
			name: "invalid candidates and surrounding whitespace",
			rollout: `{"type":"session_meta","payload":null}` + "\n" +
				`{"type":"session_meta","payload":{"model_provider":42}}` + "\n" +
				"\u00a0" + `{"type":"session_meta","payload":{"model_provider":" openai "}}` + "\u00a0\n",
			want: " openai ",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "rollout.jsonl")
			if err := os.WriteFile(path, []byte(tc.rollout), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := RolloutModelProvider(path); got != tc.want {
				t.Errorf("RolloutModelProvider = %q, want %q", got, tc.want)
			}
			if got := ModelProviderFromLines(strings.Split(tc.rollout, "\n")); got != tc.want {
				t.Errorf("ModelProviderFromLines = %q, want %q", got, tc.want)
			}
		})
	}
}
