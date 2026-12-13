package setup

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	statusLineFixtureEnv   = "USAGEBAR_SETUP_FIXTURE"
	statusLineFixtureValue = "statusline-launch"
	// windowsTestPowerShellEnv is an absolute pwsh path. Set only by an
	// explicit host-side smoke; CI on Windows leaves it unset.
	windowsTestPowerShellEnv = "USAGEBAR_TEST_POWERSHELL"
	fixtureStdErrMarker      = "usagebar-fixture-stderr"
	// windowsStatusLineAimLength is the test-layout budget. Antigravity runs
	// the saved command through cmd /c, which cannot pass more than
	// windowsCmdLineLimit characters.
	windowsStatusLineAimLength = 7000
	windowsCmdLineLimit        = 8191
	windowsMaxPathChars        = 260
)

// statusLineFixtureMode is true only for a re-exec of this test binary acting
// as the fake herdr or usagebar. go test always passes -test.* flags, so a
// stray environment value cannot swallow the suite.
func statusLineFixtureMode() bool {
	if os.Getenv(statusLineFixtureEnv) != statusLineFixtureValue {
		return false
	}
	if len(os.Args) < 2 {
		return false
	}
	switch os.Args[1] {
	case "plugin", "statusline", "cursor-statusline", "antigravity-statusline":
		return true
	default:
		return false
	}
}

func runStatusLineFixture() int {
	if len(os.Args) > 1 && os.Args[1] == "plugin" {
		return runFakeHerdr()
	}
	return runFakeUsagebar()
}

