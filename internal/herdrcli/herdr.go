/**
 * Wrapper around the herdr CLI (agent-agnostic).
 */
package herdrcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/provider"
)

const spawnTimeout = 3 * time.Second

// Source is the report-metadata source id for this plugin.
const Source = "usagebar"

// herdrBinFallbackNoticeOnce gates the fallback notice to one line per
// process. herdrBin runs on every callback and a single sidebar refresh makes
// roughly ten calls, so an ungated notice would repeat the same line forever
// in exactly the broken setup the fallback exists for, burying the plugin log
// Herdr captured. HERDR_BIN_PATH cannot change within a process, so the first
// line carries everything the repeats would. Failure notices are deliberately
// not gated: each failure can have a different cause.
var herdrBinFallbackNoticeOnce sync.Once

// herdrBin returns the herdr executable this plugin calls back through.
//
// Herdr exports the path of the running server binary as HERDR_BIN_PATH. That
// path goes stale when the binary is replaced or removed on disk, which the
// kernel reports as `<path> (deleted)`; a package manager that rotates
// versioned directories leaves the same kind of dead path behind. A stale
// value must not disable every callback, so it is used only when it names a
// runnable file and otherwise falls back to `herdr` on PATH.
func herdrBin() string {
	v := os.Getenv("HERDR_BIN_PATH")
	if v == "" {
		return "herdr"
	}
	if isRunnableFile(v) {
		return v
	}
	// Herdr captures plugin stderr, so the fallback stays visible instead of
	// turning into a silent no-op.
	herdrBinFallbackNoticeOnce.Do(func() {
		fmt.Fprintf(os.Stderr, "usagebar: HERDR_BIN_PATH=%s is not runnable, using herdr from PATH\n", v)
	})
	return "herdr"
}

// isRunnableFile reports whether path names an existing regular file with an
// executable bit set. Windows has no executable bit (Go reports 0666 or 0444
// for every file), so there a regular file is enough.
func isRunnableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	return runtime.GOOS == "windows" || info.Mode().Perm()&0o111 != 0
}

// OpenLimitsPane opens this plugin's limits pane as a right split without
// taking focus, through the same herdr binary as every other callback, and
// returns herdr's exit code. It replaces bin/open-limits-pane.sh for the
// open-limits action, which must run one command on every platform.
func OpenLimitsPane() int {
	cmd := exec.Command(herdrBin(), "plugin", "pane", "open",
		"--plugin", "usagebar", "--entrypoint", "limits",
		"--placement", "split", "--direction", "right", "--no-focus")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() > 0 {
			return exitErr.ExitCode()
		}
		fmt.Fprintf(os.Stderr, "usagebar: herdr plugin pane open failed: %v\n", err)
		return 1
	}
	return 0
}

func spawnHerdr(args ...string) (stdout string, ok bool) {
	ctx, cancel := context.WithTimeout(context.Background(), spawnTimeout)
	defer cancel()
	bin := herdrBin()
	cmd := exec.CommandContext(ctx, bin, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = nil
	cmd.Stdin = nil
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "usagebar: herdr %s failed: %v\n", herdrCallLabel(args), err)
		return "", false
	}
	return out.String(), true
}

// herdrCallLabel names the herdr subcommand for diagnostics without echoing
// reported token values.
func herdrCallLabel(args []string) string {
	if len(args) > 2 {
		args = args[:2]
	}
	return strings.Join(args, " ")
}

// PaneInfo is agent / status / session / cwd for a pane.
type PaneInfo struct {
	Agent         *string
	AgentStatus   *string
	AgentSession  *provider.AgentSession
	RowLabel      *string
	Cwd           *string
	ForegroundCwd *string
	Label         *string // raw pane rename (unlike RowLabel, no agent/displayAgent fallback)
	TabID         *string
	WorkspaceID   *string
	Tokens        map[string]string // current server-side metadata tokens; nil when none
}

// RawPaneListEntry is a pane list row from herdr (for pure buildOpenAgentPanes).
type RawPaneListEntry struct {
	PaneID        string
	Agent         string
	Label         string
	DisplayAgent  string
	Cwd           string
	ForegroundCwd string
	WorkspaceID   string
	TabID         string
	SessionKind   string
	SessionValue  string
}

// OpenAgentPane is an open agent pane with id.
type OpenAgentPane struct {
	PaneID string
	PaneInfo
}

