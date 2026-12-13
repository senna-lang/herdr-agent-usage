package setup

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

type manifestEntry struct {
	ID        string   `toml:"id"`
	On        string   `toml:"on"`
	Platforms []string `toml:"platforms"`
	Command   []string `toml:"command"`
}

type pluginManifest struct {
	MinHerdrVersion string          `toml:"min_herdr_version"`
	Platforms       []string        `toml:"platforms"`
	Build           []manifestEntry `toml:"build"`
	Startup         []manifestEntry `toml:"startup"`
	Events          []manifestEntry `toml:"events"`
	Actions         []manifestEntry `toml:"actions"`
	Panes           []manifestEntry `toml:"panes"`
}

func loadPluginManifest(t *testing.T) pluginManifest {
	t.Helper()
	var m pluginManifest
	if _, err := toml.DecodeFile(filepath.Join("..", "..", "herdr-plugin.toml"), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// checkCommand verifies that a manifest command names something that exists:
// a script under bin/ for bash / powershell, or bin/usagebar, which the
// [[build]] hook provides (bin\usagebar.exe on Windows, through PATHEXT).
func checkCommand(t *testing.T, where string, e manifestEntry) {
	t.Helper()
	if len(e.Command) == 0 {
		t.Errorf("%s: empty command", where)
		return
	}
	var script string
	switch e.Command[0] {
	case "bin/usagebar":
		return
	case "bash":
		script = e.Command[1]
	case "powershell.exe":
		for i, a := range e.Command {
			if a == "-File" && i+1 < len(e.Command) {
				script = e.Command[i+1]
			}
		}
	default:
		t.Errorf("%s: unexpected program %q", where, e.Command[0])
		return
	}
	if _, err := os.Stat(filepath.Join("..", "..", filepath.FromSlash(script))); err != nil {
		t.Errorf("%s: %s does not exist", where, script)
	}
	if e.Command[0] == "bash" && containsString(e.Platforms, "windows") {
		t.Errorf("%s: bash command on Windows", where)
	}
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// TestPluginManifestCommandsAndPlatforms keeps herdr-plugin.toml runnable on
// every declared platform. Herdr rejects duplicate action and pane ids even
// when their platforms differ, so those run one command everywhere; build,
// startup and event entries come as macOS/Linux + Windows twins.
func TestPluginManifestCommandsAndPlatforms(t *testing.T) {
	m := loadPluginManifest(t)
	if got := strings.Join(m.Platforms, ","); got != "macos,linux,windows" {
		t.Fatalf("platforms = %s", got)
	}
	// Herdr applies min_herdr_version on every platform. 0.9.0 is the first
	// tagged release whose Windows pane resolver includes herdrdev/herdr#3666,
	// so the Unix minimum rises with it.
	if m.MinHerdrVersion != "0.9.0" {
		t.Errorf("min_herdr_version = %q, want 0.9.0: Herdr applies this minimum on every platform, and Windows pane resolution requires the 0.9.0 resolver (herdrdev/herdr#3666)", m.MinHerdrVersion)
	}
	var windowsBuild []string
	for _, e := range m.Build {
		if containsString(e.Platforms, "windows") {
			windowsBuild = e.Command
		}
	}
	const windowsBuildHook = "powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File bin/ensure-binary.ps1 --in-tree"
	if strings.Join(windowsBuild, " ") != windowsBuildHook {
		t.Errorf("windows [[build]] = %q, want the exact-tag hook %q", windowsBuild, windowsBuildHook)
	}
	for _, kind := range []struct {
		name    string
		entries []manifestEntry
	}{{"build", m.Build}, {"startup", m.Startup}, {"events", m.Events}} {
		perPlatform := map[string][]string{}
		for i, e := range kind.entries {
			checkCommand(t, kind.name+"["+string(rune('0'+i))+"]", e)
			key := strings.Join(e.Platforms, ",")
			perPlatform[key] = append(perPlatform[key], e.On)
		}
		unix, windows := perPlatform["linux,macos"], perPlatform["windows"]
		sort.Strings(unix)
		sort.Strings(windows)
		if len(perPlatform) != 2 || strings.Join(unix, "|") != strings.Join(windows, "|") {
			t.Errorf("%s: macOS/Linux and Windows entries differ: %v", kind.name, perPlatform)
		}
	}
	seen := map[string]bool{}
	for _, e := range append(append([]manifestEntry{}, m.Actions...), m.Panes...) {
		if seen[e.ID] {
			t.Errorf("duplicate id %q", e.ID)
		}
		seen[e.ID] = true
		if len(e.Platforms) != 0 {
			t.Errorf("%s: actions and panes must run on every platform", e.ID)
		}
		checkCommand(t, e.ID, e)
	}
}
