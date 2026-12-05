package setup

import (
	"regexp"
	"runtime"
	"strings"
)

// bridgeOS is the platform the setup snippets are written for. It is a
// variable so tests can render either form on any host.
var bridgeOS = runtime.GOOS

// shellSafePath matches a path that needs no quoting in Git Bash, cmd.exe or
// a direct CreateProcess call.
var shellSafePath = regexp.MustCompile(`^[A-Za-z0-9_./:+@-]+$`)

// bridgeCommand is the shell command a statusLine setting runs for one of the
// plugin's statusLine bridges (statusline, cursor-statusline,
// antigravity-statusline), given the plugin root.
//
// macOS and Linux go through the bin/run-*.sh wrapper, which resolves the
// binary. Windows has no such wrapper: it runs bin/usagebar.exe directly with
// the subcommand. The path uses forward slashes, which both Git Bash (the
// shell Claude Code uses on Windows) and CreateProcess accept, keeps a UNC
// root's leading "//", and is double-quoted unless every character is safe
// unquoted.
func bridgeCommand(pluginRoot, script, subcommand string) string {
	if bridgeOS != "windows" {
		return "bash " + pluginRoot + "/bin/" + script
	}
	exe := strings.TrimRight(strings.ReplaceAll(pluginRoot, `\`, "/"), "/") + "/bin/usagebar.exe"
	if !shellSafePath.MatchString(exe) {
		exe = `"` + exe + `"`
	}
	return exe + " " + subcommand
}

// jsonString escapes s for use inside a JSON string literal in a snippet.
func jsonString(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)
}
