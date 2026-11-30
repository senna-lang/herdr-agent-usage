package omp

import "testing"

func TestExtractLatestUsageFromLines(t *testing.T) {
	lines := []string{
		`{"type":"message","message":{"role":"user","content":[]}}`,
		`{"type":"message","message":{"role":"assistant","provider":"deepseek","model":"deepseek-v4-pro","usage":{"totalTokens":100,"cost":{"total":0.01}},"contextSnapshot":{"promptTokens":250}}}`,
		`{"type":"message","message":{"role":"assistant","provider":"deepseek","model":"deepseek-v4-pro","usage":{"totalTokens":200,"cost":{"total":0.02}},"contextSnapshot":{"promptTokens":400}}}`,
	}
	got := ExtractLatestUsageFromLines(lines)
	if got == nil {
		t.Fatal("expected usage")
	}
	if got.ContextTokens != 400 || got.TotalTokens != 200 || got.Provider != "deepseek" {
		t.Fatalf("got %#v", got)
	}
}

func TestSumUsageFromLines(t *testing.T) {
	lines := []string{
		`{"type":"message","message":{"role":"assistant","timestamp":100,"usage":{"totalTokens":10,"cost":{"total":0.1}}}}`,
		`{"type":"message","message":{"role":"assistant","timestamp":200,"usage":{"totalTokens":20,"cost":{"total":0.2}}}}`,
		`{"type":"message","message":{"role":"assistant","timestamp":300,"usage":{"totalTokens":40,"cost":{"total":0.4}}}}`,
	}
	tokens, cost := SumUsageFromLines(lines, 0, 0)
	if tokens != 70 || cost < 0.699 || cost > 0.701 {
		t.Fatalf("all: tokens=%v cost=%v", tokens, cost)
	}
	tokens, cost = SumUsageFromLines(lines, 150, 250)
	if tokens != 20 || cost < 0.199 || cost > 0.201 {
		t.Fatalf("window: tokens=%v cost=%v", tokens, cost)
	}
}

func TestSumUsageForProviderFromLines_FiltersBackend(t *testing.T) {
	lines := []string{
		`{"type":"message","message":{"role":"assistant","provider":"deepseek","timestamp":100,"usage":{"totalTokens":10,"cost":{"total":0.1}}}}`,
		`{"type":"message","message":{"role":"assistant","provider":"openai","timestamp":200,"usage":{"totalTokens":20,"cost":{"total":0.2}}}}`,
		`{"type":"message","message":{"role":"assistant","provider":"deepseek","timestamp":300,"usage":{"totalTokens":40,"cost":{"total":0.4}}}}`,
	}
	tokens, cost := SumUsageForProviderFromLines(lines, "deepseek", 0, 0)
	if tokens != 50 || cost < 0.499 || cost > 0.501 {
		t.Fatalf("deepseek: tokens=%v cost=%v", tokens, cost)
	}
	tokens, cost = SumUsageForProviderFromLines(lines, "openai", 0, 0)
	if tokens != 20 || cost < 0.199 || cost > 0.201 {
		t.Fatalf("openai: tokens=%v cost=%v", tokens, cost)
	}
}

func TestExtractLatestBackendFromLines(t *testing.T) {
	lines := []string{
		`{"type":"message","message":{"role":"assistant","provider":"deepseek","model":"x","usage":{"totalTokens":1},"contextSnapshot":{"promptTokens":1},"stopReason":"stop"}}`,
		`{"type":"message","message":{"role":"assistant","provider":"openai","model":"y","usage":{"totalTokens":1},"contextSnapshot":{"promptTokens":1},"stopReason":"stop"}}`,
	}
	if got := ExtractLatestBackendFromLines(lines); got != "openai" {
		t.Fatalf("got %q", got)
	}
}

func TestExtractLatestBackendSkipsFailedAssistant(t *testing.T) {
	lines := []string{
		`{"type":"message","message":{"role":"assistant","provider":"good-prov","model":"good","usage":{"totalTokens":100},"stopReason":"stop"}}`,
		`{"type":"message","message":{"role":"assistant","provider":"bad-prov","model":"failed","usage":{"totalTokens":999},"stopReason":"error"}}`,
	}
	if got := ExtractLatestBackendFromLines(lines); got != "good-prov" {
		t.Fatalf("got %q", got)
	}
}

