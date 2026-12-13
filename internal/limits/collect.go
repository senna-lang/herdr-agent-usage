/**
 * Facade that aggregates per-provider limits for the panel.
 *
 * Default collectors use local files/DBs. Overrides remain injectable for tests.
 */
package limits

import (
	"path/filepath"
	"slices"

	"github.com/senna-lang/herdr-agent-usage/internal/providers/antigravity"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/claude"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/codex"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/devin"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/grok"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/kilo"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/kimi"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/opencode"
	"github.com/senna-lang/herdr-agent-usage/internal/setup"
)

// LimitsCollector fetches one provider's rate-limit snapshot.
type LimitsCollector func(cwd *string, nowMs int64) ProviderLimits

// ClaudeProfileCollector is one configured Claude profile's collector, keyed by
// that profile's own provider id/label so multiple accounts collect and display
// independently instead of sharing the single literal "claude" id.
type ClaudeProfileCollector struct {
	ID        string
	Label     string
	Collector LimitsCollector
}

// CodexProfileCollector is one configured Codex profile's collector. Same
// shape as ClaudeProfileCollector: each account collects and displays under
// its own provider id instead of sharing the single literal "codex" id.
type CodexProfileCollector = ClaudeProfileCollector

// GrokProfileCollector is one configured Grok profile's collector.
type GrokProfileCollector = ClaudeProfileCollector

// OpenCodeProfileCollector is one configured OpenCode profile's collector.
type OpenCodeProfileCollector = ClaudeProfileCollector

// CollectOptions configures CollectAllProviderLimits.
type CollectOptions struct {
	// Each profile family is collected in configuration order. Empty profile
	// slices synthesize their literal default collector for direct test callers.
	Claude   []ClaudeProfileCollector
	Codex    []CodexProfileCollector
	OpenCode []OpenCodeProfileCollector
	Grok     []GrokProfileCollector
	// Antigravity has no per-account profile concept (one Google account per
	// install), so unlike the profile families above it is a single
	// injectable collector rather than a slice. Nil leaves it uncollected in
	// a bare CollectOptions{}, matching the profile families' unconfigured
	// stub behavior for direct test callers.
	Antigravity LimitsCollector
	// Kilo has no per-account profile concept either (one Kilo Gateway login
	// per store), so like Antigravity it is a single injectable collector.
	Kilo LimitsCollector
	// Devin likewise keeps one login per machine (credentials.toml), so it is
	// a single injectable collector too.
	Devin LimitsCollector
	Kimi  LimitsCollector
	// Attach activity after collection (injectable for tests).
	Attach func(providers []ProviderLimits, nowMs int64) []ProviderLimits
	// Families restricts collection to these provider families (nil = all):
	// the [ui] providers setting. Skipped families' collectors never run.
	Families map[string]bool
	// Only restricts the returned rows to these provider ids (nil = all).
	// Selected profiles with an account collect their family siblings for
	// sharing. Families remains a hard exclusion; unrelated families are not
	// collected.
	Only map[string]bool

	// quotaProviders limits both rows and sibling probes to billing-eligible
	// family/profile pairs (nil = no scoped billing or active-pane filter).
	quotaProviders map[quotaProvider]bool

	// Default collectors, filters, and activity share the resolved profiles.
	billingDeps        func() BillingDeps
	activeProviderSet  func([]OpenPaneSnapshot) map[string]bool
	attachPaneActivity func([]ProviderLimits, []OpenPaneSnapshot, int64) []ProviderLimits
	codexProfiles      []codex.CodexProfile
}

// DefaultCollectOptions wires production local collectors (no network), one
// collector per configured Claude, Codex, Grok, or OpenCode profile.
func DefaultCollectOptions() CollectOptions {
	return DefaultCollectOptionsWithFamilies(ResolvedProviderFamilies())
}

// DefaultCollectOptionsWithFamilies uses an already-resolved quota policy.
func DefaultCollectOptionsWithFamilies(families map[string]bool) CollectOptions {
	return defaultCollectOptions(families, nil)
}

// DefaultCollectOptionsForReport uses the report's quota policy and Codex
// settings, including the opt-in current login email.
func DefaultCollectOptionsForReport(cfg setup.PluginConfig) CollectOptions {
	return defaultCollectOptions(cfg.QuotaPolicy.Families, &cfg)
}

