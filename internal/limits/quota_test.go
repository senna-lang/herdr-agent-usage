package limits

import (
	"database/sql"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/providers"
)

func TestBillingProviderFilter_QuotaPolicyLimitsEveryProbe(t *testing.T) {
	panes := []OpenPaneSnapshot{
		{PaneID: "claude", Agent: "claude"},
		{PaneID: "codex", Agent: "codex"},
		{PaneID: "cursor", Agent: "cursor"},
		{PaneID: "omp", Agent: "omp"},
		{PaneID: "pi", Agent: "pi"},
		{PaneID: "grok", Agent: "grok"},
	}
	for _, tc := range []struct {
		name                         string
		families                     map[string]bool
		panesOK                      bool
		want                         map[string]bool
		resolved, accounts, sessions []string
	}{
		{name: "unrestricted", panesOK: true, want: map[string]bool{"dev": true, "work": true, "codex-home": true, "opencode": true, "grok": true},
			resolved: []string{"claude", "codex", "cursor", "omp", "pi", "grok"}, accounts: []string{"dev", "work", "codex-home", "opencode", "grok"}, sessions: []string{"claude", "codex", "omp", "pi"}},
		{name: "deny all", families: map[string]bool{}, panesOK: true, want: map[string]bool{}},
		{name: "only Claude", families: map[string]bool{"claude": true}, panesOK: true, want: map[string]bool{"dev": true, "work": true}, resolved: []string{"claude", "omp", "pi"}, accounts: []string{"dev", "work"}, sessions: []string{"claude"}},
		{name: "pane query failed", families: map[string]bool{"claude": true}, want: map[string]bool{"dev": true, "work": true}, accounts: []string{"dev", "work"}},
		{name: "no reachable routes", families: map[string]bool{"devin": true}, panesOK: true, want: map[string]bool{"devin": true}, accounts: []string{"devin"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.families == nil {
				tc.accounts = append(tc.accounts, singleCollectorProviderIDs...)
				for _, id := range singleCollectorProviderIDs {
					tc.want[id] = true
				}
			}
			var resolved, accounts, sessions []string
			deps := BillingDeps{
				ClaudeProfileIDs: []string{"dev", "work"}, CodexProfileIDs: []string{"codex-home"},
				ResolvePane: func(p OpenPaneSnapshot) (string, string, bool) {
					resolved = append(resolved, p.PaneID)
					id := map[string]string{"claude": "dev", "codex": "codex-home", "omp": "opencode", "pi": "grok"}[p.Agent]
					if id == "" {
						id = p.Agent
					}
					return id, p.Agent, true
				},
				AccountMode: func(id string) BillingMode {
					accounts = append(accounts, id)
					return BillingSubscription
				},
				PaneMode: func(_ string, p OpenPaneSnapshot) BillingMode {
					sessions = append(sessions, p.PaneID)
					return BillingSubscription
				},
			}
			var got map[string]bool
			if tc.families == nil {
				got = BillingProviderFilter(panes, tc.panesOK, deps)
			} else {
				got = make(map[string]bool)
				for target := range quotaProviderFilterWith(panes, tc.panesOK, false, tc.families, deps) {
					got[target.id] = true
				}
			}
			slices.Sort(resolved)
			slices.Sort(accounts)
			slices.Sort(sessions)
			slices.Sort(tc.resolved)
			slices.Sort(tc.accounts)
			slices.Sort(tc.sessions)
			if got == nil || !maps.Equal(got, tc.want) || !slices.Equal(resolved, tc.resolved) || !slices.Equal(accounts, tc.accounts) || !slices.Equal(sessions, tc.sessions) {
				t.Fatalf("rows=%v resolved=%v accounts=%v sessions=%v; want %v %v %v %v", got, resolved, accounts, sessions, tc.want, tc.resolved, tc.accounts, tc.sessions)
			}
		})
	}
}

func TestBillingProviderFilter_QuotaUsesPaneFamilyWhenProfileIDCollides(t *testing.T) {
	// A direct OpenCode profile can use the same ID as another family's
	// canonical collector without becoming a route to that collector.
	panes := []OpenPaneSnapshot{{PaneID: "oc", Agent: "opencode"}, {PaneID: "omp", Agent: "omp"}}
	got := quotaProviderFilterWith(panes, true, false, map[string]bool{"claude": true}, BillingDeps{
		OpenCodeProfileIDs: []string{"claude"},
		ResolvePane:        func(p OpenPaneSnapshot) (string, string, bool) { return "claude", p.Agent, true },
		PaneMode: func(_ string, p OpenPaneSnapshot) BillingMode {
			if p.Agent != "omp" {
				t.Fatalf("disallowed OpenCode profile caused a pane probe: %+v", p)
			}
			return BillingPayAsYouGo
		},
	})
	if len(got) != 0 {
		t.Fatalf("not a subscription: %v", got)
	}
}

