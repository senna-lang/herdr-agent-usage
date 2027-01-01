/**
 * better-ccflare (https://github.com/tombii/better-ccflare) as an optional
 * Claude quota source.
 *
 * A better-ccflare proxy spreads one machine's Claude traffic over several
 * Anthropic accounts, and no local file records their quotas. The proxy serves
 * them at GET <url>/api/accounts, and this adapter turns that response into
 * one Claude-family row per Anthropic account. It does not say which account
 * served a pane.
 *
 * The request carries no credentials and follows no redirect. No note ever
 * contains the URL, the host or a response body. Fetches are rate limited
 * through ccflarecache.go.
 */
package limits

import (
	"cmp"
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
	"unicode"
)

const (
	ccflareSource = "better-ccflare"
	// ccflareRowName prefixes every row label, and alone labels the row shown
	// when no account is known.
	ccflareRowName = "ccflare"
	ccflareRowID   = "claude-ccflare"
	// ccflareCacheNote is shown when the cache cannot be locked or written, and
	// so no request was made.
	ccflareCacheNote = "ccflare: cache unavailable"

	ccflareFetchTimeout = 15 * time.Second
	// A real account list is a few kilobytes. A body cut off at this bound no
	// longer parses and is reported as an invalid response.
	ccflareMaxBodyBytes = 4 << 20
)

// CollectCcflareOptions configures one collection from a better-ccflare proxy.
type CollectCcflareOptions struct {
	// URL is the configured proxy URL. Empty disables the source.
	URL string
	// CachePath overrides the cache file.
	CachePath string
	// Fetch returns the /api/accounts body for a validated base URL. Nil uses
	// the HTTP client.
	Fetch func(baseURL string) ([]byte, error)
}

var errCcflareInvalidResponse = errors.New("invalid response")

// ccflareStatusError is a non-2xx answer.
type ccflareStatusError int

func (e ccflareStatusError) Error() string { return "HTTP " + strconv.Itoa(int(e)) }

// CollectCcflareAccounts returns one Claude row per Anthropic account of the
// proxy, from the shared cache while it is fresh. A failure returns the known
// accounts without windows and a note. An empty URL returns nil without
// touching the cache or the network.
func CollectCcflareAccounts(nowMs int64, opts CollectCcflareOptions) []ProviderLimits {
	raw := strings.TrimSpace(opts.URL)
	if raw == "" {
		return nil
	}
	baseURL, ok := ccflareBaseURL(raw)
	if !ok {
		return ccflareRowsWithoutWindows(nil, "[ccflare] url is invalid", nowMs)
	}

	cache := newCcflareCache(opts.CachePath, baseURL)
	entry := cache.read()
	if entry.fresh(nowMs) {
		return entry.Rows
	}
	release, err := cache.lock()
	if err != nil {
		// Fetching unlocked would let every concurrent collector hit the proxy.
		return ccflareRowsWithoutWindows(entry.Rows, ccflareCacheNote, nowMs)
	}
	defer release()
	// Another process may have refreshed the entry while this one waited.
	if entry = cache.read(); entry.fresh(nowMs) {
		return entry.Rows
	}
	// A result that cannot be stored would make every refresh hit the proxy, so
	// prove the cache writable first.
	if err := cache.save(entry); err != nil {
		return ccflareRowsWithoutWindows(entry.Rows, ccflareCacheNote, nowMs)
	}

	fetch := opts.Fetch
	if fetch == nil {
		fetch = fetchCcflareAccounts
	}
	body, err := fetch(baseURL)
	var rows []ProviderLimits
	if err == nil {
		rows, err = parseCcflareAccounts(body, nowMs)
	}
	if err != nil {
		// Old readings are dropped. Only the account names survive a failure.
		rows = ccflareRowsWithoutWindows(entry.Rows, ccflareFailureNote(err), nowMs)
	}
	// Writability was checked above; a failure since then costs one request.
	_ = cache.save(ccflareCacheEntry{FetchedAtMs: nowMs, Failed: err != nil, Rows: rows})
	return rows
}

// ccflareBaseURL accepts a plain http(s) URL only. Userinfo would be sent as
// credentials, and a query or fragment would swallow the API path.
func ccflareBaseURL(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || strings.ContainsAny(raw, "?#") {
		return "", false
	}
	return strings.TrimRight(u.String(), "/"), true
}

func fetchCcflareAccounts(baseURL string) ([]byte, error) {
	client := &http.Client{
		Timeout: ccflareFetchTimeout,
		// The configured URL is the only host this source may contact.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	response, err := client.Get(baseURL + "/api/accounts")
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, ccflareStatusError(response.StatusCode)
	}
	return io.ReadAll(io.LimitReader(response.Body, ccflareMaxBodyBytes))
}

// ccflareFailureNote classifies by error type only: the text of a transport
// error contains the request URL.
func ccflareFailureNote(err error) string {
	var status ccflareStatusError
	var netErr net.Error
	switch {
	case errors.As(err, &status):
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			return "ccflare: access denied (" + status.Error() + ")"
		}
		return "ccflare: " + status.Error()
	case errors.Is(err, errCcflareInvalidResponse):
		return "ccflare: invalid response"
	case errors.As(err, &netErr) && netErr.Timeout():
		return "ccflare: timeout"
	default:
		return "ccflare: connection failed"
	}
}