func defaultCollectOptions(families map[string]bool, reportConfig *setup.PluginConfig) CollectOptions {
	var codexProfiles []codex.CodexProfile
	if reportConfig != nil {
		// Reports still advertise Codex watch roots when quotas are disabled.
		codexProfiles = reportConfig.ResolveCodexProfiles(processEnvMap())
	}
	if families != nil && len(families) == 0 {
		return CollectOptions{Families: families, codexProfiles: codexProfiles}
	}

	profiles := ResolvedClaudeProfiles()
	multiProfile := len(profiles) > 1
	claudeCollectors := make([]ClaudeProfileCollector, len(profiles))
	for i, profile := range profiles {
		claudeCollectors[i] = ClaudeProfileCollector{
			ID:    profile.ID,
			Label: profile.Label,
			Collector: func(_ *string, nowMs int64) ProviderLimits {
				pl := CollectClaudeLimits(nowMs, CollectClaudeLimitsOptions{
					StatusLineCachePath: profile.LimitsCache,
					ClaudeJSONPath:      profile.JSONPath,
				})
				pl.ProviderID = profile.ID
				pl.Label = profile.Label
				// When 2+ accounts are configured, every row nests under one
				// shared "Claude" group in the panel, labeled by its real
				// logged-in email rather than the profile's own label — so
				// the account behind each row is always verifiable.
				return applyProfileGrouping(pl, profile, multiProfile)
			},
		}
	}

	ccflare := newCcflareSource(families, ccflareConfigFor(reportConfig), claudeProfileIDs(profiles))
	// Proxy accounts follow the local profiles and skip applyProfileGrouping,
	// which is for local profiles only.
	claudeCollectors = append(claudeCollectors, ccflare.collectors()...)

	var codexShowEmail bool
	if reportConfig == nil {
		codexProfiles = ResolvedCodexProfiles()
	} else {
		codexShowEmail = reportConfig.CodexShowEmail
	}
	multiCodex := len(codexProfiles) > 1
	codexCollectors := make([]CodexProfileCollector, len(codexProfiles))
	for i, profile := range codexProfiles {
		codexCollectors[i] = CodexProfileCollector{
			ID:    profile.ID,
			Label: profile.Label,
			Collector: func(_ *string, nowMs int64) ProviderLimits {
				accountID, email := codex.LoginIn(profile.Home, codexShowEmail)
				pl := collectCodexLimitsIn(profile.Home, profile.ID, profile.Label, accountID, nowMs)
				pl.Account = accountID
				pl.CurrentLoginEmail = email
				return applyCodexProfileGrouping(pl, profile, multiCodex)
			},
		}
	}

	grokProfiles := ResolvedGrokProfiles()
	multiGrok := len(grokProfiles) > 1
	grokCollectors := make([]GrokProfileCollector, len(grokProfiles))
	for i, profile := range grokProfiles {
		grokCollectors[i] = GrokProfileCollector{
			ID:    profile.ID,
			Label: profile.Label,
			Collector: func(_ *string, nowMs int64) ProviderLimits {
				authPath := ""
				if !profile.Implicit {
					authPath = filepath.Join(profile.Home, "auth.json")
				}
				pl := CollectGrokLimits(nowMs, CollectGrokLimitsOptions{AuthPath: authPath})
				pl.ProviderID = profile.ID
				pl.Label = profile.Label
				return applyGrokProfileGrouping(pl, profile, multiGrok)
			},
		}
	}

	openCodeProfiles := ResolvedOpenCodeProfiles()
	multiOpenCode := len(openCodeProfiles) > 1
	openCodeCollectors := make([]OpenCodeProfileCollector, len(openCodeProfiles))
	for i, profile := range openCodeProfiles {
		openCodeCollectors[i] = OpenCodeProfileCollector{
			ID:    profile.ID,
			Label: profile.Label,
			Collector: func(_ *string, nowMs int64) ProviderLimits {
				dbPath := ""
				if !profile.Implicit {
					dbPath = opencode.ResolveOpenCodeDBPathIn(profile.DataDir)
				}
				pl := CollectOpenCodeLimits(nowMs, dbPath)
				pl.ProviderID = profile.ID
				pl.Label = profile.Label
				return applyOpenCodeProfileGrouping(pl, profile, multiOpenCode)
			},
		}
	}

	return CollectOptions{
		Families: families,
		Claude:   claudeCollectors,
		Codex:    codexCollectors,
		Grok:     grokCollectors,
		OpenCode: openCodeCollectors,
		Antigravity: func(_ *string, nowMs int64) ProviderLimits {
			pl := CollectAntigravityLimits(nowMs, CollectAntigravityLimitsOptions{})
			pl.Home = antigravity.StateDir()
			pl.Installed = dirExists(pl.Home)
			return pl
		},
		Kilo: func(_ *string, nowMs int64) ProviderLimits {
			pl := CollectKiloLimits(nowMs, CollectKiloLimitsOptions{})
			pl.Home = kilo.DataDir()
			pl.Installed = dirExists(pl.Home)
			return pl
		},
		Kimi: func(_ *string, nowMs int64) ProviderLimits {
			return CollectKimiLimits(nowMs, CollectKimiLimitsOptions{})
		},
		Devin: func(_ *string, nowMs int64) ProviderLimits {
			pl := CollectDevinLimits(nowMs, CollectDevinLimitsOptions{})
			pl.Home = devin.ResolveDevinDataDir()
			pl.Installed = dirExists(pl.Home)
			return pl
		},
		billingDeps: func() BillingDeps {
			deps := billingDepsForProfiles(profiles, codexProfiles, grokProfiles, openCodeProfiles)
			// Quota filters only keep ids they know; the proxy accounts are
			// extra Claude quota owners.
			if ids := ccflare.ids(); len(ids) > 0 {
				deps.ClaudeProfileIDs = append(slices.Clone(deps.ClaudeProfileIDs), ids...)
			}
			return deps
		},
		activeProviderSet: func(panes []OpenPaneSnapshot) map[string]bool {
			active := activeProviderSetForProfiles(profiles, codexProfiles, grokProfiles, openCodeProfiles, panes)
			return withCcflareActive(active, profiles, ccflare)
		},
		attachPaneActivity: func(rows []ProviderLimits, panes []OpenPaneSnapshot, nowMs int64) []ProviderLimits {
			return collectAndAttachPaneActivityWith(rows, panes, nowMs, func(map[string]bool) paneActivityProfiles {
				return paneActivityProfiles{claude: profiles, codex: codexProfiles, grok: grokProfiles, openCode: openCodeProfiles}
			})
		},
		codexProfiles: codexProfiles,
	}
}

