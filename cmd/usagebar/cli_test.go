// CLI regressions for the statusline cwd fallback chain (resolveCwd), the
// panel layout used when stdout is not a terminal (currentLayout), and flags
// left without a value as the last argument. Tests that swap os.Stdout or
// change the working directory are not parallel.
package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/senna-lang/herdr-agent-usage/internal/core"
	"github.com/senna-lang/herdr-agent-usage/internal/limits"
	"github.com/senna-lang/herdr-agent-usage/internal/updatecheck"
)

const (
	paneWithForeground = `{"id":"cli:pane:get","result":{"type":"pane_info","pane":{"pane_id":"w1:p1","agent":"claude","cwd":"/launch/dir","foreground_cwd":"/repo/foreground"}}}`
	paneLaunchOnly     = `{"id":"cli:pane:get","result":{"type":"pane_info","pane":{"pane_id":"w1:p1","agent":"claude","cwd":"/launch/dir","foreground_cwd":null}}}`
	paneWithoutCwd     = `{"id":"cli:pane:get","result":{"type":"pane_info","pane":{"pane_id":"w1:p1","agent":"claude","cwd":null,"foreground_cwd":null}}}`
)

// herdrReplyStub is the fake herdr for the cwd tests. Each call appends
// "called" to USAGEBAR_TEST_HERDR_LOG, which isolateHostEnv reports as
// herdrCalled. It prints USAGEBAR_TEST_HERDR_REPLY and succeeds, or exits 1
// when the reply is empty.
const herdrReplyStub = `#!/bin/sh
printf 'called\n' >> "$USAGEBAR_TEST_HERDR_LOG"
if [ -n "$USAGEBAR_TEST_HERDR_REPLY" ]; then printf '%s\n' "$USAGEBAR_TEST_HERDR_REPLY"; exit 0; fi
exit 1
`

// assertSameDir checks that got names the directory dir, comparing files
// rather than strings so symlinked temp paths (macOS /var -> /private/var)
// still match.
func assertSameDir(t *testing.T, got *string, dir string) {
	t.Helper()
	if got == nil {
		t.Fatalf("resolveCwd() = nil, want process cwd %q", dir)
	}
	gotInfo, err := os.Stat(*got)
	if err != nil {
		t.Fatalf("resolveCwd() = %q: %v", *got, err)
	}
	wantInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(gotInfo, wantInfo) {
		t.Fatalf("resolveCwd() = %q, want process cwd %q", *got, dir)
	}
}

// TestResolveCwdFallbackChain covers the precedence the statusline relies on:
// a valid focused pane, then the workspace, then the herdr pane (foreground
// before launch cwd), then the process working directory. Herdr must not be
// queried once the context has an answer.
func TestResolveCwdFallbackChain(t *testing.T) {
	cases := []struct {
		name        string
		context     string // HERDR_PLUGIN_CONTEXT_JSON; "" leaves it empty
		paneID      bool   // HERDR_PANE_ID is set to w1:p1
		pane        string // pane get stub output; "" makes the herdr call fail
		want        string // expected cwd; "" means the process working directory
		queriesPane bool   // whether herdr pane get must run
	}{
		{name: "focused pane wins over workspace", context: `{"focused_pane_cwd":"/focused","workspace_cwd":"/workspace"}`, paneID: true, pane: paneWithForeground, want: "/focused"},
		{name: "workspace used when focused is null", context: `{"focused_pane_cwd":null,"workspace_cwd":"/workspace"}`, paneID: true, pane: paneWithForeground, want: "/workspace"},
		{name: "workspace used when focused is empty", context: `{"focused_pane_cwd":"","workspace_cwd":"/workspace"}`, paneID: true, pane: paneWithForeground, want: "/workspace"},
		{name: "malformed context falls back to pane foreground", context: `{"focused_pane_cwd":`, paneID: true, pane: paneWithForeground, want: "/repo/foreground", queriesPane: true},
		{name: "empty context object falls back to pane foreground", context: `{}`, paneID: true, pane: paneWithForeground, want: "/repo/foreground", queriesPane: true},
		{name: "empty context env falls back to pane foreground", paneID: true, pane: paneWithForeground, want: "/repo/foreground", queriesPane: true},
		{name: "pane foreground beats launch cwd", paneID: true, pane: paneWithForeground, want: "/repo/foreground", queriesPane: true},
		{name: "pane launch cwd when no foreground", paneID: true, pane: paneLaunchOnly, want: "/launch/dir", queriesPane: true},
		{name: "pane without any cwd uses process cwd", paneID: true, pane: paneWithoutCwd, queriesPane: true},
		{name: "failed pane query uses process cwd", paneID: true, queriesPane: true},
		{name: "no context and no pane uses process cwd"},
	}
	// Every subtest reuses this one executable: macOS scans each new executable
	// on first exec, so a shim per subtest adds a scan per subtest.
	herdr := filepath.Join(t.TempDir(), "herdr")
	if err := os.WriteFile(herdr, []byte(herdrReplyStub), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			herdrCalled := isolateHostEnv(t, "", 0)
			t.Setenv("HERDR_PLUGIN_CONTEXT_JSON", tc.context)
			if tc.paneID {
				t.Setenv("HERDR_PANE_ID", "w1:p1")
			}
			t.Setenv("HERDR_BIN_PATH", herdr)
			t.Setenv("USAGEBAR_TEST_HERDR_REPLY", tc.pane)
			dir := t.TempDir()
			t.Chdir(dir)

			got := resolveCwd()

			if queried := fileExists(herdrCalled); queried != tc.queriesPane {
				t.Fatalf("herdr pane get ran = %v, want %v", queried, tc.queriesPane)
			}
			if tc.want == "" {
				assertSameDir(t, got, dir)
				return
			}
			if got == nil || *got != tc.want {
				t.Fatalf("resolveCwd() = %v, want %q", got, tc.want)
			}
		})
	}
}

