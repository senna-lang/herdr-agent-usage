/**
 * better-ccflare as a Claude quota source: fetch, parse and map.
 *
 * Behind a better-ccflare proxy (https://github.com/tombii/better-ccflare)
 * one machine uses several Anthropic subscriptions through one base URL, and
 * no local file records any account's quota. The proxy already polls each
 * account's subscription usage and serves it at GET <url>/api/accounts, so
 * this collector turns that one response into one Claude-family row per
 * proxy account. The endpoint is read without credentials: the response
 * carries only token status fields, none of which are read here.
 *
 * The proxy is load-sensitive, so every fetch goes through the shared
 * multi-account cache in ccflarecache.go: at most one request per TTL per
 * machine, and a failure replays its own state instead of the old readings.
 * This file owns the wire format, the mapping onto ProviderLimits and the
 * error classes a failure row names; it never puts the URL or a response
 * body into a note.
 */
package limits

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// The usage windows the proxy reports are fixed-length subscription
	// windows; the lengths are display hints, the countdown comes from the
	// reported reset timestamps.
	ccflareFiveHourWindowMinutes = 5 * 60
	ccflareWeeklyWindowMinutes   = 7 * 24 * 60

	ccflareFetchTimeout = 15 * time.Second
	// ccflareMaxBodyBytes bounds a hostile or misconfigured endpoint; a real
	// account list is a few kilobytes. A body cut off at the bound is not
	// valid JSON and surfaces as "invalid response".
	ccflareMaxBodyBytes = 4 << 20

	ccflareFamily     = "claude"
	ccflareSource     = "ccflare"
	ccflareGroupLabel = "Claude (ccflare)"
	// ccflareFallbackProviderID names the single row shown when no account
	// is known (first fetch failed, or the URL is unusable).
	ccflareFallbackProviderID = "claude-ccflare"
	ccflareFallbackLabel      = "ccflare"

	ccflareInvalidURLNote = "[ccflare] url is invalid"
)

// CollectCcflareOptions injects every dependency, so no test reaches the
// network or the developer's real cache.
type CollectCcflareOptions struct {
	// URL is the [ccflare] url as configured. Empty disables the source.
	URL string
	// Fetch returns the raw /api/accounts body for a normalized base URL.
	// nil uses the real HTTP fetch.
	Fetch func(baseURL string) ([]byte, error)
	// CachePath overrides the cache file. "" means the default
	// (USAGEBAR_CCFLARE_CACHE_PATH, else historyBaseDir()/ccflare-accounts.json).
	CachePath string
}

// errCcflareInvalidResponse marks a body that is not the account array the
// proxy is documented to serve.
var errCcflareInvalidResponse = errors.New("invalid response")

// ccflareHTTPStatusError is a non-2xx answer. It is typed so the failure
// class is read from the code, never recovered from message text.
type ccflareHTTPStatusError struct{ Code int }

func (e *ccflareHTTPStatusError) Error() string { return "HTTP " + strconv.Itoa(e.Code) }

// CollectCcflareAccounts returns one claude-family row per proxy account,
// served from the cache while it is fresh. An unusable URL or a failed fetch
// yields the failure rows the spec defines instead of an empty result, so
// the user sees why the source shows nothing. An empty URL returns nil and
// never touches the network or the cache.
func CollectCcflareAccounts(nowMs int64, opts CollectCcflareOptions) []ProviderLimits {
	raw := strings.TrimSpace(opts.URL)
	if raw == "" {
		return nil
	}
	baseURL, ok := ccflareBaseURL(raw)
	if !ok {
		return []ProviderLimits{ccflareUnknownAccountRow(nowMs, ccflareInvalidURLNote)}
	}

	cache := newCcflareCache(opts.CachePath)
	urlKey := ccflareURLKey(baseURL)
	entry, _ := cache.read()
	if rows, fresh := ccflareReplay(entry, urlKey, nowMs); fresh {
		return rows
	}

	// Stale: one process refreshes, the others wait and replay its result.
	// The re-read after taking the lock is what keeps concurrent pane events
	// down to a single request.
	release := cache.lock()
	defer release()
	entry, _ = cache.read()
	if rows, fresh := ccflareReplay(entry, urlKey, nowMs); fresh {
		return rows
	}

	fetch := opts.Fetch
	if fetch == nil {
		fetch = fetchCcflareAccounts
	}
	return ccflareRefresh(cache, fetch, baseURL, urlKey, entry, nowMs)
}

// ccflareBaseURL validates the configured URL and strips trailing slashes.
// Only http(s) with a host is accepted, so a typo can never become a request
// to an unintended scheme.
func ccflareBaseURL(raw string) (string, bool) {
	base := strings.TrimRight(strings.TrimSpace(raw), "/")
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", false
	}
	return base, true
}