// PaneSessionCwd chooses the project directory used to resolve local session
// files. OMP/Pi can leave a language server in the foreground with a cwd
// inside a virtualenv; without an explicit agent session their pane cwd is
// the stable project identity. Other harnesses retain foreground-cwd priority.
func PaneSessionCwd(pane PaneInfo) *string {
	if pane.Agent != nil && (*pane.Agent == "omp" || *pane.Agent == "pi") && pane.AgentSession == nil && pane.Cwd != nil {
		return pane.Cwd
	}
	if pane.ForegroundCwd != nil {
		return pane.ForegroundCwd
	}
	return pane.Cwd
}

func firstNonEmpty(values ...string) *string {
	for _, v := range values {
		if v != "" {
			return &v
		}
	}
	return nil
}

func parseAgentSession(kind, value string) *provider.AgentSession {
	if kind == "" || value == "" {
		return nil
	}
	return &provider.AgentSession{Kind: kind, Value: value}
}

// ResolveRowLabel priority: pane rename > tab label > display_agent > agent.
func ResolveRowLabel(label, displayAgent, agent, tabLabel string) *string {
	return firstNonEmpty(label, tabLabel, displayAgent, agent)
}

// BuildOpenAgentPanes is the pure core of listOpenAgentPanes.
func BuildOpenAgentPanes(panes []RawPaneListEntry, tabLabelsByTabID map[string]string) []OpenAgentPane {
	var out []OpenAgentPane
	for _, pane := range panes {
		if pane.PaneID == "" || pane.Agent == "" {
			continue
		}
		tabLabel := ""
		if pane.TabID != "" {
			tabLabel = tabLabelsByTabID[pane.TabID]
		}
		row := ResolveRowLabel(pane.Label, pane.DisplayAgent, pane.Agent, tabLabel)
		agent := pane.Agent
		info := PaneInfo{
			Agent:        &agent,
			AgentSession: parseAgentSession(pane.SessionKind, pane.SessionValue),
			RowLabel:     row,
		}
		if pane.Cwd != "" {
			c := pane.Cwd
			info.Cwd = &c
		}
		if pane.ForegroundCwd != "" {
			c := pane.ForegroundCwd
			info.ForegroundCwd = &c
		}
		out = append(out, OpenAgentPane{PaneID: pane.PaneID, PaneInfo: info})
	}
	return out
}