// ccflareRow is the identity of one proxy row, without any reading.
func ccflareRow(providerID, label, account string, nowMs int64) ProviderLimits {
	return ProviderLimits{
		ProviderID: providerID,
		// Label is what grouped and lone rows both print, so it names the proxy.
		Label:  label,
		Family: claudeFamily,
		// The proxy's account id never equals a local Claude account key, so a
		// proxy row is never folded into a local one.
		Account:     account,
		Source:      ccflareSource,
		Configured:  true,
		FetchedAtMs: nowMs,
	}
}

// ccflareRowsWithoutWindows keeps the known account identities and replaces
// everything measured with note. With no known account it returns one row.
func ccflareRowsWithoutWindows(known []ProviderLimits, note string, nowMs int64) []ProviderLimits {
	if len(known) == 0 {
		known = []ProviderLimits{{ProviderID: ccflareRowID, Label: ccflareRowName}}
	}
	rows := make([]ProviderLimits, 0, len(known))
	for _, k := range known {
		row := ccflareRow(k.ProviderID, k.Label, k.Account, nowMs)
		row.Note = &note
		rows = append(rows, row)
	}
	ccflareIdentifyLoneRow(rows)
	return rows
}

// ccflareIdentifyLoneRow puts a single account's name in Identity: a lone row
// is headed by its family only. Several rows are titled by name already, and
// the row shown without a known account has none.
func ccflareIdentifyLoneRow(rows []ProviderLimits) {
	if len(rows) == 1 && rows[0].Account != "" {
		rows[0].Identity = rows[0].Label
	}
}

type ccflareAccountWire struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Paused   bool   `json:"paused"`
	// UsageData stays raw because its shape depends on the provider.
	UsageData json.RawMessage `json:"usageData"`
}

// parseCcflareAccounts maps the /api/accounts array to rows ordered by name,
// then account id: the proxy orders them by request count, which changes.
func parseCcflareAccounts(body []byte, nowMs int64) ([]ProviderLimits, error) {
	var accounts []ccflareAccountWire
	if err := json.Unmarshal(body, &accounts); err != nil || accounts == nil {
		return nil, errCcflareInvalidResponse
	}
	rows := make([]ProviderLimits, 0, len(accounts))
	seen := map[string]bool{}
	for _, account := range accounts {
		id := strings.TrimSpace(account.ID)
		if account.Provider != "anthropic" || id == "" || seen[id] {
			continue
		}
		seen[id] = true

		name := ccflarePrintable(account.Name)
		if name == "" {
			short := []rune(ccflarePrintable(id))
			name = string(short[:min(len(short), 8)])
		}
		row := ccflareRow(ccflareRowID+"-"+id, ccflareRowName+" "+name, id, nowMs)
		if account.Paused {
			row.Note = strPtr("paused in ccflare")
		}

		// usageData is Anthropic's usage response as the proxy last polled it.
		var usage *claudeUsagePayload
		if len(account.UsageData) > 0 && json.Unmarshal(account.UsageData, &usage) != nil {
			return nil, errCcflareInvalidResponse
		}
		if usage == nil {
			row.NoReadingYet = true
		} else {
			row.Windows = ccflareWindows(usage)
			// The proxy's reading is older than this request, by an unknown
			// amount. A window that has reset by now was read before the reset.
			for i := range row.Windows {
				row.Windows[i] = expireWindowAt(row.Windows[i], 0, nowMs)
			}
		}
		rows = append(rows, row)
	}
	// Every label has the same prefix, so this orders by name.
	slices.SortFunc(rows, func(a, b ProviderLimits) int {
		return cmp.Or(strings.Compare(a.Label, b.Label), strings.Compare(a.Account, b.Account))
	})
	ccflareIdentifyLoneRow(rows)
	return rows, nil
}

// ccflarePrintable drops control characters: the text comes over the network
// and is printed to a terminal.
func ccflarePrintable(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s))
}

// ccflareWindows applies the native Claude mapping, so a meter has the same
// id, scope, slot and duration whether it was read directly or via the proxy.
func ccflareWindows(usage *claudeUsagePayload) []LimitWindow {
	primary, secondary, tertiary, extra, _ := claudeWindowsFromPayload(usage)
	windows := claudeWindows(primary, secondary, tertiary, extra)
	ccflareIdentifyScoped(windows)
	return windows
}

// ccflareIdentifyScoped gives a model pool without a model id a meter id from
// its name, never from its position. Pools that would share an id get none.
func ccflareIdentifyScoped(windows []LimitWindow) {
	count := map[string]int{}
	for i := range windows {
		w := &windows[i]
		if w.Scope == nil {
			continue
		}
		if w.ID == "" {
			words := strings.FieldsFunc(strings.ToLower(w.Scope.Label), func(r rune) bool {
				return !unicode.IsLetter(r) && !unicode.IsDigit(r)
			})
			if len(words) > 0 {
				w.ID = "anthropic:7d:" + strings.Join(words, "-")
			}
		}
		count[w.ID]++
	}
	for i := range windows {
		if windows[i].Scope != nil && count[windows[i].ID] > 1 {
			windows[i].ID = ""
		}
	}
}
