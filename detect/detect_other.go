//go:build !darwin && !linux

package detect

import (
	"context"
	"fmt"

	"github.com/wdphoto/cardBot/fsutil"
)

// ListCards and ObserveSource report the same unsupported runtime policy as
// the detector; an empty result would wrongly imply a successful observation.
func ListCards(context.Context) ([]*Card, error) {
	return nil, fmt.Errorf("memory card detection not supported on this platform")
}

func ObserveSource(context.Context, *fsutil.Source) (*Card, error) {
	return nil, fmt.Errorf("memory card observation not supported on this platform")
}

// Detector monitors for memory card insertion/removal.
type Detector struct {
	events chan Event
}

// NewDetector creates a new card detector.
func NewDetector() *Detector {
	return &Detector{
		events: make(chan Event),
	}
}

// Start reports that detection is unavailable. This stub keeps other
// packages buildable; a successful cross-build isn't runtime support.
func (d *Detector) Start() error {
	return fmt.Errorf("memory card detection not supported on this platform")
}

// Stop halts card monitoring.
func (d *Detector) Stop() {}

// Events is inert on unsupported platforms.
func (d *Detector) Events() <-chan Event {
	return d.events
}

// Remove is a no-op on unsupported platforms.
func (d *Detector) Remove(path string) {}

// Eject is not supported on this platform.
func (d *Detector) Eject(_ context.Context, path string) error {
	return fmt.Errorf("eject not supported on this platform")
}
