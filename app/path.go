package app

import (
	"path/filepath"
	"strings"
)

func normalizeCardPath(path string) string {
	if path == "" || strings.TrimSpace(path) == "" {
		return ""
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	return abs
}

// sameCardPath matches an event (usually an absolute mount path) to a
// queue entry or command-line target. A path can be reused by another card;
// fsutil.Source, not this string comparison, establishes identity for I/O.
func sameCardPath(a, b string) bool {
	a = normalizeCardPath(a)
	b = normalizeCardPath(b)
	if a == "" || b == "" {
		return false
	}
	return a == b
}