// ccflareConfigFor reads the [ccflare] table from the report's own config
// snapshot when there is one, else from the plugin config on disk.
func ccflareConfigFor(reportConfig *setup.PluginConfig) setup.CcflareConfig {
	if reportConfig != nil {
		return reportConfig.Ccflare
	}
	return setup.ResolveCcflareConfig(processEnvMap())
}

func claudeProfileIDs(profiles []claude.ClaudeProfile) []string {
	ids := make([]string, len(profiles))
	for i, profile := range profiles {
		ids[i] = profile.ID
	}
	return ids
}

// withCcflareActive marks the proxy accounts active together with the local
// Claude profiles: they have no pane of their own, so a Claude pane being
// open is the only signal that their quota matters. The source is only read
// (and so only fetched) when that is the case.
func withCcflareActive(active map[string]bool, profiles []claude.ClaudeProfile, ccflare ccflareRowSource) map[string]bool {
	for _, profile := range profiles {
		if !active[profile.ID] {
			continue
		}
		for _, id := range ccflare.ids() {
			active[id] = true
		}
		break
	}
	return active
}

// BindPaneActivity attaches the given panes' quota activity after collection.
// Default options use the same profile snapshot for activity and quota rows.
func (opts *CollectOptions) BindPaneActivity(panes []OpenPaneSnapshot) {
	attach := opts.attachPaneActivity
	if attach == nil {
		attach = CollectAndAttachPaneActivity
	}
	opts.Attach = func(rows []ProviderLimits, nowMs int64) []ProviderLimits {
		return attach(rows, panes, nowMs)
	}
}

