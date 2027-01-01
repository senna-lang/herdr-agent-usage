// Command usagebar is the Herdr Agent Usage plugin binary.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/herdrcli"
	"github.com/senna-lang/herdr-agent-usage/internal/limits"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/antigravity"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/claude"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/cursor"
	"github.com/senna-lang/herdr-agent-usage/internal/providers/opencode"
	"github.com/senna-lang/herdr-agent-usage/internal/ratelimit"
	"github.com/senna-lang/herdr-agent-usage/internal/setup"
	"github.com/senna-lang/herdr-agent-usage/internal/update"
	"github.com/senna-lang/herdr-agent-usage/internal/updatecheck"
	"golang.org/x/term"
)

// version is overridden at release time via -ldflags "-X main.version=vX.Y.Z".
var version = "0.1.0-dev"

func main() {
	// The config dir must be known before the plugin config is loaded below.
	rest, err := applyConfigDirFlag(os.Args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "usagebar: %v\n", err)
		os.Exit(2)
	}
	if len(rest) == 0 {
		printUsage(os.Stderr)
		os.Exit(2)
	}
	cmd := rest[0]
	args := rest[1:]
	if cmd == "pane-context" {
		os.Exit(runPaneContext(args, os.Stdin, os.Stdout, os.Stderr, lookupOpenTranscripts))
	}

	limits.SetShowNotification(herdrcli.ShowNotification)
	env := environment()
	configDir := setup.ResolvePluginConfigDir(env)
	config := setup.LoadPluginConfig(configDir)
	limits.SetSidebarBars(config.SidebarBars)
	// $limit presentation is a plugin-config choice, read once per process so
	// every hook (status, watch, startup) renders the same shape.
	limits.SetSidebarWindows(setup.NormalizeSidebarWindows(
		config.SidebarWindows,
	))

	switch cmd {
	case "version", "--version", "-V":
		fmt.Printf("usagebar %s\n", version)
	case "help", "--help", "-h":
		printUsage(os.Stdout)
	case "status", "update":
		reportQuotaPolicyError(cmd, config.QuotaPolicy)
		// force when invoked as a plugin action (refresh)
		force := os.Getenv("HERDR_PLUGIN_ACTION_ID") != "" || hasFlag(args, "--force")
		update.RunUpdate(force)
		startIdleWatch()
	case "setup":
		writeToast := hasFlag(args, "--write-toast") || hasFlag(args, "--apply-toast")
		report := setup.RunSetup(setup.SetupOptions{WriteToast: writeToast})
		fmt.Print(strings.Join(report.Lines, "\n") + "\n")
	case "limits", "panel":
		if err := runLimitsPane(args, config, configDir); err != nil {
			fmt.Fprintf(os.Stderr, "usagebar limits: %v\n", err)
			os.Exit(1)
		}
	case "notify":
		if hasFlag(args, "--json") {
			runNotifyJSON(args, config)
			return
		}
		runNotify(config)
	case "startup":
		reportQuotaPolicyError(cmd, config.QuotaPolicy)
		// Herdr [[startup]] / live handoff: restore every open pane's tokens.
		update.RepublishOpenAgentPanes()
		startIdleWatch()
	case "watch":
		update.RunWatch(resolveCwd(), time.Now, time.Sleep, nil)
	case "check-update":
		runUpdateCheck(args)
	case "open-limits-pane":
		// open-limits action: one command on every platform (see herdr-plugin.toml)
		os.Exit(herdrcli.OpenLimitsPane())
	case "statusline":
		// Claude Code statusLine bridge (stdin JSON → cache + toasts + summary stdout)
		runStatusLine(env, config)
	case "cursor-statusline":
		// Cursor CLI statusLine bridge (stdin JSON → context snapshot + summary stdout)
		runCursorStatusLine()
	case "antigravity-statusline":
		// Antigravity CLI statusLine bridge (stdin JSON → context+quota snapshot + summary stdout)
		runAntigravityStatusLine(config.QuotaPolicy)
	case "collect":
		// debug: print JSON of collected limits once
		runCollectJSON(args, config)
	case "opencode-check":
		// debug: report each stage of the OpenCode Go usage path
		runOpenCodeCheck(config.QuotaPolicy)
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", cmd)
		printUsage(os.Stderr)
		os.Exit(2)
	}
}

