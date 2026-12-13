package setup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMain pins the snippets to the macOS/Linux form, which the other tests of
// this package assert, so they pass on a Windows host as well. The Windows
// form is covered by TestBridgeCommand_Windows.
func TestMain(m *testing.M) {
	if statusLineFixtureMode() {
		os.Exit(runStatusLineFixture())
	}
	bridgeOS = "linux"
	os.Exit(m.Run())
}

func withBridgeOS(t *testing.T, goos string) {
	t.Helper()
	prev := bridgeOS
	bridgeOS = goos
	t.Cleanup(func() { bridgeOS = prev })
}

func TestBridgeCommand_Unix(t *testing.T) {
	withBridgeOS(t, "darwin")
	got := bridgeCommand("/opt/plugin", "run-statusline.sh", "statusline")
	if want := "bash /opt/plugin/bin/run-statusline.sh"; got != want {
		t.Fatalf("bridgeCommand = %q, want %q", got, want)
	}
}

func TestBridgeCommand_Windows(t *testing.T) {
	withBridgeOS(t, "windows")
	configDir := `C:\Users\Jo's Plugins\$c & 配置`
	captured := `\\srv\share\Herdr\herdr.exe`
	oldRoot := `D:\My Plugins\usagebar`
	newRoot := `E:\updated checkout\usagebar`
	first := renderBridgeCommand(oldRoot, "run-statusline.sh", "statusline", configDir, captured)
	second := renderBridgeCommand(newRoot, "run-statusline.sh", "statusline", configDir, captured)
	if first != second {
		t.Fatal("saved command changed when the plugin root changed")
	}
	if strings.Contains(first, "My Plugins") || strings.Contains(first, "updated checkout") || strings.Contains(first, "HERDR_PLUGIN_ROOT") {
		t.Fatalf("plugin root leaked into the outer command: %s", first)
	}
	if strings.ContainsAny(first, "\"'$"+"`") {
		t.Fatalf("outer command is not shell-neutral: %s", first)
	}
	if !strings.HasPrefix(first, windowsStatusLinePrefix) {
		t.Fatalf("command = %q, want prefix %q", first, windowsStatusLinePrefix)
	}
	payload := strings.TrimPrefix(first, windowsStatusLinePrefix)
	if payload == "" || strings.ContainsAny(payload, " \t") || strings.HasPrefix(payload, "/") || strings.HasPrefix(payload, "+") {
		t.Fatalf("encoded payload is not a single Git Bash-safe token: %q", payload)
	}
	t.Logf("windows statusLine command length: %d bytes", len(first))
	assertEncodedCommandFits(t, first, "windows statusLine", windowsStatusLineAimLength)
	longPath := strings.Repeat("p", windowsMaxPathChars)
	maxCmd := windowsStatusLineCommand("antigravity-statusline", longPath, longPath)
	assertEncodedCommandFits(t, maxCmd, "MAX_PATH antigravity statusLine", windowsCmdLineLimit)
	assertEncodedCommandFits(t, "cmd /c "+maxCmd, "cmd /c MAX_PATH antigravity statusLine", windowsCmdLineLimit+1)
}