func TestExtractLatestBackendFollowsActiveBranch(t *testing.T) {
	lines := []string{
		`{"type":"message","id":"root","parentId":null,"message":{"role":"assistant","provider":"root-prov","model":"root-model","usage":{"totalTokens":100},"stopReason":"stop"}}`,
		`{"type":"message","id":"old","parentId":"root","message":{"role":"assistant","provider":"abandoned-prov","model":"abandoned-model","usage":{"totalTokens":999},"stopReason":"stop"}}`,
		`{"type":"message","id":"new-user","parentId":"root","message":{"role":"user","content":"new branch"}}`,
	}
	if got := ExtractLatestBackendFromLines(lines); got != "root-prov" {
		t.Fatalf("got %q", got)
	}
}

func TestExtractLatestBackendContinuesPastCompaction(t *testing.T) {
	// Occupancy is unknown after compaction, but billing still needs the backend.
	lines := []string{
		`{"type":"message","id":"a1","parentId":null,"message":{"role":"assistant","provider":"anthropic","model":"pre","usage":{"totalTokens":90000},"stopReason":"stop"}}`,
		`{"type":"compaction","id":"cmp1","parentId":"a1","tokensBefore":90000,"summary":"summary"}`,
	}
	if got := ExtractLatestBackendFromLines(lines); got != "anthropic" {
		t.Fatalf("got %q", got)
	}
	if usage := ExtractLatestUsageFromLines(lines); usage != nil {
		t.Fatalf("usage after compaction want nil, got %#v", usage)
	}
}

func TestSumUsageIncludesFailedAndAbandonedBranches(t *testing.T) {
	// Burn totals stay file-order aggregates: tree tips and failed rows still spent tokens.
	lines := []string{
		`{"type":"message","id":"root","parentId":null,"message":{"role":"assistant","provider":"anthropic","model":"root","timestamp":1,"usage":{"totalTokens":100},"stopReason":"stop"}}`,
		`{"type":"message","id":"old","parentId":"root","message":{"role":"assistant","provider":"anthropic","model":"abandoned","timestamp":2,"usage":{"totalTokens":900},"stopReason":"stop"}}`,
		`{"type":"message","id":"user","parentId":"root","message":{"role":"user","timestamp":3}}`,
		`{"type":"message","id":"err","parentId":"user","message":{"role":"assistant","provider":"anthropic","model":"bad","timestamp":4,"usage":{"totalTokens":50},"stopReason":"error"}}`,
	}
	tokens, _ := SumUsageFromLines(lines, 0, 0)
	if tokens != 1050 {
		t.Fatalf("burn tokens=%v want 1050", tokens)
	}
	if got := ExtractLatestUsageFromLines(lines); got == nil || got.ContextTokens != 100 {
		t.Fatalf("latest occupancy %#v", got)
	}
	if got := ExtractLatestBackendFromLines(lines); got != "anthropic" {
		// error tip skipped; user has no provider; root on active branch
		t.Fatalf("backend=%q", got)
	}
}

func TestExtractLatestUsageFromStockPi(t *testing.T) {
	lines := []string{
		`{"type":"message","message":{"role":"assistant","provider":"openai-codex","model":"gpt-5.6-sol","usage":{"input":100,"output":20,"cacheRead":400,"cacheWrite":0,"totalTokens":520},"stopReason":"stop"}}`,
	}
	got := ExtractLatestUsageFromLines(lines)
	if got == nil || got.ContextTokens != 520 || got.TotalTokens != 520 || got.Model != "gpt-5.6-sol" {
		t.Fatalf("got %#v", got)
	}
}

func TestExtractLatestUsageFallsBackToUsageComponents(t *testing.T) {
	lines := []string{
		`{"type":"message","message":{"role":"assistant","provider":"anthropic","model":"claude-sonnet-5","usage":{"input":100,"output":20,"cacheRead":400,"cacheWrite":10},"stopReason":"stop"}}`,
	}
	got := ExtractLatestUsageFromLines(lines)
	if got == nil || got.ContextTokens != 530 || got.TotalTokens != 530 {
		t.Fatalf("got %#v", got)
	}
}