// ccflareReplay serves a still-fresh cache entry. A failed entry replays its
// own failure state — never the readings preserved beside it — so repeated
// failures cannot copy an old window forward.
func ccflareReplay(entry ccflareCacheEntry, urlKey string, nowMs int64) ([]ProviderLimits, bool) {
	if !entry.fresh(urlKey, nowMs) {
		return nil, false
	}
	if entry.Outcome == quotaOutcomeFailed {
		return ccflareFailureRows(entry.Rows, entry.Failure, entry.FetchedAtMs), true
	}
	rows := slices.Clone(entry.Rows)
	for i := range rows {
		rows[i].FetchedAtMs = entry.FetchedAtMs
	}
	return rows, true
}

// ccflareRefresh performs the one fetch, records its outcome and returns the
// rows for it. previous is the (stale) entry read under the lock.
func ccflareRefresh(cache ccflareCache, fetch func(string) ([]byte, error), baseURL, urlKey string, previous ccflareCacheEntry, nowMs int64) []ProviderLimits {
	body, err := fetch(baseURL)
	var rows []ProviderLimits
	if err == nil {
		rows, err = parseCcflareAccounts(body, nowMs)
	}
	if err != nil {
		class := ccflareFailureClass(err)
		entry := ccflareCacheEntry{
			FetchedAtMs: nowMs,
			URLKey:      urlKey,
			Outcome:     quotaOutcomeFailed,
			// The last good rows only keep account identities stable across a
			// blip; they are kept for this same proxy and for no other.
			Rows:    ccflarePreservedRows(previous, urlKey),
			Failure: class,
		}
		cache.save(entry)
		return ccflareFailureRows(entry.Rows, class, nowMs)
	}
	cache.save(ccflareCacheEntry{FetchedAtMs: nowMs, URLKey: urlKey, Outcome: quotaOutcomeFetched, Rows: rows})
	return rows
}

// ccflarePreservedRows is the last good account list of the same proxy. An
// entry measured against another URL must never lend its accounts.
func ccflarePreservedRows(previous ccflareCacheEntry, urlKey string) []ProviderLimits {
	if previous.URLKey != urlKey {
		return nil
	}
	return previous.Rows
}

// ccflareFailureClass names what went wrong from the error's type, never
// from its text: the text of a transport error embeds the request URL, which
// a note must not show.
func ccflareFailureClass(err error) string {
	var status *ccflareHTTPStatusError
	var netErr net.Error
	switch {
	case errors.As(err, &status):
		return status.Error()
	case errors.Is(err, errCcflareInvalidResponse):
		return errCcflareInvalidResponse.Error()
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return "timeout"
	default:
		return "connection failed"
	}
}

// ccflareFailureRows is what a failed attempt shows: one row per known
// account with its identity but no window, or a single generic row when no
// account is known yet. Windows are never carried over; a failure has proven
// nothing about the quota.
func ccflareFailureRows(known []ProviderLimits, class string, fetchedAtMs int64) []ProviderLimits {
	note := "ccflare unreachable: " + class
	if len(known) == 0 {
		return []ProviderLimits{ccflareUnknownAccountRow(fetchedAtMs, note)}
	}
	rows := make([]ProviderLimits, 0, len(known))
	for _, account := range known {
		rows = append(rows, ProviderLimits{
			ProviderID:   account.ProviderID,
			Label:        account.Label,
			Family:       account.Family,
			GroupLabel:   account.GroupLabel,
			AccountLabel: account.AccountLabel,
			ProfileID:    account.ProfileID,
			ProfileLabel: account.ProfileLabel,
			Account:      account.Account,
			Source:       account.Source,
			Configured:   account.Configured,
			FetchedAtMs:  fetchedAtMs,
			Note:         strPtr(note),
		})
	}
	return rows
}

// ccflareUnknownAccountRow is the single row for "the source is configured
// but no account is known".
func ccflareUnknownAccountRow(fetchedAtMs int64, note string) ProviderLimits {
	return ProviderLimits{
		ProviderID:  ccflareFallbackProviderID,
		Label:       ccflareFallbackLabel,
		Family:      ccflareFamily,
		Source:      ccflareSource,
		Configured:  true,
		FetchedAtMs: fetchedAtMs,
		Note:        strPtr(note),
	}
}

