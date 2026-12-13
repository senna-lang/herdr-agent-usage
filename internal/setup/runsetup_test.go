/**
 * Tests for RunSetup
 */
package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunSetup_SeedsAndSnippets(t *testing.T) {
	pluginDir := t.TempDir()
	herdrDir := t.TempDir()
	herdrConfig := filepath.Join(herdrDir, "config.toml")
	if err := os.WriteFile(herdrConfig, []byte("[theme]\nname = \"x\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	report := RunSetup(SetupOptions{
		WriteToast: false,
		Env: map[string]string{
			"HERDR_PLUGIN_CONFIG_DIR": pluginDir,
			"HERDR_CONFIG":            herdrConfig,
			"HERDR_PLUGIN_ROOT":       "/tmp/plugin-root",
		},
	})
	if !report.PluginConfigSeeded || report.ToastWrote {
		t.Fatalf("seeded=%v toast=%v", report.PluginConfigSeeded, report.ToastWrote)
	}
	text := strings.Join(report.Lines, "\n")
	for _, want := range []string{
		"seeded plugin config", "toast: NOT configured", "[ui.toast]",
		"[ui.sidebar.agents]", `["state_icon", "$title"]`,
		`"$limit_high"`, `"$limit_mid"`, `"$limit_low"`, `"$cache_high"`, `"$cache_mid"`, `"$cache_low"`, `"$context"`,
		"usagebar.open-limits", "--write-toast",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
}

func TestRunSetup_ProviderPolicy(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const secret = "DEADBEEF"
	cases := []struct {
		name, config string
		want         []string
	}{
		{"default", "[ui]\n", []string{"[ui] providers: all quota families (default)"}},
		{"configured", "[ui]\nproviders = [\"codex\", \"claude\"]\n", []string{"[ui] providers: claude, codex"}},
		{"disabled", "[ui]\nproviders = []\n", []string{"[ui] providers: subscription quotas disabled (empty list)"}},
		{"invalid", "[ui]\nproviders = [\"claude\", \"" + secret + "\"]\n", []string{"subscription quotas disabled", "[ui] providers has invalid entries at positions 2;"}},
		{"wrong type", "[ui]\nproviders = \"" + secret + "\"\n", []string{"subscription quotas disabled", "[ui] providers must be an array"}},
		{"malformed Unicode escape", "[ui]\nproviders = [\"\\U" + secret + "\"]\n", []string{"subscription quotas disabled", "cannot evaluate [ui] providers: invalid TOML at line 2"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pluginDir := t.TempDir()
			if err := os.WriteFile(PluginConfigPath(pluginDir), []byte(tc.config), 0o644); err != nil {
				t.Fatal(err)
			}
			report := RunSetup(SetupOptions{Env: map[string]string{
				"HERDR_PLUGIN_CONFIG_DIR": pluginDir,
				"HERDR_CONFIG":            filepath.Join(t.TempDir(), "config.toml"),
			}})
			text := strings.Join(report.Lines, "\n")
			if strings.Contains(text, secret) {
				t.Error("setup report exposed the config secret")
			}
			for _, want := range tc.want {
				if !strings.Contains(text, want) {
					t.Errorf("missing %q in:\n%s", want, text)
				}
			}
		})
	}
}

func TestRunSetup_WriteToast(t *testing.T) {
	pluginDir := t.TempDir()
	herdrDir := t.TempDir()
	herdrConfig := filepath.Join(herdrDir, "config.toml")
	if err := os.WriteFile(herdrConfig, []byte("[theme]\nname = \"x\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	report := RunSetup(SetupOptions{
		WriteToast: true,
		Env: map[string]string{
			"HERDR_PLUGIN_CONFIG_DIR": pluginDir,
			"HERDR_CONFIG":            herdrConfig,
		},
	})
	if !report.ToastWrote {
		t.Fatal("expected toast write")
	}
	if !strings.Contains(strings.Join(report.Lines, "\n"), "appended toast config") {
		t.Fatal("missing append message")
	}
	if text := strings.Join(report.Lines, "\n"); strings.Contains(text, "--write-toast") {
		t.Fatalf("tip shown while writing toast:\n%s", text)
	}
}

func TestRunSetup_ToastStatusLine(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cases := []struct {
		name, raw, want string
	}{
		{"missing", "[theme]\nname = \"x\"\n", "  toast: NOT configured (notifications may not appear)"},
		{"section without delivery", "[ui.toast]\n", "  toast: section present, delivery not set"},
		{"delivery set", "[ui.toast]\ndelivery = \"system\"\n", "  toast: delivery=system"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			herdrConfig := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(herdrConfig, []byte(tc.raw), 0o644); err != nil {
				t.Fatal(err)
			}
			report := RunSetup(SetupOptions{Env: map[string]string{
				"HERDR_PLUGIN_CONFIG_DIR": t.TempDir(),
				"HERDR_CONFIG":            herdrConfig,
			}})
			if text := strings.Join(report.Lines, "\n"); !strings.Contains(text, tc.want) {
				t.Fatalf("missing %q in:\n%s", tc.want, text)
			}
		})
	}
}

