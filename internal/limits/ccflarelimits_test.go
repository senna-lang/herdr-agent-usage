/**
 * Tests for the better-ccflare quota source: parse, map, fetch and failure
 * classes.
 *
 * The property under test throughout: a window is only ever drawn from a
 * percentage the proxy actually reported, and every other case (null block,
 * missing percentage, bad body, transport error) yields no window plus a
 * note naming the class of failure — never a fabricated bar, and never the
 * proxy URL or response body.
 *
 * No test here reaches the network: the HTTP layer runs on a fake
 * RoundTripper, and all account names and ids are placeholders.
 */
package limits

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// ccflareNow is the pinned clock; the neighbouring kilolimits_test.go owns
// the package-wide nowMs.
const ccflareNow int64 = 1_800_000_000_000

// Placeholder account ids, never a real proxy's.
const ccflareIDA = "00000000-0000-4000-8000-00000000000a"
const ccflareIDB = "00000000-0000-4000-8000-00000000000b"

// ccflareResetEpoch is 2026-12-09T04:59:59Z, the reset in the wire sample
// (its fractional seconds are dropped).
var ccflareResetEpoch = time.Date(2026, 12, 9, 4, 59, 59, 0, time.UTC).Unix()

const ccflareSampleBody = `[
  {
    "id": "00000000-0000-4000-8000-00000000000a",
    "name": "account-a",
    "provider": "anthropic",
    "paused": false,
    "token_status": "valid",
    "usageData": {
      "five_hour": null,
      "seven_day": {"utilization": 26, "utilization_precise": 25.6, "resets_at": "2026-12-09T04:59:59.631162+00:00"},
      "limits": [
        {"kind": "weekly_all", "group": "weekly", "scope": null, "percent": 26, "percent_precise": 25.6,
         "resets_at": "2026-12-09T04:59:59.631162+00:00", "is_active": true},
        {"kind": "weekly_scoped", "group": "weekly",
         "scope": {"model": {"id": null, "display_name": "Fable"}, "surface": null},
         "percent": 0, "percent_precise": 0, "resets_at": "2026-12-09T04:59:59.631162+00:00", "is_active": false}
      ]
    }
  }
]`

func ccflareAccountJSON(id, name, usage string) string {
	return `{"id":"` + id + `","name":"` + name + `","provider":"anthropic","paused":false,"usageData":` + usage + `}`
}

// ccflareOne parses a single-account response and returns its only row.
func ccflareOne(t *testing.T, accountJSON string) ProviderLimits {
	t.Helper()
	rows, err := parseCcflareAccounts([]byte("["+accountJSON+"]"), ccflareNow)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1: %+v", len(rows), rows)
	}
	return rows[0]
}

func ccflareUsageOne(t *testing.T, usage string) ProviderLimits {
	t.Helper()
	return ccflareOne(t, ccflareAccountJSON(ccflareIDA, "account-a", usage))
}

func assertCcflareWindow(t *testing.T, name string, w *LimitWindow, wantUsed float64, wantMinutes int) {
	t.Helper()
	if w == nil {
		t.Fatalf("%s window missing", name)
	}
	if w.UsedPercentage != wantUsed {
		t.Fatalf("%s used = %v, want %v", name, w.UsedPercentage, wantUsed)
	}
	if w.WindowMinutes == nil || *w.WindowMinutes != wantMinutes {
		t.Fatalf("%s minutes = %v, want %d", name, w.WindowMinutes, wantMinutes)
	}
}