// singleCollectorQuotaSpecs pairs each still-single quota-owning provider
// id/label with the CollectOptions field carrying its collector. Profile
// families expand to one collector per configured profile instead. The spec
// IDs are checked against registered single quota owners by
// TestSingleCollectorQuotaSpecs_MatchCapabilityRegistrations, so a
// newly registered quota-owning provider that isn't wired here fails that
// test instead of silently never appearing in the panel.
var singleCollectorQuotaSpecs = []struct {
	id, label string
	field     func(CollectOptions) LimitsCollector
}{
	{
		id:    antigravity.Provider.AgentID(),
		label: "Antigravity",
		field: func(o CollectOptions) LimitsCollector { return o.Antigravity },
	},
	{
		id:    kilo.Provider.AgentID(),
		label: "Kilo",
		field: func(o CollectOptions) LimitsCollector { return o.Kilo },
	},
	{
		id:    kimi.Provider.AgentID(),
		label: "Kimi",
		field: func(o CollectOptions) LimitsCollector { return o.Kimi },
	},
	{
		id:    devin.Provider.AgentID(),
		label: "Devin",
		field: func(o CollectOptions) LimitsCollector { return o.Devin },
	},
}

// The profile families: each family id is its registered agent id, and the
// default profile of a family carries the same id.
var (
	claudeFamily   = claude.Provider.AgentID()
	codexFamily    = codex.Provider.AgentID()
	openCodeFamily = opencode.Provider.AgentID()
	grokFamily     = grok.Provider.AgentID()
)

type quotaProfileSpec struct {
	family, label string
	collectors    func(CollectOptions) []ClaudeProfileCollector
	billingIDs    func(BillingDeps) []string
}

// One ordered set of profile families drives billing and collection.
var quotaProfileSpecs = [...]quotaProfileSpec{
	{claudeFamily, "Claude", func(o CollectOptions) []ClaudeProfileCollector { return o.Claude }, func(d BillingDeps) []string { return d.ClaudeProfileIDs }},
	{codexFamily, "Codex", func(o CollectOptions) []ClaudeProfileCollector { return o.Codex }, func(d BillingDeps) []string { return d.CodexProfileIDs }},
	{openCodeFamily, "OpenCode", func(o CollectOptions) []ClaudeProfileCollector { return o.OpenCode }, func(d BillingDeps) []string { return d.OpenCodeProfileIDs }},
	{grokFamily, "Grok", func(o CollectOptions) []ClaudeProfileCollector { return o.Grok }, func(d BillingDeps) []string { return d.GrokProfileIDs }},
}

func quotaProfileSpecFor(family string) *quotaProfileSpec {
	for i := range quotaProfileSpecs {
		if quotaProfileSpecs[i].family == family {
			return &quotaProfileSpecs[i]
		}
	}
	return nil
}