func TestRunSetup_StatuslineCommandRoot(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cases := []struct {
		name, root, want string
	}{
		{"explicit root", "/opt/plugin", `"command": "bash /opt/plugin/bin/run-statusline.sh"`},
		{"default root", "", `"command": "bash /path/to/herdr-agent-usage/bin/run-statusline.sh"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			report := RunSetup(SetupOptions{Env: map[string]string{
				"HERDR_PLUGIN_CONFIG_DIR": t.TempDir(),
				"HERDR_CONFIG":            filepath.Join(t.TempDir(), "config.toml"),
				"HERDR_PLUGIN_ROOT":       tc.root,
			}})
			if text := strings.Join(report.Lines, "\n"); !strings.Contains(text, tc.want) {
				t.Fatalf("missing %q in:\n%s", tc.want, text)
			}
		})
	}
}

func TestRunSetup_WindowsWritesAPPDATAConfig(t *testing.T) {
	withBridgeOS(t, "windows")
	home := t.TempDir()
	t.Setenv("HOME", home)
	appdata := t.TempDir()
	posix := filepath.Join(home, ".config", "herdr", "config.toml")
	if err := os.MkdirAll(filepath.Dir(posix), 0o755); err != nil {
		t.Fatal(err)
	}
	const posixBody = "posix-must-stay\n"
	if err := os.WriteFile(posix, []byte(posixBody), 0o644); err != nil {
		t.Fatal(err)
	}
	herdrBin := filepath.Join(t.TempDir(), "herdr.exe")
	if err := os.WriteFile(herdrBin, []byte("not-run"), 0o644); err != nil {
		t.Fatal(err)
	}

	report := RunSetup(SetupOptions{
		WriteToast: true,
		Env: map[string]string{
			"APPDATA":        appdata,
			"HOME":           home,
			"HERDR_BIN_PATH": herdrBin,
		},
	})
	wantConfig := filepath.Join(appdata, "herdr", "config.toml")
	wantPlugin := filepath.Join(appdata, "herdr", "plugins", "config", "usagebar")
	if !report.ToastWrote {
		t.Fatalf("toast was not written: %s", strings.Join(report.Lines, "\n"))
	}
	text, err := os.ReadFile(wantConfig)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(text), "[ui.toast]") || !strings.Contains(string(text), `delivery = "herdr"`) {
		t.Fatalf("windows config = %s", text)
	}
	if got, err := os.ReadFile(posix); err != nil || string(got) != posixBody {
		t.Fatalf("POSIX config was touched: %q %v", got, err)
	}
	joined := strings.Join(report.Lines, "\n")
	if !strings.Contains(joined, wantConfig) {
		t.Fatalf("setup report does not name %s\n%s", wantConfig, joined)
	}
	if _, err := os.Stat(PluginConfigPath(wantPlugin)); err != nil {
		t.Fatalf("plugin config not seeded at Windows default: %v", err)
	}

	explicit := filepath.Join(t.TempDir(), "custom.toml")
	explicitReport := RunSetup(SetupOptions{
		WriteToast: true,
		Env: map[string]string{
			"APPDATA":                 appdata,
			"HERDR_CONFIG_PATH":       explicit,
			"HERDR_PLUGIN_CONFIG_DIR": wantPlugin,
			"HERDR_BIN_PATH":          herdrBin,
		},
	})
	if !explicitReport.ToastWrote {
		t.Fatal("expected toast write to HERDR_CONFIG_PATH")
	}
	if _, err := os.Stat(explicit); err != nil {
		t.Fatal(err)
	}
	appdataConfig, err := os.ReadFile(wantConfig)
	if err != nil {
		t.Fatal(err)
	}
	if string(appdataConfig) != string(text) {
		t.Fatal("HERDR_CONFIG_PATH write also changed the APPDATA config")
	}
}

func TestRunSetup_PluginActionRejectsRelativeNativeConfigPath(t *testing.T) {
	checkout := t.TempDir()
	t.Chdir(checkout)
	pluginDir := t.TempDir()
	report := RunSetup(SetupOptions{
		WriteToast: true,
		Env: map[string]string{
			"HERDR_PLUGIN_ACTION_ID":  "enable-toast",
			"HERDR_CONFIG_PATH":       "custom.toml",
			"HERDR_PLUGIN_CONFIG_DIR": pluginDir,
			"HERDR_PLUGIN_ROOT":       "/tmp/plugin-root",
		},
	})
	if report.ToastWrote {
		t.Fatal("ToastWrote")
	}
	if !report.PluginConfigSeeded {
		t.Fatal("plugin config was not seeded")
	}
	if _, err := os.Stat(filepath.Join(checkout, "custom.toml")); !os.IsNotExist(err) {
		t.Fatalf("checkout custom.toml err=%v", err)
	}
	text := strings.Join(report.Lines, "\n")
	if strings.Contains(text, "appended toast config") || strings.Contains(text, "Paste into custom.toml") || strings.Contains(text, "Herdr config: custom.toml") {
		t.Fatalf("relative path presented as a target:\n%s", text)
	}
	if !strings.Contains(text, "Set an absolute HERDR_CONFIG_PATH on the Herdr server") {
		t.Fatalf("missing diagnostic:\n%s", text)
	}
	if !strings.Contains(text, "statusLine") {
		t.Fatalf("missing statusLine report:\n%s", text)
	}

	absConfig := filepath.Join(t.TempDir(), "custom.toml")
	absReport := RunSetup(SetupOptions{
		WriteToast: true,
		Env: map[string]string{
			"HERDR_PLUGIN_ACTION_ID":  "enable-toast",
			"HERDR_CONFIG_PATH":       absConfig,
			"HERDR_PLUGIN_CONFIG_DIR": t.TempDir(),
		},
	})
	if !absReport.ToastWrote {
		t.Fatalf("absolute native override was not written:\n%s", strings.Join(absReport.Lines, "\n"))
	}
	if _, err := os.Stat(absConfig); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(checkout, "custom.toml")); !os.IsNotExist(err) {
		t.Fatalf("absolute write created checkout custom.toml: %v", err)
	}
}

func TestEnvFromOS_SplitsOnFirstEquals(t *testing.T) {
	t.Setenv("USAGEBAR_SETUP_TEST_KV", "a=b=c")
	if got := envFromOS()["USAGEBAR_SETUP_TEST_KV"]; got != "a=b=c" {
		t.Fatalf("value = %q, want %q", got, "a=b=c")
	}
}