func printUsage(w *os.File) {
	fmt.Fprint(w, `usagebar — Herdr Agent Usage (Go)

Usage:
  usagebar [--config-dir DIR] <command> ...
                                     DIR replaces HERDR_PLUGIN_CONFIG_DIR, for
                                     hosts that cannot set a child's environment
  usagebar status|update [--force]   Update sidebar metadata tokens for HERDR_PANE_ID
  usagebar startup                   Restore tokens for every open agent pane
  usagebar watch                     Idle $limit refresh while the limits pane is closed
  usagebar limits|panel              Interactive limits panel (q quit, r refresh)
                                     Shows providers with an open agent pane;
                                     --all shows every allowed provider
  usagebar limits --once [--all]     Print panel once to stdout
  usagebar notify                    Check non-Claude primary rate-limit toasts
  usagebar notify --json [--panes JSON|-]
                                     Print due toasts as JSON (all providers,
                                     Claude included) and record them as shown
  usagebar check-update [--current-version X.Y.Z] [--force] [--quiet]
                                     Check GitHub Releases for a newer plugin version
                                     USAGEBAR_DISABLE_UPDATE_CHECK=1 disables it
                                     Without --current-version, the version in the
                                     plugin root's herdr-plugin.toml
  usagebar open-limits-pane          Open the limits pane as a right split
  usagebar statusline                Claude Code statusLine (stdin rate_limits)
  usagebar cursor-statusline         Cursor CLI statusLine (stdin context_window)
  usagebar antigravity-statusline    Antigravity CLI statusLine (stdin context_window+quota)
  usagebar setup [--write-toast]     Seed plugin config / show snippets
  usagebar collect [--all] [--quotas-only] [--format v1] [--panes JSON|-]
                                     Print limits as JSON; --all shows every allowed provider.
                                     --quotas-only skips pane activity, API spend and cache diagnostics;
                                     --format v1 prints the versioned contract
                                     (docs/collect-json-v1.md); --panes supplies
                                     the open agent panes instead of asking herdr
  usagebar pane-context --panes JSON|-
                                     Print context for host panes with an open transcript
  usagebar opencode-check            Debug: report the OpenCode Go usage path
                                     (browser session import → opencode.ai fetch)
  usagebar version

`)
}

// runUpdateCheck is the check-update entrypoint bound to the real process
// environment, the GitHub-backed checker, and the standard streams.
func runUpdateCheck(args []string) {
	checkForUpdate(args, environment(), updatecheck.Run, os.Stdout, os.Stderr)
}

// checkForUpdate runs the release update check and reports its outcome. The
// opt-out is evaluated first, so a disabled check never resolves the state
// directory or reaches the checker, even with --force. Write errors on the
// output streams are ignored, as with fmt.Print.
func checkForUpdate(
	args []string,
	env map[string]string,
	run func(updatecheck.Options) updatecheck.Result,
	stdout, stderr io.Writer,
) {
	quiet := hasFlag(args, "--quiet")
	if updateCheckDisabled(env) {
		if !quiet {
			_, _ = fmt.Fprintf(stdout, "Agent Usage: update check is disabled by %s.\n", updateCheckDisableEnv)
		}
		return
	}
	currentVersion := flagValue(args, "--current-version")
	if currentVersion == "" {
		// Locally built binaries carry no release ldflags, so the installed
		// checkout's manifest is the source of truth (as in run-update-check.sh):
		// HERDR_PLUGIN_ROOT when Herdr exports it, else the checkout this binary
		// sits in (<root>/bin/usagebar).
		currentVersion = manifestVersion(env["HERDR_PLUGIN_ROOT"])
	}
	if currentVersion == "" {
		currentVersion = manifestVersion(executableRoot())
	}
	if currentVersion == "" {
		currentVersion = version
	}
	result := run(updatecheck.Options{
		CurrentVersion: currentVersion,
		StateDir:       setup.ResolvePluginConfigDir(env),
		Force:          hasFlag(args, "--force"),
		Notify:         updateNotification(env),
	})
	if quiet {
		return
	}
	if result.Err != nil {
		_, _ = fmt.Fprintf(stderr, "Agent Usage: could not check for updates: %v\n", result.Err)
		return
	}
	if !result.Checked {
		_, _ = fmt.Fprintln(stdout, "Agent Usage: update check is not due yet.")
		return
	}
	if !result.Update {
		_, _ = fmt.Fprintf(stdout, "Agent Usage %s is up to date.\n", result.Current)
		return
	}
	_, _ = fmt.Fprintf(stdout, "Agent Usage update available: %s (installed %s)\n", result.Latest, result.Current)
	_, _ = fmt.Fprintf(stdout, "Release and update instructions: %s\n", result.ReleaseURL)
}

func hasFlag(args []string, flag string) bool {
	for _, a := range args {
		if a == flag {
			return true
		}
	}
	return false
}

func flagValue(args []string, flag string) string {
	v, _ := flagValueOK(args, flag)
	return v
}

// flagValueOK is flagValue plus whether the flag was given with a value.
// A missing following token is "not given": callers that must reject that
// use hostFlagValue instead.
func flagValueOK(args []string, flag string) (string, bool) {
	for i, arg := range args {
		if arg == flag && i+1 < len(args) {
			return args[i+1], true
		}
	}
	return "", false
}

// hostFlagValue reads one host flag (--format, --panes). Missing, empty, and
// a following option are errors. "-" is a value (stdin), not an option.
func hostFlagValue(args []string, flag string) (string, bool, error) {
	for i, arg := range args {
		if arg != flag {
			continue
		}
		if i+1 >= len(args) || args[i+1] == "" || nextOption(args[i+1]) {
			return "", false, fmt.Errorf("%s requires a value", flag)
		}
		return args[i+1], true, nil
	}
	return "", false, nil
}

