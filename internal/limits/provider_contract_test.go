/**
 * Exhaustiveness contract between providers.Registrations and the
 * internal/limits dispatch tables that depend on it.
 *
 * Each test below asserts bidirectional equality (declared set == table's
 * key set) so both a missing addition and a stale leftover are caught. See
 * AGENTS.md's "Exhaustive Constraints for Evolving Definitions": a provider
 * newly declaring a capability must fail one of these tests until every
 * dependent table is updated, instead of compiling clean and silently never
 * appearing in the panel.
 */
package limits

import (
	"sort"
	"testing"

	providercontract "github.com/senna-lang/herdr-agent-usage/internal/provider"
	"github.com/senna-lang/herdr-agent-usage/internal/providers"
)

func sortedCopy(ids []string) []string {
	out := append([]string(nil), ids...)
	sort.Strings(out)
	return out
}

func assertSameIDSet(t *testing.T, label string, got, want []string) {
	t.Helper()
	gotSorted, wantSorted := sortedCopy(got), sortedCopy(want)
	if len(gotSorted) != len(wantSorted) {
		t.Fatalf("%s: got %v, want %v", label, gotSorted, wantSorted)
	}
	for i := range gotSorted {
		if gotSorted[i] != wantSorted[i] {
			t.Fatalf("%s: got %v, want %v", label, gotSorted, wantSorted)
		}
	}
}

// TestAgentToProvider_MatchesRegistrations guards attachactivity.go's derived
// map: every registered provider must resolve pane activity by its own id.
func TestAgentToProvider_MatchesRegistrations(t *testing.T) {
	var want []string
	for _, p := range providers.All {
		want = append(want, p.AgentID())
	}
	var got []string
	for agentID, providerID := range agentToProvider {
		if agentID != providerID {
			t.Errorf("agentToProvider[%q] = %q, want identity", agentID, providerID)
		}
		got = append(got, agentID)
	}
	assertSameIDSet(t, "agentToProvider keys", got, want)
}

func TestPaneProfileStores_MatchRegisteredAttributors(t *testing.T) {
	var want []string
	for _, p := range providers.All {
		if _, ok := p.(providercontract.PaneProfileAttributor); ok {
			want = append(want, p.AgentID())
		}
	}
	var got []string
	for id := range paneProfileStores(nil, nil, nil, nil) {
		got = append(got, id)
	}
	assertSameIDSet(t, "configured pane profile scopes", got, want)
}

// TestSingleCollectorQuotaOwnerIDs_MatchCapabilityRegistrations guards
// billingmode.go's derived list: every still-single quota-owning provider must
// be present, and no profile family must be.
func TestSingleCollectorQuotaOwnerIDs_MatchCapabilityRegistrations(t *testing.T) {
	var want []string
	for _, id := range providers.IDsWithCapability(providers.CapOwnsSubscriptionQuota) {
		if !isProfileQuotaFamily(id) {
			want = append(want, id)
		}
	}
	assertSameIDSet(t, "singleCollectorProviderIDs", singleCollectorProviderIDs, want)
}

// TestSingleCollectorQuotaSpecs_MatchCapabilityRegistrations guards collect.go's
// CollectAllProviderLimits wiring: every quota-owning provider that is still
// a single collector (not a profile family) must have a collect spec.
func TestSingleCollectorQuotaSpecs_MatchCapabilityRegistrations(t *testing.T) {
	var want []string
	for _, id := range providers.IDsWithCapability(providers.CapOwnsSubscriptionQuota) {
		if !isProfileQuotaFamily(id) {
			want = append(want, id)
		}
	}
	var got []string
	for _, s := range singleCollectorQuotaSpecs {
		got = append(got, s.id)
	}
	assertSameIDSet(t, "singleCollectorQuotaSpecs ids", got, want)
}

func TestLimitWindowDescribers_MatchCapabilityRegistrations(t *testing.T) {
	want := providers.IDsWithCapability(providers.CapOwnsSubscriptionQuota)
	var got []string
	for _, p := range providers.All {
		if d, ok := p.(providercontract.LimitWindowDescriber); ok {
			got = append(got, p.AgentID())
			for _, id := range []string{"", "unrecognized", "unrelated:primary"} {
				if w, supported := d.DescribeLimitWindow(id, 300); supported {
					t.Errorf("%s accepted unknown meter %q: %+v", p.AgentID(), id, w)
				}
			}
		}
	}
	assertSameIDSet(t, "limit-window describers", got, want)
}

// TestContextOnlyProviders_AppearInNoLimitsTable guards the other direction of
// the capability partition: a provider that reports context only must not
// appear in any limits dispatch table, so it can never contribute a limit
// window, a panel block, or a rate-limit notification.
func TestContextOnlyProviders_AppearInNoLimitsTable(t *testing.T) {
	contextOnly := map[string]bool{}
	for _, id := range providers.IDsWithCapability(providers.CapContextOnly) {
		contextOnly[id] = true
	}
	if len(contextOnly) == 0 {
		t.Skip("no context-only providers registered")
	}
	for _, id := range singleCollectorProviderIDs {
		if contextOnly[id] {
			t.Errorf("%s: context-only provider present in singleCollectorProviderIDs", id)
		}
	}
	for _, spec := range singleCollectorQuotaSpecs {
		if contextOnly[spec.id] {
			t.Errorf("%s: context-only provider present in singleCollectorQuotaSpecs", spec.id)
		}
	}
	for id := range contextOnly {
		if _, ok := providers.FindProvider(id).(providercontract.LimitWindowDescriber); ok {
			t.Errorf("%s: context-only provider describes subscription windows", id)
		}
	}
}

// Assert identity on the collector output, not only on the adapter's
// vocabulary. The order ties each ID to the measured window under test.
func assertWindowIDs(t *testing.T, windows []LimitWindow, ids ...string) {
	t.Helper()
	if len(windows) != len(ids) {
		t.Fatalf("got windows %+v, want IDs %v", windows, ids)
	}
	for i, id := range ids {
		if windows[i].ID != id {
			t.Fatalf("window %d ID = %q, want %q: %+v", i, windows[i].ID, id, windows)
		}
	}
}
