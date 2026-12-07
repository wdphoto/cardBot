//go:build darwin && (!cgo || !cardbot_native)

package detect

import (
	"context"
	"fmt"
	"path/filepath"
)

// Eject unmounts the volume at the given path using macOS diskutil.
func (d *Detector) Eject(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, ejectTimeout)
	defer cancel()
	if err := runDeviceCommand(ctx, "diskutil", "eject", path); err != nil {
		return fmt.Errorf("failed to eject %s: %w", path, err)
	}
	return nil
}

// scanVolumes compares the mount paths that have a DCIM directory now with
// those from the previous poll. This is the default macOS detector even
// with cgo enabled; only a cgo build tagged cardbot_native uses callbacks.
func (d *Detector) scanVolumes() {
	paths, _ := scanMountCards(context.Background(), darwinMountBase, false)
	if paths == nil {
		return // preserve the existing failed-base-observation policy
	}
	currentCards := make(map[string]bool)
	for _, path := range paths {
		currentCards[path] = true
		d.processCard(path, filepath.Base(path))
	}
	d.stream.removeMissing(currentCards)
}
