package config

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDaemonPatchRefusesDuplicateSectionKeys(t *testing.T) {
	for _, original := range []string{`{"daemon":{"debug":false,"DEBUG":true}}`, `{"daemon":{"debug":false,"future":1,"future":2}}`} {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(original), 0600); err != nil {
			t.Fatal(err)
		}
		o, err := Observe(path)
		if err != nil {
			t.Fatal(err)
		}
		enabled := true
		if err := o.SaveDaemon(context.Background(), DaemonPatch{Debug: &enabled}); !errors.Is(err, ErrConfigConflict) {
			t.Fatalf("duplicate keys accepted: %v", err)
		}
		after, err := os.ReadFile(path)
		if err != nil || string(after) != original {
			t.Fatalf("modified ambiguous config: %s %v", after, err)
		}
	}
}

func TestDaemonPatchPreservesUnknownAndRefusesChangedConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	original := []byte(`{"daemon":{"debug":false,"unknown":"future"},"future":{"value":3},"destination":{"path":"/fixture"}}`)
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	observed, err := Observe(path)
	if err != nil {
		t.Fatal(err)
	}
	enabled := true
	if err := observed.SaveDaemon(context.Background(), DaemonPatch{Debug: &enabled}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Daemon struct {
			Debug   bool
			Unknown string
		}
		Future      struct{ Value int }
		Destination struct{ Path string }
	}
	if err := json.Unmarshal(data, &parsed); err != nil || !parsed.Daemon.Debug || parsed.Daemon.Unknown != "future" || parsed.Future.Value != 3 || parsed.Destination.Path != "/fixture" {
		t.Fatalf("lost config: %s (%v)", data, err)
	}
	if err := observed.SaveDaemon(context.Background(), DaemonPatch{Debug: &enabled}); !errors.Is(err, ErrConfigConflict) {
		t.Fatalf("stale observation accepted: %v", err)
	}
	next, err := Observe(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := next.SaveDaemon(ctx, DaemonPatch{Debug: &enabled}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
