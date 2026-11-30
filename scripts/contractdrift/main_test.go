package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func registryClient(t *testing.T, versions map[string]string) *http.Client {
	t.Helper()
	return &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		name, err := url.PathUnescape(strings.TrimSuffix(strings.TrimPrefix(req.URL.EscapedPath(), "/"), "/latest"))
		if err != nil {
			return nil, err
		}
		version, ok := versions[name]
		if !ok {
			return response(http.StatusNotFound, `{"error":"not found"}`), nil
		}
		return response(http.StatusOK, `{"version":"`+version+`"}`), nil
	})}
}

func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}

func TestCheckCleanAndDrift(t *testing.T) {
	contracts := []upstreamContract{
		{ID: "a", Label: "A", Package: "@scope/a", TestedVersion: "1.0.0", Contracts: []string{"session schema"}},
		{ID: "b", Label: "B", Package: "b", TestedVersion: "2.0.0", Contracts: []string{"limit schema"}},
	}
	client := registryClient(t, map[string]string{"@scope/a": "1.0.0", "b": "2.1.0"})
	drifts, err := check(client, "https://registry.test", contracts)
	if err != nil {
		t.Fatal(err)
	}
	if len(drifts) != 1 || drifts[0].Contract.ID != "b" || drifts[0].Latest != "2.1.0" {
		t.Fatalf("drifts = %#v", drifts)
	}
	out := report(drifts, nil)
	for _, want := range []string{"Upstream contract drift", "Harness releases", "Tested: `2.0.0`", "Latest: `2.1.0`", "limit schema", "real authenticated pane"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}

func TestCheckPublicContractsCleanAndDrift(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/clean":
			return response(http.StatusOK, "<p>Shared WEEKLY usage&nbsp;pool resets every week</p>"), nil
		case "/drift":
			return response(http.StatusOK, "<p>A new quota system</p>"), nil
		default:
			return response(http.StatusNotFound, "nope"), nil
		}
	})}
	contracts := []publicContract{
		{ID: "a", Label: "A", URL: "https://docs.test/clean", RequiredText: []string{"shared weekly usage pool", "resets every week"}, Contracts: []string{"weekly reset"}},
		{ID: "b", Label: "B", URL: "https://docs.test/drift", RequiredText: []string{"five hour"}, Contracts: []string{"shortest window"}},
	}
	drifts, err := checkPublicContracts(client, contracts)
	if err != nil {
		t.Fatal(err)
	}
	if len(drifts) != 1 || drifts[0].Contract.ID != "b" || len(drifts[0].Missing) != 1 {
		t.Fatalf("drifts = %#v", drifts)
	}
	out := report(nil, drifts)
	for _, want := range []string{"Public provider semantics", "https://docs.test/drift", "`five hour`", "shortest window"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}

func TestCheckPublicContractsRejectsManifestAndHTTPError(t *testing.T) {
	if _, err := checkPublicContracts(&http.Client{}, []publicContract{{ID: "a"}}); err == nil {
		t.Fatal("expected incomplete manifest error")
	}
	client := &http.Client{Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return response(http.StatusBadGateway, "nope"), nil
	})}
	contracts := []publicContract{{ID: "a", Label: "A", URL: "https://docs.test/a", RequiredText: []string{"x"}, Contracts: []string{"y"}}}
	if _, err := checkPublicContracts(client, contracts); err == nil || !strings.Contains(err.Error(), "status 502") {
		t.Fatalf("expected provider status error, got %v", err)
	}
}

func TestCheckRejectsIncompleteAndDuplicateManifest(t *testing.T) {
	client := &http.Client{}
	if _, err := check(client, "http://unused", []upstreamContract{{ID: "a"}}); err == nil {
		t.Fatal("expected incomplete manifest error")
	}
	contracts := []upstreamContract{
		{ID: "a", Label: "A", Package: "a", TestedVersion: "1", Contracts: []string{"x"}},
		{ID: "a", Label: "B", Package: "b", TestedVersion: "1", Contracts: []string{"y"}},
	}
	client = registryClient(t, map[string]string{"a": "1"})
	if _, err := check(client, "https://registry.test", contracts); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("expected duplicate error, got %v", err)
	}
}