func quotaSelection(panes []OpenPaneSnapshot, panesOK bool, families map[string]bool) map[quotaProvider]bool {
	opts := CollectOptions{Families: families}
	opts.FilterQuotaProviders(panes, panesOK, true)
	return opts.quotaProviders
}

func TestQuotaProviderFilter_ActiveFallbackAndRealRoutes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("HERDR_PLUGIN_CONFIG_DIR", t.TempDir())
	transcript := filepath.Join(t.TempDir(), "routed.jsonl")
	if err := os.WriteFile(transcript, []byte(`{"type":"message","message":{"role":"assistant","provider":"opencode-go"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, agent := range []string{"omp", "pi", "kilo"} {
		t.Run(agent, func(t *testing.T) {
			pane := OpenPaneSnapshot{Agent: agent, SessionID: &transcript}
			if agent == "kilo" {
				pane = seedKiloPane(t, "ses_go", "opencode-go", `{}`)
			}
			panes := []OpenPaneSnapshot{pane}
			allow := map[string]bool{"opencode": true}
			want := map[quotaProvider]bool{{"opencode", "opencode"}: true}
			if got := quotaSelection(panes, true, allow); !maps.Equal(got, want) {
				t.Fatalf("allowed route missing: %v", got)
			}
			deny := map[string]bool{"kilo": true}
			if got := quotaSelection(panes, true, deny); len(got) != 0 {
				t.Fatalf("disabled route unexpectedly activated %v", got)
			}
			if got := quotaSelection(panes, false, allow); !maps.Equal(got, want) {
				t.Fatalf("failed pane query must keep allowed accounts: %v", got)
			}
			if got := quotaSelection(nil, true, allow); got == nil || len(got) != 0 {
				t.Fatalf("confirmed no active panes: %v", got)
			}
		})
	}
}

func TestQuotaRouteForBackend_OnlyReadsCredentialsForAllowedAmbiguousRoutes(t *testing.T) {
	for _, tc := range []struct {
		backend, family, credential string
		wantRead, wantOK, blocked   bool
	}{
		{"openai", "claude", "oauth", false, false, true},
		{"openai", "codex", "api", true, false, false},
		{"openai", "codex", "oauth", true, true, false},
		{"unmapped", "codex", "oauth", false, false, false},
		{"opencode-go", "opencode", "", false, true, false},
		{"opencode-go", "codex", "", false, false, true},
	} {
		t.Run(tc.backend+"/"+tc.family+"/"+tc.credential, func(t *testing.T) {
			read := false
			route, ok, blocked := quotaRouteForBackend(map[string]bool{tc.family: true}, tc.backend, func(backend string) string {
				if read || backend != tc.backend {
					t.Fatalf("unexpected credential lookup for %s", backend)
				}
				read = true
				return tc.credential
			})
			if read != tc.wantRead || ok != tc.wantOK || blocked != tc.blocked || (ok && route.CollectorProviderID != tc.family) {
				t.Fatalf("route=%+v read=%v ok=%v blocked=%v", route, read, ok, blocked)
			}
		})
	}
}

func TestQuotaRouteWithoutCredentialResolverKeepsDirectProfile(t *testing.T) {
	route, ok, blocked := quotaRouteForBackend(map[string]bool{"opencode": true}, "openai", nil)
	if ok || blocked || route.CollectorProviderID != "" {
		t.Fatalf("an unproven OAuth route must not override the direct profile: %+v, ok=%v, blocked=%v", route, ok, blocked)
	}
}

func TestQuotaFamilyAllowed_UsesFamilyForProfilesAndCollectorForRoutes(t *testing.T) {
	allow := map[string]bool{"codex": true}
	for _, tc := range []struct {
		agent, profile, collector string
		want                      bool
	}{
		{"Codex", "claude", "claude", true},
		{"claude", "codex", "codex", false},
		{"omp", "omp", "codex", true},
		{"pi", "pi", "claude", false},
		{"omp", "omp", "work", false},
		{"kilo", "kilo", "codex", true},
		{"cursor", "cursor", "cursor", false},
		{"unknown", "codex", "codex", false},
	} {
		if got := QuotaFamilyAllowed(allow, tc.agent, tc.profile, tc.collector); got != tc.want {
			t.Errorf("QuotaFamilyAllowed(%q, %q, %q) = %t, want %t", tc.agent, tc.profile, tc.collector, got, tc.want)
		}
	}
}

func TestCollectAllProviderLimits_QuotaExclusionPrecedesSiblingSharing(t *testing.T) {
	for _, tc := range []struct {
		name     string
		families map[string]bool
		wantRuns []string
		wantRows int
	}{
		{"deny all", map[string]bool{}, nil, 0},
		{"Claude only", map[string]bool{"claude": true}, []string{"work", "sibling"}, 1},
		{"unrestricted", nil, []string{"work", "sibling", "codex-work", "codex-sibling"}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			collector := func(id, marker string, observed int64) ClaudeProfileCollector {
				return ClaudeProfileCollector{ID: id, Collector: func(*string, int64) ProviderLimits {
					calls = append(calls, marker)
					return ProviderLimits{ProviderID: id, Account: "same-id", Source: marker, FetchedAtMs: observed, Windows: []LimitWindow{{Slot: SlotPrimary, UsedPercentage: float64(observed)}}}
				}}
			}
			attached := false
			got := CollectAllProviderLimits(nil, 10, CollectOptions{
				Families: tc.families, Only: map[string]bool{"work": true},
				Claude: []ClaudeProfileCollector{collector("work", "work", 2), collector("sibling", "sibling", 5)},
				Codex:  []CodexProfileCollector{collector("work", "codex-work", 1), collector("codex-other", "codex-sibling", 9)},
				Attach: func(rows []ProviderLimits, _ int64) []ProviderLimits {
					attached = true
					return rows
				},
			})
			if !attached || !slices.Equal(calls, tc.wantRuns) || len(got) != tc.wantRows {
				t.Fatalf("attached=%t runs=%v rows=%+v", attached, calls, got)
			}
			if len(got) > 0 && (got[0].Window(SlotPrimary).UsedPercentage != 5 || got[0].SameAccountAs != "") {
				t.Fatalf("Claude reading not from its own sibling: %+v", got[0])
			}
		})
	}
}

func TestCollectAllProviderLimits_QuotaProfileCollisionsStayScoped(t *testing.T) {
	clearClaudeDeployEnv(t)
	t.Setenv("HOME", t.TempDir())
	configDir := t.TempDir()
	t.Setenv("HERDR_PLUGIN_CONFIG_DIR", configDir)
	claudeWork, claudeOther := t.TempDir(), t.TempDir()
	codexWork, codexDonor := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(configDir, "config.toml"),
		"[[claude.profiles]]\nid = \"work\"\nconfig_dir = \""+claudeWork+"\"\n"+
			"[[claude.profiles]]\nid = \"other\"\nconfig_dir = \""+claudeOther+"\"\n"+
			"[[codex.profiles]]\nid = \"work\"\ncodex_home = \""+codexWork+"\"\n"+
			"[[codex.profiles]]\nid = \"donor\"\ncodex_home = \""+codexDonor+"\"\n")
	writeFile(t, filepath.Join(claudeWork, "settings.json"), `{"env":{"CLAUDE_CODE_USE_BEDROCK":"1"}}`)
	claudeSession, codexSession := "claude-work", "codex-work"
	writeTranscript(t, filepath.Join(claudeWork, "projects"), "-repo", claudeSession, claudeUsageLine())
	writeRollout(t, codexWork, codexSession, "/repo", 35, time.Unix(1784352000, 0))
	panes := []OpenPaneSnapshot{
		{Agent: "claude", SessionID: &claudeSession},
		{Agent: "codex", SessionID: &codexSession},
	}
	deps := DefaultBillingDeps()
	if claude, codex := PaneBillingMode("work", panes[0], deps), PaneBillingMode("work", panes[1], deps); claude != BillingPayAsYouGo || codex != BillingSubscription {
		t.Fatalf("billing fixture: Claude=%v, Codex=%v", claude, codex)
	}

	for _, tc := range []struct {
		name       string
		activeOnly bool
		other      bool
		wantRuns   []string
		wantRows   []quotaProvider
	}{
		{"active", true, false, []string{"codex-work", "codex-donor"}, []quotaProvider{{"codex", "work"}}},
		{"billing only with selected Claude sibling", false, true,
			[]string{"claude-other", "codex-work", "codex-donor"}, []quotaProvider{{"claude", "other"}, {"codex", "work"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			collector := func(id, marker string, fetched int64) ClaudeProfileCollector {
				return ClaudeProfileCollector{ID: id, Collector: func(*string, int64) ProviderLimits {
					calls = append(calls, marker)
					return ProviderLimits{ProviderID: id, Account: "same-id", Source: marker, FetchedAtMs: fetched,
						Windows: []LimitWindow{{Slot: SlotPrimary, UsedPercentage: float64(fetched)}}}
				}}
			}
			opts := CollectOptions{
				Families: map[string]bool{"claude": true, "codex": true},
				Only:     map[string]bool{"work": true, "other": tc.other},
				Claude:   []ClaudeProfileCollector{collector("work", "claude-work", 90), collector("other", "claude-other", 50)},
				Codex:    []CodexProfileCollector{collector("donor", "codex-donor", 80), collector("work", "codex-work", 40)},
			}
			opts.FilterQuotaProviders(panes, true, tc.activeOnly)
			rows := CollectAllProviderLimits(nil, 100, opts)
			var ids []quotaProvider
			for _, row := range rows {
				ids = append(ids, quotaProvider{row.Family, row.ProviderID})
			}
			if !slices.Equal(calls, tc.wantRuns) || !slices.Equal(ids, tc.wantRows) {
				t.Fatalf("runs=%v, rows=%v; want runs=%v, rows=%v", calls, ids, tc.wantRuns, tc.wantRows)
			}
			codex := rows[len(rows)-1]
			if codex.Window(SlotPrimary) == nil || codex.Window(SlotPrimary).UsedPercentage != 80 || codex.SameAccountAs != "" {
				t.Fatalf("Codex should use its eligible sibling's quota without retaining its row: %+v", codex)
			}
			if tc.other && (rows[0].Window(SlotPrimary) == nil || rows[0].Window(SlotPrimary).UsedPercentage != 50) {
				t.Fatalf("Claude should not use a PAYG or cross-family reading: %+v", rows[0])
			}
		})
	}
}

func TestQuotaProfileSpecsMatchBillingAdapter(t *testing.T) {
	var got, want []string
	for _, spec := range quotaProfileSpecs {
		got = append(got, spec.family)
	}
	for _, family := range providers.IDsWithCapability(providers.CapOwnsSubscriptionQuota) {
		if isProfileQuotaFamily(family) {
			want = append(want, family)
		}
	}
	assertSameIDSet(t, "quota profile families", got, want)
}

func TestQuotaAttachment_DoesNotResolveWhenNoRows(t *testing.T) {
	AttachPaneActivity(nil, []OpenPaneSnapshot{{Agent: "claude"}}, 0, PaneActivityDeps{
		ResolvePaneProvider: func(OpenPaneSnapshot) (string, bool) {
			t.Fatal("pane resolution ran despite having no quota rows")
			return "", false
		},
	})
}

func TestQuotaNotify_ProfileIDDoesNotCrossFamilies(t *testing.T) {
	workDir := isolatePendingToastState(t)
	row := notifyTestProvider(func(p *ProviderLimits) {
		p.ProviderID = "claude-work"
		p.Family = "codex"
	})
	got := CollectPendingToasts([]ProviderLimits{row}, notifyNowMs, nil, core.LimitPercentRemaining)
	if len(got.Toasts) != 1 || got.Toasts[0].Title != "Codex limit" {
		t.Fatalf("expected Codex toast, got %+v", got.Toasts)
	}
	if _, err := os.Stat(filepath.Join(workDir, "herdr-usagebar", "rate-limit-state.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("disabled Claude toast state was readied: %v", err)
	}
}

func TestQuotaBilling_RealProfileWithAnotherFamilyID(t *testing.T) {
	clearClaudeDeployEnv(t)
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	t.Setenv("HERDR_PLUGIN_CONFIG_DIR", dir)
	claudeDir, codexHome := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(dir, "config.toml"), "[[claude.profiles]]\nid = \"claude\"\nconfig_dir = \""+claudeDir+"\"\n"+
		"[[codex.profiles]]\nid = \"claude\"\ncodex_home = \""+codexHome+"\"\n")
	writeFile(t, filepath.Join(claudeDir, "settings.json"), `{"env":{"CLAUDE_CODE_USE_BEDROCK":"1"}}`)
	pane := OpenPaneSnapshot{Agent: "codex"}
	if got := PaneBillingMode("claude", pane, DefaultBillingDeps()); got == BillingPayAsYouGo {
		t.Fatalf("Codex read the similarly named Claude account's Bedrock evidence: %v", got)
	}
	families := map[string]bool{"codex": true}
	if got := quotaSelection([]OpenPaneSnapshot{pane}, true, families); len(got) != 1 || !got[quotaProvider{"codex", "claude"}] {
		t.Fatalf("Codex profile should remain in the scoped filter: %v", got)
	}
}

func TestQuotaRouting_DirectProfileIDIsNotAHarness(t *testing.T) {
	pane := seedKiloPane(t, "ses_foreign", "opencode-go", `{}`)
	pane.Agent = "codex"
	if got := SubscriptionLimitsProviderID("kilo", pane); got != "kilo" {
		t.Fatalf("Codex profile routed through unrelated Kilo store to %q", got)
	}
	if got := SubscriptionDisplayProviderID("kilo", pane); got != "kilo" {
		t.Fatalf("Codex profile labeled as unrelated Kilo backend %q", got)
	}
}

func TestQuotaAttachment_DoesNotBorrowAnotherFamilysPane(t *testing.T) {
	t.Setenv("OMP_SESSIONS_ROOT", t.TempDir())
	t.Setenv("PI_SESSIONS_ROOT", t.TempDir())
	t.Setenv("OPENCODE_DB", filepath.Join(t.TempDir(), "missing.db"))
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	t.Setenv("HERDR_PLUGIN_CONFIG_DIR", dir)
	claudeDir, codexHome := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(dir, "config.toml"), "[[claude.profiles]]\nid = \"claude\"\nconfig_dir = \""+claudeDir+"\"\n"+
		"[[codex.profiles]]\nid = \"claude\"\ncodex_home = \""+codexHome+"\"\n")
	sid := "sess-real"
	writeTranscript(t, filepath.Join(claudeDir, "projects"), "-repo", sid, claudeUsageLine())
	pane := OpenPaneSnapshot{Agent: "claude", PaneID: "claude", SessionID: &sid}
	const nowMs = 1767225601000 // One second after the fixture's Claude message.
	native := CollectAndAttachPaneActivity([]ProviderLimits{{ProviderID: "claude", Family: "claude"}}, []OpenPaneSnapshot{pane}, nowMs)
	if native[0].PaneActivity == nil || native[0].PaneActivity.TotalTokens != 110 {
		t.Fatalf("the native Claude row should receive its pane's activity: %+v", native[0].PaneActivity)
	}
	got := CollectAndAttachPaneActivity([]ProviderLimits{{ProviderID: "claude", Family: "codex"}}, []OpenPaneSnapshot{pane}, nowMs)
	if got[0].PaneActivity != nil {
		t.Fatalf("Codex profile borrowed activity from excluded Claude: %+v", got[0].PaneActivity)
	}
}

func TestQuotaRoute_ConfiguredOpenCodeDoesNotReadAmbientCredentials(t *testing.T) {
	home, dataDir, configDir := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HERDR_PLUGIN_CONFIG_DIR", configDir)
	writeFile(t, filepath.Join(home, ".local", "share", "opencode", "auth.json"), `{"openai":{"type":"oauth"}}`)
	writeFile(t, filepath.Join(configDir, "config.toml"), "[[opencode.profiles]]\nid = \"work\"\ndata_dir = \""+dataDir+"\"\n"+
		"[[opencode.profiles]]\nid = \"personal\"\ndata_dir = \""+t.TempDir()+"\"\n")
	session := "work-session"
	writeOpenCodeSession(t, dataDir, session, "/work")
	writeOpenCodeUsage(t, dataDir, session, 10)
	db, err := sql.Open("sqlite", filepath.Join(dataDir, "opencode.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE message SET data = json_set(data, '$.providerID', 'openai')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	pane := OpenPaneSnapshot{Agent: "opencode", SessionID: &session}
	if got := quotaSelection([]OpenPaneSnapshot{pane}, true, map[string]bool{"codex": true}); len(got) != 0 {
		t.Fatalf("configured OpenCode session inherited ambient OAuth: %v", got)
	}
	if got := quotaSelection([]OpenPaneSnapshot{pane}, true, map[string]bool{"opencode": true}); !maps.Equal(got, map[quotaProvider]bool{{"opencode", "personal"}: true}) {
		t.Fatalf("OpenCode PAYG pane must not hide the other allowed profile's quota: %v", got)
	}
}
