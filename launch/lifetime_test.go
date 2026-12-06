package launch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// This subprocess is a fixture, not launchctl, a terminal, or a device helper.
func TestBlockedCommandFixture(t *testing.T) {
	args := os.Args
	if len(args) < 3 || args[len(args)-2] != "cardbot-block-fixture" {
		return
	}
	marker := args[len(args)-1]
	if err := os.WriteFile(marker, []byte("started"), 0600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Second)
}

func TestCommandOutputCancelsBlockedHelper(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "started")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := runCommandOutput(ctx, exe, "-test.run=^TestBlockedCommandFixture$", "--", "cardbot-block-fixture", marker)
		done <- err
	}()
	deadline := time.After(2 * time.Second)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("fixture exited before cancellation: %v", err)
		case <-deadline:
			t.Fatal("fixture did not start")
		case <-ticker.C:
		}
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("helper error=%v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled helper did not exit")
	}
}

func TestFailedOpenCleansOwnCommandScript(t *testing.T) {
	var path string
	err := openWith(Options{TerminalApp: "Default", CardBotBinary: "/fixture/cardbot", MountPath: "/fixture/card"},
		func(name string, args ...string) error {
			if name != "open" || len(args) != 1 {
				t.Fatalf("unexpected call: %s %v", name, args)
			}
			path = args[0]
			t.Cleanup(func() { _ = os.Remove(path) })
			return context.Canceled
		})
	if !errors.Is(err, context.Canceled) || path == "" {
		t.Fatalf("launch err=%v path=%q", err, path)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("failed launch left temporary script: %v", err)
	}
}
