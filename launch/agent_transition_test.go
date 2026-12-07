package launch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallPreflightRejectsNonregularPlist(t *testing.T) {
	home := t.TempDir()
	p := plistPath(home)
	if err := os.MkdirAll(p, 0700); err != nil {
		t.Fatal(err)
	}
	_, err := installWith("/fixture/cardbot", home, 501, func(string, ...string) ([]byte, error) {
		t.Fatal("launchctl invoked before plist preflight")
		return nil, nil
	})
	if err == nil {
		t.Fatal("expected nonregular target rejection")
	}
}

func TestInstallCancellationAfterUnloadKeepsOriginal(t *testing.T) {
	home := t.TempDir()
	path := plistPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	before := []byte(renderPlist("/old/cardbot"))
	if err := os.WriteFile(path, before, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got, err := installWithContext(ctx, "/new/cardbot", home, 501, func(_ string, args ...string) ([]byte, error) {
		if args[0] != "bootout" {
			t.Fatal("continued after cancellation")
		}
		cancel()
		return nil, nil
	})
	if got != path || !errors.Is(err, context.Canceled) {
		t.Fatalf("partial result %s %v", got, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(before) {
		t.Fatalf("original lost: %s %v", after, err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 2 {
		t.Fatalf("recovery files: %v %v", entries, err)
	}
}

func TestInstallFailurePreservesPreviousPlist(t *testing.T) {
	for _, stage := range []string{"bootstrap", "kickstart"} {
		t.Run(stage, func(t *testing.T) {
			home := t.TempDir()
			p := plistPath(home)
			if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
				t.Fatal(err)
			}
			previous := renderPlist("/old/cardbot")
			if err := os.WriteFile(p, []byte(previous), 0600); err != nil {
				t.Fatal(err)
			}
			_, err := installWith("/new/cardbot", home, 501, func(_ string, args ...string) ([]byte, error) {
				if args[0] == "bootout" {
					data, err := os.ReadFile(p)
					if err != nil || string(data) != previous {
						t.Fatal("old plist changed before unload")
					}
				}
				if args[0] == stage {
					return nil, errors.New("fixture stage failure")
				}
				return nil, nil
			})
			if err == nil || !strings.Contains(err.Error(), stage) {
				t.Fatalf("failure: %v", err)
			}
			files, readErr := os.ReadDir(filepath.Dir(p))
			if readErr != nil {
				t.Fatal(readErr)
			}
			found := false
			for _, f := range files {
				if f.Name() == filepath.Base(p) {
					continue
				}
				backup := filepath.Join(filepath.Dir(p), f.Name())
				data, readErr := os.ReadFile(backup)
				if readErr == nil && string(data) == previous && strings.Contains(err.Error(), backup) {
					found = true
				}
			}
			if !found {
				t.Fatalf("no recovery copy: %v", files)
			}
		})
	}
}