func TestParseCcflareAccounts_FullSample(t *testing.T) {
	rows, err := parseCcflareAccounts([]byte(ccflareSampleBody), ccflareNow)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows = %d, err = %v", len(rows), err)
	}
	row := rows[0]
	wantProviderID := "claude-ccflare-" + ccflareIDA
	identity := []struct{ field, got, want string }{
		{"Family", row.Family, "claude"},
		{"ProviderID", row.ProviderID, wantProviderID},
		{"Label", row.Label, "ccflare account-a"},
		{"GroupLabel", row.GroupLabel, "Claude (ccflare)"},
		{"AccountLabel", row.AccountLabel, "account-a"},
		{"ProfileID", row.ProfileID, wantProviderID},
		{"ProfileLabel", row.ProfileLabel, "account-a"},
		{"Account", row.Account, ccflareIDA},
		{"Source", row.Source, "ccflare"},
	}
	for _, c := range identity {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.field, c.got, c.want)
		}
	}
	if !row.Configured || row.NoReadingYet || row.Note != nil || row.FetchedAtMs != ccflareNow {
		t.Errorf("flags: configured=%v noReading=%v note=%v fetchedAt=%d", row.Configured, row.NoReadingYet, row.Note, row.FetchedAtMs)
	}
	if row.Primary != nil {
		t.Errorf("five_hour is null, Primary = %+v", row.Primary)
	}
	assertCcflareWindow(t, "Secondary", row.Secondary, 25.6, 10080)
	if row.Secondary.ResetsAt == nil || *row.Secondary.ResetsAt != ccflareResetEpoch {
		t.Errorf("Secondary reset = %v, want %d", row.Secondary.ResetsAt, ccflareResetEpoch)
	}
	if len(row.Extra) != 1 {
		t.Fatalf("Extra = %+v, want the Fable window only", row.Extra)
	}
	extra := row.Extra[0]
	if extra.ID != "weekly-scoped-fable" || extra.Label != "Fable 7d" {
		t.Errorf("extra id/label = %q/%q", extra.ID, extra.Label)
	}
	// An inactive scoped limit is still shown, with its real 0%.
	assertCcflareWindow(t, "Extra", &extra.Window, 0, 10080)
}

func TestParseCcflareAccounts_FiveHourPresentVersusNull(t *testing.T) {
	present := ccflareUsageOne(t, `{"five_hour":{"utilization":40,"utilization_precise":39.5,"resets_at":"2026-12-06T09:00:00.5+00:00"},"seven_day":null,"limits":[]}`)
	assertCcflareWindow(t, "Primary", present.Primary, 39.5, 300)
	want := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC).Unix()
	if present.Primary.ResetsAt == nil || *present.Primary.ResetsAt != want {
		t.Errorf("Primary reset = %v, want %d", present.Primary.ResetsAt, want)
	}

	absent := ccflareUsageOne(t, `{"five_hour":null,"seven_day":{"utilization":10,"resets_at":""},"limits":[]}`)
	if absent.Primary != nil {
		t.Errorf("null five_hour must map to no Primary, got %+v", absent.Primary)
	}
}

func TestParseCcflareAccounts_WeeklyAllFallbackWhenSevenDayNull(t *testing.T) {
	row := ccflareUsageOne(t, `{"five_hour":null,"seven_day":null,"limits":[
	  {"kind":"weekly_scoped","group":"weekly","scope":{"model":{"display_name":"Fable"}},"percent":5},
	  {"kind":"weekly_all","group":"weekly","percent":31,"percent_precise":30.5,"resets_at":"2026-12-09T04:59:59+00:00"},
	  {"kind":"weekly_all","group":"weekly","percent":99}]}`)
	assertCcflareWindow(t, "Secondary", row.Secondary, 30.5, 10080)
	if row.Secondary.ResetsAt == nil || *row.Secondary.ResetsAt != ccflareResetEpoch {
		t.Errorf("fallback reset = %v", row.Secondary.ResetsAt)
	}
	if len(row.Extra) != 1 || row.Extra[0].ID != "weekly-scoped-fable" {
		t.Errorf("Extra = %+v", row.Extra)
	}

	none := ccflareUsageOne(t, `{"five_hour":null,"seven_day":null,"limits":[]}`)
	if none.Secondary != nil {
		t.Errorf("no seven_day and no weekly_all must leave Secondary nil, got %+v", none.Secondary)
	}
}

func TestParseCcflareAccounts_UsageDataNullIsNoReadingYet(t *testing.T) {
	rows, err := parseCcflareAccounts([]byte(`[{"id":"`+ccflareIDA+`","name":"account-a","provider":"anthropic","usageData":null}]`), ccflareNow)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows = %d, err = %v", len(rows), err)
	}
	row := rows[0]
	if !row.NoReadingYet || row.HasWindows() {
		t.Errorf("usageData null: noReading=%v windows=%v", row.NoReadingYet, row.HasWindows())
	}
	if row.Status() != StatusNoData {
		t.Errorf("status = %v, want %v", row.Status(), StatusNoData)
	}
}

