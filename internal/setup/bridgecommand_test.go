package setup

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// TestMain pins the snippets to the macOS/Linux form, which the other tests of
// this package assert, so they pass on a Windows host as well. The Windows
// form is covered by TestBridgeCommand_Windows.
func TestMain(m *testing.M) {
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
	cases := []struct{ root, want string }{
		{`C:\Users\me\herdr\plugins\usagebar`, "C:/Users/me/herdr/plugins/usagebar/bin/usagebar.exe statusline"},
		{`D:\My Plugins\usagebar`, `"D:/My Plugins/usagebar/bin/usagebar.exe" statusline`},
		{"/path/to/herdr-agent-usage", "/path/to/herdr-agent-usage/bin/usagebar.exe statusline"},
		{`C:\Users\Jo (Work)\usagebar\`, `"C:/Users/Jo (Work)/usagebar/bin/usagebar.exe" statusline`},
		{`C:\a&b$c\usagebar`, `"C:/a&b$c/usagebar/bin/usagebar.exe" statusline`},
		{`\\srv\share\usagebar`, "//srv/share/usagebar/bin/usagebar.exe statusline"},
	}
	for _, tc := range cases {
		if got := bridgeCommand(tc.root, "run-statusline.sh", "statusline"); got != tc.want {
			t.Errorf("bridgeCommand(%q) = %q, want %q", tc.root, got, tc.want)
		}
	}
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
	var cfg map[string]map[string]string
	if err := json.Unmarshal([]byte("{"+CursorStatusLineSnippet(root)+"}"), &cfg); err != nil {
		t.Fatalf("cursor snippet is not JSON: %v", err)
	}
	if got, want := cfg["statusLine"]["command"], `"D:/My Plugins/usagebar/bin/usagebar.exe" cursor-statusline`; got != want {
		t.Fatalf("cursor command = %q, want %q", got, want)
	}
	if got, want := AntigravityStatusLineSnippet(root), `/statusline "D:/My Plugins/usagebar/bin/usagebar.exe" antigravity-statusline`; got != want {
		t.Fatalf("antigravity snippet = %q, want %q", got, want)
	}
	report := RunSetup(SetupOptions{Env: map[string]string{"HERDR_PLUGIN_ROOT": root, "HERDR_PLUGIN_CONFIG_DIR": t.TempDir()}})
	want := `"command": "\"D:/My Plugins/usagebar/bin/usagebar.exe\" statusline"`
	if !strings.Contains(strings.Join(report.Lines, "\n"), want) {
		t.Fatalf("setup report lacks %s", want)
	}
}