func nextOption(value string) bool {
	return strings.HasPrefix(value, "-") && value != "-"
}

func environment() map[string]string {
	env := map[string]string{}
	for _, entry := range os.Environ() {
		if i := strings.IndexByte(entry, '='); i >= 0 {
			env[entry[:i]] = entry[i+1:]
		}
	}
	return env
}

// notificationsEnabled returns the plugin-level switch for usage-limit toasts.
// Statusline rendering and provider notifications remain available when off.
func notificationsEnabled(env map[string]string) bool {
	config := setup.LoadPluginConfig(setup.ResolvePluginConfigDir(env))
	return config.NotifyEnabled
}

// updateNotification returns the update-toast callback only when plugin
// notifications are enabled.
func updateNotification(env map[string]string) updatecheck.NotifyFunc {
	if !notificationsEnabled(env) {
		return nil
	}
	return herdrcli.ShowNotification
}

// updateCheckDisableEnv names the environment variable that opts out of the
// GitHub release update check. Any non-blank value disables it.
const updateCheckDisableEnv = "USAGEBAR_DISABLE_UPDATE_CHECK"

// updateCheckDisabled reports whether the update check is switched off by
// USAGEBAR_DISABLE_UPDATE_CHECK. This is a network policy independent of
// notify.enabled, which only gates the update toast. --force overrides only
// the check interval, never this opt-out.
func updateCheckDisabled(env map[string]string) bool {
	return strings.TrimSpace(env[updateCheckDisableEnv]) != ""
}

// runStatusLineNotifications applies configured notification policy to one
// statusline render while the caller continues rendering its summary.
func runStatusLineNotifications(
	profile claude.ClaudeProfile,
	stdinJSON string,
	nowMs int64,
	config setup.PluginConfig,
	notify ratelimit.ShowNotificationFn,
) {
	if !config.HerdrDelivers() {
		return
	}
	ratelimit.RunRateLimitCheckWithThresholdsIn(profile.StateDir, stdinJSON, nowMs, config.RemainingThresholds, notify, config.LimitPercent)
}

func resolveCwd() *string {
	if ctxRaw := os.Getenv("HERDR_PLUGIN_CONTEXT_JSON"); ctxRaw != "" {
		var ctx struct {
			FocusedPaneCwd *string `json:"focused_pane_cwd"`
			WorkspaceCwd   *string `json:"workspace_cwd"`
		}
		if err := json.Unmarshal([]byte(ctxRaw), &ctx); err == nil {
			if ctx.FocusedPaneCwd != nil && *ctx.FocusedPaneCwd != "" {
				return ctx.FocusedPaneCwd
			}
			if ctx.WorkspaceCwd != nil && *ctx.WorkspaceCwd != "" {
				return ctx.WorkspaceCwd
			}
		}
	}
	if paneID := os.Getenv("HERDR_PANE_ID"); paneID != "" {
		pane := herdrcli.GetPaneInfo(paneID)
		if pane.ForegroundCwd != nil {
			return pane.ForegroundCwd
		}
		if pane.Cwd != nil {
			return pane.Cwd
		}
	}
	cwd, err := os.Getwd()
	if err != nil || cwd == "" {
		return nil
	}
	return &cwd
}

func openPaneSnapshots() ([]limits.OpenPaneSnapshot, bool) {
	return update.ListOpenPaneSnapshots()
}

// panelSnapshot is what one panel render needs: subscription providers plus
// pay-as-you-go spend blocks for the backends open panes are running.
type panelSnapshot struct {
	providers     []limits.ProviderLimits
	apiUsage      []limits.APIProviderUsage
	lowCachePanes []limits.LowCachePane
}

// paneSource lists the open agent panes and whether the list is trustworthy.
type paneSource func() ([]limits.OpenPaneSnapshot, bool)

// displayAccountSources lists the optional account sources. Only the display
// paths attach them, so notifications and sidebar updates never touch them.
var displayAccountSources = func(cfg setup.PluginConfig) []limits.QuotaAccountSource {
	return limits.CcflareAccountSources(cfg.Ccflare)
}

