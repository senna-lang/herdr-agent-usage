/**
 * Tests for periodic session-cache fan-out onto sidebar $cache tokens.
 */
package update

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/herdrcli"
	"github.com/senna-lang/herdr-agent-usage/internal/limits"
	"github.com/senna-lang/herdr-agent-usage/internal/provider"
)

func TestPublishOpenPaneCaches_ClearsAmbiguousWorkingPane(t *testing.T) {
	const missingSession = "22222222-3333-4444-8555-666666666666"
	for _, tc := range []struct {
		name, listedSession, liveSession string
		wantClear                        bool
	}{
		{"duplicate", duplicateClaudeSession, duplicateClaudeSession, true},
		{"missing", missingSession, missingSession, false},
		{"rebound", duplicateClaudeSession, missingSession, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := useDuplicateClaudeSession(t, `[]`)
			pane := fmt.Sprintf(`{"result":{"pane":{"agent":"claude","agent_status":"working",
				"agent_session":{"kind":"id","value":%q},
				"tokens":{"cache":"cache hit 75.0%%","cache_mid":"cache hit 75.0%%",
				"limit":"home-account","context":"⛁ 25%% (50k)"}}}}`, tc.liveSession)
			log := useQuotaHerdr(t, root, sidebarClaudePaneList(tc.listedSession), pane)
			if err := os.WriteFile(log, nil, 0o600); err != nil {
				t.Fatal(err)
			}

			PublishOpenPaneCaches(time.Unix(1_700_000_000, 0))

			metadata := quotaMetadata(t, log)
			for _, name := range []string{"cache", "cache_mid"} {
				cleared := strings.Contains(metadata, " --clear-token "+name+"\n")
				replaced := strings.Contains(metadata, " --token "+name+"=")
				if cleared != tc.wantClear || replaced {
					t.Errorf("cache-only refresh cleared %s=%t, replaced=%t, want cleared=%t and no replacement; writes: %q",
						name, cleared, replaced, tc.wantClear, metadata)
				}
			}
			for _, name := range []string{"limit", "context"} {
				if strings.Contains(metadata, " --clear-token "+name+"\n") || strings.Contains(metadata, " --token "+name+"=") {
					t.Errorf("cache-only refresh touched %s: %q", name, metadata)
				}
			}
		})
	}
}

func TestPublishOpenPaneCachesWith_LeavesReboundCacheAfterAmbiguityLookup(t *testing.T) {
	const reboundSession = "33333333-4444-4555-8666-777777777777"
	live := sidebarClaudePaneInfo(duplicateClaudeSession, map[string]string{"cache_mid": "cache hit 75.0%"})
	listed := paneSnapshot("p1", live)
	rebound := sidebarClaudePaneInfo(reboundSession, map[string]string{"cache_high": "cache hit 87.0%"})
	writer := metadataTokenWriter{
		set: func(_, _, name, value string) bool {
			t.Errorf("old session lookup wrote %s=%q on the rebound pane", name, value)
			return true
		},
		clear: func(_, _, name string) bool {
			t.Errorf("old session lookup cleared %s on the rebound pane", name)
			return true
		},
	}

	publishOpenPaneCachesWith(
		writer,
		func() ([]limits.OpenPaneSnapshot, bool) { return []limits.OpenPaneSnapshot{listed}, true },
		func(string) herdrcli.PaneInfo { return live },
		func(limits.OpenPaneSnapshot) (string, provider.PaneProfileMatch) {
			live = rebound
			return "", provider.PaneProfileAmbiguous
		},
		func(string, herdrcli.PaneInfo, string) *core.ContextUsage { return nil },
		time.Unix(0, 0),
	)

	if live.AgentSession.Value != reboundSession {
		t.Fatal("test did not exercise rebinding during ambiguity lookup")
	}
}