func TestCheckFailsOnRegistryError(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return response(http.StatusBadGateway, "nope"), nil
	})}
	contracts := []upstreamContract{{ID: "a", Label: "A", Package: "a", TestedVersion: "1", Contracts: []string{"x"}}}
	if _, err := check(client, "https://registry.test", contracts); err == nil || !strings.Contains(err.Error(), "status 502") {
		t.Fatalf("expected registry status error, got %v", err)
	}
}

type route struct {
	status int
	body   string
}

func ok(body string) route { return route{http.StatusOK, body} }

var harnessManifestJSON = `[{"id":"mid","label":"Mid","package":"mid-pkg","testedVersion":"1.0.0","contracts":["mid contract"]},{"id":"zeta","label":"Zeta","package":"zeta-pkg","testedVersion":"1.0.0","contracts":["zeta contract"]},{"id":"alpha","label":"Alpha","package":"alpha-pkg","testedVersion":"1.0.0","contracts":["alpha contract"]}]`

var providerManifestJSON = `[{"id":"yy","label":"Yy Doc","url":"https://docs.test/yy","requiredText":["new quota"],"contracts":["yy contract"]},{"id":"xx","label":"Xx Doc","url":"https://docs.test/xx","requiredText":["weekly"],"contracts":["xx contract"]},{"id":"cc","label":"Cc Doc","url":"https://docs.test/cc","requiredText":["new quota"],"contracts":["cc contract"]}]`

var latestClean = map[string]string{"mid-pkg": "1.0.0", "zeta-pkg": "1.0.0", "alpha-pkg": "1.0.0"}

var latestDrift = map[string]string{"mid-pkg": "1.1.0", "zeta-pkg": "1.0.0", "alpha-pkg": "2.0.0"}

var docsClean = map[string]route{"yy": ok("<p>New quota</p>"), "xx": ok("<p>weekly</p>"), "cc": ok("<p>NEW   quota</p>")}

var docsDrift = map[string]route{"yy": ok("<p>weekly pool</p>"), "xx": ok("<p>weekly</p>"), "cc": ok("<p>plain</p>")}

// routesFor serves registry metadata under registryHost and provider pages under docs.test.
func routesFor(registryHost string, latest map[string]string, docs map[string]route) map[string]route {
	routes := make(map[string]route, len(latest)+len(docs))
	for pkg, version := range latest {
		routes[registryHost+"/"+pkg+"/latest"] = ok(`{"version":"` + version + `"}`)
	}
	for path, r := range docs {
		routes["docs.test/"+path] = r
	}
	return routes
}

// installRoutes replaces http.DefaultTransport so every request must match an exact host+path route.
func installRoutes(t *testing.T, routes map[string]route) {
	t.Helper()
	previous := http.DefaultTransport
	http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		key := req.URL.Host + req.URL.EscapedPath()
		if _, ok := req.Context().Deadline(); !ok {
			t.Errorf("request to %s has no deadline", key)
		}
		r, found := routes[key]
		if !found {
			return nil, fmt.Errorf("unexpected request %s", key)
		}
		return response(r.status, r.body), nil
	})
	t.Cleanup(func() { http.DefaultTransport = previous })
}