// Quota-only dashboards need Herdr only when filtering by open panes.
// The family policy applies whether or not we have panes.
func collectSnapshot(nowMs int64, activeOnly, includeActivity bool, listPanes paneSource, cfg setup.PluginConfig, opts limits.CollectOptions) panelSnapshot {
	var snaps []limits.OpenPaneSnapshot
	var panesOK bool
	if includeActivity || (activeOnly && !cfg.QuotaPolicy.Disabled()) {
		snaps, panesOK = listPanes()
	}
	snap := panelSnapshot{providers: []limits.ProviderLimits{}}
	if !cfg.QuotaPolicy.Disabled() {
		if activeOnly {
			opts.FilterQuotaProviders(snaps, panesOK, true)
		}
		if includeActivity {
			opts.BindPaneActivity(snaps)
		}
		base := limits.CollectAllProviderLimits(resolveCwd(), nowMs, opts)
		hist := limits.LoadUsageHistory()
		res := limits.EnrichRunOut(base, hist, nowMs, limits.DefaultRunOutOptions)
		limits.SaveUsageHistory(res.History)
		snap.providers = res.Providers
	}
	if !includeActivity {
		return snap
	}

	// Pay-as-you-go blocks have no quota to run out of, so they skip the
	// run-out enrichment entirely. Cache diagnostics stay sidebar-only except
	// the explicit red-band warnings passed to the panel.
	if cfg.CacheDisplay {
		snap.lowCachePanes = update.CollectLowCachePanes(snaps)
	}
	snap.apiUsage = limits.CollectAPIProviderUsage(snaps, nowMs)
	return snap
}

func currentLayout(percent core.LimitPercent) limits.PanelLayout {
	cols, rows := 44, 24
	// Prefer live TTY size (Herdr pane size), then COLUMNS/LINES.
	if w, h, err := term.GetSize(int(os.Stdout.Fd())); err == nil {
		if w > 0 {
			cols = w
		}
		if h > 0 {
			rows = h
		}
	} else {
		if v := os.Getenv("COLUMNS"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				cols = n
			}
		}
		if v := os.Getenv("LINES"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				rows = n
			}
		}
	}
	color := term.IsTerminal(int(os.Stdout.Fd())) && os.Getenv("NO_COLOR") == ""
	return limits.PanelLayout{Columns: cols, Rows: rows, Color: color, LimitPercent: percent}
}

// paintFrame draws text on the alternate screen.
// After term.MakeRaw, \n alone is LF without CR (staircase wrap). Always use \r\n.
func paintFrame(text string) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\n", "\r\n")
	_, _ = os.Stdout.WriteString("\x1b[H\x1b[2J\x1b[3J" + text + "\x1b[J\x1b[H")
}

func runLimitsPane(args []string, cfg setup.PluginConfig, configDir string) error {
	reportQuotaPolicyError("limits", cfg.QuotaPolicy)
	once := hasFlag(args, "--once")
	// --all bypasses the open-pane filter, not the quota policy.
	activeOnly := !hasFlag(args, "--all")
	collectPanel := func(nowMs int64) panelSnapshot {
		opts := limits.DefaultCollectOptionsWithFamilies(cfg.QuotaPolicy.Families)
		opts.AccountSources = displayAccountSources(cfg)
		return collectSnapshot(nowMs, activeOnly, true, openPaneSnapshots, cfg, opts)
	}
	formatPanel := func(snap panelSnapshot, nowMs int64) string {
		layout := currentLayout(cfg.LimitPercent)
		quotaMessage := quotaPolicyMessage(cfg.QuotaPolicy)
		if quotaMessage != "" {
			layout.EmptyMessage = quotaMessage
		} else if activeOnly {
			layout.EmptyMessage = "(no agent panes open)"
		}
		layout.LowCachePanes = snap.lowCachePanes
		// The pane snapshot has been through MarkInUse. Raw format callers do not set this.
		layout.Collected = true
		if quotaMessage != "" && len(snap.apiUsage) != 0 {
			// EmptyMessage is not rendered when there are PAYG blocks.
			layout.Rows = max(1, layout.Rows-1)
			return "  " + quotaMessage + "\n" + limits.FormatUsagePanel(snap.providers, snap.apiUsage, nowMs, layout)
		}
		return limits.FormatUsagePanel(snap.providers, snap.apiUsage, nowMs, layout)
	}
	if once || !term.IsTerminal(int(os.Stdout.Fd())) {
		nowMs := time.Now().UnixMilli()
		snap := collectPanel(nowMs)
		text := formatPanel(snap, nowMs)
		fmt.Print(text)
		if !strings.HasSuffix(text, "\n") {
			fmt.Println()
		}
		return nil
	}

	// Interactive alternate screen
	enter := "\x1b[?1049h\x1b[?25l"
	leave := "\x1b[?25h\x1b[?1049l"
	_, _ = os.Stdout.WriteString(enter)
	defer func() { _, _ = os.Stdout.WriteString(leave) }()

	paintFrame("loading…\n")

	// Cache last snapshot so resize can re-layout instantly without re-collecting.
	// All painting (paintCached/renderFull) happens on this goroutine only: the
	// SIGWINCH handler forwards events through channels instead of writing to
	// stdout itself, so a resize repaint can never interleave escape sequences
	// with an in-progress full render.
	var (
		cachedSnap   panelSnapshot
		cachedLoaded bool
		cachedNowMs  int64
	)

	paintCached := func() {
		if !cachedLoaded {
			return
		}
		paintFrame(formatPanel(cachedSnap, cachedNowMs))
	}

	renderFull := func() {
		if cachedLoaded {
			cfg = setup.LoadPluginConfig(configDir)
		}
		nowMs := time.Now().UnixMilli()
		cachedSnap = collectPanel(nowMs)
		cachedLoaded = true
		cachedNowMs = nowMs
		update.PublishCollectedLimits(cachedSnap.providers, nowMs)
		update.PublishOpenPaneCaches(time.UnixMilli(nowMs))
		// Touched last: the heartbeat is evidence this tick's publish calls
		// above actually ran, not merely that a render loop is alive. See
		// heartbeat.go — a heartbeat that predates the publish calls could
		// keep looking fresh from a stale, unrestarted process that no
		// longer runs this logic at all.
		update.TouchPaneHeartbeat(time.Now())
		paintFrame(formatPanel(cachedSnap, nowMs))
	}
	renderFull()

	ticker := time.NewTicker(update.PaneRefreshInterval)
	defer ticker.Stop()

	// SIGWINCH: instant layout-only repaint (debounced full refresh after drag
	// ends). The goroutine only signals; painting stays on the main loop.
	winch := make(chan os.Signal, 1)
	notifyResize(winch)
	defer signal.Stop(winch)

	resizeQuick := make(chan struct{}, 1)
	resizeFull := make(chan struct{}, 1)
	go func() {
		var debounce *time.Timer
		for range winch {
			// Ask the main loop for an immediate re-layout with cached data
			// (snappy while dragging).
			select {
			case resizeQuick <- struct{}{}:
			default:
			}
			if debounce != nil {
				debounce.Stop()
			}
			debounce = time.AfterFunc(120*time.Millisecond, func() {
				select {
				case resizeFull <- struct{}{}:
				default:
				}
			})
		}
	}()

	oldState, err := term.MakeRaw(int(os.Stdin.Fd()))
	if err != nil {
		// No raw keys: keep auto-refreshing / resize-handling until killed.
		for {
			select {
			case <-ticker.C:
				renderFull()
			case <-resizeQuick:
				paintCached()
			case <-resizeFull:
				renderFull()
			}
		}
	}
	defer term.Restore(int(os.Stdin.Fd()), oldState)

	// stdin read in goroutine
	keys := make(chan byte, 8)
	go func() {
		buf := make([]byte, 1)
		for {
			n, err := os.Stdin.Read(buf)
			if n > 0 {
				keys <- buf[0]
			}
			if err != nil {
				return
			}
		}
	}()

	for {
		select {
		case <-ticker.C:
			renderFull()
		case <-resizeQuick:
			// Instant re-layout with cached data while the drag is ongoing.
			paintCached()
		case <-resizeFull:
			// After resize settles, refresh data once (still fast enough).
			renderFull()
		case ch := <-keys:
			switch ch {
			case 'q', 'Q', 3: // ctrl-c
				return nil
			case 'r', 'R':
				paintFrame("refreshing…\n")
				renderFull()
			}
		}
	}
}

