package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/fsutil"
	"github.com/senna-lang/herdr-agent-usage/internal/limits"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/claude"
)

func TestClaudeObservationOnlyUnmatchedProfile(t *testing.T) {
	root := review141Sandbox(t, true)
	active := filepath.Join(root, "home", ".claude")
	configured := filepath.Join(root, "claude-work")
	writeQuotaFixture(t, filepath.Join(root, "plugin", "config.toml"), fmt.Sprintf(`[notify]
enabled = true

[ui]
providers = []

[[claude.profiles]]
id = "claude-work"
config_dir = %q
`, configured))
	before := review141Snapshot(t, root)
	stdin := `{"session_id":"11111111-2222-4333-8444-555555555555","context_window":{"context_window_size":200000}}`
	got := review141Run(t, root, &stdin, "statusline")
	if got.code != 0 || got.stdout != "" {
		t.Fatalf("unmatched observation-only statusline: exit %d, stdout %q, stderr %q; want exit 0 and empty stdout", got.code, got.stdout, got.stderr)
	}
	if after := review141Snapshot(t, root); after != before {
		t.Fatalf("unmatched observation-only statusline changed the sandbox\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if !strings.Contains(strings.ToLower(got.stderr), "no claude profile matches") ||
		!strings.Contains(got.stderr, "CLAUDE_CONFIG_DIR="+active) || !strings.Contains(got.stderr, configured) {
		t.Errorf("stderr = %q; want a profile mismatch diagnostic naming active directory %s and configured directory %s", got.stderr, active, configured)
	}
}

func TestClaudeObservedContextWindowFromStatusLine(t *testing.T) {
	root := review141Sandbox(t, true)
	personal := filepath.Join(root, "claude-personal")
	work := filepath.Join(root, "claude-work")
	writeQuotaFixture(t, filepath.Join(root, "plugin", "config.toml"), fmt.Sprintf(`[notify]
enabled = true

[ui]
providers = []

[[claude.profiles]]
id = "claude"
config_dir = %q

[[claude.profiles]]
id = "claude-work"
config_dir = %q
`, personal, work))

	const (
		sharedID      = "11111111-2222-4333-8444-555555555555"
		secondID      = "22222222-3333-4444-8555-666666666666"
		legacyID      = "33333333-4444-4555-8666-777777777777"
		bareOpus      = "claude-opus-5"
		standard      = 200_000
		extended      = 1_000_000
		cacheRead     = 10_000
		cacheCreation = 5_000
	)
	type session struct {
		configDir, id, path string
		contextTokens       int
	}
	now := time.Now()
	writeTranscript := func(configDir, id, model string, contextTokens int) session {
		t.Helper()
		path := filepath.Join(configDir, "projects", "repo", id+".jsonl")
		writeQuotaFixture(t, path, fmt.Sprintf(`{"type":"assistant","sessionId":%q,"timestamp":%q,"message":{"model":%q,"usage":{"input_tokens":%d,"cache_read_input_tokens":%d,"cache_creation_input_tokens":%d,"output_tokens":1000}}}`+"\n",
			id, now.UTC().Format(time.RFC3339Nano), model, contextTokens-cacheRead-cacheCreation, cacheRead, cacheCreation))
		return session{configDir: configDir, id: id, path: path, contextTokens: contextTokens}
	}
	first := writeTranscript(personal, sharedID, bareOpus, 50_000)
	duplicate := writeTranscript(work, sharedID, bareOpus, 60_000)
	second := writeTranscript(personal, secondID, bareOpus, 70_000)
	legacy := writeTranscript(work, legacyID, "claude-opus-4-5", 80_000)

	// Quota data would otherwise be eligible to render, cache, and notify.
	rateLimits := fmt.Sprintf(`"rate_limits":{"five_hour":{"used_percentage":95,"resets_at":%d}}`, now.Add(time.Hour).Unix())
	runStatusLine := func(label string, target session, windowField string) {
		t.Helper()
		stdin := fmt.Sprintf(`{"session_id":%q,%s%s}`, target.id, windowField, rateLimits)
		env := append(review141Env(root), "CLAUDE_CONFIG_DIR="+target.configDir)
		got := review141RunEnv(t, env, &stdin, "statusline")
		if got.code != 0 || got.stdout != "" {
			t.Fatalf("%s: deny-all statusline exit %d, stdout %q, stderr %q; want exit 0 and no quota summary", label, got.code, got.stdout, got.stderr)
		}
	}
	observe := func(label string, target session, window int) {
		t.Helper()
		// These counters disagree with the transcript. Only the window size is authoritative here.
		runStatusLine(label, target, fmt.Sprintf(`"context_window":{"context_window_size":%d,"total_input_tokens":7,"total_output_tokens":13,"current_usage":{"input_tokens":3,"cache_read_input_tokens":5,"cache_creation_input_tokens":11,"output_tokens":17}},`, window))
	}
	checkUsage := func(label, resolver string, usage *core.ContextUsage, wantTokens, wantWindow int) {
		t.Helper()
		if usage == nil {
			t.Errorf("%s (%s): no context usage", label, resolver)
			return
		}
		if usage.ContextTokens != wantTokens {
			t.Errorf("%s (%s): context tokens = %d, want %d from transcript", label, resolver, usage.ContextTokens, wantTokens)
		}
		if cache := usage.Cache; cache == nil {
			t.Errorf("%s (%s): no prompt-cache counters", label, resolver)
		} else if cache.ReadTokens != cacheRead || cache.CreationTokens != cacheCreation {
			t.Errorf("%s (%s): cache read/create tokens = %d/%d, want %d/%d from transcript",
				label, resolver, cache.ReadTokens, cache.CreationTokens, cacheRead, cacheCreation)
		}
		if usage.WindowTokens == nil {
			t.Errorf("%s (%s): context window absent, want %d", label, resolver, wantWindow)
		} else if *usage.WindowTokens != wantWindow {
			t.Errorf("%s (%s): context window = %d, want %d", label, resolver, *usage.WindowTokens, wantWindow)
		}
	}
	check := func(label string, target session, window int) {
		t.Helper()
		var tui *core.ContextUsage
		if transcript := claude.ResolveUsageForSessionIn(filepath.Join(target.configDir, "projects"), target.id); transcript != nil {
			usage := claude.ToContextUsage(*transcript)
			tui = &usage
		}
		checkUsage(label, "TUI", tui, target.contextTokens, window)
		checkUsage(label, "Desktop", claude.Provider.ResolveOpenTranscriptUsage([]string{target.path}), target.contextTokens, window)
	}

	check("unobserved bare Opus 5", first, extended)
	observe("200k observation", first, standard)
	check("observed 200k on bare Opus 5", first, standard)
	check("same UUID in the other profile", duplicate, extended)
	check("other session with the same bare model", second, extended)

	observe("1M observation on the same bare model", second, extended)
	check("observed 1M on the same bare model", second, extended)
	check("first session retains 200k", first, standard)

	check("unobserved 200k-table model", legacy, standard)
	observe("1M observation on the 200k-table model", legacy, extended)
	check("observed 1M overrides the 200k table", legacy, extended)
	check("duplicate UUID remains unobserved", duplicate, extended)

	runStatusLine("missing context window", first, "")
	check("missing context window preserves 200k", first, standard)
	observe("invalid zero context window", first, 0)
	check("invalid zero context window preserves 200k", first, standard)

	for _, path := range []string{
		filepath.Join(personal, "herdr-usagebar", "claude-limits-latest.json"),
		filepath.Join(work, "herdr-usagebar", "claude-limits-latest.json"),
		filepath.Join(root, "home", ".claude", "herdr-usagebar", "claude-limits-latest.json"),
		filepath.Join(root, "herdr-called"),
	} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("deny-all statusline: stat %s = %v; want path absent", path, err)
		}
	}
}