func TestParseCcflareAccounts_IgnoresUnknownKindsAndFields(t *testing.T) {
	row := ccflareUsageOne(t, `{"five_hour":null,"future_block":{"x":1},"seven_day":{"utilization":10,"extra_field":true},"limits":[
	  {"kind":"monthly_credit","group":"monthly","percent":77,"brand_new":[1,2]},
	  {"kind":"weekly_scoped","group":"weekly","scope":{"model":{"display_name":"Fable"},"unknown":1},"percent":3}]}`)
	assertCcflareWindow(t, "Secondary", row.Secondary, 10, 10080)
	if len(row.Extra) != 1 || row.Extra[0].ID != "weekly-scoped-fable" {
		t.Errorf("unknown kind leaked into Extra: %+v", row.Extra)
	}
}

func TestParseCcflareAccounts_PercentRules(t *testing.T) {
	tests := []struct {
		name  string
		block string
		want  float64
		ok    bool
	}{
		{"precise wins over rounded", `{"utilization":26,"utilization_precise":25.6}`, 25.6, true},
		{"rounded when precise absent", `{"utilization":26}`, 26, true},
		{"rounded when precise null", `{"utilization":26,"utilization_precise":null}`, 26, true},
		{"above 100 clamps", `{"utilization_precise":130.2}`, 100, true},
		{"below 0 clamps", `{"utilization":-4}`, 0, true},
		{"real zero is kept", `{"utilization":0,"utilization_precise":0}`, 0, true},
		{"missing percent is no window", `{"resets_at":"2026-12-09T04:59:59+00:00"}`, 0, false},
		{"null percents are no window", `{"utilization":null,"utilization_precise":null}`, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			row := ccflareUsageOne(t, `{"five_hour":`+tt.block+`,"seven_day":null,"limits":[]}`)
			if !tt.ok {
				if row.Primary != nil {
					t.Fatalf("window invented from no percentage: %+v", row.Primary)
				}
				return
			}
			assertCcflareWindow(t, "Primary", row.Primary, tt.want, 300)
		})
	}
}

func TestParseCcflareAccounts_UnparsableResetKeepsWindow(t *testing.T) {
	for _, resets := range []string{`"not a time"`, `""`, `null`} {
		t.Run(resets, func(t *testing.T) {
			row := ccflareUsageOne(t, `{"seven_day":{"utilization":10,"resets_at":`+resets+`}}`)
			assertCcflareWindow(t, "Secondary", row.Secondary, 10, 10080)
			if row.Secondary.ResetsAt != nil {
				t.Errorf("reset = %d, want nil", *row.Secondary.ResetsAt)
			}
		})
	}
}

func TestParseCcflareAccounts_ScopedIDsAndLabels(t *testing.T) {
	scoped := func(scope, extra string) string {
		return `{"kind":"weekly_scoped","group":"weekly","scope":` + scope + `,"percent":1` + extra + `}`
	}
	limits := strings.Join([]string{
		scoped(`{"model":{"id":"id-ignored","display_name":"Fable"}}`, ""),
		scoped(`{"model":{"display_name":"Fable"}}`, ""),
		scoped(`{"model":{"display_name":"fable"}}`, ""),
		scoped(`{"model":{"id":"claude-haiku-4.5","display_name":null}}`, ""),
		scoped(`{"model":{"display_name":" "},"surface":"Claude Code"}`, ""),
		scoped(`null`, ""),
		scoped(`{"model":{"display_name":"!!!"}}`, ""),
		scoped(`{"model":{"display_name":"Fable 2"}}`, ""),
	}, ",")
	row := ccflareUsageOne(t, `{"five_hour":null,"seven_day":null,"limits":[`+limits+`]}`)

	// The ordinal fallback counts weekly_scoped entries, so the null scope
	// (6th) and the symbol-only name (7th) carry 6 and 7.
	want := []struct{ id, label string }{
		{"weekly-scoped-fable", "Fable 7d"},
		{"weekly-scoped-fable-2", "Fable 7d"},
		{"weekly-scoped-fable-3", "fable 7d"},
		{"weekly-scoped-claude-haiku-4-5", "claude-haiku-4.5 7d"},
		{"weekly-scoped-claude-code", "Claude Code 7d"},
		{"weekly-scoped-6", "6 7d"},
		{"weekly-scoped-7", "!!! 7d"},
		// "Fable 2" slugs to fable-2, which the duplicate suffix of the
		// second "Fable" already took; it must not collide.
		{"weekly-scoped-fable-2-2", "Fable 2 7d"},
	}
	if len(row.Extra) != len(want) {
		t.Fatalf("Extra = %+v", row.Extra)
	}
	seen := map[string]bool{}
	for i, w := range want {
		got := row.Extra[i]
		if got.ID != w.id || got.Label != w.label {
			t.Errorf("extra[%d] = %q/%q, want %q/%q", i, got.ID, got.Label, w.id, w.label)
		}
		if seen[got.ID] {
			t.Errorf("duplicate extra id %q", got.ID)
		}
		seen[got.ID] = true
	}
}

