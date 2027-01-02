package main

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

// useTransport swaps http.DefaultTransport so the default HTTP client never
// reaches the network. The previous transport is restored on cleanup.
func useTransport(t *testing.T, rt http.RoundTripper) {
	t.Helper()
	prev := http.DefaultTransport
	http.DefaultTransport = rt
	t.Cleanup(func() { http.DefaultTransport = prev })
}

func serve(status int, body string) roundTripFunc {
	return func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: status,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) {
	return 0, errors.New("connection reset")
}

func TestRunUsesDefaultURL(t *testing.T) {
	useTransport(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if got := r.URL.String(); got != defaultLiteLLMURL {
			t.Errorf("requested %q, want %q", got, defaultLiteLLMURL)
		}
		if _, ok := r.Context().Deadline(); !ok {
			t.Error("model map request has no deadline")
		}
		return serve(http.StatusOK, `{}`)(r)
	}))

	var stdout, stderr bytes.Buffer
	if code := run("", &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestRunNoDrift(t *testing.T) {
	const fixture = `{
		"claude-opus-4-5": {"litellm_provider": "anthropic", "max_input_tokens": 200000},
		"claude-haiku-4-5": {"litellm_provider": "anthropic", "max_input_tokens": 200000.0},
		"claude-sonnet-5": {"litellm_provider": "anthropic", "max_input_tokens": "1000000.0"},
		"claude-opus-5": {"litellm_provider": "anthropic", "max_input_tokens": null},
		"gpt-4": {"litellm_provider": "openai", "max_input_tokens": 128000},
		"claude-3-haiku-20240307": {"litellm_provider": "anthropic", "max_input_tokens": 999},
		"claude-sonnet-4-5-20250929": {"litellm_provider": "anthropic", "max_input_tokens": 200000},
		"sample_spec": "documentation stub, not an object",
		"claude-broken": {"litellm_provider": "anthropic", "max_input_tokens": "abc"}
	}`
	useTransport(t, serve(http.StatusOK, fixture))

	var stdout, stderr bytes.Buffer
	code := run("https://example.test/map.json", &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr=%q", code, stderr.String())
	}
	const want = "No model-window drift: all tracked Anthropic models match LiteLLM.\n"
	if stdout.String() != want {
		t.Errorf("stdout = %q, want %q", stdout.String(), want)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want empty", stderr.String())
	}
}

func TestRunDriftReport(t *testing.T) {
	const (
		mismatchLine   = "- `claude-opus-4-5` — repo says 200000, LiteLLM says 300000"
		uncoveredLine  = "- `claude-future-9` — LiteLLM context window 500000, not tracked by `modelwindows.go`"
		mismatchHead   = "### Context-window mismatches"
		uncoveredHead  = "### Untracked models"
		mismatchEntry  = `"claude-opus-4-5": {"litellm_provider": "anthropic", "max_input_tokens": 300000}`
		uncoveredEntry = `"claude-future-9": {"litellm_provider": "anthropic", "max_input_tokens": 500000}`
	)
	tests := []struct {
		name    string
		fixture string
		lines   []string
		present []string
		absent  []string
	}{
		{
			name:    "mismatch and untracked",
			fixture: "{" + mismatchEntry + ", " + uncoveredEntry + "}",
			lines:   []string{mismatchLine, uncoveredLine},
			present: []string{mismatchHead, uncoveredHead},
		},
		{
			name:    "mismatch only",
			fixture: "{" + mismatchEntry + "}",
			lines:   []string{mismatchLine},
			present: []string{mismatchHead},
			absent:  []string{uncoveredHead, uncoveredLine},
		},
		{
			name:    "untracked only",
			fixture: "{" + uncoveredEntry + "}",
			lines:   []string{uncoveredLine},
			present: []string{uncoveredHead},
			absent:  []string{mismatchHead, mismatchLine},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useTransport(t, serve(http.StatusOK, tt.fixture))

			var stdout, stderr bytes.Buffer
			code := run("https://example.test/map.json", &stdout, &stderr)
			if code != 2 {
				t.Fatalf("exit code = %d, want 2; stderr=%q", code, stderr.String())
			}
			out := stdout.String()
			if !strings.HasPrefix(out, "## Claude model-window drift detected\n") {
				t.Errorf("report missing title:\n%s", out)
			}
			for _, s := range tt.lines {
				if !strings.Contains(out, s) {
					t.Errorf("report missing line %q:\n%s", s, out)
				}
			}
			for _, s := range tt.present {
				if !strings.Contains(out, s) {
					t.Errorf("report missing heading %q:\n%s", s, out)
				}
			}
			for _, s := range tt.absent {
				if strings.Contains(out, s) {
					t.Errorf("report unexpectedly contains %q:\n%s", s, out)
				}
			}
		})
	}
}

func TestRunCheckerFailures(t *testing.T) {
	tests := []struct {
		name      string
		rt        http.RoundTripper
		wantInErr string
	}{
		{
			name: "transport error",
			rt: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return nil, errors.New("connection refused")
			}),
			wantInErr: "connection refused",
		},
		{
			name:      "http error status",
			rt:        serve(http.StatusInternalServerError, ""),
			wantInErr: "status 500",
		},
		{
			name: "read error",
			rt: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(failingReader{}),
				}, nil
			}),
			wantInErr: "connection reset",
		},
		{
			name:      "malformed root",
			rt:        serve(http.StatusOK, "[]"),
			wantInErr: "parse LiteLLM JSON",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useTransport(t, tt.rt)

			var stdout, stderr bytes.Buffer
			code := run("https://example.test/map.json", &stdout, &stderr)
			if code != 1 {
				t.Fatalf("exit code = %d, want 1", code)
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want empty", stdout.String())
			}
			if !strings.HasPrefix(stderr.String(), "model-drift: checker failed: ") {
				t.Errorf("stderr = %q, missing checker prefix", stderr.String())
			}
			if !strings.Contains(stderr.String(), tt.wantInErr) {
				t.Errorf("stderr = %q, want it to contain %q", stderr.String(), tt.wantInErr)
			}
		})
	}
}

func TestRunIssue154ModelsNoDrift(t *testing.T) {
	const fixture = `{
		"claude-haiku-5-5": {"litellm_provider": "anthropic", "max_input_tokens": 1000000},
		"claude-mythos-5-1": {"litellm_provider": "anthropic", "max_input_tokens": 1000000},
		"claude-mythos-5-2": {"litellm_provider": "anthropic", "max_input_tokens": 1000000}
	}`
	useTransport(t, serve(http.StatusOK, fixture))

	var stdout, stderr bytes.Buffer
	code := run("https://example.test/map.json", &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	const want = "No model-window drift: all tracked Anthropic models match LiteLLM.\n"
	if stdout.String() != want {
		t.Errorf("stdout = %q, want %q", stdout.String(), want)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want empty", stderr.String())
	}
}
