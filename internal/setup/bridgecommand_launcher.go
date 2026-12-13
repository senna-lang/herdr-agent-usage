package setup

import (
	"encoding/base64"
	"encoding/binary"
	"strings"
	"unicode/utf16"
)

// windowsStatusLinePrefix is the fixed argv of the Claude and Cursor Windows
// statusLine commands. Git Bash finds powershell.exe on PATH. The only variable
// token is the UTF-16LE base64 payload, which carries no shell metacharacters.
// The script itself starts with '$' so that payload's first character is 'J':
// Git Bash's MSYS path conversion rewrites an argument that starts with '/'
// and would otherwise corrupt -EncodedCommand. Antigravity does not use this
// prefix; its renderer quotes the SystemRoot PowerShell path for cmd /c.
const windowsStatusLinePrefix = "powershell.exe -NoLogo -NoProfile -NonInteractive -EncodedCommand "

// windowsLauncherTemplate is the PowerShell 5.1 launcher encoded into the
// saved command. Diagnostics stay short so two 260-unit paths still fit under
// cmd.exe's 8191-character limit, including Antigravity's quoted powershell
// path and the "cmd /c " wrapper the length tests add.
//
// {{C}} and {{H}} are UTF-16LE Base64 paths (the same encoder as -EncodedCommand).
// The script decodes them with Unicode, which is UTF-16LE, not UTF-8. Lookup
// stdout stays a BOM-free UTF-8 reader. {{S}} is the fixed subcommand, quoted
// once in Go. Replacement is one pass, so path data is not scanned for
// placeholders and is never passed to Invoke-Expression.
//
// Two ProcessStartInfo objects, no helper functions. Lookup closes its stdin
// so the statusLine JSON stays available for the child, and inherits stderr.
// The child sets no standard-stream redirection: UseShellExecute=false then
// inherits the OS stdin, stdout, and stderr handles. The script does not
// change console code pages or Console.InputEncoding.
//
// herdr resolution is HERDR_BIN_PATH, then one Get-Command of herdr.exe, then
// the captured path. The selected path is copied onto the usagebar child so a
// later toast uses that executable even when the agent had no PATH entry.
// -EA Ignore is SilentlyContinue without writing $Error. `?` is Where-Object
// and keeps the canonical plugin_id usagebar, skipping a decoy entry ahead of it.
//
// ConvertFrom-Json lives in Microsoft.PowerShell.Utility. Import-Module is
// pinned under $PSHOME/Modules so an inherited PowerShell 7 PSModulePath cannot
// autoload an incompatible copy. Join-Path keeps the pin valid in Windows
// PowerShell 5.1 and in pwsh.
const windowsLauncherTemplate = `$ErrorActionPreference='Stop'
$sub={{S}}
$enc=[Text.Encoding]::Unicode
$cfg=$enc.GetString([Convert]::FromBase64String('{{C}}'))
$cap=$enc.GetString([Convert]::FromBase64String('{{H}}'))
$h=$env:HERDR_BIN_PATH
if(-not($h -and [IO.File]::Exists($h))){$c=@(Get-Command herdr.exe -CommandType Application -EA Ignore)[0];if($c){$h=$c.Source}elseif($cap -and [IO.File]::Exists($cap)){$h=$cap}else{[Console]::Error.WriteLine('usagebar: herdr not found');exit 1}}
$l=[Diagnostics.Process]::new()
$i=$l.StartInfo=[Diagnostics.ProcessStartInfo]::new($h,'plugin list --json --plugin usagebar')
$i.UseShellExecute=$false
$i.RedirectStandardInput=$i.RedirectStandardOutput=$true
$i.StandardOutputEncoding=[Text.UTF8Encoding]::new($false)
[void]$l.Start();$l.StandardInput.Close();$j=$l.StandardOutput.ReadToEnd();$l.WaitForExit()
if($l.ExitCode -ne 0){[Console]::Error.WriteLine("usagebar: plugin list exit $($l.ExitCode)");exit $l.ExitCode}
Import-Module (Join-Path $PSHOME 'Modules/Microsoft.PowerShell.Utility')
$r=[string]@(($j|ConvertFrom-Json).result.plugins|? plugin_id -eq usagebar)[0].plugin_root
if([string]::IsNullOrWhiteSpace($r)){[Console]::Error.WriteLine('usagebar: no usagebar root');exit 1}
$b=[IO.Path]::Combine($r,'bin','usagebar.exe')
if(-not [IO.File]::Exists($b)){[Console]::Error.WriteLine("usagebar: binary missing: $b");exit 1}
$p=[Diagnostics.Process]::new()
$s=$p.StartInfo=[Diagnostics.ProcessStartInfo]::new($b,$sub)
$s.UseShellExecute=$false
$s.EnvironmentVariables['HERDR_BIN_PATH']=$h
$s.EnvironmentVariables['HERDR_PLUGIN_CONFIG_DIR']=$cfg
[void]$p.Start();$p.WaitForExit();exit $p.ExitCode
`

func windowsLauncherScript(subcommand, configDir, capturedHerdr string) string {
	// One pass: replacements are not scanned again, so a path that contains a
	// placeholder cannot rewrite the subcommand or the other path.
	return strings.NewReplacer(
		"{{S}}", powershellSingleQuoted(subcommand),
		"{{C}}", encodePowerShellCommand(configDir),
		"{{H}}", encodePowerShellCommand(capturedHerdr),
	).Replace(windowsLauncherTemplate)
}

func windowsStatusLineCommand(subcommand, configDir, capturedHerdr string) string {
	return windowsStatusLinePrefix + encodePowerShellCommand(windowsLauncherScript(subcommand, configDir, capturedHerdr))
}

// powershellSingleQuoted quotes a fixed token such as the subcommand. Paths
// are not quoted this way: PowerShell also treats typographic quotes as
// delimiters. An ASCII apostrophe is the only character doubled here.
func powershellSingleQuoted(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// encodePowerShellCommand is the -EncodedCommand payload and the path
// payload: UTF-16LE, no BOM. 260 UTF-16 code units encode to 696 Base64
// characters, which bounds each path's contribution to the script.
func encodePowerShellCommand(script string) string {
	units := utf16.Encode([]rune(script))
	buf := make([]byte, len(units)*2)
	for i, unit := range units {
		binary.LittleEndian.PutUint16(buf[i*2:], unit)
	}
	return base64.StdEncoding.EncodeToString(buf)
}
