/**
 * Path helpers for values that cross a host boundary (config files,
 * host-reported session paths): they arrive in the host's form, which may
 * not match this process's OS.
 */
package fsutil

import (
	"path"
	"path/filepath"
	"strings"
)

// IsAbsHostForm reports whether path is absolute in either host form: a
// volume-qualified Windows path (C:\...) or a rooted Unix path (/...). Use
// for values a host or config supplied; for this process's own paths,
// filepath.IsAbs is the right test.
func IsAbsHostForm(path string) bool {
	return filepath.IsAbs(path) || strings.HasPrefix(path, "/")
}

// CleanHostForm normalizes a host-supplied path without flipping its form:
// a leading / (Unix form) is cleaned with Unix semantics so separators and
// dot segments collapse without turning into backslashes on Windows; any
// other form is cleaned with native semantics. home replaces a ~ or ~/
// prefix before cleaning, with the same form-preservation rule.
func CleanHostForm(p, home string) string {
	if p == "" {
		return ""
	}
	if home != "" && (p == "~" || strings.HasPrefix(p, "~/")) {
		p = home + strings.TrimPrefix(p, "~")
	}
	if strings.HasPrefix(p, "/") {
		return path.Clean(p)
	}
	return filepath.Clean(p)
}

// JoinHostForm joins elems preserving the leading element's form: a Unix
// root stays Unix (path.Join), anything else uses native filepath.Join.
// Use when the first element is a host-supplied path the result is compared
// against or reported back in the same form.
func JoinHostForm(elems ...string) string {
	if len(elems) == 0 {
		return ""
	}
	if strings.HasPrefix(elems[0], "/") {
		return path.Join(elems...)
	}
	return filepath.Join(elems...)
}