func quotaPolicyMessage(policy setup.QuotaPolicy) string {
	if policy.Err != nil {
		return "(invalid [ui] providers; quotas disabled)"
	}
	if policy.Disabled() {
		return "(subscription quotas disabled)"
	}
	return ""
}

func reportQuotaPolicyError(command string, policy setup.QuotaPolicy) {
	if policy.Err != nil {
		fmt.Fprintf(os.Stderr, "usagebar %s: %v\n", command, policy.Err)
	}
}

func runNotify(config setup.PluginConfig) {
	reportQuotaPolicyError("notify", config.QuotaPolicy)
	if !config.HerdrDelivers() || config.QuotaPolicy.Disabled() {
		return
	}
	nowMs := time.Now().UnixMilli()
	providers := collectNotifiableLimits(nowMs, config.QuotaPolicy.Families, openPaneSnapshots)
	limits.NotifyProviderPrimaryLimitsWithThresholds(providers, nowMs, config.RemainingThresholds, config.LimitPercent)
}

// runNotifyJSON prints every toast due now for a host to post itself and
// records them as shown. Like herdr delivery it honours [notify] enabled,
// the quota policy and the billing gate (no toasts for pay-as-you-go setups).
// --panes supplies the open panes that billing reads.
func runNotifyJSON(args []string, config setup.PluginConfig) {
	// Reject a bad --panes before the enabled shortcut, so a disabled
	// config cannot turn a malformed flag into an empty success.
	listPanes, err := collectPaneSource(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "usagebar notify: %v\n", err)
		os.Exit(2)
	}
	reportQuotaPolicyError("notify", config.QuotaPolicy)
	report := limits.PendingToastsReport{Version: limits.CollectReportVersion, Toasts: []limits.PendingToast{}}
	if config.NotifyEnabled && !config.QuotaPolicy.Disabled() {
		nowMs := time.Now().UnixMilli()
		providers := collectNotifiableLimits(nowMs, config.QuotaPolicy.Families, listPanes)
		report = limits.CollectPendingToasts(providers, nowMs, config.RemainingThresholds, config.LimitPercent)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(report)
}

