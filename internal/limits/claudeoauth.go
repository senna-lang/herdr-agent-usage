/**
 * Cached Anthropic OAuth usage collection for Claude Code profiles.
 *
 * Claude Code's local statusLine cache and ~/.claude.json carry 5h and 7d
 * overall buckets, while model-scoped weekly buckets (e.g. "Fable 7d") are
 * exposed on Anthropic's /api/oauth/usage endpoint. This collector reuses
 * Claude Code's OAuth bearer token from `.credentials.json` against the pinned
 * endpoint (HTTPS only, no redirects) and caches only the resolved
 * ProviderLimits keyed by a one-way account digest — never the token.
 */
package limits

import (
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/providers/claude"
)

const (
	// claudeOAuthUsageURL is pinned. The bearer token is only ever sent to
	// this host, and the client refuses to follow redirects away from it.
	claudeOAuthUsageURL = "https://api.anthropic.com/api/oauth/usage"

	claudeOAuthBetaHeader = "oauth-2025-04-20"
	claudeOAuthUserAgent  = "claude-code/2.1.346"

	// A successful OAuth usage reading is reused for three minutes so routine
	// panel refreshes stay off the network.
	claudeOAuthSuccessTTLMs = 180_000
	// A failed attempt backs off for ten minutes (e.g. transient 429 or outage).
	claudeOAuthFailureTTLMs = 600_000
	// Preserved model-scoped windows from the last good fetch stay reusable
	// onto fresher statusLine snapshots for up to one hour during a transient
	// refresh failure.
	claudeOAuthPreservedMaxAgeMs = 60 * 60_000
)

// ClaudeOAuthUsage is the normalized window set returned by Anthropic's
// /api/oauth/usage endpoint.
type ClaudeOAuthUsage struct {
	Primary   *LimitWindow
	Secondary *LimitWindow
	Tertiary  *LimitWindow
	Extra     []*LimitWindow
}

// claudeOAuthHTTPClient never follows a redirect, so the bearer token cannot
// be replayed to a host this collector did not choose.
func claudeOAuthHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func fetchClaudeOAuthUsage(accessToken string) (*ClaudeOAuthUsage, error) {
	return fetchClaudeOAuthUsageFrom(claudeOAuthHTTPClient(), claudeOAuthUsageURL, accessToken)
}

func fetchClaudeOAuthUsageFrom(client *http.Client, endpoint, accessToken string) (*ClaudeOAuthUsage, error) {
	request, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+accessToken)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("anthropic-beta", claudeOAuthBetaHeader)
	request.Header.Set("User-Agent", claudeOAuthUserAgent)

	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()

	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", response.StatusCode)
	}
	return parseClaudeOAuthUsage(body)
}

func parseClaudeOAuthUsage(body []byte) (*ClaudeOAuthUsage, error) {
	primary, secondary, tertiary, extra, ok := claudeWindowsFromUsagePayload(body)
	if !ok {
		return nil, fmt.Errorf("oauth usage response had no usable windows")
	}
	return &ClaudeOAuthUsage{
		Primary:   primary,
		Secondary: secondary,
		Tertiary:  tertiary,
		Extra:     extra,
	}, nil
}

func claudeOAuthQuotaCache(cachePath string) quotaCache {
	return quotaCache{
		path:         func() string { return cachePath },
		successTTLMs: claudeOAuthSuccessTTLMs,
		failureTTLMs: claudeOAuthFailureTTLMs,
	}
}

func hasClaudeOAuthWindows(usage *ClaudeOAuthUsage) bool {
	if usage == nil {
		return false
	}
	if usage.Primary != nil || usage.Secondary != nil || usage.Tertiary != nil {
		return true
	}
	for _, w := range usage.Extra {
		if w != nil {
			return true
		}
	}
	return false
}

func hasScopedWindows(pl *ProviderLimits) bool {
	if pl == nil {
		return false
	}
	if pl.Tertiary != nil {
		return true
	}
	for _, w := range pl.Extra {
		if w != nil {
			return true
		}
	}
	return false
}

