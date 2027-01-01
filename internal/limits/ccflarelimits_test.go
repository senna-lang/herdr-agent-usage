/**
 * Tests for the better-ccflare quota mapping, its rendering and its HTTP
 * request. All account names and ids are placeholders and every server is a
 * loopback test server.
 */
package limits

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const ccflareNow int64 = 1_800_000_000_000

const (
	ccflareIDA = "00000000-0000-4000-8000-00000000000a"
	ccflareIDB = "00000000-0000-4000-8000-00000000000b"
)

func ccflareAccountJSON(id, name, usage string) string {
	return `{"id":"` + id + `","name":"` + name + `","provider":"anthropic","paused":false,"usageData":` + usage + `}`
}

// ccflareUsageRow parses one account with the given usageData.
func ccflareUsageRow(t *testing.T, usage string) ProviderLimits {
	t.Helper()
	rows, err := parseCcflareAccounts([]byte("["+ccflareAccountJSON(ccflareIDA, "account-a", usage)+"]"), ccflareNow)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows = %+v, err = %v", rows, err)
	}
	return rows[0]
}

// ccflareMeters summarizes windows as "id=used/minutes[scope label]".
func ccflareMeters(windows []LimitWindow) string {
	parts := make([]string, 0, len(windows))
	for _, w := range windows {
		part := w.ID + "=" + shareText(w.UsedPercentage)
		if w.WindowMinutes != nil {
			part += "/" + itoa(*w.WindowMinutes)
		}
		if w.Scope != nil {
			part += "[" + w.Scope.Label + "]"
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, " ")
}

func TestParseCcflareAccounts_QuotaShapes(t *testing.T) {
	const (
		session = `{"kind":"session","group":"session","percent":12,"resets_at":"2027-02-09T04:59:59.5+00:00"}`
		weekly  = `{"kind":"weekly_all","group":"weekly","percent":34}`
		scoped  = `{"kind":"weekly_scoped","group":"weekly","percent":56,"scope":{"model":{"id":null,"display_name":"Fable"},"surface":null}}`
	)
	tests := []struct {
		name  string
		usage string
		want  string
	}{
		{
			"flat only",
			`{"five_hour":{"utilization":40},"seven_day":{"utilization":26}}`,
			"anthropic:5h=40/300 anthropic:7d=26/10080",
		},
		{
			"limits only",
			`{"limits":[` + session + `,` + weekly + `,` + scoped + `]}`,
			"anthropic:5h=12/300 anthropic:7d=34/10080 anthropic:7d:fable=56/10080[Fable]",
		},
		{
			"both forms count once and the flat reading wins",
			`{"five_hour":{"utilization":40},"seven_day":{"utilization":26},"limits":[` + session + `,` + weekly + `,` + scoped + `]}`,
			"anthropic:5h=40/300 anthropic:7d=26/10080 anthropic:7d:fable=56/10080[Fable]",
		},
		{
			"flat object without a percentage falls back",
			`{"five_hour":{"resets_at":null},"seven_day":null,"limits":[` + session + `,` + weekly + `]}`,
			"anthropic:5h=12/300 anthropic:7d=34/10080",
		},
		{
			"missing readings are absent, a measured zero is kept",
			`{"five_hour":{"utilization":null},"seven_day":{"utilization":0},"limits":[{"kind":"session"},{"kind":"weekly_scoped","scope":{"model":{"display_name":"Fable"}}}]}`,
			"anthropic:7d=0/10080",
		},
		{
			"model id names the meter",
			`{"limits":[{"kind":"weekly_scoped","percent":5,"scope":{"model":{"id":"model-x","display_name":"Model X"}}}]}`,
			"anthropic:7d:model-x=5/10080[Model X]",
		},
		{
			"pools sharing a name get no id",
			`{"limits":[{"kind":"weekly_scoped","percent":1,"scope":{"model":{"display_name":"Fable"}}},{"kind":"weekly_scoped","percent":2,"scope":{"model":{"display_name":"fable"}}},{"kind":"weekly_scoped","percent":3,"scope":{"model":{"display_name":"Opus 5"}}}]}`,
			"=1/10080[Fable] =2/10080[fable] anthropic:7d:opus-5=3/10080[Opus 5]",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ccflareMeters(ccflareUsageRow(t, tt.usage).Windows); got != tt.want {
				t.Fatalf("windows = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestParseCcflareAccounts_ScopedIDsIgnoreResponseOrder(t *testing.T) {
	fable := `{"kind":"weekly_scoped","percent":1,"scope":{"model":{"display_name":"Fable"}}}`
	opus := `{"kind":"weekly_scoped","percent":2,"scope":{"model":{"display_name":"Opus"}}}`
	ids := func(limits string) map[string]string {
		out := map[string]string{}
		for _, w := range ccflareUsageRow(t, `{"limits":[`+limits+`]}`).Windows {
			out[w.Scope.Label] = w.ID
		}
		return out
	}
	want := map[string]string{"Fable": "anthropic:7d:fable", "Opus": "anthropic:7d:opus"}
	for _, order := range []string{fable + "," + opus, opus + "," + fable} {
		if got := ids(order); !reflect.DeepEqual(got, want) {
			t.Errorf("ids = %v, want %v", got, want)
		}
	}
}

// The proxy's reading of a meter must be described like a direct one.
func TestParseCcflareAccounts_MatchesNativeClaudeMapping(t *testing.T) {
	const usage = `{"five_hour":{"utilization":25,"resets_at":"2027-02-09T04:59:59.6+00:00"},"seven_day":{"utilization":40},"limits":[{"kind":"weekly_scoped","percent":42,"scope":{"model":{"id":"fable","display_name":"Fable"}}}]}`
	native, err := parseClaudeOAuthUsage([]byte(usage))
	if err != nil {
		t.Fatal(err)
	}
	if got := ccflareUsageRow(t, usage).Windows; !reflect.DeepEqual(got, native.Windows) {
		t.Fatalf("proxy windows = %+v, native = %+v", got, native.Windows)
	}
}

func TestParseCcflareAccounts_Accounts(t *testing.T) {
	body := "[" + strings.Join([]string{
		`{"id":"` + ccflareIDA + `","name":"account-a","provider":"anthropic","paused":true,"usageData":{"seven_day":{"utilization":20}}}`,
		// Other providers report other shapes, which must not break the list.
		`{"id":"other","name":"other","provider":"openai-compatible","usageData":{"limits":{"daily":1},"five_hour":7}}`,
		`{"id":" ","name":"no-id","provider":"anthropic"}`,
		`{"id":"` + ccflareIDA + `","name":"repeated","provider":"anthropic"}`,
		`{"id":"` + ccflareIDB + `","name":" \u001b\n ","provider":"anthropic","usageData":null}`,
	}, ",") + "]"
	rows, err := parseCcflareAccounts([]byte(body), ccflareNow)
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows = %+v, err = %v", rows, err)
	}
	// Rows are ordered by name: the id prefix sorts before "account-a".
	b, a := rows[0], rows[1]
	if a.ProviderID != "claude-ccflare-"+ccflareIDA || a.Label != "ccflare account-a" || a.Account != ccflareIDA ||
		a.Family != "claude" || a.Source != "better-ccflare" || !a.Configured || a.FetchedAtMs != ccflareNow {
		t.Errorf("identity = %+v", a)
	}
	if a.Note == nil || *a.Note != "paused in ccflare" || len(a.Windows) != 1 {
		t.Errorf("paused account: note = %v, windows = %+v", a.Note, a.Windows)
	}
	if b.Label != "ccflare 00000000" || b.Status() != StatusNoData {
		t.Errorf("unnamed account without usage: label = %q, status = %v", b.Label, b.Status())
	}
}

// The proxy's reading predates the request, so a window that has reset by then
// was read before the reset.
func TestParseCcflareAccounts_ElapsedWindowsAreReset(t *testing.T) {
	at := func(offsetMs int64) string {
		return time.UnixMilli(ccflareNow + offsetMs).UTC().Format(time.RFC3339)
	}
	windows := ccflareUsageRow(t, `{"five_hour":{"utilization":96,"resets_at":"`+at(-10_000)+`"},`+
		`"seven_day":{"utilization":50,"resets_at":"`+at(0)+`"},`+
		`"limits":[{"kind":"weekly_scoped","percent":30,"resets_at":"`+at(3_600_000)+`","scope":{"model":{"display_name":"Fable"}}}]}`).Windows
	if got, want := ccflareMeters(windows), "anthropic:5h=0/300 anthropic:7d=0/10080 anthropic:7d:fable=30/10080[Fable]"; got != want {
		t.Fatalf("windows = %q, want %q", got, want)
	}
	if windows[0].ResetsAt != nil || windows[1].ResetsAt != nil || windows[2].ResetsAt == nil {
		t.Errorf("reset times = %v %v %v, want only the future one", windows[0].ResetsAt, windows[1].ResetsAt, windows[2].ResetsAt)
	}
}

// The proxy lists accounts by request count; rows must not move with it.
func TestParseCcflareAccounts_OrderIgnoresResponseOrder(t *testing.T) {
	alpha := ccflareAccountJSON(ccflareIDB, "alpha", `null`)
	twinA := ccflareAccountJSON(ccflareIDA, "twin", `null`)
	twinB := ccflareAccountJSON("00000000-0000-4000-8000-00000000000c", "twin", `null`)
	want := []string{ccflareIDB, ccflareIDA, "00000000-0000-4000-8000-00000000000c"}
	for _, order := range [][]string{{twinB, twinA, alpha}, {twinA, alpha, twinB}} {
		rows, err := parseCcflareAccounts([]byte("["+strings.Join(order, ",")+"]"), ccflareNow)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, row := range rows {
			got = append(got, row.Account)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("accounts = %v, want %v", got, want)
		}
	}
}

// A lone row is headed by its family alone, so Identity names the account,
// with or without a reading.
func TestCcflareFailureRows_IdentityNamesALoneAccount(t *testing.T) {
	identities := func(rows []ProviderLimits) []string {
		out := make([]string, len(rows))
		for i, row := range rows {
			out[i] = row.Identity
		}
		return out
	}
	for name, tc := range map[string]struct {
		accounts []string
		want     []string
	}{
		"one known account":  {[]string{ccflareAccountJSON(ccflareIDA, "account-a", `null`)}, []string{"ccflare account-a"}},
		"two known accounts": {[]string{ccflareAccountJSON(ccflareIDA, "account-a", `null`), ccflareAccountJSON(ccflareIDB, "account-b", `null`)}, []string{"", ""}},
		"no known account":   {nil, []string{""}},
	} {
		fake, path := newCcflareFake(), ccflareCachePath(t)
		if tc.accounts == nil {
			fake.err = ccflareStatusError(500)
		}
		fake.body = "[" + strings.Join(tc.accounts, ",") + "]"
		fake.collect(ccflareTestURL, path, ccflareNow)
		fake.err = ccflareStatusError(500)
		// The second failure starts from the rows the first one stored.
		for _, at := range []int64{ccflareNow + 300_000, ccflareNow + 600_000} {
			if got := identities(fake.collect(ccflareTestURL, path, at)); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s: identities = %q, want %q", name, got, tc.want)
			}
		}
	}
}

func TestParseCcflareAccounts_InvalidBodies(t *testing.T) {
	bodies := []string{
		``, `<html>`, `{"accounts":[]}`, `null`, `[1]`,
		`[` + ccflareAccountJSON(ccflareIDA, "a", `{"seven_day":{"utilization":"high"}}`) + `]`,
		`[` + ccflareAccountJSON(ccflareIDA, "a", `"text"`) + `]`,
	}
	for _, body := range bodies {
		if rows, err := parseCcflareAccounts([]byte(body), ccflareNow); !errors.Is(err, errCcflareInvalidResponse) || rows != nil {
			t.Errorf("body %q: rows = %+v, err = %v", body, rows, err)
		}
	}
}

// The panel and the v1 report must both say which rows come from the proxy and
// keep the accounts apart, next to a local Claude row and on their own.
func TestCcflareRowsInPanelAndReport(t *testing.T) {
	proxy, err := parseCcflareAccounts([]byte("["+
		ccflareAccountJSON(ccflareIDA, "account-a", `{"five_hour":{"utilization":40}}`)+","+
		ccflareAccountJSON(ccflareIDB, "account-b", `{"seven_day":{"utilization":70}}`)+"]"), ccflareNow)
	if err != nil {
		t.Fatal(err)
	}
	local := ProviderLimits{ProviderID: "claude", Family: "claude", Label: "Claude", Configured: true}
	lone, err := parseCcflareAccounts([]byte("["+ccflareAccountJSON(ccflareIDA, "account-a", `{"five_hour":{"utilization":40}}`)+"]"), ccflareNow)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		rows       []ProviderLimits
		labels     []string
		identities []string
	}{
		"grouped with a local row": {append([]ProviderLimits{local}, proxy...), []string{"ccflare account-a", "ccflare account-b"}, []string{"", ""}},
		"alone":                    {lone, []string{"ccflare account-a"}, []string{"ccflare account-a"}},
	}
	for name, tc := range cases {
		rows := MarkInUse(tc.rows, false)
		for _, size := range []PanelLayout{{Columns: 44, Rows: 9999}, {Columns: 44, Rows: 8}} {
			size.Collected = true
			panel := FormatUsagePanel(rows, nil, ccflareNow, size)
			for _, label := range tc.labels {
				if !strings.Contains(panel, label) {
					t.Errorf("%s (%d rows): panel lacks %q:\n%s", name, size.Rows, label, panel)
				}
			}
		}

		report := BuildCollectReport(CollectReportInput{Providers: rows, NowMs: ccflareNow, Collected: true})
		var labels, identities []string
		for _, group := range report.DisplayGroups {
			for _, member := range group.Members {
				row := report.Providers[member.Index]
				if row.Source != "better-ccflare" {
					continue
				}
				if len(member.AlsoIn) != 0 || row.Family != "claude" || len(row.Windows) != 1 {
					t.Errorf("%s: member = %+v, row = %+v", name, member, row)
				}
				labels = append(labels, row.Label)
				identities = append(identities, row.Identity)
			}
		}
		if !reflect.DeepEqual(labels, tc.labels) {
			t.Errorf("%s: report labels = %v, want %v", name, labels, tc.labels)
		}
		if !reflect.DeepEqual(identities, tc.identities) {
			t.Errorf("%s: report identities = %q, want %q", name, identities, tc.identities)
		}
	}
}

// A row without windows must stay visible: it carries the only explanation.
func TestCcflareFailureRowsStayVisible(t *testing.T) {
	rows := MarkInUse(ccflareRowsWithoutWindows(nil, "ccflare: timeout", ccflareNow), false)
	panel := FormatUsagePanel(rows, nil, ccflareNow, PanelLayout{Columns: 44, Rows: 9999, Collected: true})
	if !strings.Contains(panel, "ccflare: timeout") {
		t.Errorf("panel lacks the note:\n%s", panel)
	}
	report := BuildCollectReport(CollectReportInput{Providers: rows, NowMs: ccflareNow, Collected: true})
	if len(report.DisplayGroups) != 1 || report.Providers[0].Label != "ccflare" || report.Providers[0].Status != StatusUnavailable {
		t.Errorf("report = %+v", report)
	}
}

// ccflareViaHTTP collects through the production HTTP client.
func ccflareViaHTTP(t *testing.T, url string) []ProviderLimits {
	t.Helper()
	return CollectCcflareAccounts(ccflareNow, CollectCcflareOptions{URL: url, CachePath: ccflareCachePath(t)})
}

func ccflareNote(t *testing.T, rows []ProviderLimits) string {
	t.Helper()
	if len(rows) == 0 || rows[0].Note == nil {
		t.Fatalf("rows = %+v, want a note", rows)
	}
	return *rows[0].Note
}

func TestCcflareRequest_IsOneCredentialLessGet(t *testing.T) {
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.RequestURI()+" "+r.Header.Get("Authorization")+r.Header.Get("Cookie"))
		_, _ = w.Write([]byte("[" + ccflareAccountJSON(ccflareIDA, "account-a", `{"seven_day":{"utilization":10}}`) + "]"))
	}))
	defer server.Close()

	rows := ccflareViaHTTP(t, "  "+server.URL+"/prefix// ")
	if len(rows) != 1 || rows[0].Label != "ccflare account-a" || len(rows[0].Windows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	if want := []string{"GET /prefix/api/accounts "}; !reflect.DeepEqual(seen, want) {
		t.Fatalf("requests = %q, want %q", seen, want)
	}
}