// CollectAllProviderLimits runs collectors by family, preserving configuration
// order in the report and during sharing, then attaches pane activity.
// Families skips excluded collectors entirely. Pass DefaultCollectOptions()
// for production local collectors.
func CollectAllProviderLimits(cwd *string, nowMs int64, opts CollectOptions) []ProviderLimits {
	if (opts.Families != nil && len(opts.Families) == 0) || (opts.quotaProviders != nil && len(opts.quotaProviders) == 0) {
		if opts.Attach != nil {
			return opts.Attach(nil, nowMs)
		}
		return nil
	}

	collect := func(collector LimitsCollector, id, label string) ProviderLimits {
		if collector != nil {
			return collector(cwd, nowMs)
		}
		return ProviderLimits{
			ProviderID:  id,
			Label:       label,
			Source:      "stub",
			FetchedAtMs: nowMs,
			Note:        strPtr("limits collector not configured"),
		}
	}
	// A profile family's default id names the family.
	inFamily := func(family string, pl ProviderLimits) ProviderLimits {
		pl.Family = family
		return pl
	}
	familyAllowed := func(family string) bool {
		return opts.Families == nil || opts.Families[family]
	}
	quotaAllowed := func(family, id string) bool {
		return opts.quotaProviders == nil || opts.quotaProviders[quotaProvider{family, id}]
	}
	idSelected := func(family, id string) bool {
		return (opts.Only == nil || opts.Only[id]) && quotaAllowed(family, id)
	}

	capacity := len(singleCollectorQuotaSpecs)
	for _, spec := range quotaProfileSpecs {
		if familyAllowed(spec.family) {
			capacity += max(1, len(spec.collectors(opts)))
		}
	}

	base := make([]ProviderLimits, 0, capacity)
	collectFamily := func(family string, specs []ClaudeProfileCollector) {
		if opts.Only == nil && opts.quotaProviders == nil {
			for _, spec := range specs {
				base = append(base, inFamily(family, collect(spec.Collector, spec.ID, spec.Label)))
			}
			return
		}

		start := len(base)
		base = base[:start+len(specs)]
		hasAccount := false
		for i, spec := range specs {
			if idSelected(family, spec.ID) {
				base[start+i] = inFamily(family, collect(spec.Collector, spec.ID, spec.Label))
				hasAccount = hasAccount || base[start+i].Account != ""
			}
		}
		end := start
		for i, spec := range specs {
			if idSelected(family, spec.ID) {
				base[end] = base[start+i]
			} else if hasAccount && quotaAllowed(family, spec.ID) {
				base[end] = inFamily(family, collect(spec.Collector, spec.ID, spec.Label))
			} else {
				continue
			}
			end++
		}
		base = base[:end]
	}
	for _, spec := range quotaProfileSpecs {
		if !familyAllowed(spec.family) {
			continue
		}
		collectors := spec.collectors(opts)
		if len(collectors) == 0 {
			collectors = []ClaudeProfileCollector{{ID: spec.family, Label: spec.label}}
		}
		collectFamily(spec.family, collectors)
	}
	for _, spec := range singleCollectorQuotaSpecs {
		if familyAllowed(spec.id) && idSelected(spec.id, spec.id) {
			base = append(base, inFamily(spec.id, collect(spec.field(opts), spec.id, spec.label)))
		}
	}

	for i := range base {
		base[i] = expireElapsedWindows(base[i], nowMs)
	}
	base = ShareAccountWindows(base)
	if opts.Only != nil || opts.quotaProviders != nil {
		filtered := base[:0]
		for _, p := range base {
			if idSelected(p.Family, p.ProviderID) {
				filtered = append(filtered, p)
			}
		}
		base = reanchorSameAccount(filtered)
	}
	base = MarkInUse(base, opts.Families != nil)
	if opts.Attach != nil {
		return opts.Attach(base, nowMs)
	}
	return base
}

// expireElapsedWindows treats a window as fully reset when its usage was
// observed before a resetsAt that has since passed. Collectors that read a
// cached snapshot (a Codex rollout, a Claude statusLine cache) keep reporting
// the pre-reset usage until the harness runs again, so an idle provider would
// otherwise sit at e.g. 96% used with a "soon" reset indefinitely.
//
// A reading taken at or after resetsAt is left alone: it already reflects the
// reset. That covers rolling estimates computed now (OpenCode's local 5h
// window), whose resetsAt is only when the oldest event leaves the window and
// can round down to now while newer usage is still inside it.
func expireElapsedWindows(p ProviderLimits, nowMs int64) ProviderLimits {
	expire := func(w *LimitWindow) *LimitWindow {
		if w == nil || w.ResetsAt == nil {
			return w
		}
		if resetMs := *w.ResetsAt * 1000; resetMs > nowMs || p.FetchedAtMs >= resetMs {
			return w
		}
		return &LimitWindow{UsedPercentage: 0, WindowMinutes: w.WindowMinutes}
	}
	p.Primary = expire(p.Primary)
	p.Secondary = expire(p.Secondary)
	p.Tertiary = expire(p.Tertiary)
	if len(p.Extra) > 0 {
		// Build a new slice: p is a copy, but its Extra shares the caller's
		// backing array, which must keep the reading as collected.
		extra := make([]NamedWindow, len(p.Extra))
		for i, named := range p.Extra {
			named.Window = *expire(&named.Window)
			extra[i] = named
		}
		p.Extra = extra
	}
	return p
}

func strPtr(s string) *string { return &s }
