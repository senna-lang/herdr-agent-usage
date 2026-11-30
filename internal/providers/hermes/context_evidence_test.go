package hermes

import (
	"os"
	"path/filepath"
	"testing"
)

// A session row carries usage evidence only when some counted token, a
// recorded backend, or a window is present; an empty row is not observable.
// Each partial row below isolates one evidence channel.
func TestContextEvidenceSeparatesEmptyFromPartialRows(t *testing.T) {
	home := t.TempDir()
	db := openFixture(t, home)
	_, err := db.Exec(`INSERT INTO sessions (id) VALUES ('empty');
INSERT INTO sessions (id, output_tokens) VALUES ('output', 17);
INSERT INTO sessions (id, billing_provider) VALUES ('backend', 'llm-rosetta');
INSERT INTO sessions (id, model_config) VALUES ('window', '{"context_length":12345}');`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	if got := ResolveUsageIn(home, "empty"); got != nil {
		t.Fatalf("evidence-free row=%#v, want nil", got)
	}

	got := ResolveUsageIn(home, "output")
	if got == nil || got.Billing == nil {
		t.Fatalf("output-only usage=%#v", got)
	}
	if !got.ContextUnavailable || got.Billing.Tokens != 17 {
		t.Fatalf("output-only usage=%#v, want unavailable context and 17 billing tokens", got)
	}

	got = ResolveUsageIn(home, "backend")
	if got == nil || got.Billing == nil {
		t.Fatalf("backend-only usage=%#v", got)
	}
	if !got.ContextUnavailable || got.Billing.Backend != "llm-rosetta" {
		t.Fatalf("backend-only usage=%#v, want unavailable context and llm-rosetta backend", got)
	}

	got = ResolveUsageIn(home, "window")
	if got == nil || got.WindowTokens == nil {
		t.Fatalf("window-only usage=%#v", got)
	}
	if !got.ContextUnavailable || *got.WindowTokens != 12345 {
		t.Fatalf("window-only usage=%#v, want unavailable context and window 12345", got)
	}
}

// The context_length_cache keys are "<model>@<base url>". A provider-prefixed
// model also falls back to its bare name, and the gateway runtime base URL
// overrides the billing base URL. A leading slash is not a provider prefix.
func TestContextWindowCacheKeysUseGatewayHostAndProviderPrefix(t *testing.T) {
	home := t.TempDir()
	db := openFixture(t, home)
	_, err := db.Exec(`INSERT INTO sessions (id, model, model_config, input_tokens, billing_base_url) VALUES
('gateway', 'vendor/model-y', '{"context_length":0,"gateway_runtime":{"context_length":0,"base_url":"https://cache.example.test/v1/"}}', 100, 'https://billing.example.test/v1'),
('leading', '/model-z', '{}', 100, 'https://cache.example.test/v1')`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	cache := "context_lengths:\n" +
		"  vendor/model-y@https://cache.example.test/v1: 64000\n" +
		"  model-y@https://cache.example.test/v1: 0\n" +
		"  model-z@https://cache.example.test/v1: 32000\n"
	if err := os.WriteFile(filepath.Join(home, "context_length_cache.yaml"), []byte(cache), 0600); err != nil {
		t.Fatal(err)
	}

	got := ResolveUsageIn(home, "gateway")
	if got == nil || got.WindowTokens == nil {
		t.Fatalf("gateway usage=%#v, want a resolved window", got)
	}
	if *got.WindowTokens != 64000 {
		t.Fatalf("gateway window=%d, want full-key 64000", *got.WindowTokens)
	}

	got = ResolveUsageIn(home, "leading")
	if got == nil || got.Billing == nil {
		t.Fatalf("leading-slash usage=%#v; lifetime tokens must keep the row observable", got)
	}
	if got.Billing.Tokens != 100 {
		t.Fatalf("leading-slash billing tokens=%d, want 100", got.Billing.Tokens)
	}
	if got.WindowTokens != nil {
		t.Fatalf("leading-slash window=%d, want nil", *got.WindowTokens)
	}
}
