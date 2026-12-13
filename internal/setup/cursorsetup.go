/**
 * Cursor statusLine setup guidance.
 *
 * Cursor's context usage reaches this plugin only through its statusLine, which
 * the user must configure. Setup deliberately prints instructions and never
 * edits Cursor's configuration: cli-config.json is Cursor's own file, a user may
 * already have a statusLine command there, and replacing it would silently take
 * over a surface the plugin does not own.
 */
package setup

import "strings"

// CursorStatusLineSnippet is the cli-config.json entry enabling Cursor context
// usage, given the plugin root. On Windows the saved command does not use the
// plugin root; it resolves the installed checkout on every invocation and
// passes the current plugin config directory to usagebar.
func CursorStatusLineSnippet(pluginRoot string) string {
	env := envFromOS()
	return cursorStatusLineSnippet(pluginRoot, ResolvePluginConfigDir(env), captureHerdrExecutable(env))
}

func cursorStatusLineSnippet(pluginRoot, configDir, capturedHerdr string) string {
	command := renderBridgeCommand(pluginRoot, "run-cursor-statusline.sh", "cursor-statusline", configDir, capturedHerdr)
	return `  "statusLine": {
    "type": "command",
    "command": "` + jsonString(command) + `"
  }`
}

// cursorSetupLines renders the Cursor section of the setup report.
//
// The documented configuration locations are listed rather than probed: Cursor
// documents both CURSOR_CONFIG_DIR and, on Linux/BSD, XDG_CONFIG_HOME/cursor,
// but not their precedence, so the guidance names them and leaves the choice to
// the reader instead of asserting an order this plugin cannot verify.
func cursorSetupLines(pluginRoot, configDir, capturedHerdr string) []string {
	command := renderBridgeCommand(pluginRoot, "run-cursor-statusline.sh", "cursor-statusline", configDir, capturedHerdr)
	return []string{
		"Cursor statusLine (optional, for Cursor context usage):",
		"  Add to Cursor's cli-config.json — this plugin never edits that file.",
		"",
		"  Config location (documented by Cursor):",
		"    ~/.cursor/cli-config.json                     default",
		"    $CURSOR_CONFIG_DIR/cli-config.json            when that variable is set",
		"    $XDG_CONFIG_HOME/cursor/cli-config.json       Linux/BSD, when that variable is set",
		"",
		cursorStatusLineSnippet(pluginRoot, configDir, capturedHerdr),
		"",
		"  If a statusLine command is already configured, keep it and chain:",
		"  have your existing script pass its stdin through to",
		"  " + strings.TrimPrefix(command, "bash ") + " and print both outputs.",
		"",
	}
}