func runFakeHerdr() int {
	if !fixtureStdinClosedEmpty() {
		fmt.Fprintln(os.Stderr, "usagebar fixture: herdr lookup saw stdin")
		return 1
	}
	if got, want := strings.Join(os.Args[1:], " "), "plugin list --json --plugin usagebar"; got != want {
		fmt.Fprintf(os.Stderr, "usagebar fixture: unexpected herdr args: %q\n", os.Args[1:])
		return 2
	}
	if count := os.Getenv("USAGEBAR_FIXTURE_LOOKUPS"); count != "" {
		f, err := os.OpenFile(count, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		_, _ = f.WriteString("1\n")
		_ = f.Close()
	}
	rootBytes, err := os.ReadFile(os.Getenv("USAGEBAR_FIXTURE_ROOT_FILE"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	root := strings.TrimRight(string(rootBytes), "\r\n")
	body, err := fixturePluginList(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if _, err := os.Stdout.Write(body); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// fixtureStdinClosedEmpty accepts a closed lookup pipe. .NET Framework may
// write a UTF-8 BOM into that pipe when it builds the redirected StreamWriter;
// the real herdr plugin list never reads stdin. JSON means the lookup consumed
// the statusLine payload and must fail.
func fixtureStdinClosedEmpty() bool {
	done := make(chan []byte, 1)
	go func() {
		b, _ := io.ReadAll(os.Stdin)
		done <- b
	}()
	select {
	case b := <-done:
		return len(b) == 0 || bytes.Equal(b, []byte{0xEF, 0xBB, 0xBF})
	case <-time.After(300 * time.Millisecond):
		return false
	}
}

// fixturePluginList is Herdr's plugin_list success shape, with plugin_root
// left as raw UTF-8 so the launcher must decode stdout as UTF-8. A decoy
// entry comes first; selecting it would launch a binary that is not there.
func fixturePluginList(root string) ([]byte, error) {
	type source struct {
		Kind string `json:"kind"`
	}
	type plugin struct {
		PluginID        string `json:"plugin_id"`
		Name            string `json:"name"`
		Version         string `json:"version"`
		MinHerdrVersion string `json:"min_herdr_version"`
		ManifestPath    string `json:"manifest_path"`
		PluginRoot      string `json:"plugin_root"`
		Enabled         bool   `json:"enabled"`
		Source          source `json:"source"`
	}
	payload := struct {
		ID     string `json:"id"`
		Result struct {
			Type    string   `json:"type"`
			Plugins []plugin `json:"plugins"`
		} `json:"result"`
	}{}
	payload.ID = "cli:plugin"
	payload.Result.Type = "plugin_list"
	payload.Result.Plugins = []plugin{
		{
			PluginID:     "other",
			Name:         "Other",
			Version:      "0",
			ManifestPath: `C:\missing\herdr-plugin.toml`,
			PluginRoot:   `C:\missing-decoy`,
			Enabled:      true,
			Source:       source{Kind: "local"},
		},
		{
			PluginID:        "usagebar",
			Name:            "Agent Usage",
			Version:         "0.1.0",
			MinHerdrVersion: "0.9.0",
			ManifestPath:    filepath.Join(root, "herdr-plugin.toml"),
			PluginRoot:      root,
			Enabled:         true,
			Source:          source{Kind: "local"},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return append(body, '\n'), nil
}

type statusLineFixtureReport struct {
	Args      []string `json:"args"`
	ConfigDir string   `json:"configDir"`
	HerdrBin  string   `json:"herdrBin"`
	StdinB64  string   `json:"stdinB64"`
	Exe       string   `json:"exe"`
}

func runFakeUsagebar() int {
	stdin, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	report := statusLineFixtureReport{
		Args:      append([]string(nil), os.Args...),
		ConfigDir: os.Getenv("HERDR_PLUGIN_CONFIG_DIR"),
		HerdrBin:  os.Getenv("HERDR_BIN_PATH"),
		StdinB64:  base64.StdEncoding.EncodeToString(stdin),
		Exe:       exe,
	}
	body, err := json.Marshal(report)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := os.WriteFile(os.Getenv("USAGEBAR_FIXTURE_REPORT"), body, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if _, err := os.Stdout.Write(stdin); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Fprintf(os.Stderr, "%s:%d\n", fixtureStdErrMarker, len(stdin))
	code := 0
	if v := os.Getenv("USAGEBAR_FIXTURE_EXIT"); v != "" {
		if _, err := fmt.Sscan(v, &code); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
	}
	return code
}

// TestBridge_WindowsShellLaunch is the Windows smoke. CI selects it with
// -run TestBridge_WindowsShellLaunch. Other hosts run it only when
// USAGEBAR_TEST_POWERSHELL is an absolute pwsh path.
func TestBridge_WindowsShellLaunch(t *testing.T) {
	explicit, powershellDir := windowsTestPowerShell(t)
	if runtime.GOOS != "windows" && !explicit {
		t.Skip("TestBridge_WindowsShellLaunch executes on Windows")
	}
	if !explicit {
		if _, err := exec.LookPath("powershell.exe"); err != nil {
			t.Fatal("powershell.exe is not on PATH")
		}
	}
	layout := newWindowsLaunchLayout(t, powershellDir)
	assertWindowsLaunchCommandLength(t, layout)
	for _, shell := range []string{"powershell", "gitbash"} {
		t.Run(shell, func(t *testing.T) {
			if shell == "gitbash" && !explicit && gitBashExe() == "" {
				t.Skip("Git Bash not installed")
			}
			runWindowsRootSwap(t, shell, newWindowsLaunchLayout(t, powershellDir))
		})
	}
	t.Run("HERDR_BIN_PATH", func(t *testing.T) {
		runWindowsLookup(t, "binpath", newWindowsLaunchLayout(t, powershellDir))
	})
	t.Run("PATH", func(t *testing.T) {
		runWindowsLookup(t, "path", newWindowsLaunchLayout(t, powershellDir))
	})
	t.Run("cmd", func(t *testing.T) {
		if runtime.GOOS != "windows" {
			t.Skip("cmd.exe smoke executes on Windows")
		}
		runWindowsCmdSmoke(t, newWindowsLaunchLayout(t, powershellDir))
	})
}

func windowsTestPowerShell(t *testing.T) (explicit bool, dir string) {
	t.Helper()
	raw := os.Getenv(windowsTestPowerShellEnv)
	if raw == "" {
		return false, ""
	}
	if !filepath.IsAbs(raw) {
		t.Fatalf("%s must be an absolute path, got %q", windowsTestPowerShellEnv, raw)
	}
	info, err := os.Stat(raw)
	if err != nil {
		t.Fatal(err)
	}
	if info.IsDir() {
		t.Fatalf("%s is a directory: %s", windowsTestPowerShellEnv, raw)
	}
	dir = t.TempDir()
	if err := os.Symlink(raw, filepath.Join(dir, "powershell.exe")); err != nil {
		t.Fatal(err)
	}
	return true, dir
}

func runWindowsRootSwap(t *testing.T, shell string, layout windowsLaunchLayout) {
	t.Helper()
	// Claude snippet from RunSetup, not a launcher built in the test. The
	// child assertion checks that this saved command passes the resolved
	// config dir and still preserves bytes, output, and exit after a root swap.
	command := claudeCommandFromRunSetup(t, layout)
	t.Logf("%s command length %d", shell, len(command))
	stdin := []byte("{\"ok\":true,\"path\":\"Jo\u2019s {{CONFIG_DIR}}\"}\x00")

	writeRootFile(t, layout.rootFile, layout.oldRoot)
	started := time.Now()
	stdout, stderr := runWindowsCommand(t, shell, layout, command, stdin, layout.launchEnv(t, layout.oldReport, 17, ""), 17)
	assertWindowsStdio(t, stdout, stderr, stdin)
	t.Logf("%s old-root run %s", shell, time.Since(started))
	assertWindowsChild(t, layout.oldReport, layout.oldRoot, layout.configDir, layout.herdr, stdin, "statusline")
	if lookups := countLines(t, layout.lookups); lookups != 1 {
		t.Fatalf("herdr lookups = %d, want 1", lookups)
	}

	if err := os.RemoveAll(layout.oldRoot); err != nil {
		t.Fatal(err)
	}
	writeRootFile(t, layout.rootFile, layout.newRoot)
	if err := os.WriteFile(layout.lookups, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// Same saved command after the old checkout is gone.
	stdout, stderr = runWindowsCommand(t, shell, layout, command, stdin, layout.launchEnv(t, layout.newReport, 0, ""), 0)
	assertWindowsStdio(t, stdout, stderr, stdin)
	assertWindowsChild(t, layout.newReport, layout.newRoot, layout.configDir, layout.herdr, stdin, "statusline")
	if lookups := countLines(t, layout.lookups); lookups != 1 {
		t.Fatalf("herdr lookups after root change = %d, want 1", lookups)
	}
}

func assertWindowsLaunchCommandLength(t *testing.T, layout windowsLaunchLayout) {
	t.Helper()
	command := antigravityCommandFromRunSetup(t, layout)
	t.Logf("antigravity command length %d", len(command))
	assertEncodedCommandFits(t, command, "test-layout antigravity command", windowsStatusLineAimLength)
	assertEncodedCommandFits(t, "cmd /c "+command, "cmd /c test-layout antigravity command", windowsCmdLineLimit+1)
	longPath := strings.Repeat("p", windowsMaxPathChars)
	maxCmd := windowsStatusLineCommand("antigravity-statusline", longPath, longPath)
	assertEncodedCommandFits(t, maxCmd, "MAX_PATH antigravity command", windowsCmdLineLimit)
	assertEncodedCommandFits(t, "cmd /c "+maxCmd, "cmd /c MAX_PATH antigravity command", windowsCmdLineLimit+1)
}

func assertEncodedCommandFits(t *testing.T, command, label string, limit int) {
	t.Helper()
	if len(command) >= limit {
		t.Fatalf("%s length %d, want < %d", label, len(command), limit)
	}
}

func antigravityCommandFromRunSetup(t *testing.T, layout windowsLaunchLayout) string {
	t.Helper()
	withBridgeOS(t, "windows")
	report := RunSetup(SetupOptions{Env: map[string]string{
		"HERDR_PLUGIN_CONFIG_DIR": layout.configDir,
		"HERDR_BIN_PATH":          layout.herdr,
		"HERDR_PLUGIN_ROOT":       filepath.Join(t.TempDir(), "synthetic-plugin-root"),
		"HERDR_CONFIG":            filepath.Join(t.TempDir(), "isolated-config.toml"),
	}})
	text := strings.Join(report.Lines, "\n")
	marker := "/statusline " + windowsAntigravityStatusLinePrefix
	idx := strings.Index(text, marker)
	if idx < 0 {
		t.Fatalf("antigravity command missing from setup report:\n%s", text)
	}
	line := text[idx+len("/statusline "):]
	if nl := strings.IndexByte(line, '\n'); nl >= 0 {
		line = line[:nl]
	}
	return strings.TrimSpace(line)
}

func runWindowsCmdSmoke(t *testing.T, layout windowsLaunchLayout) {
	t.Helper()
	command := antigravityCommandFromRunSetup(t, layout)
	stdin := []byte("{\"agy\":true,\"path\":\"Jo\u2019s {{CONFIG_DIR}}\"}\x00")
	writeRootFile(t, layout.rootFile, layout.newRoot)
	stdout, stderr := runWindowsCommand(t, "cmd", layout, command, stdin, layout.launchEnv(t, layout.newReport, 17, ""), 17)
	assertWindowsStdio(t, stdout, stderr, stdin)
	assertWindowsChild(t, layout.newReport, layout.newRoot, layout.configDir, layout.herdr, stdin, "antigravity-statusline")
}

func claudeCommandFromRunSetup(t *testing.T, layout windowsLaunchLayout) string {
	t.Helper()
	withBridgeOS(t, "windows")
	report := RunSetup(SetupOptions{Env: map[string]string{
		"HERDR_PLUGIN_CONFIG_DIR": layout.configDir,
		"HERDR_BIN_PATH":          layout.herdr,
		"HERDR_PLUGIN_ROOT":       filepath.Join(t.TempDir(), "synthetic-plugin-root"),
		"HERDR_CONFIG":            filepath.Join(t.TempDir(), "isolated-config.toml"),
	}})
	return statusLineCommandFromReport(t, strings.Join(report.Lines, "\n"))
}

func runWindowsLookup(t *testing.T, mode string, layout windowsLaunchLayout) {
	t.Helper()
	stdin := []byte("{\"lookup\":true,\"path\":\"Jo\u2019s {{SUBCOMMAND}}\"}\x00")
	writeRootFile(t, layout.rootFile, layout.newRoot)
	var command string
	var env []string
	switch mode {
	case "binpath":
		missing := filepath.Join(t.TempDir(), "missing-herdr.exe")
		command = windowsStatusLineCommand("statusline", layout.configDir, missing)
		env = layout.launchEnv(t, layout.newReport, 0, layout.herdr)
	case "path":
		missing := filepath.Join(t.TempDir(), "missing-herdr.exe")
		command = windowsStatusLineCommand("cursor-statusline", layout.configDir, missing)
		env = withEnv(layout.launchEnv(t, layout.newReport, 0, ""), "PATH", layout.pathWith(filepath.Dir(layout.herdr)))
	default:
		t.Fatalf("unknown lookup mode %s", mode)
	}
	stdout, stderr := runWindowsCommand(t, "powershell", layout, command, stdin, env, 0)
	assertWindowsStdio(t, stdout, stderr, stdin)
	wantSub := "statusline"
	if mode == "path" {
		wantSub = "cursor-statusline"
	}
	assertWindowsChild(t, layout.newReport, layout.newRoot, layout.configDir, layout.herdr, stdin, wantSub)
}

type windowsLaunchLayout struct {
	configDir     string
	herdr         string
	oldRoot       string
	newRoot       string
	rootFile      string
	lookups       string
	oldReport     string
	newReport     string
	powershellDir string
}

func newWindowsLaunchLayout(t *testing.T, powershellDir string) windowsLaunchLayout {
	t.Helper()
	base := t.TempDir()
	// Curly apostrophe plus the launcher placeholders: a valid path, not a payload.
	marker := "Jo\u2019s {{CONFIG_DIR}} {{CAPTURED_HERDR_B64}} {{SUBCOMMAND}}"
	layout := windowsLaunchLayout{
		configDir:     filepath.Join(base, "config", marker),
		herdr:         filepath.Join(base, "Herdr Install", marker, "herdr.exe"),
		oldRoot:       filepath.Join(base, "old root", marker),
		newRoot:       filepath.Join(base, "new root", marker),
		rootFile:      filepath.Join(base, "root.txt"),
		lookups:       filepath.Join(base, "lookups.txt"),
		oldReport:     filepath.Join(base, "old-report.json"),
		newReport:     filepath.Join(base, "new-report.json"),
		powershellDir: powershellDir,
	}
	if err := os.MkdirAll(layout.configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	installFixtureExe(t, layout.herdr)
	installFixtureExe(t, filepath.Join(layout.oldRoot, "bin", "usagebar.exe"))
	installFixtureExe(t, filepath.Join(layout.newRoot, "bin", "usagebar.exe"))
	return layout
}

func (l windowsLaunchLayout) launchEnv(t *testing.T, report string, exitCode int, herdrBin string) []string {
	t.Helper()
	env := l.sanitizedEnv()
	env = append(env,
		statusLineFixtureEnv+"="+statusLineFixtureValue,
		"USAGEBAR_FIXTURE_ROOT_FILE="+l.rootFile,
		"USAGEBAR_FIXTURE_REPORT="+report,
		"USAGEBAR_FIXTURE_LOOKUPS="+l.lookups,
		fmt.Sprintf("USAGEBAR_FIXTURE_EXIT=%d", exitCode),
	)
	if herdrBin != "" {
		env = append(env, "HERDR_BIN_PATH="+herdrBin)
	}
	return env
}

func (l windowsLaunchLayout) sanitizedEnv() []string {
	var env []string
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(key) {
		case "HERDR_BIN_PATH", statusLineFixtureEnv, "PATH", "PATHEXT", windowsTestPowerShellEnv:
			continue
		default:
			env = append(env, entry)
		}
	}
	env = append(env, "PATH="+l.pathWith())
	if runtime.GOOS == "windows" {
		env = append(env, "PATHEXT=.COM;.EXE;.BAT;.CMD")
	}
	return env
}

// pathWith is the launch PATH. On Windows it keeps System32 and
// System32\WindowsPowerShell\v1.0, where cmd.exe and powershell.exe live,
// and joins with the platform list separator.
func (l windowsLaunchLayout) pathWith(extra ...string) string {
	parts := make([]string, 0, len(extra)+3)
	if l.powershellDir != "" {
		parts = append(parts, l.powershellDir)
	}
	parts = append(parts, extra...)
	if runtime.GOOS == "windows" {
		system32 := system32Dir()
		parts = append(parts, system32, filepath.Join(system32, "WindowsPowerShell", "v1.0"))
	}
	return strings.Join(parts, string(filepath.ListSeparator))
}

func system32Dir() string {
	return filepath.Join(os.Getenv("SystemRoot"), "System32")
}

func installFixtureExe(t *testing.T, dest string) {
	t.Helper()
	src, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if resolved, err := filepath.EvalSymlinks(src); err == nil {
		src = resolved
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}
	// A hardlink shares the running test image. Windows denies unlink of that
	// image after the fixture process exits, so the root-swap cleanup cannot
	// remove the old checkout. Copies are separate files. Unix may still link.
	if runtime.GOOS != "windows" {
		if err := os.Link(src, dest); err == nil {
			return
		}
	}
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		t.Fatal(copyErr)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
}

func writeRootFile(t *testing.T, path, root string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(root), 0o644); err != nil {
		t.Fatal(err)
	}
}

func withEnv(env []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if !strings.EqualFold(name, key) {
			out = append(out, entry)
		}
	}
	return append(out, prefix+value)
}

func runWindowsCommand(t *testing.T, shell string, layout windowsLaunchLayout, command string, stdin []byte, env []string, wantExit int) (stdout, stderr []byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	switch shell {
	case "powershell":
		// The saved command is unchanged. The trailing exit only lets the
		// test observe the native exit code; Windows PowerShell -Command
		// does not propagate it on its own. An explicit pwsh fixture is
		// invoked by its symlink path; LookPath would ignore cmd.Env.
		exe := "powershell.exe"
		if layout.powershellDir != "" {
			exe = filepath.Join(layout.powershellDir, "powershell.exe")
		}
		// The preference assignment is test-only. pwsh can otherwise treat
		// inherited native stderr as a failed command and hide the exit code.
		cmd = exec.CommandContext(ctx, exe, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", "$PSNativeCommandUseErrorActionPreference = $false; "+command+"; exit $LASTEXITCODE")
	case "gitbash":
		bash := gitBashExe()
		if layout.powershellDir != "" {
			bash = "/bin/bash"
		}
		if bash == "" {
			t.Fatal("Git Bash not installed")
		}
		cmd = exec.CommandContext(ctx, bash, "-c", command)
	case "cmd":
		if runtime.GOOS != "windows" {
			t.Fatal("cmd.exe smoke executes on Windows")
		}
		// No argv: Go would quote this for CommandLineToArgvW, and cmd.exe
		// would treat the escaped quotes as part of the program name.
		cmd = exec.CommandContext(ctx, filepath.Join(system32Dir(), "cmd.exe"))
		setWindowsCmdLine(cmd, windowsCmdLine(t, command))
	default:
		t.Fatalf("unknown shell %s", shell)
	}
	cmd.Env = env
	cmd.Dir = t.TempDir()
	cmd.Stdin = bytes.NewReader(stdin)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("%s: %v\nstdout: %s\nstderr: %s", shell, err, outBuf.Bytes(), errBuf.Bytes())
		}
		code = exitErr.ExitCode()
	}
	if code != wantExit {
		t.Fatalf("%s exit %d, want %d\nstdout: %s\nstderr: %s", shell, code, wantExit, outBuf.Bytes(), errBuf.Bytes())
	}
	return outBuf.Bytes(), errBuf.Bytes()
}

func assertWindowsStdio(t *testing.T, stdout, stderr, stdin []byte) {
	t.Helper()
	if !bytes.Equal(stdout, stdin) {
		t.Fatalf("stdout = %q, want %q", stdout, stdin)
	}
	marker := fmt.Sprintf("%s:%d\n", fixtureStdErrMarker, len(stdin))
	if !bytes.Contains(stderr, []byte(marker)) {
		t.Fatalf("stderr = %q, want marker %s", stderr, marker)
	}
}

func sameLaunchPath(got, want string) bool {
	if got == "" || want == "" {
		return false
	}
	if strings.EqualFold(filepath.Clean(got), filepath.Clean(want)) {
		return true
	}
	resolvedGot, errGot := filepath.EvalSymlinks(got)
	resolvedWant, errWant := filepath.EvalSymlinks(want)
	return errGot == nil && errWant == nil && strings.EqualFold(filepath.Clean(resolvedGot), filepath.Clean(resolvedWant))
}

func assertWindowsChild(t *testing.T, reportPath, pluginRoot, configDir, herdrBin string, stdin []byte, subcommand string) {
	t.Helper()
	body, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatal(err)
	}
	var report statusLineFixtureReport
	if err := json.Unmarshal(body, &report); err != nil {
		t.Fatalf("report: %v\n%s", err, body)
	}
	if len(report.Args) != 2 || report.Args[1] != subcommand {
		t.Fatalf("child args = %#v, want [exe %s]", report.Args, subcommand)
	}
	if report.ConfigDir != configDir {
		t.Fatalf("HERDR_PLUGIN_CONFIG_DIR = %q, want %q", report.ConfigDir, configDir)
	}
	if !sameLaunchPath(report.HerdrBin, herdrBin) {
		t.Fatalf("HERDR_BIN_PATH = %q, want %q", report.HerdrBin, herdrBin)
	}
	gotStdin, err := base64.StdEncoding.DecodeString(report.StdinB64)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotStdin, stdin) {
		t.Fatalf("stdin = %q, want %q", gotStdin, stdin)
	}
	wantExe := filepath.Join(pluginRoot, "bin", "usagebar.exe")
	if resolved, err := filepath.EvalSymlinks(wantExe); err == nil {
		wantExe = resolved
	}
	if !strings.EqualFold(filepath.Clean(report.Exe), filepath.Clean(wantExe)) {
		t.Fatalf("child exe = %q, want %q", report.Exe, wantExe)
	}
}

func countLines(t *testing.T, path string) int {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(body) == 0 {
		return 0
	}
	return bytes.Count(body, []byte("\n"))
}

// windowsCmdLine is the native Antigravity invocation. When this process has
// a console, the fixture selects CP65001 for that cmd.exe only and restores
// the previous page afterwards. The launcher itself never calls chcp.
func windowsCmdLine(t *testing.T, command string) string {
	t.Helper()
	cp, ok := windowsConsoleCodePage()
	if !ok {
		return command
	}
	t.Logf("cmd.exe smoke under CP65001 (console was %d)", cp)
	cmdExe := filepath.Join(system32Dir(), "cmd.exe")
	t.Cleanup(func() {
		_ = exec.Command(cmdExe, "/d", "/c", fmt.Sprintf("chcp %d>nul", cp)).Run()
	})
	return fmt.Sprintf("chcp 65001>nul && %s", command)
}

func windowsConsoleCodePage() (int, bool) {
	if runtime.GOOS != "windows" || !windowsHasConsole() {
		return 0, false
	}
	out, err := exec.Command(filepath.Join(system32Dir(), "cmd.exe"), "/d", "/c", "chcp").Output()
	if err != nil {
		return 0, false
	}
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return 0, false
	}
	n, err := strconv.Atoi(fields[len(fields)-1])
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

func windowsHasConsole() bool {
	for _, f := range []*os.File{os.Stdin, os.Stdout, os.Stderr} {
		fi, err := f.Stat()
		if err == nil && fi.Mode()&os.ModeCharDevice != 0 {
			return true
		}
	}
	return false
}

func gitBashExe() string {
	candidates := []string{
		filepath.Join(os.Getenv("ProgramFiles"), "Git", "bin", "bash.exe"),
		filepath.Join(os.Getenv("ProgramFiles(x86)"), "Git", "bin", "bash.exe"),
		filepath.Join(os.Getenv("LocalAppData"), "Programs", "Git", "bin", "bash.exe"),
	}
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		info, err := os.Stat(candidate)
		if err == nil && info.Mode().IsRegular() {
			return candidate
		}
	}
	return ""
}
