package kimi

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/provider"
)

func fixture(t *testing.T, wire string) (string, string) {
	t.Helper()
	home := t.TempDir()
	id := "session_example"
	dir := filepath.Join(home, "sessions", "wd_project_123", id)
	if err := os.MkdirAll(filepath.Join(dir, "agents", "main"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "agents", "main", "wire.jsonl"), []byte(wire), 0600); err != nil {
		t.Fatal(err)
	}
	entry := `{"sessionId":"` + id + `","sessionDir":"` + dir + `","workDir":"/work/project"}` + "\n"
	if err := os.WriteFile(filepath.Join(home, "session_index.jsonl"), []byte(entry), 0600); err != nil {
		t.Fatal(err)
	}
	return home, id
}

func TestResolveUsageIn_LatestTurnMeasurement(t *testing.T) {
	home, id := fixture(t, `{"type":"usage.record","agentId":"main","usageScope":"turn","usage":{"inputOther":5,"inputCacheRead":2,"inputCacheCreation":1}}`+"\n"+
		`{"type":"usage.record","agentId":"agent-0","usageScope":"turn","usage":{"inputOther":99,"inputCacheRead":0,"inputCacheCreation":0}}`+"\n"+
		`{"type":"usage.record","agentId":"main","usageScope":"session","usage":{"inputOther":88,"inputCacheRead":0,"inputCacheCreation":0}}`+"\n"+
		`{"type":"usage.record","agentId":"main","usageScope":"turn","usage":{"inputOther":10,"inputCacheRead":20,"inputCacheCreation":3}}`+"\n")
	cwd := "/work/project"
	got := ResolveUsageIn(home, id, &cwd)
	if got == nil || got.ContextTokens != 33 || got.WindowTokens != nil || got.Cache == nil || got.Cache.ReadTokens != 20 {
		t.Fatalf("usage = %+v", got)
	}
	other := "/work/other"
	if got := ResolveUsageIn(home, id, &other); got != nil {
		t.Fatalf("wrong cwd resolved: %+v", got)
	}
}

func TestResolveUsageIn_UnknownOrInvalidMeasurements(t *testing.T) {
	for _, wire := range []string{
		`{"type":"usage.record","agentId":"main","usageScope":"turn","usage":{"inputOther":10,"inputCacheCreation":0}}`,
		`{"type":"usage.record","agentId":"main","usageScope":"turn","usage":{"inputOther":-1,"inputCacheRead":0,"inputCacheCreation":0}}`,
		`{"type":"usage.record","agentId":"main","usageScope":"session","usage":{"inputOther":10,"inputCacheRead":0,"inputCacheCreation":0}}`,
	} {
		home, id := fixture(t, wire+"\n")
		if got := ResolveUsageIn(home, id, nil); got != nil {
			t.Fatalf("invalid measurement resolved: %+v", got)
		}
	}
}

func TestResolveUsageIn_ClearAndCompactionInvalidateOldTurn(t *testing.T) {
	for _, event := range []string{"context.clear", "context.apply_compaction"} {
		home, id := fixture(t, `{"type":"usage.record","agentId":"main","usageScope":"turn","usage":{"inputOther":10,"inputCacheRead":2,"inputCacheCreation":0}}`+"\n"+
			`{"type":"`+event+`","agentId":"main"}`+"\n")
		if got := ResolveUsageIn(home, id, nil); got != nil {
			t.Fatalf("%s left stale usage: %+v", event, got)
		}
	}
}