func TestClaudeObservedContextWindowContentionDoesNotBlockStatusLine(t *testing.T) {
	root := review141Sandbox(t, true)
	writeQuotaFixture(t, filepath.Join(root, "plugin", "config.toml"), `[notify]
enabled = true
delivery = "herdr"
remaining_thresholds = [50]
`)
	writeQuotaFixture(t, filepath.Join(root, "herdr"), `#!/bin/sh
if [ "$1" = notification ] && [ "$2" = show ]; then
  printf '%s\n' "$*" >> "$USAGEBAR_TEST_HERDR_LOG"
  printf '%s\n' '{"result":{"shown":true}}'
  exit 0
fi
exit 1
`)
	toastLog := filepath.Join(root, "herdr-called")
	resetsAt := time.Now().Add(time.Hour).Unix()
	// Establish 75% remaining in the same window before crossing below 50%.
	seed := fmt.Sprintf(`{"rate_limits":{"five_hour":{"used_percentage":25,"resets_at":%d}}}`, resetsAt)
	if got := review141Run(t, root, &seed, "statusline"); got.code != 0 || got.stdout != "5h:75%\n" || got.stderr != "" {
		t.Fatalf("seed quota window: %+v", got)
	}
	if _, err := os.Stat(toastLog); !os.IsNotExist(err) {
		t.Fatalf("before threshold crossing: stat toast log = %v; want no toast", err)
	}
	stateDir := filepath.Join(root, "home", ".claude", "herdr-usagebar")
	observationPath := filepath.Join(stateDir, "claude-context-windows-projects.json")
	if err := fsutil.MkdirPrivate(stateDir); err != nil {
		t.Fatal(err)
	}
	lock, err := fsutil.OpenPrivateLock(observationPath + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	if err := fsutil.LockExclusive(lock, false); err != nil {
		lock.Close()
		t.Fatal(err)
	}
	stdin := fmt.Sprintf(`{"session_id":"11111111-2222-4333-8444-555555555555","context_window":{"context_window_size":200000},"rate_limits":{"five_hour":{"used_percentage":55,"resets_at":%d}}}`, resetsAt)

	// A blocking implementation is released by the guard so the test can
	// distinguish it from a child that exits (including toast delivery) first.
	completed := make(chan struct{})
	released := make(chan struct{})
	guard := time.NewTimer(5 * time.Second)
	defer guard.Stop()
	var completedBeforeRelease bool
	var releaseErr error
	go func() {
		defer close(released)
		select {
		case <-completed:
			completedBeforeRelease = true
		case <-guard.C:
		}
		releaseErr = lock.Close()
	}()
	got := func() review141Result {
		defer func() {
			close(completed)
			<-released
		}()
		return review141Run(t, root, &stdin, "statusline")
	}()

	if releaseErr != nil {
		t.Fatalf("release observation lock: %v", releaseErr)
	}
	if got.code != 0 || got.stdout != "5h:45%\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q; want normal quota summary", got.code, got.stdout, got.stderr)
	}
	if !strings.Contains(got.stderr, "Claude context window cache write failed") || !strings.Contains(got.stderr, fsutil.ErrLockBusy.Error()) {
		t.Errorf("stderr = %q; want observation lock timeout diagnostic", got.stderr)
	}
	if _, err := os.Stat(observationPath); !os.IsNotExist(err) {
		t.Errorf("after observation lock timeout: stat cache = %v; want no observation file", err)
	}
	written, err := os.ReadFile(filepath.Join(stateDir, "claude-limits-latest.json"))
	if err != nil {
		t.Fatalf("quota cache was not written: %v", err)
	}
	var cache limits.ClaudeLimitsCacheFile
	if err := json.Unmarshal(written, &cache); err != nil {
		t.Fatalf("decode quota cache: %v", err)
	}
	if five := cache.FiveHour; five == nil || five.UsedPercentage != 55 || five.ResetsAt == nil || *five.ResetsAt != resetsAt {
		t.Errorf("quota cache did not preserve the five-hour window: %s", written)
	}
	if !completedBeforeRelease {
		t.Error("statusline did not complete while the observation lock was held; the guard had to release it")
	}
	toast, err := os.ReadFile(toastLog)
	if err != nil || !strings.HasPrefix(string(toast), "notification show Session limit --body 50% remaining") {
		t.Errorf("Claude threshold toast missing from child that ran under contention: log=%q, err=%v", toast, err)
	}
}