func TestParseCcflareAccounts_ScopedWindowRules(t *testing.T) {
	row := ccflareUsageOne(t, `{"five_hour":null,"seven_day":null,"limits":[
	  {"kind":"weekly_scoped","group":"daily","scope":{"model":{"display_name":"Alpha"}},"percent":12,"is_active":false},
	  {"kind":"weekly_scoped","group":"weekly","scope":{"model":{"display_name":"Beta"}}},
	  {"kind":"weekly_scoped","group":"weekly","scope":{"model":{"display_name":"Gamma"}},"percent":8,"percent_precise":7.5}]}`)
	if len(row.Extra) != 2 {
		t.Fatalf("Extra = %+v, want Alpha and Gamma (Beta has no percentage)", row.Extra)
	}
	alpha, gamma := row.Extra[0], row.Extra[1]
	if alpha.ID != "weekly-scoped-alpha" || alpha.Window.UsedPercentage != 12 || alpha.Window.WindowMinutes != nil {
		t.Errorf("non-weekly scoped limit = %+v, want no window length", alpha)
	}
	if gamma.ID != "weekly-scoped-gamma" || gamma.Window.UsedPercentage != 7.5 {
		t.Errorf("gamma = %+v", gamma)
	}
	assertCcflareWindow(t, "Gamma", &gamma.Window, 7.5, 10080)
}

func TestParseCcflareAccounts_SkipsOtherProvidersAndUnusableIDs(t *testing.T) {
	body := "[" + strings.Join([]string{
		`{"id":"` + ccflareIDA + `","name":"account-a","provider":"anthropic"}`,
		`{"id":"00000000-0000-4000-8000-0000000000ff","name":"other","provider":"openai-compatible"}`,
		`{"id":"00000000-0000-4000-8000-0000000000fe","name":"unset"}`,
		`{"id":"!!!","name":"symbols-only","provider":"anthropic"}`,
		`{"id":"` + ccflareIDA + `","name":"account-a-again","provider":"anthropic"}`,
		`{"id":"` + ccflareIDB + `","name":"account-b","provider":"anthropic"}`,
	}, ",") + "]"
	rows, err := parseCcflareAccounts([]byte(body), ccflareNow)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range rows {
		names = append(names, r.AccountLabel)
	}
	if got := strings.Join(names, ","); got != "account-a,account-b" {
		t.Errorf("accounts = %q, want response order of the unique anthropic ones", got)
	}
}

func TestParseCcflareAccounts_IdentityDetails(t *testing.T) {
	t.Run("provider id is lowercased and sanitized", func(t *testing.T) {
		row := ccflareOne(t, `{"id":"AbC_12-Z!","name":"n","provider":"anthropic"}`)
		if row.ProviderID != "claude-ccflare-abc12-z" || row.ProfileID != row.ProviderID {
			t.Errorf("ProviderID = %q", row.ProviderID)
		}
		if row.Account != "AbC_12-Z!" {
			t.Errorf("Account must keep the proxy id verbatim, got %q", row.Account)
		}
	})
	t.Run("empty name falls back to the first 8 id characters", func(t *testing.T) {
		row := ccflareOne(t, `{"id":"`+ccflareIDA+`","name":"  ","provider":"anthropic"}`)
		if row.Label != "ccflare 00000000" || row.AccountLabel != "00000000" || row.ProfileLabel != "00000000" {
			t.Errorf("labels = %q / %q / %q", row.Label, row.AccountLabel, row.ProfileLabel)
		}
	})
	t.Run("paused account keeps its windows and says so", func(t *testing.T) {
		row := ccflareOne(t, `{"id":"`+ccflareIDA+`","name":"n","provider":"anthropic","paused":true,"usageData":{"seven_day":{"utilization":20}}}`)
		if row.Note == nil || *row.Note != "paused in ccflare" {
			t.Errorf("note = %v", row.Note)
		}
		assertCcflareWindow(t, "Secondary", row.Secondary, 20, 10080)
	})
}

func TestParseCcflareAccounts_EmptyArrayYieldsNoRows(t *testing.T) {
	rows, err := parseCcflareAccounts([]byte(" [ ] "), ccflareNow)
	if err != nil || len(rows) != 0 {
		t.Fatalf("rows = %+v, err = %v", rows, err)
	}
}

