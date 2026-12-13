/**
 * Orchestrates the usagebar setup.
 * - Seed the plugin config
 * - Inspect the Herdr toast config
 * - Optionally append the toast config (--write-toast)
 * - Print snippets to paste
 */
package setup

import (
	"os"
	"path/filepath"
	"strings"
)

// SetupOptions configures runSetup.
type SetupOptions struct {
	// WriteToast appends toast config when missing.
	WriteToast bool
	Env        map[string]string
}

// SetupReport is the setup command output.
type SetupReport struct {
	Lines              []string
	PluginConfigSeeded bool
	ToastWrote         bool
}

// RunSetup seeds plugin config, optionally writes toast, and prints snippets.
func RunSetup(options SetupOptions) SetupReport {
	env := options.Env
	if env == nil {
		env = envFromOS()
	}
	var lines []string
	pluginDir := ResolvePluginConfigDir(env)
	herdrConfigPath := ResolveHerdrConfigPath(env)

	lines = append(lines, "Agent Usage · setup", "──────────────────")

	seeded := SeedPluginConfigIfMissing(pluginDir)
	pluginPath := PluginConfigPath(pluginDir)
	pluginCfg := LoadPluginConfig(pluginDir)
	if seeded {
		lines = append(lines, "✓ seeded plugin config: "+pluginPath)
	} else {
		lines = append(lines, "· plugin config exists: "+pluginPath)
	}
	thr := make([]string, len(pluginCfg.RemainingThresholds))
	for i, n := range pluginCfg.RemainingThresholds {
		thr[i] = itoa(n)
	}
	lines = append(lines,
		"  notify.enabled="+boolStr(pluginCfg.NotifyEnabled)+"  thresholds=["+strings.Join(thr, ", ")+"]",
	)
	lines = append(lines, quotaPolicyReportLine(pluginCfg.QuotaPolicy))
	home, _ := os.UserHomeDir()
	lines = append(lines, claudeProfileReportLines(
		pluginCfg.ClaudeProfiles,
		ResolveClaudeProfiles(env),
		home,
	)...)
	lines = append(lines, codexProfileReportLines(
		pluginCfg.CodexProfiles,
		ResolveCodexProfiles(env),
		home,
	)...)
	lines = append(lines, grokProfileReportLines(
		pluginCfg.GrokProfiles,
		ResolveGrokProfiles(env),
		home,
	)...)
	lines = append(lines, openCodeProfileReportLines(
		pluginCfg.OpenCodeProfiles,
		ResolveOpenCodeProfiles(env),
		env,
		home,
	)...)

	// Plugin actions run in the checkout cwd. A relative native
	// HERDR_CONFIG_PATH is resolved by the Herdr server against its own cwd,
	// which setup cannot infer. Do not read, write, or present that path.
	// Legacy HERDR_CONFIG and absolute HERDR_CONFIG_PATH keep resolver order.
	blockedRelative := relativeNativeConfigBlockedInPluginAction(env)
	toastWrote := false
	if options.WriteToast && !blockedRelative {
		result := AppendToastConfigIfMissing(herdrConfigPath)
		toastWrote = result.Wrote
		if result.Wrote {
			lines = append(lines, "✓ "+result.Reason, "  run: herdr server reload-config", "")
		} else {
			lines = append(lines, "· "+result.Reason, "")
		}
	}

	if blockedRelative {
		lines = append(lines,
			"HERDR_CONFIG_PATH is relative ("+env["HERDR_CONFIG_PATH"]+"). This plugin action cannot use it: the Herdr server resolves a relative path against the server cwd, not the plugin checkout.",
			"Set an absolute HERDR_CONFIG_PATH on the Herdr server, then retry.",
			"",
		)
	} else {
		toastStatusText := "Herdr config not found yet"
		if _, err := os.Stat(herdrConfigPath); err == nil {
			raw, _ := os.ReadFile(herdrConfigPath)
			status := InspectToastConfig(string(raw))
			switch {
			case status.Kind == "missing":
				toastStatusText = "toast: NOT configured (notifications may not appear)"
			case status.Delivery == nil:
				toastStatusText = "toast: section present, delivery not set"
			default:
				toastStatusText = "toast: delivery=" + *status.Delivery
			}
		}
		lines = append(lines,
			"Herdr config: "+herdrConfigPath,
			"  "+toastStatusText,
			"",
			"── Paste into "+herdrConfigPath+" ──",
			"",
		)
	}
	lines = append(lines,
		"# Sidebar context + provider limit rows (Herdr 0.7.4+)",
		"# If [ui.sidebar.agents] already exists, merge these rows; do not add a duplicate table.",
		strings.TrimRight(SidebarRowsSnippet(), "\n"),
		"",
		"# Toast delivery (required for rate-limit notifications)",
		strings.TrimRight(ToastConfigSnippet(), "\n"),
		"",
		"# Optional keybindings",
		strings.TrimRight(KeybindingSnippet(), "\n"),
		"",
		"Then: herdr server reload-config",
		"",
	)
	if !options.WriteToast {
		lines = append(lines,
			"Tip: run with --write-toast to append the toast block automatically",
			"     (only if [ui.toast] is missing; never overwrites).",
			"",
		)
	}
	root := env["HERDR_PLUGIN_ROOT"]
	if root == "" {
		root = "/path/to/herdr-agent-usage"
	}
	// The Windows launcher bakes this directory into the saved command and
	// passes it to usagebar as HERDR_PLUGIN_CONFIG_DIR. It does not bake the
	// plugin root: that is resolved on every statusLine invocation.
	capturedHerdr := ""
	if bridgeOS == "windows" {
		capturedHerdr = captureHerdrExecutable(env)
	}
	lines = append(lines,
		"Claude statusLine (optional, for CC rate windows):",
		`  "command": "`+jsonString(renderBridgeCommand(root, "run-statusline.sh", "statusline", pluginDir, capturedHerdr))+`"`,
		"",
	)
	lines = append(lines, cursorSetupLines(root, pluginDir, capturedHerdr)...)
	lines = append(lines, antigravitySetupLines(root, pluginDir, capturedHerdr)...)

	return SetupReport{Lines: lines, PluginConfigSeeded: seeded, ToastWrote: toastWrote}
}

// relativeNativeConfigBlockedInPluginAction reports whether this process is a
// Herdr plugin action and the config path it would use is a relative native
// HERDR_CONFIG_PATH. Legacy HERDR_CONFIG wins before that native path, matching
// ResolveHerdrConfigPath. Direct CLI runs are not plugin actions, so a
// cwd-relative HERDR_CONFIG_PATH stays usable there. Absolute checks use the
// process-native filepath.IsAbs, the same native path rule as other setup paths.
func relativeNativeConfigBlockedInPluginAction(env map[string]string) bool {
	if env["HERDR_PLUGIN_ACTION_ID"] == "" || env["HERDR_CONFIG"] != "" {
		return false
	}
	path := env["HERDR_CONFIG_PATH"]
	return path != "" && !filepath.IsAbs(path)
}

func envFromOS() map[string]string {
	env := map[string]string{}
	for _, e := range os.Environ() {
		if i := strings.IndexByte(e, '='); i >= 0 {
			env[e[:i]] = e[i+1:]
		}
	}
	return env
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [12]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