func collectNotifiableLimits(nowMs int64, families map[string]bool, listPanes paneSource) []limits.ProviderLimits {
	opts := limits.DefaultCollectOptionsWithFamilies(families)
	snaps, panesOK := listPanes()
	opts.FilterQuotaProviders(snaps, panesOK, false)
	return limits.CollectAllProviderLimits(resolveCwd(), nowMs, opts)
}

func startIdleWatch() {
	if update.WatchAlreadyRunning(time.Now()) {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	cmd := exec.Command(exe, "watch")
	cmd.Env = os.Environ()
	cmd.SysProcAttr = detachedProcAttr()
	_ = cmd.Start()
}

func runStatusLine(env map[string]string, config setup.PluginConfig) {
	reportQuotaPolicyError("statusline", config.QuotaPolicy)
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[usagebar-rate] read stdin: %v\n", err)
		os.Exit(1)
	}
	observation, observed := claude.ParseContextWindowObservation(data)
	stdinJSON := string(data)
	allowQuota := config.QuotaPolicy.Allows(claude.Provider.AgentID())
	promptCache := ratelimit.ParsePromptCache(stdinJSON)
	needsQuotaFlow := allowQuota || promptCache != nil
	if !needsQuotaFlow && !observed {
		return
	}
	nowMs := time.Now().UnixMilli()

	// Route this statusLine invocation to the profile matching its own
	// CLAUDE_CONFIG_DIR. The statusLine runs inside the Claude process, so the
	// env var identifies the account; when it is unset Claude is running the
	// default account and the profile for ~/.claude is the match.
	profile, profiles, known := setup.ResolveActiveClaudeProfile(env)
	var rateLimits *ratelimit.RateLimitsInput
	if allowQuota {
		rateLimits = ratelimit.ParseRateLimits(stdinJSON)
	}
	if !known {
		// Never write or notify for an unmatched account. Report the
		// mismatch even when only a context window would have been cached.
		fmt.Fprintf(os.Stderr, "[usagebar-rate] no claude profile matches CLAUDE_CONFIG_DIR=%s; configured config_dirs: %s (skipping cache write and notifications)\n",
			describeConfigDir(env["CLAUDE_CONFIG_DIR"]), describeProfileDirs(profiles))
		if needsQuotaFlow {
			printStatusLineSummary(rateLimits, config.LimitPercent)
		}
		return
	}
	if observed {
		if err := profile.WriteContextWindowObservation(env["CLAUDE_CONFIG_DIR"], observation, nowMs); err != nil {
			fmt.Fprintf(os.Stderr, "[usagebar-context] Claude context window cache write failed: %v\n", err)
		}
	}
	if !needsQuotaFlow {
		return
	}

	input := limits.RateLimitsInput{}
	if rateLimits != nil {
		if rateLimits.FiveHour != nil {
			input.FiveHour = &struct {
				UsedPercentage float64
				ResetsAt       int64
			}{rateLimits.FiveHour.UsedPercentage, rateLimits.FiveHour.ResetsAt}
		}
		if rateLimits.SevenDay != nil {
			input.SevenDay = &struct {
				UsedPercentage float64
				ResetsAt       int64
			}{rateLimits.SevenDay.UsedPercentage, rateLimits.SevenDay.ResetsAt}
		}
	}
	hasWindows := input.FiveHour != nil || input.SevenDay != nil
	if hasWindows {
		input = limits.WithClaudeAccountProvenance(input, profile.JSONPath)
	}
	if promptCache != nil {
		input.PromptCachePresent = true
		input.PromptCacheExpiresAt = promptCache.ExpiresAt
	}
	if hasWindows || input.PromptCachePresent {
		// Empty-payload guard lives in WriteClaudeLimitsCacheGuarded so `{}`
		// cannot clobber a valid cache.
		if _, err := limits.WriteClaudeLimitsCacheGuarded(input, nowMs, profile.LimitsCache); err != nil {
			fmt.Fprintf(os.Stderr, "[usagebar-rate] cache write failed: %v\n", err)
		}
	}
	if !allowQuota {
		return
	}

	notify := statusLineNotifier(herdrcli.ShowNotification, profile, profiles)

	func() {
		defer func() {
			if r := recover(); r != nil {
				fmt.Fprintf(os.Stderr, "[usagebar-rate] check failed: %v\n", r)
			}
		}()
		runStatusLineNotifications(profile, stdinJSON, nowMs, config, notify)
	}()
	printStatusLineSummary(rateLimits, config.LimitPercent)
}

// statusLineNotifier names the account in a Claude toast title ("Session
// limit · work") whenever the account is not the lone implicit default, so
// two accounts' alerts are distinguishable.
func statusLineNotifier(show ratelimit.ShowNotificationFn, profile claude.ClaudeProfile, profiles []claude.ClaudeProfile) ratelimit.ShowNotificationFn {
	label := claude.ToastAccountLabel(profile, profiles)
	if label == "" {
		return show
	}
	return func(title, body string) bool { return show(ratelimit.WithAccountLabel(title, label), body) }
}

