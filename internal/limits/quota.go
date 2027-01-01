package limits

import (
	"slices"
	"strings"

	"github.com/senna-lang/herdr-agent-usage/internal/limitscore"
	"github.com/senna-lang/herdr-agent-usage/internal/providers"
)

// QuotaFamilyAllowed checks the actual harness family for a direct profile, or
// the canonical collector for an explicit route. A profile id is not a family
// id even when it is spelled the same as a registered provider.
func QuotaFamilyAllowed(families map[string]bool, agent, providerID, limitsProviderID string) bool {
	harness := agentToProvider[strings.ToLower(agent)]
	family := harness
	if limitsProviderID != "" && limitsProviderID != providerID && paneRouteSourceFor(harness).backend != nil {
		family = limitsProviderID
	}
	return (families == nil || families[family]) && providers.ProviderHasCapability(family, providers.CapOwnsSubscriptionQuota)
}

// QuotaSubscriptionLimitsProviderID resolves a quota owner without reading
// credentials for denied routes. A blocked route still returns its collector
// ID so a caller checking QuotaFamilyAllowed cannot fall back to direct quota.
func QuotaSubscriptionLimitsProviderID(providerID string, pane OpenPaneSnapshot, families map[string]bool) string {
	if families == nil {
		return SubscriptionLimitsProviderID(providerID, pane)
	}
	harness := agentToProvider[strings.ToLower(pane.Agent)]
	if harness != providerID {
		return providerID
	}
	source := paneRouteSourceFor(harness)
	if source.backend == nil || (!families[harness] && !limitscore.HasAllowedSubscriptionRoute(families)) {
		return providerID
	}
	if route, ok, blocked := quotaRouteForBackend(families, source.backend(pane), source.credential); ok || blocked {
		return route.CollectorProviderID
	}
	return providerID
}

// matchedAccountSources keeps the sources that some open pane positively uses.
// An unknown pane list is no evidence.
func matchedAccountSources(sources []QuotaAccountSource, panes []OpenPaneSnapshot, panesOK bool) []QuotaAccountSource {
	if !panesOK {
		return nil
	}
	var matched []QuotaAccountSource
	for _, source := range sources {
		if source.MatchesPane != nil && slices.ContainsFunc(panes, source.MatchesPane) {
			matched = append(matched, source)
		}
	}
	return matched
}

// FilterQuotaProviders applies subscription billing and optionally requires an
// open pane. A configured family policy keeps profiles scoped to their family;
// an unset policy retains the legacy provider-ID filters. Account sources have
// no billing classification: only the open-pane requirement filters them.
func (opts *CollectOptions) FilterQuotaProviders(panes []OpenPaneSnapshot, panesOK, activeOnly bool) {
	if activeOnly {
		opts.AccountSources = matchedAccountSources(opts.AccountSources, panes, panesOK)
	}
	billingDeps := opts.billingDeps
	if billingDeps == nil {
		billingDeps = DefaultBillingDeps
	}
	if opts.Families == nil {
		var active map[string]bool
		if activeOnly && panesOK {
			activeProviderSet := opts.activeProviderSet
			if activeProviderSet == nil {
				activeProviderSet = ActiveProviderSet
			}
			active = activeProviderSet(panes)
		}
		opts.quotaProviders = nil
		filter := IntersectFilters(active, BillingProviderFilter(panes, panesOK, billingDeps()))
		opts.Only = IntersectFilters(filter, opts.Only)
		return
	}
	if len(opts.Families) == 0 || (activeOnly && panesOK && len(panes) == 0) {
		opts.quotaProviders = map[quotaProvider]bool{}
		return
	}
	opts.quotaProviders = quotaProviderFilterWith(panes, panesOK, activeOnly, opts.Families, billingDeps())
}

type quotaProvider struct{ family, id string }

type quotaPaneTarget struct {
	provider      quotaProvider
	harness       string
	routed        bool
	directMode    BillingMode
	hasDirectMode bool
}

func quotaProviderFilterWith(panes []OpenPaneSnapshot, panesOK, activeOnly bool, families map[string]bool, deps BillingDeps) map[quotaProvider]bool {
	set := make(map[quotaProvider]bool)
	if len(families) == 0 {
		return set
	}
	var active map[string]bool
	if activeOnly && panesOK {
		active = make(map[string]bool)
	}
	type billedPane struct {
		target quotaPaneTarget
		pane   OpenPaneSnapshot
	}
	byProvider := make(map[quotaProvider][]billedPane)
	if panesOK {
		canRoute := limitscore.HasAllowedSubscriptionRoute(families)
		for _, pane := range panes {
			harness := agentToProvider[strings.ToLower(pane.Agent)]
			if !families[harness] && (!canRoute || paneRouteSourceFor(harness).backend == nil) {
				continue
			}
			var target quotaPaneTarget
			var ok bool
			if deps.quotaResolvePane != nil {
				target, ok = deps.quotaResolvePane(families, pane)
			} else {
				target, ok = injectedQuotaPane(&deps, harness, pane)
			}
			if !ok {
				// An unresolved direct profile pane still activates its family.
				if active != nil && families[harness] && quotaProfileSpecFor(harness) != nil {
					active[harness] = true
				}
				continue
			}
			if !families[target.provider.family] {
				continue
			}
			if active != nil {
				active[target.provider.family] = true
			}
			byProvider[target.provider] = append(byProvider[target.provider], billedPane{target, pane})
		}
	}

	forEachBillingQuotaProvider(&deps, func(family string) bool {
		return families[family] && (active == nil || active[family])
	}, func(provider quotaProvider) {
		account := BillingUnknown
		if deps.quotaAccountMode != nil {
			account = deps.quotaAccountMode(provider)
		} else if deps.AccountMode != nil {
			account = deps.AccountMode(provider.id)
		}
		if account == BillingPayAsYouGo {
			return
		}
		panes := byProvider[provider]
		if len(panes) == 0 {
			set[provider] = true
			return
		}
		for _, entry := range panes {
			session := BillingUnknown
			if deps.quotaPaneMode != nil {
				session = deps.quotaPaneMode(entry.target, entry.pane)
			} else if deps.PaneMode != nil {
				session = deps.PaneMode(entry.target.harness, entry.pane)
			}
			if CombineBillingModes(account, session) != BillingPayAsYouGo {
				set[provider] = true
				return
			}
		}
	})
	return set
}

func injectedQuotaPane(deps *BillingDeps, harness string, pane OpenPaneSnapshot) (quotaPaneTarget, bool) {
	id, modeHarness, ok := harness, harness, harness != ""
	if deps.ResolvePane != nil {
		id, modeHarness, ok = deps.ResolvePane(pane)
	}
	if !ok {
		return quotaPaneTarget{}, false
	}
	if spec := quotaProfileSpecFor(harness); spec != nil && slices.Contains(spec.billingIDs(*deps), id) {
		return quotaPaneTarget{provider: quotaProvider{harness, id}, harness: modeHarness}, true
	}
	if id == harness && providers.ProviderHasCapability(harness, providers.CapOwnsSubscriptionQuota) {
		return quotaPaneTarget{provider: quotaProvider{harness, id}, harness: modeHarness}, true
	}
	if paneRouteSourceFor(harness).backend != nil && providers.ProviderHasCapability(id, providers.CapOwnsSubscriptionQuota) {
		return quotaPaneTarget{provider: quotaProvider{id, id}, harness: modeHarness, routed: true}, true
	}
	return quotaPaneTarget{}, false
}
