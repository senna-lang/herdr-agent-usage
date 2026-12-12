/**
 * Builds OpenPaneSnapshot rows from Herdr's open-agent pane list so the
 * limits pane and the $limit publisher see the same set of panes.
 */
package update

import (
	"github.com/senna-lang/herdr-agent-usage/internal/herdrcli"
	"github.com/senna-lang/herdr-agent-usage/internal/limits"
)

// ListOpenPaneSnapshots lists open agent panes. ok=false means the herdr
// query failed (unknown state), as opposed to a confirmed empty list.
func ListOpenPaneSnapshots() ([]limits.OpenPaneSnapshot, bool) {
	open, ok := herdrcli.ListOpenAgentPanesOK()
	if !ok {
		return nil, false
	}
	snaps := make([]limits.OpenPaneSnapshot, 0, len(open))
	for _, p := range open {
		snaps = append(snaps, paneSnapshot(p.PaneID, p.PaneInfo))
	}
	return snaps, true
}

func paneSnapshot(paneID string, pane herdrcli.PaneInfo) limits.OpenPaneSnapshot {
	snapshot := limits.OpenPaneSnapshot{PaneID: paneID, Cwd: herdrcli.PaneSessionCwd(pane)}
	if pane.Agent != nil {
		snapshot.Agent = *pane.Agent
	}
	snapshot.Label = snapshot.Agent
	if pane.RowLabel != nil {
		snapshot.Label = *pane.RowLabel
	}
	if pane.AgentSession != nil {
		snapshot.SessionID = &pane.AgentSession.Value
	}
	return snapshot
}

// Tokens from pane get belong to its live binding, not necessarily to the
// session that was present when pane list ran.
func livePaneSnapshot(listed limits.OpenPaneSnapshot, pane herdrcli.PaneInfo) (limits.OpenPaneSnapshot, bool) {
	if pane.Agent == nil || *pane.Agent != listed.Agent {
		return limits.OpenPaneSnapshot{}, false
	}
	if listed.SessionID == nil {
		if pane.AgentSession != nil {
			return limits.OpenPaneSnapshot{}, false
		}
	} else if pane.AgentSession == nil || *listed.SessionID != pane.AgentSession.Value {
		return limits.OpenPaneSnapshot{}, false
	}
	return paneSnapshot(listed.PaneID, pane), true
}
