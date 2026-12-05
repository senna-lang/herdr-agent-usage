package main

import (
	"os"
	"slices"
	"testing"
)

func TestApplyConfigDirFlag(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		want    []string
		wantDir string
	}{
		{"separate value", []string{"--config-dir", "/cfg", "collect", "--all"}, []string{"collect", "--all"}, "/cfg"},
		{"equals form", []string{"--config-dir=C:/cfg dir", "notify", "--json"}, []string{"notify", "--json"}, "C:/cfg dir"},
		{"no flag", []string{"collect", "--config-dir", "/x"}, []string{"collect", "--config-dir", "/x"}, "unchanged"},
		{"no args", nil, nil, "unchanged"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HERDR_PLUGIN_CONFIG_DIR", "unchanged")
			got, err := applyConfigDirFlag(tc.args)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("args = %q, want %q", got, tc.want)
			}
			if dir := os.Getenv("HERDR_PLUGIN_CONFIG_DIR"); dir != tc.wantDir {
				t.Fatalf("HERDR_PLUGIN_CONFIG_DIR = %q, want %q", dir, tc.wantDir)
			}
		})
	}
}

func TestApplyConfigDirFlagRejectsMissingDirectory(t *testing.T) {
	for _, args := range [][]string{{"--config-dir"}, {"--config-dir", ""}, {"--config-dir="}} {
		t.Setenv("HERDR_PLUGIN_CONFIG_DIR", "unchanged")
		if _, err := applyConfigDirFlag(args); err == nil {
			t.Fatalf("applyConfigDirFlag(%q) accepted a missing directory", args)
		}
		if dir := os.Getenv("HERDR_PLUGIN_CONFIG_DIR"); dir != "unchanged" {
			t.Fatalf("applyConfigDirFlag(%q) changed the environment to %q", args, dir)
		}
	}
}
