//go:build linux

package detect

import (
	"context"
	"fmt"
	"path/filepath"
)

// Eject unmounts the volume at the given path.
// Tries udisksctl first, then umount if the first command fails.
func (d *Detector) Eject(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, ejectTimeout)
	defer cancel()
	if err := runDeviceCommand(ctx, "udisksctl", "unmount", "--mount-point", path); err == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// Fall back only if the operation still has time and has not been cancelled.
	if err := runDeviceCommand(ctx, "umount", path); err != nil {
		return fmt.Errorf("failed to unmount %s: %w", path, err)
	}
	return nil
}

// scanVolumes looks for DCIM directories, not device identifiers. sysfs
// and /proc/mounts enter later in hardware_linux.go to describe a found card.
func (d *Detector) scanVolumes() {
	currentCards := make(map[string]bool)
	for _, base := range linuxMountBases() {
		// Preserve the watcher's partial-poll policy; a finite list uses
		// the same discovery but reports incomplete observations as errors.
		paths, _ := scanMountCards(context.Background(), base, true)
		for _, path := range paths {
			currentCards[path] = true
			d.processCard(path, filepath.Base(path))
		}
	}
	d.stream.removeMissing(currentCards)
}
