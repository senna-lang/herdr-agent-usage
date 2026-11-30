/**
 * Tests for OpenCode message token extraction.
 */
package opencode

import (
	"encoding/json"
	"testing"
)

func TestContextTokensFromMessageTokens(t *testing.T) {
	got := ContextTokensFromMessageTokens(506, 23_710, 0)
	if got == nil || *got != 506+23_710 {
		t.Fatalf("got %#v", got)
	}
	if ContextTokensFromMessageTokens(0, 0, 0) != nil {
		t.Fatal("expected nil for zeros")
	}
}

func TestUsageFromMessageData(t *testing.T) {
	got := UsageFromMessageData(map[string]any{
		"role": "assistant", "modelID": "minimax-m3", "providerID": "opencode-go",
		"tokens": map[string]any{"input": float64(100), "cache": map[string]any{"read": float64(50), "write": float64(10)}},
	})
	if got == nil || got.ContextTokens != 160 || got.ModelID == nil || *got.ModelID != "minimax-m3" {
		t.Fatalf("got %+v", got)
	}

	got = UsageFromMessageData(map[string]any{
		"role":       "assistant",
		"modelID":    "",
		"providerID": "",
		"model":      map[string]any{"modelID": "minimax-m3", "providerID": "opencode-go"},
		"tokens":     map[string]any{"input": float64(10), "cache": map[string]any{"read": float64(0)}},
	})
	if got == nil || got.ContextTokens != 10 {
		t.Fatalf("nested model got %+v", got)
	}
	if got.ModelID == nil || *got.ModelID != "minimax-m3" {
		t.Fatalf("nested model ID got %+v", got)
	}
	if got.ProviderID == nil || *got.ProviderID != "opencode-go" {
		t.Fatalf("nested provider ID got %+v", got)
	}

	if UsageFromMessageData(map[string]any{"role": "user", "tokens": map[string]any{"input": float64(100)}}) != nil {
		t.Fatal("user should be nil")
	}
}

func TestUsageFromLatestMessageJSONs(t *testing.T) {
	rows := []string{
		mustJSON(map[string]any{"role": "user"}),
		mustJSON(map[string]any{
			"role": "assistant", "modelID": "minimax-m3", "providerID": "opencode-go",
			"tokens": map[string]any{"input": 200, "cache": map[string]any{"read": 800}},
		}),
		mustJSON(map[string]any{
			"role": "assistant", "tokens": map[string]any{"input": 1, "cache": map[string]any{"read": 1}},
		}),
	}
	got := UsageFromLatestMessageJSONs(rows)
	if got == nil || got.ContextTokens != 1000 {
		t.Fatalf("got %+v", got)
	}

	if UsageFromLatestMessageJSONs([]string{
		mustJSON(map[string]any{"role": "user"}),
		mustJSON(map[string]any{"role": "assistant"}),
	}) != nil {
		t.Fatal("expected nil")
	}
}

func TestUsageFromLatestMessageJSONs_SplitsLatestAndSessionCache(t *testing.T) {
	rows := []string{
		mustJSON(map[string]any{
			"role": "assistant", "modelID": "minimax-m3", "providerID": "opencode-go",
			"tokens": map[string]any{"input": 50, "cache": map[string]any{"read": 450, "write": 0}},
		}),
		mustJSON(map[string]any{
			"role":   "assistant",
			"tokens": map[string]any{"input": 100, "cache": map[string]any{"read": 800, "write": 100}},
		}),
	}
	got := UsageFromLatestMessageJSONs(rows)
	if got == nil || got.ContextTokens != 500 {
		t.Fatalf("latest occupancy %+v", got)
	}
	if got.Cache == nil || got.Cache.FreshInputTokens != 50 || got.Cache.ReadTokens != 450 || got.Cache.CreationTokens != 0 {
		t.Fatalf("latest cache %+v", got.Cache)
	}
	if got.SessionCache == nil || got.SessionCache.FreshInputTokens != 150 || got.SessionCache.ReadTokens != 1250 || got.SessionCache.CreationTokens != 100 {
		t.Fatalf("session cache %+v", got.SessionCache)
	}
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}
