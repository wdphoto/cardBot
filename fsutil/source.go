package fsutil

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrSourceChanged means the mount path no longer identifies the card acquired
// for this operation. It is distinct from a write error on the correct card.
var ErrSourceChanged = errors.New("source card changed or is unavailable")

// ErrInvalidSource distinguishes an existing non-directory from a missing path.
var ErrInvalidSource = errors.New("invalid source card")

// Source identifies a card between phases without holding a mount open while
// the app waits for input. Each I/O phase opens and closes its own pinned root.
type Source struct {
	path string
	info os.FileInfo
}

// IdentifySource remembers which directory the mount path names now. It
// does not take a snapshot of the files in DCIM or keep the card mounted.
func IdentifySource(path string) (*Source, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%w: source is not a directory: %s", ErrInvalidSource, path)
	}
	return &Source{path: path, info: info}, nil
}

func (s *Source) Path() string { return s.path }

// Check detects a removal/replacement. A check followed by pathname I/O is
// not a pin; use Open for the actual reads, writes and rename.
func (s *Source) Check() error {
	info, err := os.Stat(s.path)
	if err != nil {
		return fmt.Errorf("%w: %s: %w", ErrSourceChanged, s.path, err)
	}
	if !os.SameFile(s.info, info) {
		return fmt.Errorf("%w: %s", ErrSourceChanged, s.path)
	}
	return nil
}

// Open checks the identity of the opened directory, not just the pathname
// before opening it. The caller owns the returned root for this I/O phase.
func (s *Source) Open() (*os.Root, error) {
	root, err := os.OpenRoot(s.path)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSourceChanged, err)
	}
	info, err := root.Stat(".")
	if err != nil || !os.SameFile(s.info, info) {
		root.Close()
		return nil, fmt.Errorf("%w: %s", ErrSourceChanged, s.path)
	}
	return root, nil
}