func TestCcflareRequest_RefusedURLsMakeNoRequest(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`[]`))
	}))
	defer server.Close()
	host := strings.TrimPrefix(server.URL, "http://")

	for _, raw := range []string{
		"http://user:secret@" + host,
		"http://user@" + host,
		server.URL + "?token=secret",
		server.URL + "?",
		server.URL + "#secret",
		server.URL + "#",
		"ftp://" + host,
		host,
		"http://",
		"http://:8080",
		"http://bad host",
	} {
		path := ccflareCachePath(t)
		rows := CollectCcflareAccounts(ccflareNow, CollectCcflareOptions{URL: raw, CachePath: path})
		if note := ccflareNote(t, rows); note != "[ccflare] url is invalid" || len(rows) != 1 {
			t.Errorf("url %q: rows = %+v, note = %q", raw, rows, note)
		}
		assertNoCcflareFile(t, path)
	}
	if n := requests.Load(); n != 0 {
		t.Fatalf("refused urls made %d requests", n)
	}
}

func TestCcflareRequest_NeverFollowsRedirects(t *testing.T) {
	var redirected atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		redirected.Add(1)
		_, _ = w.Write([]byte(`[]`))
	}))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/api/accounts", http.StatusFound)
	}))
	defer server.Close()

	if note := ccflareNote(t, ccflareViaHTTP(t, server.URL)); note != "ccflare: HTTP 302" {
		t.Errorf("note = %q", note)
	}
	if n := redirected.Load(); n != 0 {
		t.Fatalf("the redirect was followed %d times", n)
	}
}

