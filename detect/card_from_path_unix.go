//go:build darwin || linux

package detect

import "path/filepath"

// CardFromPath builds a Card from a mount path using filesystem stats and
// hardware enrichment, or returns nil if the directory can't be inspected.
// Unlike automatic detection, it leaves the missing-DCIM check to the app.
func CardFromPath(path string) *Card {
	path = filepath.Clean(path)
	if path == "" {
		return nil
	}
	return buildCard(path, filepath.Base(path))
}
