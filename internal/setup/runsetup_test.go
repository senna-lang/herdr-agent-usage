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

func TestEnvFromOS_SplitsOnFirstEquals(t *testing.T) {
	t.Setenv("USAGEBAR_SETUP_TEST_KV", "a=b=c")
	if got := envFromOS()["USAGEBAR_SETUP_TEST_KV"]; got != "a=b=c" {
		t.Fatalf("value = %q, want %q", got, "a=b=c")
	}
}