func TestCcflareRequest_StatusNotes(t *testing.T) {
	for status, want := range map[int]string{
		http.StatusUnauthorized:       "ccflare: access denied (HTTP 401)",
		http.StatusForbidden:          "ccflare: access denied (HTTP 403)",
		http.StatusServiceUnavailable: "ccflare: HTTP 503",
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "secret-body", status)
		}))
		if note := ccflareNote(t, ccflareViaHTTP(t, server.URL)); note != want {
			t.Errorf("status %d: note = %q, want %q", status, note, want)
		}
		server.Close()
	}
}

type ccflareTimeoutError struct{}

func (ccflareTimeoutError) Error() string   { return "i/o timeout" }
func (ccflareTimeoutError) Timeout() bool   { return true }
func (ccflareTimeoutError) Temporary() bool { return false }

// *url.Error prints the request URL, so no note may be built from error text.
func TestCcflareNotes_NeverLeakTheURL(t *testing.T) {
	const secretURL = "http://secret-host.example.test:8080/secret-path"
	for want, cause := range map[string]error{
		"ccflare: timeout":           ccflareTimeoutError{},
		"ccflare: connection failed": errors.New("dial tcp secret-host.example.test:8080: refused"),
	} {
		rows := CollectCcflareAccounts(ccflareNow, CollectCcflareOptions{
			URL:       secretURL,
			CachePath: ccflareCachePath(t),
			Fetch: func(string) ([]byte, error) {
				return nil, &url.Error{Op: "Get", URL: secretURL, Err: cause}
			},
		})
		if note := ccflareNote(t, rows); note != want {
			t.Errorf("note = %q, want %q", note, want)
		}
	}

	// The real client against a closed port.
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	if note := ccflareNote(t, ccflareViaHTTP(t, server.URL+"/secret-path")); note != "ccflare: connection failed" {
		t.Errorf("note = %q", note)
	}
}

func TestCcflareRequest_Limits(t *testing.T) {
	if ccflareFetchTimeout != 15*time.Second {
		t.Errorf("timeout = %v, want 15s", ccflareFetchTimeout)
	}
	// A valid list padded past the bound is cut off and refused.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("[" + strings.Repeat(" ", ccflareMaxBodyBytes) + "]"))
	}))
	defer server.Close()
	if note := ccflareNote(t, ccflareViaHTTP(t, server.URL)); note != "ccflare: invalid response" {
		t.Errorf("note = %q", note)
	}
}
