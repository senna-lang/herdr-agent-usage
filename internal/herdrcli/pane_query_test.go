/**
 * Wire-response tests for the herdr query wrappers: GetPaneInfo, GetTabInfo,
 * GetWorkspaceInfo and GetSidebarWidthColumns. Each subtest feeds the JSON a
 * herdr CLI call prints through a stand-in executable, so the envelope shape is
 * what is under test.
 */
package herdrcli

import (
	"reflect"
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/provider"
)

// newPaneQueryShim installs a herdr stand-in that prints
// HERDR_TEST_QUERY_RESPONSE byte-for-byte, and points both the herdr binary
// override and PATH at it. Subtests choose their response with t.Setenv.
func newPaneQueryShim(t *testing.T) {
	installHerdrShim(t, "#!/bin/sh\nprintf '%s' \"$HERDR_TEST_QUERY_RESPONSE\"\n")
}

func TestGetPaneInfo_ReadsWireResponse(t *testing.T) {
	newPaneQueryShim(t)

	t.Run("pane with agent session", func(t *testing.T) {
		t.Setenv("HERDR_TEST_QUERY_RESPONSE", `{"id":"cli:pane:get","result":{"type":"pane_info","pane":{"agent":"claude","agent_status":"working","label":"review","display_agent":"Claude","cwd":"/repo","foreground_cwd":"/repo/sub","tab_id":"w6:t1","workspace_id":"w6","agent_session":{"kind":"claude_code","value":"sess-1"}}}}`)
		got := GetPaneInfo("w6:p1")
		if deref(got.Agent) != "claude" || deref(got.Label) != "review" || deref(got.ForegroundCwd) != "/repo/sub" {
			t.Fatalf("agent=%q label=%q foreground_cwd=%q", deref(got.Agent), deref(got.Label), deref(got.ForegroundCwd))
		}
		want := provider.AgentSession{Kind: "claude_code", Value: "sess-1"}
		if got.AgentSession == nil || *got.AgentSession != want {
			t.Fatalf("AgentSession = %+v want %+v", got.AgentSession, want)
		}
	})

	for _, tt := range []struct {
		name    string
		session string
	}{
		{name: "kind without value", session: `{"kind":"claude_code"}`},
		{name: "value without kind", session: `{"value":"sess-1"}`},
	} {
		t.Run("partial session "+tt.name, func(t *testing.T) {
			t.Setenv("HERDR_TEST_QUERY_RESPONSE", `{"id":"cli:pane:get","result":{"pane":{"agent":"claude","agent_session":`+tt.session+`}}}`)
			got := GetPaneInfo("w6:p1")
			if got.AgentSession != nil {
				t.Fatalf("AgentSession = %+v want nil", got.AgentSession)
			}
			if deref(got.Agent) != "claude" {
				t.Fatalf("agent = %q want claude", deref(got.Agent))
			}
		})
	}

	for _, tt := range []struct {
		name     string
		response string
	}{
		{name: "empty output", response: ``},
		{name: "not json", response: `{"result":`},
		{name: "no result", response: `{"id":"cli:pane:get"}`},
		{name: "no pane", response: `{"result":{}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HERDR_TEST_QUERY_RESPONSE", tt.response)
			if got := GetPaneInfo("w6:p1"); !reflect.DeepEqual(got, PaneInfo{}) {
				t.Fatalf("got %+v want zero PaneInfo", got)
			}
		})
	}
}

// tabAndWorkspaceResponse carries both result.tab and result.workspace, so one
// shim answers both getters with distinct labels.
const tabAndWorkspaceResponse = `{"id":"cli:tab:get","result":{"tab":{"label":"build","number":3,"tab_id":"w6:t3","workspace_id":"w6"},"workspace":{"label":"herdr-agent-usage","workspace_id":"w6"}}}`

func TestGetTabAndWorkspaceInfo_ReadsWireResponse(t *testing.T) {
	newPaneQueryShim(t)

	t.Run("valid ids resolve tab and workspace", func(t *testing.T) {
		t.Setenv("HERDR_TEST_QUERY_RESPONSE", tabAndWorkspaceResponse)
		if got, want := GetTabInfo("w6:t3"), (TabInfo{Label: "build", Number: 3}); got != want {
			t.Fatalf("GetTabInfo = %+v want %+v", got, want)
		}
		if got, want := GetWorkspaceInfo("w6"), (WorkspaceInfo{Label: "herdr-agent-usage"}); got != want {
			t.Fatalf("GetWorkspaceInfo = %+v want %+v", got, want)
		}
	})

	t.Run("empty ids return zero even when herdr responds", func(t *testing.T) {
		t.Setenv("HERDR_TEST_QUERY_RESPONSE", tabAndWorkspaceResponse)
		if got := GetTabInfo(""); got != (TabInfo{}) {
			t.Fatalf("GetTabInfo(\"\") = %+v want zero", got)
		}
		if got := GetWorkspaceInfo(""); got != (WorkspaceInfo{}) {
			t.Fatalf("GetWorkspaceInfo(\"\") = %+v want zero", got)
		}
	})

	for _, tt := range []struct {
		name     string
		response string
	}{
		{name: "empty output", response: ``},
		{name: "not json", response: `{"result":`},
		{name: "no tab or workspace", response: `{"result":{}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HERDR_TEST_QUERY_RESPONSE", tt.response)
			if got := GetTabInfo("w6:t3"); got != (TabInfo{}) {
				t.Fatalf("GetTabInfo = %+v want zero", got)
			}
			if got := GetWorkspaceInfo("w6"); got != (WorkspaceInfo{}) {
				t.Fatalf("GetWorkspaceInfo = %+v want zero", got)
			}
		})
	}
}

func TestGetSidebarWidthColumns_ReadsWireResponse(t *testing.T) {
	newPaneQueryShim(t)

	for _, tt := range []struct {
		name     string
		response string
		// want is the expected column count; 0 means nil (width unknown).
		want int
	}{
		{name: "positive x", response: `{"id":"cli:pane:layout","result":{"layout":{"area":{"x":32,"y":0,"width":180,"height":50}}}}`, want: 32},
		{name: "one column", response: `{"id":"cli:pane:layout","result":{"layout":{"area":{"x":1,"y":0,"width":180,"height":50}}}}`, want: 1},
		{name: "zero x", response: `{"id":"cli:pane:layout","result":{"layout":{"area":{"x":0,"y":0,"width":180,"height":50}}}}`},
		{name: "negative x", response: `{"id":"cli:pane:layout","result":{"layout":{"area":{"x":-4,"y":0,"width":180,"height":50}}}}`},
		{name: "missing area", response: `{"result":{"layout":{}}}`},
		{name: "missing x", response: `{"result":{"layout":{"area":{"y":0}}}}`},
		{name: "malformed json", response: `{"result":`},
		{name: "empty output", response: ``},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HERDR_TEST_QUERY_RESPONSE", tt.response)
			got := GetSidebarWidthColumns("w6:p1")
			if tt.want == 0 {
				if got != nil {
					t.Fatalf("got %d want nil", *got)
				}
				return
			}
			if got == nil {
				t.Fatalf("got nil want %d", tt.want)
			}
			if *got != tt.want {
				t.Fatalf("got %d want %d", *got, tt.want)
			}
		})
	}
}
