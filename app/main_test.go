package app

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/briandowns/spinner"
	"github.com/wdphoto/cardBot/config"
)

type failedStartDetector struct{ *fakeDetector }

func (d failedStartDetector) Start() error { return errors.New("fixture start failed") }

func TestDetectorStartFailureClearsScanner(t *testing.T) {
	a := New(Config{Cfg: config.Defaults(), newDetector: func() cardDetector { return failedStartDetector{newFakeDetector()} }})
	// A placeholder for the boot scanner. It never writes to a real terminal.
	a.spinner = spinner.New(spinner.CharSets[9], time.Second, spinner.WithWriter(io.Discard))
	if err := a.Run(context.Background()); err == nil || a.spinner != nil {
		t.Fatalf("start failure: err=%v scanner retained=%v", err, a.spinner != nil)
	}
}

// Event-loop tests supply input events directly, without reading process
// stdin. Only tests that exercise the actual reader provide an Input.
func TestSessionEOFStopsWatcher(t *testing.T) {
	fd := newFakeDetector()
	a := New(Config{
		Cfg:         config.Defaults(),
		Input:       strings.NewReader(""),
		newDetector: func() cardDetector { return fd },
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("EOF left an unattended watcher running")
	}
	if a.phase != phaseShuttingDown {
		t.Fatalf("phase=%v, want shutting down", a.phase)
	}
}