// The public Antigravity command, including the cmd /c wrapper Antigravity
// adds, must stay within cmd.exe's limit for ASCII and CJK paths near 260
// UTF-16 units. The fillers are BMP, so rune count is the UTF-16 length.
// Length is the saved command, not the decoded script.
func TestAntigravityRenderedCommandLength(t *testing.T) {
	withBridgeOS(t, "windows")
	for _, tc := range []struct {
		name string
		unit string
	}{
		{name: "ASCII", unit: "a"},
		{name: "CJK", unit: "字"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configDir := nearMaxWindowsPath(`C:\`, `\plugins\config\usagebar`, tc.unit)
			captured := nearMaxWindowsPath(`C:\`, `\herdr.exe`, tc.unit)
			for _, path := range []string{configDir, captured} {
				if n := len([]rune(path)); n < 250 || n > windowsMaxPathChars {
					t.Fatalf("%s path UTF-16 units = %d, want near %d", tc.name, n, windowsMaxPathChars)
				}
			}
			command := renderedAntigravityCommand(t, configDir, captured)
			assertEncodedCommandFits(t, command, tc.name+" antigravity command", windowsCmdLineLimit)
			assertEncodedCommandFits(t, "cmd /c "+command, tc.name+" cmd /c antigravity command", windowsCmdLineLimit+1)
		})
	}
}

func nearMaxWindowsPath(prefix, suffix, unit string) string {
	n := windowsMaxPathChars - len([]rune(prefix)) - len([]rune(suffix))
	return prefix + strings.Repeat(unit, n) + suffix
}

func renderedAntigravityCommand(t *testing.T, configDir, captured string) string {
	t.Helper()
	snippet := antigravityStatusLineSnippet("unused", configDir, captured)
	const prefix = "/statusline "
	if !strings.HasPrefix(snippet, prefix+windowsAntigravityStatusLinePrefix) {
		t.Fatalf("antigravity command = %q", snippet)
	}
	return strings.TrimPrefix(snippet, prefix)
}

// A backslash or quote in a macOS/Linux root must not break the JSON snippet.
func TestJSONStringEscapesBackslashAndQuote(t *testing.T) {
	in := `a\b"c`
	var out string
	if err := json.Unmarshal([]byte(`"`+jsonString(in)+`"`), &out); err != nil || out != in {
		t.Fatalf("round trip of %q = %q, %v", in, out, err)
	}
}

// The Windows snippets must stay valid JSON (Claude settings.json, Cursor
// cli-config.json) even when the command carries quotes.
func TestWindowsSnippetsAreValidJSON(t *testing.T) {
	withBridgeOS(t, "windows")
	root := `D:\My Plugins\usagebar`
	configDir := `C:\Users\Jo's Plugins\$c & 配置`
	captured := `\\srv\share\Herdr\herdr.exe`
	var cfg map[string]map[string]string
	if err := json.Unmarshal([]byte("{"+cursorStatusLineSnippet(root, configDir, captured)+"}"), &cfg); err != nil {
		t.Fatalf("cursor snippet is not JSON: %v", err)
	}
	cursorCmd := cfg["statusLine"]["command"]
	if !strings.HasPrefix(cursorCmd, windowsStatusLinePrefix) {
		t.Fatalf("cursor command = %q", cursorCmd)
	}
	if strings.Contains(cursorCmd, "My Plugins") || strings.Contains(cursorCmd, configDir) || strings.Contains(cursorCmd, captured) {
		t.Fatal("cursor command embedded a path or the plugin root")
	}
	agy := antigravityStatusLineSnippet(root, configDir, captured)
	if !strings.HasPrefix(agy, "/statusline "+windowsAntigravityStatusLinePrefix) {
		t.Fatalf("antigravity snippet = %q", agy)
	}
	agyCmd := strings.TrimPrefix(agy, "/statusline ")
	if strings.Contains(agyCmd, "My Plugins") || strings.Contains(agyCmd, configDir) || strings.Contains(agyCmd, captured) {
		t.Fatal("antigravity command embedded a path or the plugin root")
	}

	herdrBin := filepath.Join(t.TempDir(), "herdr.exe")
	if err := os.WriteFile(herdrBin, []byte("not-run"), 0o644); err != nil {
		t.Fatal(err)
	}
	pluginDir := t.TempDir()
	report := RunSetup(SetupOptions{Env: map[string]string{
		"HERDR_PLUGIN_ROOT":       root,
		"HERDR_PLUGIN_CONFIG_DIR": pluginDir,
		"HERDR_BIN_PATH":          herdrBin,
		"HERDR_CONFIG":            filepath.Join(t.TempDir(), "config.toml"),
	}})
	text := strings.Join(report.Lines, "\n")
	command := statusLineCommandFromReport(t, text)
	if !strings.HasPrefix(command, windowsStatusLinePrefix) {
		t.Fatalf("setup command = %q", command)
	}
	if strings.Contains(command, "My Plugins") || strings.Contains(command, pluginDir) || strings.Contains(command, herdrBin) {
		t.Fatal("setup command embedded a path or the plugin root")
	}
}

func statusLineCommandFromReport(t *testing.T, text string) string {
	t.Helper()
	const marker = `"command": "`
	i := strings.Index(text, marker)
	if i < 0 {
		t.Fatalf("setup report has no command: %s", text)
	}
	rest := text[i+len(marker):]
	end := strings.Index(rest, `"`)
	if end < 0 {
		t.Fatal("setup report command is not terminated")
	}
	var command string
	if err := json.Unmarshal([]byte(`"`+rest[:end]+`"`), &command); err != nil {
		t.Fatal(err)
	}
	return command
}
