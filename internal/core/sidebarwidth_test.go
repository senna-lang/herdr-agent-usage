/**
 * Tests for ParseSidebarWidthFromToml / ResolveSidebarWidth / ResolveConfigSidebarWidth.
 */
package core

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestParseSidebarWidthFromToml_ReadsUI(t *testing.T) {
	toml := `
[theme]
name = "tokyo-night"

[ui]
agent_panel_sort = "spaces"
sidebar_width = 32
`
	got := ParseSidebarWidthFromToml(toml)
	if got == nil || *got != 32 {
		t.Fatalf("got %#v, want 32", got)
	}
}

func TestParseSidebarWidthFromToml_IgnoresComments(t *testing.T) {
	toml := `
[ui]
# sidebar_width = 32
agent_panel_sort = "spaces"
`
	if got := ParseSidebarWidthFromToml(toml); got != nil {
		t.Fatalf("got %#v, want nil", got)
	}
}

func TestParseSidebarWidthFromToml_IgnoresUIToast(t *testing.T) {
	toml := `
[ui]
agent_panel_sort = "spaces"

[ui.toast]
delay_seconds = 1
`
	if got := ParseSidebarWidthFromToml(toml); got != nil {
		t.Fatalf("got %#v, want nil", got)
	}
}

func TestParseSidebarWidthFromToml_RejectsZeroAndNegative(t *testing.T) {
	for _, value := range []string{"0", "-4"} {
		toml := "[ui]\nsidebar_width = " + value + "\n"
		if got := ParseSidebarWidthFromToml(toml); got != nil {
			t.Fatalf("sidebar_width = %s: got %#v, want nil", value, got)
		}
	}
}

func TestDefaultSidebarWidth(t *testing.T) {
	if DefaultSidebarWidth != 26 {
		t.Fatalf("DefaultSidebarWidth = %d, want 26", DefaultSidebarWidth)
	}
}

func TestResolveSidebarWidth_PrefersLive(t *testing.T) {
	live := 21
	if got := ResolveSidebarWidth(&live, 32); got != 21 {
		t.Fatalf("got %d, want 21", got)
	}
}

func TestResolveSidebarWidth_ZeroLiveFallsBackToConfig(t *testing.T) {
	live := 0
	if got := ResolveSidebarWidth(&live, 40); got != 40 {
		t.Fatalf("got %d, want config width 40 when live width is zero", got)
	}
	if got := ResolveSidebarWidth(&live, 0); got != DefaultSidebarWidth {
		t.Fatalf("got %d, want default %d when live width is zero and config unset", got, DefaultSidebarWidth)
	}
}

func TestResolveSidebarWidth_FallsBackToConfigThenDefault(t *testing.T) {
	if got := ResolveSidebarWidth(nil, 0); got <= 0 {
		t.Fatalf("got %d, want > 0", got)
	}
	if got := ResolveSidebarWidth(nil, 0); got != DefaultSidebarWidth {
		t.Fatalf("got %d, want default %d", got, DefaultSidebarWidth)
	}
	if got := ResolveSidebarWidth(nil, 40); got != 40 {
		t.Fatalf("got %d, want 40", got)
	}
}

func writeHerdrConfig(t *testing.T, path string, width int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	content := fmt.Sprintf("[ui]\nsidebar_width = %d\n", width)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestResolveConfigSidebarWidth_ConfigDiscoveryPriority(t *testing.T) {
	cases := []struct {
		name       string
		herdrPath  string // relative to the case base dir; "" means empty
		unsetHerdr bool   // HERDR_CONFIG_PATH removed from the environment
		xdgConfig  string // relative to the case base dir; "" means empty
		want       int
	}{
		{
			name:      "explicit HERDR_CONFIG_PATH wins over XDG and HOME",
			herdrPath: "explicit.toml",
			xdgConfig: "xdg",
			want:      31,
		},
		{
			name:       "unset override uses XDG_CONFIG_HOME over HOME",
			unsetHerdr: true,
			xdgConfig:  "xdg",
			want:       33,
		},
		{
			name:      "empty override and empty XDG fall back to HOME",
			herdrPath: "",
			xdgConfig: "",
			want:      35,
		},
		{
			name:      "absent explicit path falls back to default without other env paths",
			herdrPath: "missing.toml",
			xdgConfig: "xdg",
			want:      DefaultSidebarWidth,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			writeHerdrConfig(t, filepath.Join(base, "explicit.toml"), 31)
			writeHerdrConfig(t, filepath.Join(base, "xdg", "herdr", "config.toml"), 33)
			writeHerdrConfig(t, filepath.Join(base, "home", ".config", "herdr", "config.toml"), 35)

			resolve := func(rel string) string {
				if rel == "" {
					return ""
				}
				return filepath.Join(base, rel)
			}

			t.Setenv("HOME", filepath.Join(base, "home"))
			t.Setenv("HERDR_CONFIG_PATH", resolve(tc.herdrPath))
			if tc.unsetHerdr {
				if err := os.Unsetenv("HERDR_CONFIG_PATH"); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("XDG_CONFIG_HOME", resolve(tc.xdgConfig))

			if got := ResolveConfigSidebarWidth(); got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}
}