func TestExtractLatestUsageSkipsFailedAssistant(t *testing.T) {
	lines := []string{
		`{"type":"message","message":{"role":"assistant","provider":"anthropic","model":"good","usage":{"totalTokens":100},"stopReason":"stop"}}`,
		`{"type":"message","message":{"role":"assistant","provider":"anthropic","model":"failed","usage":{"totalTokens":999},"stopReason":"error"}}`,
	}
	got := ExtractLatestUsageFromLines(lines)
	if got == nil || got.ContextTokens != 100 || got.Model != "good" {
		t.Fatalf("got %#v", got)
	}
}

func TestExtractLatestUsageUnknownImmediatelyAfterCompaction(t *testing.T) {
	lines := []string{
		`{"type":"message","id":"a1","parentId":null,"message":{"role":"assistant","usage":{"totalTokens":90000},"stopReason":"stop"}}`,
		`{"type":"compaction","id":"cmp1","parentId":"a1","tokensBefore":90000,"summary":"summary"}`,
	}
	if got := ExtractLatestUsageFromLines(lines); got != nil {
		t.Fatalf("got %#v", got)
	}

	lines = append(lines, `{"type":"message","id":"a2","parentId":"cmp1","message":{"role":"assistant","usage":{"totalTokens":22000},"stopReason":"stop"}}`)
	got := ExtractLatestUsageFromLines(lines)
	if got == nil || got.ContextTokens != 22000 {
		t.Fatalf("post-compaction got %#v", got)
	}
}

func TestExtractLatestUsageFollowsActiveBranch(t *testing.T) {
	lines := []string{
		`{"type":"message","id":"root","parentId":null,"message":{"role":"assistant","model":"root-model","usage":{"totalTokens":100},"stopReason":"stop"}}`,
		`{"type":"message","id":"old","parentId":"root","message":{"role":"assistant","model":"abandoned-model","usage":{"totalTokens":999},"stopReason":"stop"}}`,
		`{"type":"message","id":"new-user","parentId":"root","message":{"role":"user","content":"new branch"}}`,
	}
	got := ExtractLatestUsageFromLines(lines)
	if got == nil || got.ContextTokens != 100 || got.Model != "root-model" {
		t.Fatalf("got %#v", got)
	}
}

func TestExtractLatestUsageFromLines_SessionCacheAndExplicitAnthropicTTL(t *testing.T) {
	lines := []string{
		`{"type":"message","id":"w","parentId":null,"message":{"role":"assistant","provider":"anthropic","model":"claude-sonnet-5","timestamp":1700000000000,"usage":{"totalTokens":100,"cacheRead":0,"cacheWrite":100,"cacheWrite1h":100},"stopReason":"stop","contextSnapshot":{"promptTokens":100}}}`,
		`{"type":"message","id":"r","parentId":"w","message":{"role":"assistant","provider":"anthropic","model":"claude-sonnet-5","timestamp":1700000060000,"usage":{"totalTokens":100,"cacheRead":100,"cacheWrite":0,"cttl":{"ephemeral5m":100}},"stopReason":"stop","contextSnapshot":{"promptTokens":200}}}`,
	}
	got := ExtractLatestUsageFromLines(lines)
	if got == nil || got.ContextTokens != 200 {
		t.Fatalf("occupancy %+v", got)
	}
	if got.Cache == nil || got.Cache.ReadTokens != 100 || got.Cache.CreationTokens != 0 {
		t.Fatalf("latest cache %+v", got.Cache)
	}
	if got.SessionCache == nil || got.SessionCache.ReadTokens != 100 || got.SessionCache.CreationTokens != 100 {
		t.Fatalf("session cache %+v", got.SessionCache)
	}
	if got.Cache.TTLSeconds == nil || *got.Cache.TTLSeconds != 300 {
		t.Fatalf("ttl %+v", got.Cache.TTLSeconds)
	}
	if got.Cache.LastActivityUnix == nil || *got.Cache.LastActivityUnix != 1_700_000_060 {
		t.Fatalf("last activity %+v", got.Cache.LastActivityUnix)
	}
	hourUsage := ExtractLatestUsageFromLines(lines[:1])
	if hourUsage == nil || hourUsage.Cache == nil || hourUsage.Cache.TTLSeconds == nil || *hourUsage.Cache.TTLSeconds != 3600 {
		t.Fatalf("explicit 1h bucket must set a 3600s TTL, got %+v", hourUsage)
	}
}