// preservedScopedSnapshot returns the last good reading's scoped windows for
// this same account when observed within claudeOAuthPreservedMaxAgeMs. Its
// FetchedAtMs remains the original observation time so elapsed-window expiry
// checks against the real observation rather than the failed refresh time.
func preservedScopedSnapshot(previous quotaCacheEntry, accountID string, nowMs int64) *ProviderLimits {
	if previous.AccountID != accountID || previous.Limits == nil {
		return nil
	}
	observedMs := previous.Limits.FetchedAtMs
	if observedMs <= 0 || nowMs < observedMs || nowMs-observedMs > claudeOAuthPreservedMaxAgeMs {
		return nil
	}
	if !hasScopedWindows(previous.Limits) {
		return nil
	}
	copyLimits := *previous.Limits
	copyLimits.FetchedAtMs = observedMs
	return &copyLimits
}

func collectClaudeOAuthUsage(
	nowMs int64,
	creds *claude.OAuthCredentials,
	cachePath string,
	fetchFn func(string) (*ClaudeOAuthUsage, error),
) (fresh *ProviderLimits, preservedScoped *ProviderLimits) {
	if creds == nil || creds.AccessToken == "" {
		return nil, nil
	}
	accountID := claude.OAuthCredentialID(creds)
	if accountID == "" {
		return nil, nil
	}

	cache := claudeOAuthQuotaCache(cachePath)
	var previous quotaCacheEntry
	if cachePath != "" {
		previous, _ = cache.read()
		if cached, ok := cache.replay(previous, accountID, nowMs); ok {
			if previous.Outcome == quotaOutcomeFetched {
				return &cached, nil
			}
			if previous.Outcome == quotaOutcomeFailed {
				return nil, preservedScopedSnapshot(previous, accountID, nowMs)
			}
		}
	}

	// Token is already expired; skip the network call and only fall back to
	// any still-valid preserved scoped windows.
	if creds.ExpiresAtMs > 0 && nowMs >= creds.ExpiresAtMs {
		return nil, preservedScopedSnapshot(previous, accountID, nowMs)
	}

	if fetchFn == nil {
		fetchFn = fetchClaudeOAuthUsage
	}
	usage, err := fetchFn(creds.AccessToken)
	if err != nil || !hasClaudeOAuthWindows(usage) {
		if cachePath != "" {
			cache.save(quotaCacheEntry{
				FetchedAtMs: nowMs,
				AccountID:   accountID,
				Outcome:     quotaOutcomeFailed,
				Failure: &ProviderLimits{
					ProviderID:  "claude",
					Label:       "Claude",
					Source:      "none",
					FetchedAtMs: nowMs,
				},
				Limits: preservedQuotaSnapshot(previous, accountID),
			})
		}
		return nil, preservedScopedSnapshot(previous, accountID, nowMs)
	}

	pl := ProviderLimits{
		ProviderID:  "claude",
		Label:       "Claude",
		Primary:     usage.Primary,
		Secondary:   usage.Secondary,
		Tertiary:    usage.Tertiary,
		Extra:       usage.Extra,
		Source:      "claude oauth usage",
		FetchedAtMs: nowMs,
	}
	if cachePath != "" {
		cache.save(quotaCacheEntry{
			FetchedAtMs: nowMs,
			AccountID:   accountID,
			Outcome:     quotaOutcomeFetched,
			Limits:      &pl,
		})
	}
	return &pl, nil
}

// mergeClaudeScopedWindows attaches OAuth model-scoped buckets (Tertiary and
// Extra) onto a fresher primary/secondary reading (such as statusLine) that
// lacks them. Each attached window is checked for expiry against the OAuth
// snapshot's own observation time rather than inheriting out.FetchedAtMs.
func mergeClaudeScopedWindows(out *ProviderLimits, oauthFresh, oauthPreserved *ProviderLimits, nowMs int64) {
	if out == nil || out.Tertiary != nil || len(out.Extra) > 0 {
		return
	}
	var scopedSource *ProviderLimits
	switch {
	case hasScopedWindows(oauthFresh):
		scopedSource = oauthFresh
	case hasScopedWindows(oauthPreserved):
		scopedSource = oauthPreserved
	default:
		return
	}
	if scopedSource.Tertiary != nil {
		out.Tertiary = expireWindowAt(scopedSource.Tertiary, scopedSource.FetchedAtMs, nowMs)
	}
	if len(scopedSource.Extra) > 0 {
		extra := make([]*LimitWindow, len(scopedSource.Extra))
		for i, w := range scopedSource.Extra {
			extra[i] = expireWindowAt(w, scopedSource.FetchedAtMs, nowMs)
		}
		out.Extra = extra
	}
}
