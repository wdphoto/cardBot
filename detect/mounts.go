//go:build darwin || linux

package detect

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/wdphoto/cardBot/fsutil"
)

const darwinMountBase = "/Volumes"

func linuxMountBases() []string { return []string{"/run/media", "/media", "/mnt"} }

// scanMountCards performs the same DCIM candidate discovery as the watcher.
// A nil result means the base could not be enumerated. With an enumerated
// base, retain observed candidates even if an individual entry failed:
// legacy polling consumes that partial observation, finite listing refuses it.
func scanMountCards(ctx context.Context, base string, nested bool) ([]string, error) {
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0)
	var problems []error
	probe := func(path string) bool {
		found, err := probeMemoryCard(path)
		if err != nil {
			problems = append(problems, fmt.Errorf("checking %s: %w", path, err))
		}
		if found {
			paths = append(paths, path)
		}
		return found
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return paths, err
		}
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(base, entry.Name())
		if probe(path) || !nested {
			continue
		}
		// Linux also supports /media/$USER/CARD, one level below the base.
		subEntries, err := os.ReadDir(path)
		if err != nil {
			problems = append(problems, fmt.Errorf("reading %s: %w", path, err))
			continue
		}
		for _, child := range subEntries {
			if err := ctx.Err(); err != nil {
				return paths, err
			}
			if child.IsDir() {
				probe(filepath.Join(path, child.Name()))
			}
		}
	}
	return paths, errors.Join(problems...)
}

// ListCards makes one filesystem-only observation, without running or
// waiting on a detector or invoking hardware enrichment processes.
func ListCards(ctx context.Context) ([]*Card, error) {
	if runtime.GOOS == "darwin" {
		return listCardsAt(ctx, []string{darwinMountBase}, false)
	}
	return listCardsAt(ctx, linuxMountBases(), true)
}

func listCardsAt(ctx context.Context, bases []string, nested bool) ([]*Card, error) {
	var paths []string
	for _, base := range bases {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		found, err := scanMountCards(ctx, base, nested)
		if found == nil && os.IsNotExist(err) {
			continue // absent standard mount bases are normal
		}
		if err != nil {
			return nil, fmt.Errorf("enumerating cards at %s: %w", base, err)
		}
		paths = append(paths, found...)
	}
	slices.Sort(paths)
	paths = slices.Compact(paths)
	cards := make([]*Card, 0, len(paths))
	for _, path := range paths {
		source, err := fsutil.IdentifySource(path)
		if err != nil {
			return nil, fmt.Errorf("acquiring listed card: %w", err)
		}
		card, err := ObserveSource(ctx, source)
		if err != nil {
			return nil, err
		}
		cards = append(cards, card)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return cards, nil
}