func printStatusLineSummary(rateLimits *ratelimit.RateLimitsInput, percent core.LimitPercent) {
	summary := ratelimit.FormatStatusLineSummary(rateLimits, percent)
	if summary != "" {
		fmt.Println(summary)
	}
}

// describeConfigDir renders CLAUDE_CONFIG_DIR for the profile-miss diagnostic,
// distinguishing "unset" (the default account) from an explicit value.
func describeConfigDir(configDir string) string {
	if configDir == "" {
		return "(unset, i.e. the default account)"
	}
	return configDir
}

// describeProfileDirs lists the configured profiles as id=config_dir pairs.
func describeProfileDirs(profiles []claude.ClaudeProfile) string {
	parts := make([]string, len(profiles))
	for i, p := range profiles {
		parts[i] = p.ID + "=" + p.ConfigDir
	}
	return strings.Join(parts, ", ")
}

// runOpenCodeCheck reports each stage of the OpenCode Go usage path so a
// failure can be attributed to the browser session or to the fetch, without
// printing any cookie value.
func runOpenCodeCheck(policy setup.QuotaPolicy) {
	reportQuotaPolicyError("opencode-check", policy)
	if !policy.Allows(opencode.Provider.AgentID()) {
		fmt.Println("OpenCode quota collection is disabled by [ui] providers.")
		return
	}
	nowMs := time.Now().UnixMilli()
	cookie := ""

	if env := strings.TrimSpace(os.Getenv("OPENCODE_GO_COOKIE")); env != "" {
		cookie = env
		fmt.Println("cookie: OPENCODE_GO_COOKIE is set (browser import skipped)")
	} else if strings.TrimSpace(os.Getenv("USAGEBAR_DISABLE_BROWSER_COOKIES")) != "" {
		// Distinguish "opted out" from "looked and found nothing".
		fmt.Println("cookie: browser import is disabled by USAGEBAR_DISABLE_BROWSER_COOKIES")
		fmt.Println("        unset it, or set OPENCODE_GO_COOKIE, to use official usage")
		return
	} else {
		imported, probes, ok := limits.ImportBrowserCookieHeaderWithProbes(limits.OpenCodeCookieDomain, nowMs)
		fmt.Printf("browser profiles probed: %d\n", len(probes))
		for _, p := range probes {
			switch {
			case p.Rows == 0:
				fmt.Printf("  - %s / %s: no %s cookies\n", p.Browser, p.Profile, limits.OpenCodeCookieDomain)
			case !p.KeychainOK:
				fmt.Printf("  - %s / %s: %d cookies, but the Keychain password was unavailable"+
					" (access denied, or the Safe Storage item is named differently)\n", p.Browser, p.Profile, p.Rows)
			case p.Decrypted == 0:
				fmt.Printf("  - %s / %s: %d cookies, none decrypted (unexpected encryption scheme)\n", p.Browser, p.Profile, p.Rows)
			default:
				fmt.Printf("  - %s / %s: %d cookies, %d decrypted\n", p.Browser, p.Profile, p.Rows, p.Decrypted)
			}
		}
		if !ok {
			fmt.Printf("cookie: no %s session imported\n", limits.OpenCodeCookieDomain)
			fmt.Println("        sign in to opencode.ai in Chrome/Arc, allow Keychain access when macOS asks,")
			fmt.Println("        or set OPENCODE_GO_COOKIE manually")
			return
		}
		cookie = imported.Header
		fmt.Printf("cookie: imported from %s / %s (%d cookies: %s)\n",
			imported.Browser, imported.Profile, len(imported.Names), strings.Join(imported.Names, ", "))
	}

	// Deliberately bypasses the collector's usage cache: this command exists to
	// exercise the live path, so it always makes the request.
	snap := limits.FetchOpenCodeGoWebUsage(cookie, nowMs)
	if snap == nil {
		fmt.Println("fetch: opencode.ai returned no usage (session expired, or the page changed)")
		return
	}
	fmt.Printf("fetch: workspace %s via %s\n", snap.WorkspaceID, snap.Source)
	pl := limits.ProviderLimitsFromWebSnapshot(*snap, nowMs)
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(limits.DebugSnapshot(pl))
}

