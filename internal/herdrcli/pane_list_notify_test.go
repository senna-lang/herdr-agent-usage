/**
 * Tests for ListOpenAgentPanesOK and ShowNotification against a fake herdr CLI.
 */
package herdrcli

import (
	"strconv"
	"testing"
)

// shimPanesJSON is a pane list with an agent pane that has a session, an agent
// pane whose tab has no label, and an agent pane with a tab but no workspace.
const shimPanesJSON = `{"id":"cli:pane:list","result":{"type":"pane_list","panes":[` +
	`{"pane_id":"w1:p1","agent":"claude","display_agent":"Claude Code","cwd":"/work/app",` +
	`"workspace_id":"work-1","tab_id":"tab-1","agent_session":{"kind":"claude","value":"sess-1"}},` +
	`{"pane_id":"w1:p2","agent":"codex","display_agent":"Codex","workspace_id":"work-1","tab_id":"tab-2"},` +
	`{"pane_id":"w1:p3","agent":"pi","display_agent":"Pi","tab_id":"tab-9"}]}}`

// shimTabsJSON labels work-1's tabs. The malformed entries (no tab_id, no
// label, empty tab_id) must be skipped without disturbing the valid ones.
const shimTabsJSON = `{"id":"cli:tab:list","result":{"type":"tab_list","tabs":[` +
	`{"tab_id":"tab-1","label":"build"},` +
	`{"tab_id":"tab-2","label":""},` +
	`{"tab_id":"tab-3"},` +
	`{"label":"nobody"},` +
	`{"tab_id":"","label":"ghost"}]}}`

// shimStrayTabsJSON is what any other tab list call returns. A pane without a
// workspace must never read it.
const shimStrayTabsJSON = `{"result":{"tabs":[{"tab_id":"tab-9","label":"stray"}]}}`

// paneListShimScript answers `pane list` and `tab list --workspace work-1` with
// the stdout and exit code selected by HERDR_TEST_PANE_LIST_* (see
// setPaneListResponses). Any other tab list call gets the stray tabs.
const paneListShimScript = `#!/bin/sh
case "$*" in
"pane list")
printf '%s' "$HERDR_TEST_PANE_LIST_PANES"
exit "$HERDR_TEST_PANE_LIST_PANES_EXIT" ;;
"tab list --workspace work-1")
printf '%s' "$HERDR_TEST_PANE_LIST_TABS"
exit "$HERDR_TEST_PANE_LIST_TABS_EXIT" ;;
"tab list --workspace "*)
printf '%s' '` + shimStrayTabsJSON + `'
exit 0 ;;
*) exit 2 ;;
esac
`

// notifyShimScript answers `notification show build-ok --body done` with the
// stdout and exit code selected by HERDR_TEST_NOTIFY_* (see setNotifyResponse).
const notifyShimScript = `#!/bin/sh
case "$*" in
"notification show build-ok --body done")
printf '%s' "$HERDR_TEST_NOTIFY_PAYLOAD"
exit "$HERDR_TEST_NOTIFY_EXIT" ;;
*) exit 2 ;;
esac
`

// installHerdrShim points HERDR_BIN_PATH and PATH at a fake herdr script.
func installHerdrShim(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	bin := writeFakeHerdr(t, dir, script)
	t.Setenv("HERDR_BIN_PATH", bin)
	t.Setenv("PATH", dir)
}

// setPaneListResponses selects what paneListShimScript prints and exits with.
func setPaneListResponses(t *testing.T, panes string, panesExit int, tabs string, tabsExit int) {
	t.Helper()
	t.Setenv("HERDR_TEST_PANE_LIST_PANES", panes)
	t.Setenv("HERDR_TEST_PANE_LIST_PANES_EXIT", strconv.Itoa(panesExit))
	t.Setenv("HERDR_TEST_PANE_LIST_TABS", tabs)
	t.Setenv("HERDR_TEST_PANE_LIST_TABS_EXIT", strconv.Itoa(tabsExit))
}

// setNotifyResponse selects what notifyShimScript prints and exits with.
func setNotifyResponse(t *testing.T, payload string, exit int) {
	t.Helper()
	t.Setenv("HERDR_TEST_NOTIFY_PAYLOAD", payload)
	t.Setenv("HERDR_TEST_NOTIFY_EXIT", strconv.Itoa(exit))
}