func TestParseCcflareAccounts_InvalidBodies(t *testing.T) {
	bodies := []string{
		``,
		`not json`,
		`{"accounts":[]}`,
		`null`,
		`"text"`,
		`[1,2]`,
		`[{"id":"` + ccflareIDA + `","provider":"anthropic","usageData":{"seven_day":{"utilization":10,"resets_at":12345}}}]`,
		`[{"id":"x","provider":"anthropic"`,
		`[{"id":"` + ccflareIDA + `","provider":"anthropic","usageData":{"seven_day":{"utilization":"high"}}}]`,
	}
	for _, body := range bodies {
		t.Run(body, func(t *testing.T) {
			rows, err := parseCcflareAccounts([]byte(body), ccflareNow)
			if !errors.Is(err, errCcflareInvalidResponse) || rows != nil {
				t.Fatalf("rows = %+v, err = %v, want invalid response", rows, err)
			}
		})
	}
}

// ccflareTimeoutError is a transport error that reports a timeout the way
// net errors do, without a socket.
type ccflareTimeoutError struct{}

func (ccflareTimeoutError) Error() string   { return "i/o timeout" }
func (ccflareTimeoutError) Timeout() bool   { return true }
func (ccflareTimeoutError) Temporary() bool { return false }

func TestCcflareFailureClass(t *testing.T) {
	leakyURL := "http://secret-host.example.test:8080/api/accounts"
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"typed net timeout", ccflareTimeoutError{}, "timeout"},
		{"wrapped net timeout", fmt.Errorf("fetch: %w", ccflareTimeoutError{}), "timeout"},
		{"url error around deadline", &url.Error{Op: "Get", URL: leakyURL, Err: context.DeadlineExceeded}, "timeout"},
		{"deadline exceeded", context.DeadlineExceeded, "timeout"},
		{"HTTP status", &ccflareHTTPStatusError{Code: 503}, "HTTP 503"},
		{"wrapped HTTP status", fmt.Errorf("fetch: %w", &ccflareHTTPStatusError{Code: 404}), "HTTP 404"},
		{"invalid body", errCcflareInvalidResponse, "invalid response"},
		{"wrapped invalid body", fmt.Errorf("parse: %w", errCcflareInvalidResponse), "invalid response"},
		{"refused connection", &net.OpError{Op: "dial", Err: errors.New("connection refused")}, "connection failed"},
		{"url error around refusal", &url.Error{Op: "Get", URL: leakyURL, Err: errors.New("connection refused")}, "connection failed"},
		{"plain error", errors.New("boom"), "connection failed"},
		// A message that merely mentions the words must not steer the class.
		{"timeout only in text", errors.New("timeout while reading"), "connection failed"},
		{"HTTP only in text", errors.New("HTTP 500 from upstream"), "connection failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ccflareFailureClass(tt.err); got != tt.want {
				t.Fatalf("class = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCcflareBaseURL(t *testing.T) {
	tests := []struct {
		raw  string
		want string
		ok   bool
	}{
		{"http://ccflare.example.lan:8080", "http://ccflare.example.lan:8080", true},
		{"  https://ccflare.example.lan/  ", "https://ccflare.example.lan", true},
		{"http://ccflare.example.lan:8080///", "http://ccflare.example.lan:8080", true},
		{"https://proxy.example.lan/ccflare/", "https://proxy.example.lan/ccflare", true},
		{"HTTP://ccflare.example.lan", "HTTP://ccflare.example.lan", true},
		{"ftp://ccflare.example.lan", "", false},
		{"ccflare.example.lan:8080", "", false},
		{"//ccflare.example.lan", "", false},
		{"http://", "", false},
		{"https:///path", "", false},
		{"://nope", "", false},
		{"http://bad host", "", false},
		{"not a url", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			got, ok := ccflareBaseURL(tt.raw)
			if got != tt.want || ok != tt.ok {
				t.Fatalf("ccflareBaseURL(%q) = %q, %v; want %q, %v", tt.raw, got, ok, tt.want, tt.ok)
			}
		})
	}
}

type ccflareRoundTrip func(*http.Request) (*http.Response, error)

func (f ccflareRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func ccflareResponse(r *http.Request, status int, header http.Header, body io.Reader) *http.Response {
	if header == nil {
		header = http.Header{}
	}
	return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(body), Request: r}
}