// ccflareHTTPClient never follows a redirect: the proxy URL is the one host
// the user chose, and a redirect would send the request somewhere they did
// not.
func ccflareHTTPClient() *http.Client {
	return &http.Client{
		Timeout: ccflareFetchTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func fetchCcflareAccounts(baseURL string) ([]byte, error) {
	return fetchCcflareAccountsWith(ccflareHTTPClient(), baseURL)
}

// fetchCcflareAccountsWith issues the single credential-less GET. The client
// is a parameter so a test can substitute the transport without a socket.
func fetchCcflareAccountsWith(client *http.Client, baseURL string) ([]byte, error) {
	request, err := http.NewRequest(http.MethodGet, baseURL+"/api/accounts", nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, &ccflareHTTPStatusError{Code: response.StatusCode}
	}
	return io.ReadAll(io.LimitReader(response.Body, ccflareMaxBodyBytes))
}

// ccflareText reads a JSON string and silently yields "" for any other type.
// It is used for the scope fields whose real type the observed responses
// never showed (only null), so an unexpected shape there cannot fail the
// whole account list.
type ccflareText string

func (t *ccflareText) UnmarshalJSON(raw []byte) error {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		*t = ccflareText(s)
	}
	return nil
}

// The wire types read only the fields the mapping needs; everything else in
// the response, unknown kinds included, is ignored by encoding/json.
type ccflareAccountWire struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Provider  string            `json:"provider"`
	Paused    bool              `json:"paused"`
	UsageData *ccflareUsageWire `json:"usageData"`
}

type ccflareUsageWire struct {
	FiveHour *ccflareWindowWire `json:"five_hour"`
	SevenDay *ccflareWindowWire `json:"seven_day"`
	Limits   []ccflareLimitWire `json:"limits"`
}

type ccflareWindowWire struct {
	Utilization        *float64 `json:"utilization"`
	UtilizationPrecise *float64 `json:"utilization_precise"`
	ResetsAt           string   `json:"resets_at"`
}

type ccflareLimitWire struct {
	Kind           string            `json:"kind"`
	Group          string            `json:"group"`
	Scope          *ccflareScopeWire `json:"scope"`
	Percent        *float64          `json:"percent"`
	PercentPrecise *float64          `json:"percent_precise"`
	ResetsAt       string            `json:"resets_at"`
}

type ccflareScopeWire struct {
	Model   *ccflareScopeModelWire `json:"model"`
	Surface ccflareText            `json:"surface"`
}

type ccflareScopeModelWire struct {
	ID          ccflareText `json:"id"`
	DisplayName ccflareText `json:"display_name"`
}

// parseCcflareAccounts maps the /api/accounts body to one row per Anthropic
// account, in response order. Anything that is not a JSON array is an
// invalid response, which includes a bare null.
func parseCcflareAccounts(body []byte, fetchedAtMs int64) ([]ProviderLimits, error) {
	var accounts []ccflareAccountWire
	if err := json.Unmarshal(body, &accounts); err != nil || accounts == nil {
		return nil, errCcflareInvalidResponse
	}
	rows := make([]ProviderLimits, 0, len(accounts))
	seen := map[string]bool{}
	for _, account := range accounts {
		if account.Provider != "anthropic" {
			continue
		}
		row, ok := ccflareAccountRow(account, fetchedAtMs)
		// An id with nothing usable left after sanitizing cannot name a row,
		// and a repeated id would collide on ProviderID; both are skipped.
		if !ok || seen[row.ProviderID] {
			continue
		}
		seen[row.ProviderID] = true
		rows = append(rows, row)
	}
	return rows, nil
}

func ccflareAccountRow(account ccflareAccountWire, fetchedAtMs int64) (ProviderLimits, bool) {
	id := ccflareSanitizeID(account.ID)
	if id == "" {
		return ProviderLimits{}, false
	}
	providerID := "claude-ccflare-" + id
	name := strings.TrimSpace(account.Name)
	if name == "" {
		// An unnamed account still needs a distinguishing label.
		name = ccflareShortID(account.ID, 8)
	}
	row := ProviderLimits{
		ProviderID:   providerID,
		Label:        "ccflare " + name,
		Family:       ccflareFamily,
		GroupLabel:   ccflareGroupLabel,
		AccountLabel: name,
		ProfileID:    providerID,
		ProfileLabel: name,
		// The proxy's own account id: an opaque join key that cannot equal
		// a local Claude account key, so same-account folding never merges a
		// proxy row into a local one.
		Account:     account.ID,
		Source:      ccflareSource,
		Configured:  true,
		FetchedAtMs: fetchedAtMs,
	}
	if account.Paused {
		row.Note = strPtr("paused in ccflare")
	}
	if account.UsageData == nil {
		row.NoReadingYet = true
		return row, true
	}
	usage := account.UsageData
	row.Primary = ccflareWindow(usage.FiveHour, ccflareFiveHourWindowMinutes)
	row.Secondary = ccflareWindow(usage.SevenDay, ccflareWeeklyWindowMinutes)
	if row.Secondary == nil {
		row.Secondary = ccflareWeeklyAllFallback(usage.Limits)
	}
	row.Extra = ccflareScopedWindows(usage.Limits)
	return row, true
}