func runCollectJSON(args []string, cfg setup.PluginConfig) {
	format, formatSet, err := hostFlagValue(args, "--format")
	if err != nil {
		fmt.Fprintf(os.Stderr, "usagebar collect: %v\n", err)
		os.Exit(2)
	}
	if formatSet && format != "v1" {
		fmt.Fprintf(os.Stderr, "usagebar collect: unknown --format %q (want v1)\n", format)
		os.Exit(2)
	}
	listPanes, err := collectPaneSource(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "usagebar collect: %v\n", err)
		os.Exit(2)
	}
	reportQuotaPolicyError("collect", cfg.QuotaPolicy)
	nowMs := time.Now().UnixMilli()
	activeOnly := !hasFlag(args, "--all")
	opts := limits.DefaultCollectOptionsForReport(cfg)
	opts.AccountSources = displayAccountSources(cfg)
	snap := collectSnapshot(nowMs, activeOnly, !hasFlag(args, "--quotas-only"), listPanes, cfg, opts)
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if format == "" {
		// Legacy debug shape: Go field names, unversioned. Kept as-is.
		var rows []limits.DebugProvider
		if snap.providers != nil {
			rows = make([]limits.DebugProvider, len(snap.providers))
			for i, p := range snap.providers {
				rows[i] = limits.DebugSnapshot(p)
			}
		}
		_ = enc.Encode(struct {
			Providers []limits.DebugProvider    `json:"providers"`
			APIUsage  []limits.APIProviderUsage `json:"apiUsage,omitempty"`
		}{rows, snap.apiUsage})
		return
	}
	filter := limits.CollectFilterAll
	if activeOnly {
		filter = limits.CollectFilterOpenPanes
	}
	report := limits.BuildCollectReport(limits.CollectReportInput{
		Providers:     snap.providers,
		APIUsage:      snap.apiUsage,
		LowCachePanes: snap.lowCachePanes,
		WatchDirs:     opts.WatchDirs(),
		WatchFiles:    limits.WatchFiles(),
		Filter:        filter,
		LimitPercent:  cfg.LimitPercent,
		NowMs:         nowMs,
		Collected:     true,
	})
	if message := quotaPolicyMessage(cfg.QuotaPolicy); message != "" {
		report.EmptyMessage = message
	}
	_ = enc.Encode(report)
}

// collectPaneSource picks where `collect` learns the open agent panes:
// `--panes <json>` (a JSON array, or "-" for stdin) from a host that knows
// its own panes, otherwise the herdr pane query.
func collectPaneSource(args []string) (paneSource, error) {
	raw, ok, err := hostFlagValue(args, "--panes")
	if err != nil {
		return nil, err
	}
	if !ok {
		return openPaneSnapshots, nil
	}
	data := []byte(raw)
	if raw == "-" {
		read, err := io.ReadAll(os.Stdin)
		if err != nil {
			return nil, fmt.Errorf("read --panes from stdin: %w", err)
		}
		data = read
	}
	snaps, err := limits.ParseOpenPanesJSON(data)
	if err != nil {
		return nil, fmt.Errorf("--panes: %w", err)
	}
	return func() ([]limits.OpenPaneSnapshot, bool) { return snaps, true }, nil
}

// runCursorStatusLine records one Cursor statusLine payload and prints the line
// Cursor renders above its prompt.
//
// An unusable payload exits non-zero with empty stdout, which Cursor documents
// as "keep the previous status line" — the correct outcome for an update that
// carries no usage, and one that leaves the stored snapshot untouched.
func runCursorStatusLine() {
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		os.Exit(1)
	}
	stateDir := cursor.StateDir()
	if stateDir == "" {
		os.Exit(1)
	}
	text, err := cursor.RunStatusLineIn(cursor.SessionsDir(stateDir), data, os.Getenv("HERDR_PANE_ID"), time.Now().UnixMilli())
	if err != nil {
		os.Exit(1)
	}
	fmt.Print(text)
}

// runAntigravityStatusLine records one Antigravity CLI statusLine payload and
// prints the line Antigravity renders in place of its own default status
// line (configuring a custom statusLine command fully replaces the built-in
// one; see `agy` `/statusline help`).
//
// An unusable payload exits non-zero with empty stdout, matching Cursor's
// bridge: an update carrying no usable snapshot must leave the stored one
// untouched rather than blanking the rendered line.
func runAntigravityStatusLine(policy setup.QuotaPolicy) {
	reportQuotaPolicyError("antigravity-statusline", policy)
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		os.Exit(1)
	}
	stateDir := antigravity.StateDir()
	if stateDir == "" {
		os.Exit(1)
	}
	allowQuota := policy.Allows(antigravity.Provider.AgentID())
	text, err := antigravity.RunStatusLineIn(antigravity.SessionsDir(stateDir), data, os.Getenv("HERDR_PANE_ID"), time.Now().UnixMilli(), allowQuota)
	if err != nil {
		os.Exit(1)
	}
	fmt.Print(text)
}

// manifestVersionPattern matches the top-level version line of
// herdr-plugin.toml, the same line run-update-check.sh reads with awk.
var manifestVersionPattern = regexp.MustCompile(`(?m)^version = "([^"]+)"`)

// executableRoot is the plugin root this binary is installed in (the parent
// of its bin directory), or "" when the executable path is unknown. A
// variable so tests can point it elsewhere.
var executableRoot = func() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Dir(filepath.Dir(exe))
}

// manifestVersion is the version recorded in root/herdr-plugin.toml, or ""
// when root is empty or the manifest is missing or has no version line.
func manifestVersion(root string) string {
	if root == "" {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(root, "herdr-plugin.toml"))
	if err != nil {
		return ""
	}
	if m := manifestVersionPattern.FindSubmatch(raw); m != nil {
		return string(m[1])
	}
	return ""
}