// ccflareClientWith returns the production client with its transport swapped
// for a fake, so the redirect and timeout policy under test stay the real one.
func ccflareClientWith(rt ccflareRoundTrip) *http.Client {
	client := ccflareHTTPClient()
	client.Transport = rt
	return client
}

func TestFetchCcflareAccounts_RequestShape(t *testing.T) {
	var got *http.Request
	client := ccflareClientWith(func(r *http.Request) (*http.Response, error) {
		got = r
		return ccflareResponse(r, http.StatusOK, nil, strings.NewReader(`[]`)), nil
	})
	body, err := fetchCcflareAccountsWith(client, "http://ccflare.example.lan:8080/prefix")
	if err != nil || string(body) != "[]" {
		t.Fatalf("body = %q, err = %v", body, err)
	}
	if got.Method != http.MethodGet || got.URL.String() != "http://ccflare.example.lan:8080/prefix/api/accounts" {
		t.Errorf("request = %s %s", got.Method, got.URL)
	}
	if got.Header.Get("Accept") != "application/json" {
		t.Errorf("Accept = %q", got.Header.Get("Accept"))
	}
	if got.Header.Get("Authorization") != "" || got.Header.Get("Cookie") != "" {
		t.Errorf("the request must carry no credentials: %v", got.Header)
	}
	if client.Timeout != 15*time.Second {
		t.Errorf("timeout = %v, want 15s", client.Timeout)
	}
}

func TestFetchCcflareAccounts_NonSuccessIsTypedHTTPError(t *testing.T) {
	for _, status := range []int{199, 301, 401, 404, 500, 503} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			client := ccflareClientWith(func(r *http.Request) (*http.Response, error) {
				return ccflareResponse(r, status, nil, strings.NewReader(`[{"id":"leak"}]`)), nil
			})
			body, err := fetchCcflareAccountsWith(client, "http://ccflare.example.lan")
			var statusErr *ccflareHTTPStatusError
			if !errors.As(err, &statusErr) || statusErr.Code != status || body != nil {
				t.Fatalf("body = %q, err = %v, want HTTP %d", body, err, status)
			}
			if got := ccflareFailureClass(err); got != fmt.Sprintf("HTTP %d", status) {
				t.Errorf("class = %q", got)
			}
		})
	}
}

func TestFetchCcflareAccounts_NeverFollowsRedirects(t *testing.T) {
	requests := 0
	client := ccflareClientWith(func(r *http.Request) (*http.Response, error) {
		requests++
		header := http.Header{"Location": []string{"http://elsewhere.example.test/api/accounts"}}
		return ccflareResponse(r, http.StatusFound, header, strings.NewReader("")), nil
	})
	_, err := fetchCcflareAccountsWith(client, "http://ccflare.example.lan")
	var statusErr *ccflareHTTPStatusError
	if !errors.As(err, &statusErr) || statusErr.Code != http.StatusFound {
		t.Fatalf("err = %v, want HTTP 302", err)
	}
	if requests != 1 {
		t.Fatalf("requests = %d, a redirect must not be followed", requests)
	}
}

func TestFetchCcflareAccounts_BodyIsBounded(t *testing.T) {
	huge := strings.NewReader("[" + strings.Repeat(" ", 5<<20) + "]")
	client := ccflareClientWith(func(r *http.Request) (*http.Response, error) {
		return ccflareResponse(r, http.StatusOK, nil, huge), nil
	})
	body, err := fetchCcflareAccountsWith(client, "http://ccflare.example.lan")
	if err != nil || len(body) != 4<<20 {
		t.Fatalf("len = %d, err = %v, want exactly the 4 MiB bound", len(body), err)
	}
	// The cut-off body is not a complete array, so it reads as a bad response.
	if _, err := parseCcflareAccounts(body, ccflareNow); !errors.Is(err, errCcflareInvalidResponse) {
		t.Fatalf("parse of truncated body = %v, want invalid response", err)
	}
}

func TestFetchCcflareAccounts_TransportErrorKeepsItsTypeForClassification(t *testing.T) {
	client := ccflareClientWith(func(r *http.Request) (*http.Response, error) {
		return nil, ccflareTimeoutError{}
	})
	_, err := fetchCcflareAccountsWith(client, "http://secret-host.example.test")
	if got := ccflareFailureClass(err); got != "timeout" {
		t.Fatalf("class = %q, want timeout (err = %v)", got, err)
	}
}
