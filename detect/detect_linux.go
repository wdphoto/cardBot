//go:build linux

package detect

import (
	"context"
	"fmt"
	"os"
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

// getMountPoints returns the standard Linux mount base directories for removable media.
// Modern distros (Fedora, Ubuntu 20+) use /run/media/$USER/CARDNAME (nested).
// Older distros use /media/CARDNAME or /media/$USER/CARDNAME (flat or nested).
// Manual mounts often appear under /mnt/CARDNAME (flat).
func getMountPoints() []string {
	return []string{
		"/run/media", // systemd / modern GNOME, KDE
		"/media",     // traditional / older distros
		"/mnt",       // manual mounts
	}
}

// scanVolumes looks for DCIM directories, not device identifiers. sysfs
// and /proc/mounts enter later in hardware_linux.go to describe a found card.
func (d *Detector) scanVolumes() {
	mountPoints := getMountPoints()
	currentCards := make(map[string]bool)

	for _, mountBase := range mountPoints {
		entries, err := os.ReadDir(mountBase)
		if err != nil {
			continue
		}

		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			path := filepath.Join(mountBase, entry.Name())

			// Check if this entry is a card directly (flat mount: /media/CARD, /mnt/CARD).
			if isMemoryCard(path) {
				currentCards[path] = true
				d.processCard(path, entry.Name())
				continue
			}

			// Otherwise treat it as a user namespace and scan one level deeper
			// (nested mount: /run/media/user/CARD, /media/user/CARD).
			subEntries, err := os.ReadDir(path)
			if err != nil {
				continue
			}
			for _, subEntry := range subEntries {
				if !subEntry.IsDir() {
					continue
				}
				subPath := filepath.Join(path, subEntry.Name())
				if isMemoryCard(subPath) {
					currentCards[subPath] = true
					d.processCard(subPath, subEntry.Name())
				}
			}
		}
	}

	d.stream.removeMissing(currentCards)
}
