/**
 * Tests for Kilo's session-row extraction.
 *
 * The properties under test: the context reading is exactly input plus cache
 * read plus cache write with output excluded, the payload cap is inclusive at
 * maxPartBytes, and a message's provider and model come from the nested v2
 * shape ahead of the top-level shape.
 */
package kilo

import (
	"strings"
	"testing"
)

func TestParseStepUsage_ContextIsInputPlusCacheAndExcludesOutput(t *testing.T) {
	raw := `{"type":"step-finish","model":{"providerID":"kilo","modelID":"model-step"},"tokens":{"input":7,"output":5,"cache":{"read":11,"write":13}}}`
	got := ParseStepUsage(raw)
	if got == nil {
		t.Fatal("completed step was rejected")
	}
	if got.CacheFresh != 7 || got.CacheRead != 11 || got.CacheWrite != 13 {
		t.Fatalf("components = fresh %d, read %d, write %d; want 7, 11, 13",
			got.CacheFresh, got.CacheRead, got.CacheWrite)
	}
	if got.ContextTokens != 31 {
		t.Fatalf("context = %d, want 31 (input+read+write, output excluded)", got.ContextTokens)
	}
	if got.ProviderID != "kilo" || got.ModelID != "model-step" {
		t.Fatalf("identity = %q/%q, want kilo/model-step", got.ProviderID, got.ModelID)
	}
}

// stepFinishPadded returns a completed step whose JSON is exactly size bytes,
// padded with insignificant whitespace after the opening brace. The payload is
// never printed, so a failure stays readable.
func stepFinishPadded(t *testing.T, size int) string {
	t.Helper()
	const body = `{"type":"step-finish","tokens":{"input":1,"output":2,"cache":{"read":3,"write":4}}}`
	pad := size - len(body)
	if pad < 0 {
		t.Fatalf("size %d is smaller than the payload", size)
	}
	return "{" + strings.Repeat(" ", pad) + body[1:]
}

func TestParseStepUsage_PayloadCapIsInclusive(t *testing.T) {
	at := stepFinishPadded(t, maxPartBytes)
	if len(at) != maxPartBytes {
		t.Fatalf("fixture length = %d, want %d", len(at), maxPartBytes)
	}
	got := ParseStepUsage(at)
	if got == nil {
		t.Fatal("payload exactly at the cap was rejected")
	}
	if got.ContextTokens != 8 {
		t.Fatalf("context at the cap = %d, want 8", got.ContextTokens)
	}

	over := stepFinishPadded(t, maxPartBytes+1)
	if got := ParseStepUsage(over); got != nil {
		t.Fatalf("payload one byte over the cap was parsed: context %d", got.ContextTokens)
	}
}

func TestParseMessageIdentity(t *testing.T) {
	for _, tc := range []struct {
		name         string
		raw          string
		wantProvider string
		wantModel    string
	}{
		{
			name:         "nested model prefers modelID over id and nested provider over top level",
			raw:          `{"providerID":"prov-top","modelID":"model-top","model":{"providerID":"prov-nested","modelID":"model-modelid","id":"model-id"}}`,
			wantProvider: "prov-nested",
			wantModel:    "model-modelid",
		},
		{
			name:         "nested model with only id uses id",
			raw:          `{"providerID":"prov-top","modelID":"model-top","model":{"providerID":"prov-nested","id":"model-id"}}`,
			wantProvider: "prov-nested",
			wantModel:    "model-id",
		},
		{
			name:         "nested provider absent falls back to top-level provider and model",
			raw:          `{"providerID":"prov-top","modelID":"model-top","model":{"modelID":"model-nested"}}`,
			wantProvider: "prov-top",
			wantModel:    "model-top",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseMessageIdentity(tc.raw)
			if got.ProviderID != tc.wantProvider || got.ModelID != tc.wantModel {
				t.Fatalf("identity = %q/%q, want %q/%q",
					got.ProviderID, got.ModelID, tc.wantProvider, tc.wantModel)
			}
		})
	}
}