func TestPublishOpenPaneCachesWith_WritesCacheOnly(t *testing.T) {
	agent := "claude"
	status := "idle"
	expires := int64(1_700_000_300)
	pane := herdrcli.PaneInfo{
		Agent:       &agent,
		AgentStatus: &status,
		Tokens: map[string]string{
			"limit":   "5h 72%",
			"context": "⛁ 13% (130k)",
		},
	}
	written := map[string]string{}
	writer := metadataTokenWriter{
		set: func(_, _, name, value string) bool {
			written[name] = value
			return true
		},
		clear: func(_, _, name string) bool {
			written[name] = ""
			return true
		},
	}

	publishOpenPaneCachesWith(
		writer,
		func() ([]limits.OpenPaneSnapshot, bool) {
			return []limits.OpenPaneSnapshot{{PaneID: "p1", Agent: agent}}, true
		},
		func(string) herdrcli.PaneInfo { return pane },
		func(limits.OpenPaneSnapshot) (string, provider.PaneProfileMatch) {
			return "claude", provider.PaneProfileResolved
		},
		func(string, herdrcli.PaneInfo, string) *core.ContextUsage {
			return &core.ContextUsage{Cache: &core.CacheUsage{HitPercent: 80, ExpiresAtUnix: &expires}}
		},
		time.Unix(1_700_000_000, 0),
	)

	if got := written["cache_high"]; got != "cache hit 80.0% · ttl≈5m" {
		t.Fatalf("cache_high=%q", got)
	}
	if written["cache_mid"] != "" || written["cache_low"] != "" {
		t.Fatalf("inactive bands: %v", written)
	}
	if written["cache"] != "" {
		t.Fatalf("unstyled $cache must clear: %v", written)
	}
	if _, ok := written["limit"]; ok {
		t.Fatalf("cache publisher changed $limit: %v", written)
	}
	if _, ok := written["context"]; ok {
		t.Fatalf("cache publisher changed $context: %v", written)
	}
}

func TestPublishOpenPaneCachesWith_ClearsUnresolvedSettledCache(t *testing.T) {
	agent := "claude"
	status := "idle"
	pane := herdrcli.PaneInfo{
		Agent:       &agent,
		AgentStatus: &status,
		Tokens:      map[string]string{"cache": "cache hit 99.6% · ttl≈5m"},
	}
	cleared := false
	writer := metadataTokenWriter{
		set:   func(_, _, _, _ string) bool { return true },
		clear: func(_, _, name string) bool { cleared = name == "cache"; return true },
	}

	publishOpenPaneCachesWith(
		writer,
		func() ([]limits.OpenPaneSnapshot, bool) {
			return []limits.OpenPaneSnapshot{{PaneID: "p1", Agent: agent}}, true
		},
		func(string) herdrcli.PaneInfo { return pane },
		func(limits.OpenPaneSnapshot) (string, provider.PaneProfileMatch) {
			return "", provider.PaneProfileMissing
		},
		func(string, herdrcli.PaneInfo, string) *core.ContextUsage {
			t.Fatal("unresolved pane must not resolve usage")
			return nil
		},
		time.Unix(0, 0),
	)
	if !cleared {
		t.Fatal("unresolved settled pane must clear stale $cache")
	}
}

func TestPublishOpenPaneCachesWith_RetainsWorkingCacheWithoutUsage(t *testing.T) {
	agent := "claude"
	status := "working"
	pane := herdrcli.PaneInfo{
		Agent:       &agent,
		AgentStatus: &status,
		Tokens:      map[string]string{"cache": "cache hit 99.6% · ttl≈5m"},
	}
	wrote := false
	writer := metadataTokenWriter{
		set:   func(_, _, _, _ string) bool { wrote = true; return true },
		clear: func(_, _, _ string) bool { wrote = true; return true },
	}

	publishOpenPaneCachesWith(
		writer,
		func() ([]limits.OpenPaneSnapshot, bool) {
			return []limits.OpenPaneSnapshot{{PaneID: "p1", Agent: agent}}, true
		},
		func(string) herdrcli.PaneInfo { return pane },
		func(limits.OpenPaneSnapshot) (string, provider.PaneProfileMatch) {
			return "claude", provider.PaneProfileResolved
		},
		func(string, herdrcli.PaneInfo, string) *core.ContextUsage { return nil },
		time.Unix(0, 0),
	)
	if wrote {
		t.Fatal("working pane must retain its last-known-good $cache")
	}
}

