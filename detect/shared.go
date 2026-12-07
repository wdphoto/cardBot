//go:build darwin || linux

package detect

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/wdphoto/cardBot/fsutil"
)

// buildCard constructs a Card from a mount path and volume name.
// Returns nil if filesystem stats cannot be read.
// A quick lookup supplies the disk ID at arrival when available; details follow
// in the background for the info display. Neither the ID nor the brand hint
// is how later reads verify the card: they use card.Source.
func buildCard(path, name string) *Card {
	return buildCardWithHardware(path, name, QuickHardwareInfo, GetHardwareInfo)
}

// Pass lookups per call so tests cannot replace a function used by another
// card's background enrichment.
func buildCardWithHardware(path, name string, quick func(string) *HardwareInfo, full func(string) (*HardwareInfo, error)) *Card {
	source, err := fsutil.IdentifySource(path)
	if err != nil {
		return nil
	}
	card, err := describeCard(source, name)
	if err != nil {
		return nil
	}
	// Preserve the legacy caller's path spelling for events and handoffs.
	card.Path = path

	// Pre-populate device ID synchronously (single diskutil/sysfs call)
	// so it's available immediately for the detection message.
	card.SetHW(quick(path))

	// Full hardware enrichment in background (includes system_profiler etc.).
	go func() {
		if hw, err := full(path); err == nil {
			card.SetHW(hw)
		}
	}()

	return card
}

// describeCard is the filesystem-only observation shared with finite queries.
// Hardware enrichment is deliberately owned by the watcher path above.
func describeCard(source *fsutil.Source, name string) (*Card, error) {
	path := source.Path()
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		if changed := source.Check(); changed != nil {
			return nil, changed
		}
		return nil, fmt.Errorf("reading card storage: %w", err)
	}
	total := int64(stat.Blocks) * int64(stat.Bsize)
	free := int64(stat.Bavail) * int64(stat.Bsize)
	card := &Card{Source: source, Path: path, Name: name, TotalBytes: total, UsedBytes: total - free, Brand: detectBrand(path)}
	if err := source.Check(); err != nil {
		return nil, err
	}
	return card, nil
}

// ObserveSource provides a bounded caller-owned observation of the acquired
// card. Validate DCIM through the pinned root, without starting a detector.
func ObserveSource(ctx context.Context, source *fsutil.Source) (*Card, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, err := source.Open()
	if err != nil {
		return nil, err
	}
	info, err := root.Lstat("DCIM")
	root.Close()
	if os.IsNotExist(err) {
		return nil, fmt.Errorf("%w: no DCIM directory at %s", fsutil.ErrInvalidSource, source.Path())
	}
	if err != nil {
		return nil, fmt.Errorf("inspecting DCIM: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%w: DCIM is not a directory at %s", fsutil.ErrInvalidSource, source.Path())
	}
	card, err := describeCard(source, filepath.Base(source.Path()))
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return card, nil
}

// detectBrand identifies camera brand from DCIM subfolder naming patterns.
// Supports Nikon, Canon, Sony, Fujifilm, Panasonic, and Olympus.
// This is a display hint, not a test for whether a card can be ingested.
func detectBrand(path string) string {
	dcim := filepath.Join(path, "DCIM")
	entries, err := os.ReadDir(dcim)
	if err != nil {
		return "Unknown"
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := strings.ToUpper(entry.Name())

		// Nikon: 100NIKON, 100NCZ_9 (Z9), 100NCZ_8 (Z8), 100NZ_6 (Z6), 100ND850 (D850)
		// "ND" requires a digit suffix to avoid false positives (e.g. STANDARD, ANDROID).
		// Confidence: High for NIKON, Medium for NCZ_/NZ_/ND prefix patterns.
		if strings.Contains(name, "NIKON") ||
			strings.Contains(name, "NCZ") ||
			strings.Contains(name, "NZ_") ||
			containsNDModel(name) {
			return "Nikon"
		}

		// Canon: 100CANON, 100EOS5D, 100EOSR5
		// Confidence: High for CANON, Medium for EOS patterns.
		if strings.Contains(name, "CANON") ||
			strings.Contains(name, "EOS") {
			return "Canon"
		}

		// Sony: 100MSDCF (consistent across Alpha series), 101SONY
		// Confidence: High.
		if strings.Contains(name, "MSDCF") ||
			strings.Contains(name, "SONY") {
			return "Sony"
		}

		// Fujifilm: 100_FUJI, 101_FUJI
		// Confidence: High.
		if strings.Contains(name, "FUJI") {
			return "Fujifilm"
		}

		// Panasonic: 100_PANA (inferred, needs verification)
		// Confidence: Low.
		if strings.Contains(name, "PANA") ||
			strings.Contains(name, "LUMIX") {
			return "Panasonic"
		}

		// Olympus: 100OLYMP
		// Confidence: Medium — older Olympus confirmed, OM System uncertain.
		if strings.Contains(name, "OLYMP") {
			return "Olympus"
		}
	}

	return "Unknown"
}

// containsNDModel reports whether s contains an "ND" followed immediately by a digit,
// matching Nikon D-series folder names like 100ND850 or 100ND750 while rejecting
// common false positives like STANDARD or ANDROID.
func containsNDModel(s string) bool {
	for i := 0; i+2 < len(s); i++ {
		if s[i] == 'N' && s[i+1] == 'D' && s[i+2] >= '0' && s[i+2] <= '9' {
			return true
		}
	}
	return false
}

// probeMemoryCard reports whether a candidate contains a DCIM directory.
func probeMemoryCard(path string) (bool, error) {
	info, err := os.Stat(filepath.Join(path, "DCIM"))
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return info.IsDir(), nil
}