func runCLI(t *testing.T, upstream, provider, registryURL string, routes map[string]route) (int, string, string) {
	t.Helper()
	installRoutes(t, routes)
	var stdout, stderr bytes.Buffer
	code := run([]byte(upstream), []byte(provider), registryURL, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func assertInOrder(t *testing.T, out string, wants []string) {
	t.Helper()
	rest := out
	for _, want := range wants {
		i := strings.Index(rest, want)
		if i < 0 {
			t.Fatalf("missing %q in order after previous sections:\n%s", want, out)
		}
		rest = rest[i+len(want):]
	}
}

func TestRunReportsCleanFromDefaultRegistry(t *testing.T) {
	code, stdout, stderr := runCLI(t, harnessManifestJSON, providerManifestJSON, "", routesFor("registry.npmjs.org", latestClean, docsClean))
	if code != 0 || stderr != "" {
		t.Fatalf("code = %d, stderr = %q", code, stderr)
	}
	want := "No upstream contract drift: harness releases and public provider semantics match their tested baselines.\n"
	if stdout != want {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestRunReportsDriftSections(t *testing.T) {
	cases := []struct {
		name        string
		registryURL string
		routes      map[string]route
		wantOut     []string
		absent      []string
	}{
		{name: "registry drift only", registryURL: "https://registry.test/", routes: routesFor("registry.test", latestDrift, docsClean), wantOut: []string{"## Upstream contract drift detected", "## Harness releases", "### Alpha (`alpha-pkg`)", "### Mid (`mid-pkg`)"}, absent: []string{"## Public provider semantics", "Zeta", "Yy Doc"}},
		{name: "public drift only", registryURL: "https://registry.test", routes: routesFor("registry.test", latestClean, docsDrift), wantOut: []string{"## Upstream contract drift detected", "## Public provider semantics", "### Cc Doc", "### Yy Doc"}, absent: []string{"## Harness releases", "Alpha", "Xx Doc"}},
		{name: "both drift", registryURL: "https://registry.test", routes: routesFor("registry.test", latestDrift, docsDrift), wantOut: []string{"## Upstream contract drift detected", "## Harness releases", "### Alpha (`alpha-pkg`)", "### Mid (`mid-pkg`)", "## Public provider semantics", "### Cc Doc", "### Yy Doc"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, stdout, stderr := runCLI(t, harnessManifestJSON, providerManifestJSON, c.registryURL, c.routes)
			if code != 2 || stderr != "" {
				t.Fatalf("code = %d, stderr = %q, want exit 2 without stderr", code, stderr)
			}
			assertInOrder(t, stdout, c.wantOut)
			for _, s := range c.absent {
				if strings.Contains(stdout, s) {
					t.Fatalf("unexpected %q in:\n%s", s, stdout)
				}
			}
		})
	}
}

func TestRunRejectsInvalidInputsAndFetchFailures(t *testing.T) {
	cases := []struct {
		name     string
		upstream string
		provider string
		routes   map[string]route
		wantErr  string
	}{
		{name: "invalid release manifest", upstream: "{", provider: providerManifestJSON, wantErr: "contract-drift: invalid manifest:"},
		{name: "invalid provider manifest", upstream: harnessManifestJSON, provider: "[", wantErr: "contract-drift: invalid provider manifest:"},
		{name: "incomplete release entry", upstream: `[{"id":"alpha"}]`, provider: providerManifestJSON, wantErr: "contract-drift: checker failed: incomplete contract manifest entry"},
		{name: "registry error", upstream: harnessManifestJSON, provider: providerManifestJSON, routes: map[string]route{"registry.test/mid-pkg/latest": {http.StatusBadGateway, "nope"}}, wantErr: "contract-drift: checker failed: mid: GET https://registry.test/mid-pkg/latest: status 502"},
		{name: "public error", upstream: harnessManifestJSON, provider: providerManifestJSON, routes: routesFor("registry.test", latestClean, map[string]route{"yy": {http.StatusBadGateway, "nope"}}), wantErr: "contract-drift: provider checker failed: yy: GET https://docs.test/yy: status 502"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, stdout, stderr := runCLI(t, c.upstream, c.provider, "https://registry.test", c.routes)
			if code != 1 || stdout != "" || !strings.Contains(stderr, c.wantErr) {
				t.Fatalf("code = %d, stdout = %q, stderr = %q; want exit 1 with %q", code, stdout, stderr, c.wantErr)
			}
		})
	}
}
