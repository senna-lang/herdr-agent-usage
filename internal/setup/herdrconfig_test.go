/**
 * Tests for Herdr toast config inspect/append
 */
package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInspectToastConfig_Missing(t *testing.T) {
	status := InspectToastConfig("[theme]\nname = \"x\"\n")
	if status.Kind != "missing" {
		t.Fatalf("got %+v", status)
	}
}

func TestInspectToastConfig_Delivery(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "double quoted", raw: "[ui.toast]\ndelivery = \"herdr\"\n", want: "herdr"},
		{name: "single quoted with comment", raw: "[ui.toast]\ndelivery = 'system' # desktop notifications\n", want: "system"},
		{name: "recommended snippet", raw: ToastConfigSnippet(), want: "herdr"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status := InspectToastConfig(tt.raw)
			if status.Kind != "present" || status.Delivery == nil || *status.Delivery != tt.want {
				t.Fatalf("got %+v, want delivery=%q", status, tt.want)
			}
		})
	}
}

func TestAppendToastConfigIfMissing_Writes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("[theme]\nname = \"tokyo-night\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := AppendToastConfigIfMissing(path)
	if !r.Wrote {
		t.Fatalf("expected write: %+v", r)
	}
	text, _ := os.ReadFile(path)
	s := string(text)
	if !strings.Contains(s, "[theme]") || !strings.Contains(s, "[ui.toast]") || !strings.Contains(s, `delivery = "herdr"`) {
		t.Fatalf("got %s", s)
	}
}

func TestAppendToastConfigIfMissing_Preserves(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	original := "[ui.toast]\ndelivery = \"system\"\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	r := AppendToastConfigIfMissing(path)
	if r.Wrote {
		t.Fatal("should not write")
	}
	text, _ := os.ReadFile(path)
	if string(text) != original {
		t.Fatalf("mutated: %q", text)
	}
}

func TestToastConfigSnippet(t *testing.T) {
	s := ToastConfigSnippet()
	if !strings.Contains(s, "[ui.toast]") || !strings.Contains(s, "delivery") {
		t.Fatalf("%q", s)
	}
}

func TestResolveHerdrConfigPath_Precedence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got := ResolveHerdrConfigPath(map[string]string{
		"HERDR_CONFIG":      "/explicit.toml",
		"HERDR_CONFIG_PATH": "/herdr.toml",
		"XDG_CONFIG_HOME":   "/xdg",
	}); got != "/explicit.toml" {
		t.Fatalf("legacy override: got %q", got)
	}
	if got := ResolveHerdrConfigPath(map[string]string{
		"HERDR_CONFIG_PATH": "/herdr.toml",
		"XDG_CONFIG_HOME":   "/xdg",
	}); got != "/herdr.toml" {
		t.Fatalf("HERDR_CONFIG_PATH: got %q", got)
	}
	if got := ResolveHerdrConfigPath(map[string]string{"XDG_CONFIG_HOME": "/xdg"}); got != filepath.Join("/xdg", "herdr", "config.toml") {
		t.Fatalf("XDG: got %q", got)
	}
	if got := ResolveHerdrConfigPath(map[string]string{}); got != filepath.Join(home, ".config", "herdr", "config.toml") {
		t.Fatalf("home default: got %q", got)
	}
}

func TestResolveHerdrConfigPath_Windows(t *testing.T) {
	withBridgeOS(t, "windows")
	appdata := `C:\Users\me\AppData\Roaming`
	profile := `C:\Users\me`
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{
			name: "legacy HERDR_CONFIG outranks HERDR_CONFIG_PATH",
			env: map[string]string{
				"HERDR_CONFIG":      `D:\explicit.toml`,
				"HERDR_CONFIG_PATH": `D:\herdr.toml`,
				"XDG_CONFIG_HOME":   `D:\xdg`,
				"APPDATA":           appdata,
			},
			want: `D:\explicit.toml`,
		},
		{
			name: "HERDR_CONFIG_PATH outranks XDG and APPDATA",
			env: map[string]string{
				"HERDR_CONFIG_PATH": `D:\herdr.toml`,
				"XDG_CONFIG_HOME":   `D:\xdg`,
				"APPDATA":           appdata,
			},
			want: `D:\herdr.toml`,
		},
		{
			name: "XDG outranks APPDATA",
			env: map[string]string{
				"XDG_CONFIG_HOME": `D:\xdg`,
				"APPDATA":         appdata,
			},
			want: filepath.Join(`D:\xdg`, "herdr", "config.toml"),
		},
		{
			name: "empty XDG falls through to APPDATA",
			env: map[string]string{
				"XDG_CONFIG_HOME": "",
				"APPDATA":         appdata,
			},
			want: filepath.Join(appdata, "herdr", "config.toml"),
		},
		{
			name: "APPDATA default",
			env:  map[string]string{"APPDATA": appdata},
			want: filepath.Join(appdata, "herdr", "config.toml"),
		},
		{
			name: "USERPROFILE roaming fallback",
			env:  map[string]string{"USERPROFILE": profile},
			want: filepath.Join(profile, "AppData", "Roaming", "herdr", "config.toml"),
		},
		{
			name: "HOME config fallback",
			env:  map[string]string{"HOME": `D:\home`},
			want: filepath.Join(`D:\home`, ".config", "herdr", "config.toml"),
		},
		{
			name: "temp fallback",
			env:  map[string]string{},
			want: filepath.Join(os.TempDir(), "herdr", "config.toml"),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResolveHerdrConfigPath(tc.env); got != tc.want {
				t.Fatalf("ResolveHerdrConfigPath = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAppendToastConfigIfMissing_Separators(t *testing.T) {
	const marker = "# --- added by Agent Usage (usagebar) setup ---\n"
	snippet := ToastConfigSnippet()
	cases := []struct {
		name, raw, want string
	}{
		{"empty file", "", marker + snippet},
		{"no trailing newline", "[theme]\nname = \"x\"", "[theme]\nname = \"x\"\n\n" + marker + snippet},
		{"single trailing newline", "[theme]\nname = \"x\"\n", "[theme]\nname = \"x\"\n\n" + marker + snippet},
		{"blank line already", "[theme]\nname = \"x\"\n\n", "[theme]\nname = \"x\"\n\n" + marker + snippet},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte(tc.raw), 0o644); err != nil {
				t.Fatal(err)
			}
			if res := AppendToastConfigIfMissing(path); !res.Wrote {
				t.Fatalf("expected write, reason %q", res.Reason)
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAppendToastConfigIfMissing_ReportsExistingSection(t *testing.T) {
	cases := []struct {
		name, raw, reason string
	}{
		{"delivery set", "[ui.toast]\ndelivery = \"system\"\n", "toast already configured (delivery=system)"},
		{"section without delivery", "[ui.toast]\n", "toast section already present"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte(tc.raw), 0o644); err != nil {
				t.Fatal(err)
			}
			if res := AppendToastConfigIfMissing(path); res.Wrote || res.Reason != tc.reason {
				t.Fatalf("wrote=%v reason=%q, want reason %q", res.Wrote, res.Reason, tc.reason)
			}
		})
	}
}
