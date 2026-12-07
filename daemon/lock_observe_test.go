//go:build darwin || linux

package daemon

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLockObservationDoesNotCreateOrReplaceSingleton(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cardbot.pid.lock")
	if held, err := LockHeld(path); err != nil || held {
		t.Fatalf("absent: %v %v", held, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("observation created lock: %v", err)
	}
	lock, err := acquireProcessLock(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	original, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if held, err := LockHeld(path); err != nil || !held {
		t.Fatalf("held: %v %v", held, err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if held, err := LockHeld(path); err != nil || held {
		t.Fatalf("idle: %v %v", held, err)
	}
	now, err := os.Stat(path)
	if err != nil || !os.SameFile(original, now) {
		t.Fatalf("lock replaced: %v", err)
	}
}
