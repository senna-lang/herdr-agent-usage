/**
 * Antigravity CLI statusLine setup guidance.
 *
 * Antigravity's context and quota usage reach this plugin only through its
 * statusLine, which the user must configure via the `/statusline <command>`
 * slash command inside `agy` itself — there is no config file to edit, unlike
 * Cursor's cli-config.json. Configuring it fully replaces Antigravity's
 * built-in status line rather than chaining with it.
 */
package setup

// AntigravityStatusLineSnippet is the `/statusline` command enabling
// Antigravity context and quota usage, given the plugin root. On Windows the
// saved command does not use the plugin root; it resolves the installed
// checkout on every invocation.
func AntigravityStatusLineSnippet(pluginRoot string) string {
	env := envFromOS()
	return antigravityStatusLineSnippet(pluginRoot, ResolvePluginConfigDir(env), captureHerdrExecutable(env))
}

// windowsAntigravityStatusLinePrefix is the cmd /c form. Antigravity documents
// that it runs the saved command with cmd /c, so the executable is the quoted
// Windows PowerShell path under %SystemRoot%, not a PATH search for
// powershell.exe. Claude and Cursor keep windowsStatusLinePrefix.
const windowsAntigravityStatusLinePrefix = `"%SystemRoot%\System32\WindowsPowerShell\v1.0\powershell.exe" -NoLogo -NoProfile -NonInteractive -EncodedCommand `

func antigravityStatusLineSnippet(pluginRoot, configDir, capturedHerdr string) string {
	if bridgeOS != "windows" {
		return "/statusline " + renderBridgeCommand(pluginRoot, "run-antigravity-statusline.sh", "antigravity-statusline", configDir, capturedHerdr)
	}
	// cmd variant is chosen here, not by branching on the provider name in the
	// shared launcher.
	script := windowsLauncherScript("antigravity-statusline", configDir, capturedHerdr)
	return "/statusline " + windowsAntigravityStatusLinePrefix + encodePowerShellCommand(script)
}

// antigravitySetupLines renders the Antigravity section of the setup report.
func antigravitySetupLines(pluginRoot, configDir, capturedHerdr string) []string {
	return []string{
		"Antigravity CLI statusLine (optional, for Antigravity context + quota usage):",
		"  Run inside `agy` itself — there is no config file to edit:",
		"",
		"  " + antigravityStatusLineSnippet(pluginRoot, configDir, capturedHerdr),
		"",
		"  This replaces Antigravity's built-in status line with the one this",
		"  plugin renders. Run `/statusline delete` inside agy to revert.",
		"",
	}
}