func TestResolveUsageIn_MainAgentUndoSwitchHidesRetractedTurn(t *testing.T) {
	const prior = `{"type":"usage.record","agentId":"main","usageScope":"turn","usage":{"inputOther":42,"inputCacheRead":0,"inputCacheCreation":0}}`
	const retracted = `{"type":"usage.record","agentId":"main","usageScope":"turn","usage":{"inputOther":90000,"inputCacheRead":0,"inputCacheCreation":0}}`
	const switched = `{"type":"agent.switched","agentId":"main","branch":"b1","reason":"undo","base":{"branch":"main","line":1},"turns":1,"legacyUndoLine":4,"time":3}`
	const undo = `{"type":"context.undo","agentId":"main","count":1,"time":3}`
	const undone = `{"type":"context.undone","agentId":"main","turns":1,"time":3}`
	triple := prior + "\n" + retracted + "\n" + switched + "\n" + undo + "\n" + undone + "\n"

	home, id := fixture(t, triple)
	if got := ResolveUsageIn(home, id, nil); got != nil {
		t.Fatalf("undone turn shown: %+v", got)
	}

	home, id = fixture(t, triple+`{"type":"usage.record","agentId":"main","usageScope":"turn","usage":{"inputOther":7,"inputCacheRead":1,"inputCacheCreation":0}}`+"\n")
	if got := ResolveUsageIn(home, id, nil); got == nil || got.ContextTokens != 8 {
		t.Fatalf("usage after undo = %+v", got)
	}

	for _, event := range []string{"agent.switched", "context.undo", "context.undone"} {
		home, id = fixture(t, prior+"\n"+retracted+"\n"+`{"type":"`+event+`","agentId":"main"}`+"\n")
		if got := ResolveUsageIn(home, id, nil); got != nil {
			t.Fatalf("%s left retracted usage: %+v", event, got)
		}
		home, id = fixture(t, prior+"\n"+`{"type":"`+event+`","agentId":"agent-0"}`+"\n")
		if got := ResolveUsageIn(home, id, nil); got == nil || got.ContextTokens != 42 {
			t.Fatalf("subagent %s hid main usage: %+v", event, got)
		}
	}
}

func TestResolveUsageIn_RejectsIndexEscape(t *testing.T) {
	home, id := fixture(t, `{"type":"usage.record","agentId":"main","usageScope":"turn","usage":{"inputOther":10,"inputCacheRead":0,"inputCacheCreation":0}}`+"\n")
	bad := `{"sessionId":"` + id + `","sessionDir":"/tmp/elsewhere/` + id + `","workDir":"/work/project"}` + "\n"
	if err := os.WriteFile(filepath.Join(home, "session_index.jsonl"), []byte(bad), 0600); err != nil {
		t.Fatal(err)
	}
	if got := ResolveUsageIn(home, id, nil); got != nil {
		t.Fatalf("escaped index resolved: %+v", got)
	}
}

func TestResolveUsageIn_RejectsWireSymlink(t *testing.T) {
	home, id := fixture(t, `{"type":"usage.record","agentId":"main","usageScope":"turn","usage":{"inputOther":10,"inputCacheRead":0,"inputCacheCreation":0}}`+"\n")
	path := filepath.Join(home, "sessions", "wd_project_123", id, "agents", "main", "wire.jsonl")
	outside := filepath.Join(t.TempDir(), "other.jsonl")
	if err := os.WriteFile(outside, []byte(`{"type":"usage.record","agentId":"main","usageScope":"turn","usage":{"inputOther":99,"inputCacheRead":0,"inputCacheCreation":0}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if got := ResolveUsageIn(home, id, nil); got != nil {
		t.Fatalf("symlink resolved: %+v", got)
	}
}

func TestProviderRequiresSessionID(t *testing.T) {
	if Provider.AgentID() != "kimi" {
		t.Fatal("wrong agent id")
	}
	for _, input := range []provider.UsageResolveInput{{}, {Session: &provider.AgentSession{Kind: "path", Value: "/work/session"}}} {
		if got := Provider.ResolveUsage(input); got != nil {
			t.Fatalf("unexpected usage: %+v", got)
		}
	}
}

func TestProviderResolvesSessionInConfiguredHome(t *testing.T) {
	home, id := fixture(t, `{"type":"usage.record","agentId":"main","usageScope":"turn","usage":{"inputOther":7,"inputCacheRead":3,"inputCacheCreation":0}}`+"\n")
	t.Setenv("KIMI_CODE_HOME", home)
	if got := Provider.ResolveUsage(provider.UsageResolveInput{Session: &provider.AgentSession{Kind: "id", Value: id}}); got == nil || got.ContextTokens != 10 {
		t.Fatalf("provider usage = %+v", got)
	}
}