// GetPaneInfo fetches pane get JSON for paneId.
func GetPaneInfo(paneID string) PaneInfo {
	stdout, ok := spawnHerdr("pane", "get", paneID)
	if !ok || stdout == "" {
		return PaneInfo{}
	}
	var parsed struct {
		Result *struct {
			Pane *struct {
				Agent         *string           `json:"agent"`
				AgentStatus   *string           `json:"agent_status"`
				Label         *string           `json:"label"`
				DisplayAgent  *string           `json:"display_agent"`
				Cwd           *string           `json:"cwd"`
				ForegroundCwd *string           `json:"foreground_cwd"`
				TabID         *string           `json:"tab_id"`
				WorkspaceID   *string           `json:"workspace_id"`
				Tokens        map[string]string `json:"tokens"`
				AgentSession  *struct {
					Kind  *string `json:"kind"`
					Value *string `json:"value"`
				} `json:"agent_session"`
			} `json:"pane"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil || parsed.Result == nil || parsed.Result.Pane == nil {
		return PaneInfo{}
	}
	p := parsed.Result.Pane
	var session *provider.AgentSession
	if p.AgentSession != nil && p.AgentSession.Kind != nil && p.AgentSession.Value != nil {
		session = parseAgentSession(*p.AgentSession.Kind, *p.AgentSession.Value)
	}
	agent := p.Agent
	rowLabel := firstNonEmpty(
		deref(p.Label),
		deref(p.DisplayAgent),
		deref(agent),
	)
	return PaneInfo{
		Agent:         agent,
		AgentStatus:   p.AgentStatus,
		AgentSession:  session,
		RowLabel:      rowLabel,
		Cwd:           p.Cwd,
		ForegroundCwd: p.ForegroundCwd,
		Label:         p.Label,
		TabID:         p.TabID,
		WorkspaceID:   p.WorkspaceID,
		Tokens:        p.Tokens,
	}
}

// TabInfo is a tab's rename label and its auto-assigned number. Herdr
// defaults a fresh tab's label to its own number as a string (e.g. tab 1
// starts out labeled "1"), which callers use to detect an un-renamed tab.
type TabInfo struct {
	Label  string
	Number int
}

// parseTabInfo is the pure core of GetTabInfo.
func parseTabInfo(stdout string) TabInfo {
	var parsed struct {
		Result *struct {
			Tab *struct {
				Label  *string `json:"label"`
				Number *int    `json:"number"`
			} `json:"tab"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil || parsed.Result == nil || parsed.Result.Tab == nil {
		return TabInfo{}
	}
	t := parsed.Result.Tab
	info := TabInfo{Label: deref(t.Label)}
	if t.Number != nil {
		info.Number = *t.Number
	}
	return info
}

// GetTabInfo fetches tab get JSON for tabID.
func GetTabInfo(tabID string) TabInfo {
	if tabID == "" {
		return TabInfo{}
	}
	stdout, ok := spawnHerdr("tab", "get", tabID)
	if !ok || stdout == "" {
		return TabInfo{}
	}
	return parseTabInfo(stdout)
}

// WorkspaceInfo is a workspace's ("space") rename label.
type WorkspaceInfo struct {
	Label string
}

// parseWorkspaceInfo is the pure core of GetWorkspaceInfo.
func parseWorkspaceInfo(stdout string) WorkspaceInfo {
	var parsed struct {
		Result *struct {
			Workspace *struct {
				Label *string `json:"label"`
			} `json:"workspace"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil || parsed.Result == nil || parsed.Result.Workspace == nil {
		return WorkspaceInfo{}
	}
	return WorkspaceInfo{Label: deref(parsed.Result.Workspace.Label)}
}

// GetWorkspaceInfo fetches workspace get JSON for workspaceID.
func GetWorkspaceInfo(workspaceID string) WorkspaceInfo {
	if workspaceID == "" {
		return WorkspaceInfo{}
	}
	stdout, ok := spawnHerdr("workspace", "get", workspaceID)
	if !ok || stdout == "" {
		return WorkspaceInfo{}
	}
	return parseWorkspaceInfo(stdout)
}

// PaneNaming is the naming context behind a pane's sidebar row-1 title,
// flattened out of PaneInfo's pointers so callers compose plain strings.
type PaneNaming struct {
	PaneLabel      string
	TabLabel       string
	TabNumber      int
	WorkspaceLabel string
}

// buildPaneNaming is the pure core of GetPaneNaming: the fetchers are
// injected so the round-trip skip below is testable without a live herdr.
func buildPaneNaming(
	pane PaneInfo,
	getTab func(string) TabInfo,
	getWorkspace func(string) WorkspaceInfo,
) PaneNaming {
	tab := getTab(deref(pane.TabID))
	naming := PaneNaming{
		PaneLabel: deref(pane.Label),
		TabLabel:  tab.Label,
		TabNumber: tab.Number,
	}
	// The workspace name only ever serves as the tab name's fallback, so a
	// tab that names itself costs one CLI round-trip here instead of two.
	if core.TabLabelIsDefault(tab.Label, tab.Number) {
		naming.WorkspaceLabel = getWorkspace(deref(pane.WorkspaceID)).Label
	}
	return naming
}

// GetPaneNaming resolves the pane's own label plus the tab and workspace
// labels its sidebar title falls back through.
func GetPaneNaming(pane PaneInfo) PaneNaming {
	return buildPaneNaming(pane, GetTabInfo, GetWorkspaceInfo)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// GetSidebarWidthColumns returns layout area.x as the sidebar width. That holds
// where Herdr lays the terminal area out right of the sidebar (0.8.x); Herdr
// 0.9.3 returns x = 0, reported here as unknown (nil).
func GetSidebarWidthColumns(paneID string) *int {
	stdout, ok := spawnHerdr("pane", "layout", "--pane", paneID)
	if !ok || stdout == "" {
		return nil
	}
	var parsed struct {
		Result *struct {
			Layout *struct {
				Area *struct {
					X *float64 `json:"x"`
				} `json:"area"`
			} `json:"layout"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil {
		return nil
	}
	if parsed.Result == nil || parsed.Result.Layout == nil || parsed.Result.Layout.Area == nil || parsed.Result.Layout.Area.X == nil {
		return nil
	}
	x := *parsed.Result.Layout.Area.X
	if x <= 0 {
		return nil
	}
	v := int(x)
	return &v
}

// SetMetadataToken reports one named presentation token for use in configurable
// Herdr 0.7.4+ sidebar rows (for example $limit).
func SetMetadataToken(paneID, source, name, value string) bool {
	_, ok := spawnHerdr("pane", "report-metadata", paneID, "--source", source, "--token", name+"="+value)
	return ok
}

// ClearMetadataToken removes one named presentation token owned by source.
func ClearMetadataToken(paneID, source, name string) bool {
	_, ok := spawnHerdr("pane", "report-metadata", paneID, "--source", source, "--clear-token", name)
	return ok
}

// ShowNotification runs herdr notification show; returns whether shown.
func ShowNotification(title, body string) bool {
	stdout, ok := spawnHerdr("notification", "show", title, "--body", body)
	if !ok || stdout == "" {
		return false
	}
	var parsed struct {
		Result *struct {
			Shown *bool `json:"shown"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil {
		return false
	}
	return parsed.Result != nil && parsed.Result.Shown != nil && *parsed.Result.Shown
}

// ListOpenAgentPanes lists panes that have an attached agent.
func ListOpenAgentPanes() []OpenAgentPane {
	panes, _ := ListOpenAgentPanesOK()
	return panes
}

// ListOpenAgentPanesOK is ListOpenAgentPanes plus whether the pane query
// succeeded, so callers can distinguish "no agent panes open" (ok=true,
// empty) from "herdr query failed" (ok=false).
func ListOpenAgentPanesOK() ([]OpenAgentPane, bool) {
	stdout, ok := spawnHerdr("pane", "list")
	if !ok || stdout == "" {
		return nil, false
	}
	var parsed struct {
		Result *struct {
			Panes []struct {
				PaneID        *string `json:"pane_id"`
				Agent         *string `json:"agent"`
				Label         *string `json:"label"`
				DisplayAgent  *string `json:"display_agent"`
				Cwd           *string `json:"cwd"`
				ForegroundCwd *string `json:"foreground_cwd"`
				WorkspaceID   *string `json:"workspace_id"`
				TabID         *string `json:"tab_id"`
				AgentSession  *struct {
					Kind  *string `json:"kind"`
					Value *string `json:"value"`
				} `json:"agent_session"`
			} `json:"panes"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil || parsed.Result == nil {
		return nil, false
	}
	workspaceIDs := map[string]struct{}{}
	var raw []RawPaneListEntry
	for _, p := range parsed.Result.Panes {
		entry := RawPaneListEntry{
			PaneID: deref(p.PaneID),
			Agent:  deref(p.Agent),
		}
		entry.Label = deref(p.Label)
		entry.DisplayAgent = deref(p.DisplayAgent)
		entry.Cwd = deref(p.Cwd)
		entry.ForegroundCwd = deref(p.ForegroundCwd)
		entry.WorkspaceID = deref(p.WorkspaceID)
		entry.TabID = deref(p.TabID)
		if p.AgentSession != nil {
			entry.SessionKind = deref(p.AgentSession.Kind)
			entry.SessionValue = deref(p.AgentSession.Value)
		}
		if entry.WorkspaceID != "" {
			workspaceIDs[entry.WorkspaceID] = struct{}{}
		}
		raw = append(raw, entry)
	}
	tabLabels := map[string]string{}
	for ws := range workspaceIDs {
		for k, v := range fetchTabLabels(ws) {
			tabLabels[k] = v
		}
	}
	return BuildOpenAgentPanes(raw, tabLabels), true
}

func fetchTabLabels(workspaceID string) map[string]string {
	stdout, ok := spawnHerdr("tab", "list", "--workspace", workspaceID)
	if !ok || stdout == "" {
		return nil
	}
	var parsed struct {
		Result *struct {
			Tabs []struct {
				TabID *string `json:"tab_id"`
				Label *string `json:"label"`
			} `json:"tabs"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil || parsed.Result == nil {
		return nil
	}
	out := map[string]string{}
	for _, tab := range parsed.Result.Tabs {
		if tab.TabID != nil && *tab.TabID != "" && tab.Label != nil && *tab.Label != "" {
			out[*tab.TabID] = *tab.Label
		}
	}
	return out
}
