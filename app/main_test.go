package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wdphoto/cardBot/config"
)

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