func TestExtractLatestUsageFromLines_AnthropicCacheWithoutTTLEvidenceHasNoTTL(t *testing.T) {
	lines := []string{
		`{"type":"message","id":"a","parentId":null,"message":{"role":"assistant","provider":"anthropic","model":"claude-sonnet-5","timestamp":1700000000000,"usage":{"totalTokens":100,"cacheRead":80,"cacheWrite":20},"stopReason":"stop","contextSnapshot":{"promptTokens":100}}}`,
	}
	got := ExtractLatestUsageFromLines(lines)
	if got == nil || got.Cache == nil {
		t.Fatalf("cache %+v", got)
	}
	if got.Cache.TTLSeconds != nil {
		t.Fatalf("unqualified Anthropic cache must not infer TTL: %+v", got.Cache)
	}
}

func TestExtractLatestUsageFromLines_CacheHitIncludesFreshInput(t *testing.T) {
	lines := []string{
		`{"type":"message","id":"a","parentId":null,"message":{"role":"assistant","provider":"anthropic","model":"claude-sonnet-5","usage":{"input":100,"cacheRead":800,"cacheWrite":100},"stopReason":"stop","contextSnapshot":{"promptTokens":1000}}}`,
	}
	got := ExtractLatestUsageFromLines(lines)
	if got == nil || got.Cache == nil {
		t.Fatalf("cache %+v", got)
	}
	if got.Cache.FreshInputTokens != 100 || got.Cache.ReadTokens != 800 || got.Cache.CreationTokens != 100 {
		t.Fatalf("counters %+v", got.Cache)
	}
	if got.Cache.HitPercent != 80 {
		t.Fatalf("hit=%v want 80", got.Cache.HitPercent)
	}
}

func TestExtractLatestUsageFromLines_NonAnthropicHasNoTTL(t *testing.T) {
	lines := []string{
		`{"type":"message","id":"a","parentId":null,"message":{"role":"assistant","provider":"openai-codex","model":"model-b","timestamp":1700000000,"usage":{"totalTokens":100,"cacheRead":70,"cacheWrite":0},"stopReason":"stop","contextSnapshot":{"promptTokens":100}}}`,
	}
	got := ExtractLatestUsageFromLines(lines)
	if got == nil || got.Cache == nil || got.Cache.ReadTokens != 70 {
		t.Fatalf("cache %+v", got)
	}
	if got.Cache.TTLSeconds != nil || got.Cache.LastActivityUnix != nil {
		t.Fatalf("non-anthropic must not guess TTL: %+v", got.Cache)
	}
}

func TestExtractLatestUsageFromLines_CompactionResetsCache(t *testing.T) {
	lines := []string{
		`{"type":"message","id":"a1","parentId":null,"message":{"role":"assistant","provider":"anthropic","usage":{"totalTokens":90000,"cacheRead":80000,"cacheWrite":100},"stopReason":"stop"}}`,
		`{"type":"compaction","id":"cmp1","parentId":"a1","tokensBefore":90000,"summary":"summary"}`,
		`{"type":"message","id":"a2","parentId":"cmp1","message":{"role":"assistant","provider":"anthropic","usage":{"totalTokens":22000,"cacheRead":180,"cacheWrite":0},"stopReason":"stop"}}`,
	}
	got := ExtractLatestUsageFromLines(lines)
	if got == nil || got.ContextTokens != 22000 {
		t.Fatalf("occupancy %+v", got)
	}
	if got.Cache == nil || got.Cache.ReadTokens != 180 || got.Cache.CreationTokens != 0 {
		t.Fatalf("post-compact latest cache must not include pre-compact rows: %+v", got.Cache)
	}
	if got.SessionCache == nil || got.SessionCache.ReadTokens != 180 || got.SessionCache.CreationTokens != 0 {
		t.Fatalf("post-compact session cache must not include pre-compact rows: %+v", got.SessionCache)
	}
}
