package setup

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// bridgeOS is the platform the setup snippets and Herdr config roots are
// written for. It is a variable so tests can render either form on any host.
var bridgeOS = runtime.GOOS

// bridgeCommand is the shell command a statusLine setting runs for one of the
// plugin's statusLine bridges (statusline, cursor-statusline,
// antigravity-statusline), given the plugin root.
//
// macOS and Linux go through the bin/run-*.sh wrapper. Windows does not embed
// the plugin root: renderBridgeCommand builds a shell-neutral powershell.exe
// launcher that resolves the installed checkout on every invocation. Antigravity's
// cmd /c form is rendered by antigravityStatusLineSnippet, not by a provider
// branch here.
func bridgeCommand(pluginRoot, script, subcommand string) string {
	return renderBridgeCommand(pluginRoot, script, subcommand, "", "")
}

// renderBridgeCommand builds the statusLine command. On Windows, configDir is
// passed to the usagebar child as HERDR_PLUGIN_CONFIG_DIR and capturedHerdr is
// the absolute herdr executable recorded at setup, used only when the current
// HERDR_BIN_PATH and PATH do not name one. pluginRoot is not part of the
// Windows command.
func renderBridgeCommand(pluginRoot, script, subcommand, configDir, capturedHerdr string) string {
	if bridgeOS != "windows" {
		return "bash " + pluginRoot + "/bin/" + script
	}
	return windowsStatusLineCommand(subcommand, configDir, capturedHerdr)
}

// captureHerdrExecutable records an absolute herdr executable for the Windows
// launcher's last-resort fallback. A relative or missing HERDR_BIN_PATH is
// not captured; the launcher still honors a valid HERDR_BIN_PATH at runtime.
func captureHerdrExecutable(env map[string]string) string {
	if p := env["HERDR_BIN_PATH"]; filepath.IsAbs(p) && herdrExecutableValid(p) {
		return p
	}
	for _, name := range []string{"herdr.exe", "herdr"} {
		found, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		abs, err := filepath.Abs(found)
		if err != nil || !filepath.IsAbs(abs) || !herdrExecutableValid(abs) {
			continue
		}
		return abs
	}
	return ""
}

// herdrExecutableValid reports whether path is a regular file. The captured
// value is a Windows fallback, and Windows has no executable-bit check.
func herdrExecutableValid(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// jsonString escapes s for use inside a JSON string literal in a snippet.
func jsonString(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)
}