// ccflareWindow maps a five_hour/seven_day object; null maps to no window.
func ccflareWindow(w *ccflareWindowWire, windowMinutes int) *LimitWindow {
	if w == nil {
		return nil
	}
	return ccflareBuildWindow(w.UtilizationPrecise, w.Utilization, w.ResetsAt, &windowMinutes)
}

// ccflareWeeklyAllFallback covers a response whose seven_day object is
// missing: the overall weekly limit is also listed in limits[].
func ccflareWeeklyAllFallback(limits []ccflareLimitWire) *LimitWindow {
	for _, limit := range limits {
		if limit.Kind == "weekly_all" {
			minutes := ccflareWeeklyWindowMinutes
			return ccflareBuildWindow(limit.PercentPrecise, limit.Percent, limit.ResetsAt, &minutes)
		}
	}
	return nil
}

// ccflareScopedWindows turns every weekly_scoped limit into a named extra
// window, in response order. is_active is deliberately not a filter: an
// inactive scoped limit still has a quota the user may want to see.
func ccflareScopedWindows(limits []ccflareLimitWire) []NamedWindow {
	var extras []NamedWindow
	usedIDs := map[string]bool{}
	ordinal := 0
	for _, limit := range limits {
		if limit.Kind != "weekly_scoped" {
			continue
		}
		ordinal++
		var minutes *int
		if limit.Group == "weekly" {
			m := ccflareWeeklyWindowMinutes
			minutes = &m
		}
		window := ccflareBuildWindow(limit.PercentPrecise, limit.Percent, limit.ResetsAt, minutes)
		if window == nil {
			continue
		}
		text := ccflareScopeText(limit.Scope)
		if text == "" {
			text = strconv.Itoa(ordinal)
		}
		slug := ccflareSlug(text)
		if slug == "" {
			// Text with no ASCII letters or digits (e.g. only symbols) slugs
			// to nothing; the ordinal keeps the ID valid kebab-case.
			slug = strconv.Itoa(ordinal)
		}
		extras = append(extras, NamedWindow{
			ID:     ccflareUniqueID("weekly-scoped-"+slug, usedIDs),
			Label:  text + " 7d",
			Window: *window,
		})
	}
	return extras
}

// ccflareScopeText is the human name of what a scoped limit covers: the
// model's display name, else its id, else the surface.
func ccflareScopeText(scope *ccflareScopeWire) string {
	if scope == nil {
		return ""
	}
	var candidates []string
	if scope.Model != nil {
		candidates = append(candidates, string(scope.Model.DisplayName), string(scope.Model.ID))
	}
	candidates = append(candidates, string(scope.Surface))
	for _, candidate := range candidates {
		if trimmed := strings.TrimSpace(candidate); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// ccflareUniqueID returns base, or base-2, base-3, … when taken, so two
// scoped limits that slug alike stay distinguishable and stable.
func ccflareUniqueID(base string, used map[string]bool) string {
	id := base
	for n := 2; used[id]; n++ {
		id = base + "-" + strconv.Itoa(n)
	}
	used[id] = true
	return id
}

// ccflareBuildWindow converts one reported window. The precise percentage
// wins when present; a window with neither percentage is absent, never 0%,
// because a zero would claim an unmeasured window is empty. An unparsable
// reset only drops the countdown, not the window.
func ccflareBuildWindow(precise, plain *float64, resetsAt string, windowMinutes *int) *LimitWindow {
	percent := precise
	if percent == nil {
		percent = plain
	}
	if percent == nil {
		return nil
	}
	window := &LimitWindow{
		UsedPercentage: min(max(*percent, 0), 100),
		WindowMinutes:  windowMinutes,
	}
	if parsed, err := time.Parse(time.RFC3339Nano, resetsAt); err == nil {
		resets := parsed.Unix()
		window.ResetsAt = &resets
	}
	return window
}

// ccflareSanitizeID lowercases the id and drops every character outside
// [a-z0-9-], so it is safe inside a ProviderID.
func ccflareSanitizeID(id string) string {
	var out strings.Builder
	for _, r := range id {
		switch {
		case r >= 'A' && r <= 'Z':
			out.WriteRune(r + ('a' - 'A'))
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-':
			out.WriteRune(r)
		}
	}
	return out.String()
}

// ccflareSlug turns display text into kebab-case: every run of characters
// outside [a-z0-9] becomes one dash, with no leading or trailing dash.
func ccflareSlug(text string) string {
	var out strings.Builder
	pendingDash := false
	for _, r := range strings.ToLower(text) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if pendingDash && out.Len() > 0 {
				out.WriteByte('-')
			}
			pendingDash = false
			out.WriteRune(r)
		} else {
			pendingDash = true
		}
	}
	return out.String()
}

func ccflareShortID(s string, n int) string {
	runes := []rune(s)
	if len(runes) > n {
		runes = runes[:n]
	}
	return string(runes)
}
