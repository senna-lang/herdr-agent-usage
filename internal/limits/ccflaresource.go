/**
 * Wires the better-ccflare accounts into one options build.
 *
 * CollectCcflareAccounts is the fetcher; this file decides WHETHER it runs
 * and hands its rows to the generic Claude-family plumbing. The rule that
 * shapes everything here: a collector must never fetch. CollectAllProviderLimits
 * asks for the collector list more than once and may run a collector more than
 * once, and the billing and active-pane filters need the row ids before any
 * collector runs. So the accounts are fetched at most once per options build,
 * on first use, and every consumer reads that one result.
 */
package limits

import (
	"sync"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/setup"
)

// collectCcflareSource is the fetch seam; tests swap it to count calls without a
// network or a cache file.
var collectCcflareSource = CollectCcflareAccounts

// ccflareRowSource holds the accounts of one options build. The zero value is
// the disabled source: no rows, no ids, no collectors.
type ccflareRowSource struct {
	rows func() []ProviderLimits
}

// newCcflareSource returns the disabled source when the proxy is not
// configured or the [ui] providers policy excludes the Claude family, so a
// disabled setup never touches the cache or the network. localClaudeIDs are
// the configured Claude profile ids: a ccflare row may not shadow one of them.
func newCcflareSource(families map[string]bool, cfg setup.CcflareConfig, localClaudeIDs []string) ccflareRowSource {
	if cfg.URL == "" || (families != nil && !families[claudeFamily]) {
		return ccflareRowSource{}
	}
	return ccflareRowSource{rows: sync.OnceValue(func() []ProviderLimits {
		fetched := collectCcflareSource(time.Now().UnixMilli(), CollectCcflareOptions{URL: cfg.URL})
		return dedupeCcflareRows(fetched, localClaudeIDs)
	})}
}

// dedupeCcflareRows drops rows whose provider id repeats an earlier row or
// names a local Claude profile: ids are the join key for filters and rows.
func dedupeCcflareRows(rows []ProviderLimits, localClaudeIDs []string) []ProviderLimits {
	seen := make(map[string]bool, len(localClaudeIDs)+len(rows))
	for _, id := range localClaudeIDs {
		seen[id] = true
	}
	kept := make([]ProviderLimits, 0, len(rows))
	for _, row := range rows {
		if seen[row.ProviderID] {
			continue
		}
		seen[row.ProviderID] = true
		kept = append(kept, row)
	}
	return kept
}

// ids returns the provider ids of the rows, fetching on first use.
func (s ccflareRowSource) ids() []string {
	if s.rows == nil {
		return nil
	}
	rows := s.rows()
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ProviderID
	}
	return ids
}

// collectors returns one Claude-family collector per row. Each returns the
// row already fetched, so running it again or later never reaches the proxy.
func (s ccflareRowSource) collectors() []ClaudeProfileCollector {
	if s.rows == nil {
		return nil
	}
	rows := s.rows()
	collectors := make([]ClaudeProfileCollector, len(rows))
	for i, row := range rows {
		collectors[i] = ClaudeProfileCollector{
			ID:        row.ProviderID,
			Label:     row.Label,
			Collector: func(*string, int64) ProviderLimits { return row },
		}
	}
	return collectors
}