func TestPublishOpenPaneCachesWith_ClearsInvalidatedWorkingCacheLow(t *testing.T) {
	agent := "claude"
	status := "working"
	pane := herdrcli.PaneInfo{
		Agent:       &agent,
		AgentStatus: &status,
		Tokens:      map[string]string{"cache_low": "cache hit 99.6% · ttl≈5m"},
	}
	var cleared []string
	setCalled := false
	writer := metadataTokenWriter{
		set: func(_, _, _, _ string) bool { setCalled = true; return true },
		clear: func(_, _, key string) bool {
			cleared = append(cleared, key)
			return true
		},
	}

	publishOpenPaneCachesWith(
		writer,
		func() ([]limits.OpenPaneSnapshot, bool) {
			return []limits.OpenPaneSnapshot{{PaneID: "p1", Agent: agent}}, true
		},
		func(string) herdrcli.PaneInfo { return pane },
		func(limits.OpenPaneSnapshot) (string, provider.PaneProfileMatch) {
			return agent, provider.PaneProfileResolved
		},
		func(string, herdrcli.PaneInfo, string) *core.ContextUsage {
			return &core.ContextUsage{ContextInvalidated: true}
		},
		time.Unix(0, 0),
	)
	if setCalled {
		t.Fatal("invalidated context must not set cache tokens")
	}
	if len(cleared) != 1 || cleared[0] != "cache_low" {
		t.Fatalf("invalidated context must clear cache_low only, got %v", cleared)
	}
}

func TestPublishOpenPaneCachesWith_UsesSessionHitRate(t *testing.T) {
	agent := "omp"
	status := "idle"
	expires := int64(1_700_000_300)
	pane := herdrcli.PaneInfo{Agent: &agent, AgentStatus: &status, Tokens: map[string]string{}}
	written := map[string]string{}
	writer := metadataTokenWriter{
		set: func(_, _, name, value string) bool {
			written[name] = value
			return true
		},
		clear: func(_, _, name string) bool {
			written[name] = ""
			return true
		},
	}
	publishOpenPaneCachesWith(
		writer,
		func() ([]limits.OpenPaneSnapshot, bool) {
			return []limits.OpenPaneSnapshot{{PaneID: "p1", Agent: agent}}, true
		},
		func(string) herdrcli.PaneInfo { return pane },
		func(limits.OpenPaneSnapshot) (string, provider.PaneProfileMatch) {
			return "omp", provider.PaneProfileResolved
		},
		func(string, herdrcli.PaneInfo, string) *core.ContextUsage {
			return &core.ContextUsage{
				Cache:        &core.CacheUsage{HitPercent: 0, ExpiresAtUnix: &expires},
				SessionCache: &core.CacheUsage{HitPercent: 43.1},
			}
		},
		time.Unix(1_700_000_000, 0),
	)
	if got := written["cache_low"]; got != "cache hit 43.1% · ttl≈5m" {
		t.Fatalf("cache_low=%q", got)
	}
	if written["cache_high"] != "" || written["cache_mid"] != "" {
		t.Fatalf("inactive bands: %v", written)
	}
}

func TestClearOpenPaneCacheTokensWith_ClearsWorkingPaneCache(t *testing.T) {
	agent := "claude"
	status := "working"
	pane := herdrcli.PaneInfo{
		Agent:       &agent,
		AgentStatus: &status,
		Tokens: map[string]string{
			"cache_high": "cache hit 99.6%",
			"cache_low":  "cache hit 43.1%",
		},
	}
	cleared := map[string]bool{}
	writer := metadataTokenWriter{
		set: func(_, _, _, _ string) bool { return true },
		clear: func(_, _, name string) bool {
			cleared[name] = true
			return true
		},
	}

	clearOpenPaneCacheTokensWith(
		writer,
		func() ([]limits.OpenPaneSnapshot, bool) {
			return []limits.OpenPaneSnapshot{{PaneID: "p1", Agent: agent}}, true
		},
		func(string) herdrcli.PaneInfo { return pane },
	)

	for _, name := range []string{"cache_high", "cache_low"} {
		if !cleared[name] {
			t.Fatalf("did not clear %s: %v", name, cleared)
		}
	}
}
