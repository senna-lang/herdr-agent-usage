package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeTailFixture(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fixture.jsonl")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	return path
}

func TestReadLastNLines(t *testing.T) {
	const content = "alpha\nbeta\ngamma\n"

	tests := []struct {
		name     string
		content  string
		maxBytes int
		want     []string
	}{
		{
			// Budget 8 starts inside "beta", so the first returned line is a clipped fragment.
			name:     "clipped budget cuts into first returned line",
			content:  content,
			maxBytes: 8,
			want:     []string{"a", "gamma", ""},
		},
		{
			name:     "budget larger than file preserves blank lines and trailing empty entry",
			content:  "one\n\ntwo\n",
			maxBytes: 1000,
			want:     []string{"one", "", "two", ""},
		},
		{
			name:     "empty file yields no lines",
			content:  "",
			maxBytes: 1000,
			want:     nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeTailFixture(t, tt.content)
			got, err := ReadLastNLines(path, tt.maxBytes)
			if err != nil {
				t.Fatalf("ReadLastNLines error: %v", err)
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("ReadLastNLines = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestReadLastNLinesErrors(t *testing.T) {
	t.Run("missing path matches os.ErrNotExist", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "missing.jsonl")
		_, err := ReadLastNLines(path, 1000)
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("ReadLastNLines error = %v, want os.ErrNotExist", err)
		}
	})

	t.Run("nonempty directory returns a read error", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "child"), []byte("x"), 0o600); err != nil {
			t.Fatalf("write child: %v", err)
		}
		lines, err := ReadLastNLines(dir, 1000)
		if err == nil {
			t.Fatalf("ReadLastNLines(dir) = %q, nil error; want non-nil error", lines)
		}
	})
}

func TestReadFirstLine(t *testing.T) {
	const longLineLen = 70 * 1024
	longLine := strings.Repeat("a", longLineLen)

	tests := []struct {
		name     string
		content  string
		maxBytes int
		want     string
	}{
		{
			name:     "early newline followed by other data",
			content:  "first\nsecond\nthird\n",
			maxBytes: 1024,
			want:     "first",
		},
		{
			name:     "newline at byte zero returns empty line",
			content:  "\nabc\n",
			maxBytes: 1024,
			want:     "",
		},
		{
			name:     "budget ending mid-line returns only its prefix",
			content:  "abcdefgh\nrest",
			maxBytes: 4,
			want:     "abcd",
		},
		{
			name:     "newline after line longer than one buffer",
			content:  longLine + "\nnext\n",
			maxBytes: 128 * 1024,
			want:     longLine,
		},
		{
			name:     "budget ending in the second read stops before the newline",
			content:  longLine + "\nnext\n",
			maxBytes: 66 * 1024,
			want:     longLine[:66*1024],
		},
		{
			name:     "final line without newline trims spaces tabs and carriage returns",
			content:  " \t\r value \t\r ",
			maxBytes: 1024,
			want:     "value",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeTailFixture(t, tt.content)
			got, err := ReadFirstLine(path, tt.maxBytes)
			if err != nil {
				t.Fatalf("ReadFirstLine error: %v", err)
			}
			if len(got) != len(tt.want) || got != tt.want {
				t.Fatalf("ReadFirstLine length = %d, want %d; preview %q", len(got), len(tt.want), preview(got))
			}
		})
	}
}

func TestReadFirstLineErrors(t *testing.T) {
	t.Run("whitespace-only input matches os.ErrNotExist", func(t *testing.T) {
		path := writeTailFixture(t, " \t\r ")
		got, err := ReadFirstLine(path, 1024)
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("ReadFirstLine = %q, error %v; want os.ErrNotExist", got, err)
		}
	})

	t.Run("missing path matches os.ErrNotExist", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "missing.jsonl")
		got, err := ReadFirstLine(path, 1024)
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("ReadFirstLine = %q, error %v; want os.ErrNotExist", got, err)
		}
	})
}

// preview returns a bounded prefix of s for failure messages.
func preview(s string) string {
	const limit = 40
	if len(s) > limit {
		return s[:limit] + "..."
	}
	return s
}