func TestListOpenAgentPanesOK_ResolvesRowLabels(t *testing.T) {
	installHerdrShim(t, paneListShimScript)
	setPaneListResponses(t, shimPanesJSON, 0, shimTabsJSON, 0)

	panes, ok := ListOpenAgentPanesOK()
	if !ok {
		t.Fatal("ok = false, want true")
	}
	want := []struct{ id, label string }{
		{"w1:p1", "build"},
		{"w1:p2", "Codex"},
		{"w1:p3", "Pi"},
	}
	if len(panes) != len(want) {
		t.Fatalf("got %d panes, want %d", len(panes), len(want))
	}
	for i, w := range want {
		if panes[i].PaneID != w.id || deref(panes[i].RowLabel) != w.label {
			t.Fatalf("pane %d = %q/%q, want %q/%q", i, panes[i].PaneID, deref(panes[i].RowLabel), w.id, w.label)
		}
	}
	s := panes[0].AgentSession
	if s == nil || s.Kind != "claude" || s.Value != "sess-1" {
		t.Fatalf("session = %+v, want claude/sess-1", s)
	}
}

func TestListOpenAgentPanesOK_PaneQueryFailureOrMalformedPayload(t *testing.T) {
	installHerdrShim(t, paneListShimScript)
	for _, tt := range []struct {
		name   string
		panes  string
		exit   int
		wantOK bool
	}{
		{name: "well-formed empty list", panes: `{"result":{"panes":[]}}`, wantOK: true},
		{name: "malformed JSON", panes: `{"result":`},
		{name: "type mismatch", panes: `{"result":{"panes":[{"pane_id":"w1:p1","agent":"claude"},{"pane_id":7}]}}`},
		{name: "missing result", panes: `{"id":"cli:pane:list"}`},
		{name: "no output", panes: ""},
		{name: "failed call ignores printed payload", panes: shimPanesJSON, exit: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			setPaneListResponses(t, tt.panes, tt.exit, shimTabsJSON, 0)

			panes, ok := ListOpenAgentPanesOK()
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOK)
			}
			if !tt.wantOK && panes != nil {
				t.Fatalf("panes = %+v, want nil", panes)
			}
			if tt.wantOK && len(panes) != 0 {
				t.Fatalf("got %d panes, want 0", len(panes))
			}
		})
	}
}

func TestListOpenAgentPanesOK_TabLookupFailureFallsBackToDisplayAgent(t *testing.T) {
	installHerdrShim(t, paneListShimScript)
	for _, tt := range []struct {
		name string
		tabs string
		exit int
	}{
		{name: "failed call ignores printed payload", tabs: shimTabsJSON, exit: 1},
		{name: "malformed JSON", tabs: `{"result":`},
		{name: "type mismatch", tabs: `{"result":{"tabs":[{"tab_id":"tab-1","label":"build"},{"tab_id":5}]}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			setPaneListResponses(t, shimPanesJSON, 0, tt.tabs, tt.exit)

			panes, ok := ListOpenAgentPanesOK()
			if !ok {
				t.Fatal("ok = false, want true: the pane query succeeded")
			}
			if len(panes) != 3 {
				t.Fatalf("got %d panes, want 3", len(panes))
			}
			if got := deref(panes[0].RowLabel); got != "Claude Code" {
				t.Fatalf("row label = %q, want display_agent %q", got, "Claude Code")
			}
		})
	}
}

func TestShowNotification_ReportsShown(t *testing.T) {
	installHerdrShim(t, notifyShimScript)
	for _, tt := range []struct {
		name    string
		payload string
		exit    int
		want    bool
	}{
		{name: "shown true", payload: `{"result":{"shown":true}}`, want: true},
		{name: "shown false", payload: `{"result":{"shown":false}}`},
		{name: "shown missing", payload: `{"result":{}}`},
		{name: "result missing", payload: `{"id":"cli:notification:show"}`},
		{name: "malformed JSON", payload: `{"result":`},
		{name: "no output", payload: ""},
		{name: "failed call ignores printed payload", payload: `{"result":{"shown":true}}`, exit: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			setNotifyResponse(t, tt.payload, tt.exit)

			if got := ShowNotification("build-ok", "done"); got != tt.want {
				t.Fatalf("ShowNotification = %v, want %v", got, tt.want)
			}
		})
	}
}