// TestCurrentLayoutWithoutTerminal runs the layout with stdout replaced by a
// pipe, as when a host captures the output. Only positive COLUMNS and LINES
// may change the size; anything else keeps the 44x24 default, and color stays
// off. The plugin config supplies the limit percent direction.
func TestCurrentLayoutWithoutTerminal(t *testing.T) {
	const defaultPercent = core.LimitPercentRemaining
	cases := []struct {
		name        string
		columns     string
		lines       string
		config      string // config.toml in the plugin config dir
		wantCols    int
		wantRows    int
		wantPercent core.LimitPercent
	}{
		{name: "positive size and used percent", columns: "100", lines: "30", config: "[ui]\nlimit_percent = \"used\"\n", wantCols: 100, wantRows: 30, wantPercent: core.LimitPercentUsed},
		{name: "mixed positive and non-numeric", columns: "120", lines: "tall", wantCols: 120, wantRows: 24, wantPercent: defaultPercent},
		{name: "non-numeric ignored", columns: "wide", lines: "x", wantCols: 44, wantRows: 24, wantPercent: defaultPercent},
		{name: "zero ignored", columns: "0", lines: "0", wantCols: 44, wantRows: 24, wantPercent: defaultPercent},
		{name: "negative ignored", columns: "-5", lines: "-7", wantCols: 44, wantRows: 24, wantPercent: defaultPercent},
		{name: "unset uses defaults", wantCols: 44, wantRows: 24, wantPercent: defaultPercent},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			isolateHostEnv(t, tc.config, 0)
			t.Setenv("COLUMNS", tc.columns)
			t.Setenv("LINES", tc.lines)

			layout := layoutOnPipe(t)

			if layout.Columns != tc.wantCols || layout.Rows != tc.wantRows {
				t.Fatalf("size = %dx%d, want %dx%d", layout.Columns, layout.Rows, tc.wantCols, tc.wantRows)
			}
			if layout.Color {
				t.Fatal("non-terminal stdout must not enable ANSI color")
			}
			if layout.LimitPercent != tc.wantPercent {
				t.Fatalf("LimitPercent = %q, want %q", layout.LimitPercent, tc.wantPercent)
			}
		})
	}
}

// layoutOnPipe runs currentLayout with os.Stdout replaced by a pipe and
// restores the original stdout before returning.
func layoutOnPipe(t *testing.T) limits.PanelLayout {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = read.Close()
		_ = write.Close()
	})
	original := os.Stdout
	os.Stdout = write
	defer func() { os.Stdout = original }()
	return currentLayout(testPluginConfig().LimitPercent)
}

// TestCheckForUpdateTrailingCurrentVersionUsesBinaryVersion covers a
// --current-version flag with no value. It must not consume the next token or
// pass an empty version; the binary version is used instead.
func TestCheckForUpdateTrailingCurrentVersionUsesBinaryVersion(t *testing.T) {
	spy := &updateCheckSpy{result: updatecheck.Result{Checked: true, Current: version}}
	var stdout, stderr bytes.Buffer
	env := map[string]string{"HERDR_PLUGIN_CONFIG_DIR": t.TempDir()}

	checkForUpdate([]string{"--current-version"}, env, spy.run, &stdout, &stderr)

	if spy.calls != 1 {
		t.Fatalf("checker called %d times, want 1", spy.calls)
	}
	if got := spy.options[0].CurrentVersion; got != version {
		t.Fatalf("CurrentVersion = %q, want binary version %q", got, version)
	}
}

// TestCollectPaneSourceTrailingPanesFlagIsError covers --panes as the final
// argument. It must return an error naming the flag, not silently read the
// live pane snapshots.
func TestCollectPaneSourceTrailingPanesFlagIsError(t *testing.T) {
	src, err := collectPaneSource([]string{"--panes"})
	if err == nil {
		t.Fatal("collectPaneSource([--panes]) returned no error")
	}
	if !strings.Contains(err.Error(), "--panes") {
		t.Fatalf("error %q does not name --panes", err)
	}
	if src != nil {
		t.Fatal("collectPaneSource([--panes]) returned a pane source alongside the error")
	}
}
