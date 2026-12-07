//go:build darwin || linux

package detect

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/wdphoto/cardBot/fsutil"
)

func TestListCardsOneObservation(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	flat := filepath.Join(base, "A Card ")
	nested := filepath.Join(base, "user", "B Card")
	for _, p := range []string{flat, nested} {
		if err := os.MkdirAll(filepath.Join(p, "DCIM", "100NIKON"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(base, "not-card"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		nested bool
		count  int
	}{{false, 1}, {true, 2}} {
		cards, err := listCardsAt(context.Background(), []string{base, base, filepath.Join(base, "missing")}, tc.nested)
		if err != nil || len(cards) != tc.count {
			t.Fatalf("nested=%t: cards=%v err=%v", tc.nested, cards, err)
		}
		for i, c := range cards {
			want := flat
			if i == 1 {
				want = nested
			}
			if c.Path != want || c.Source == nil || c.Brand != "Nikon" || c.HW() != nil || c.TotalBytes <= 0 {
				t.Fatalf("card=%+v", c)
			}
		}
	}
	cards, err := listCardsAt(context.Background(), []string{filepath.Join(base, "missing")}, true)
	if err != nil || cards == nil || len(cards) != 0 {
		t.Fatalf("empty list=%v err=%v", cards, err)
	}
}

func TestListCardsRejectsIncompleteInventory(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	file := filepath.Join(base, "not-directory")
	if err := os.WriteFile(file, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if cards, err := listCardsAt(context.Background(), []string{base, file}, false); err == nil || cards != nil {
		t.Fatalf("incomplete inventory: cards=%v err=%v", cards, err)
	}
	blocked := filepath.Join(base, "blocked")
	if err := os.Mkdir(blocked, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(blocked, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(blocked, 0700) })
	if _, err := os.ReadDir(blocked); !os.IsPermission(err) {
		t.Skip("permission restriction not enforced for this user")
	}
	if cards, err := listCardsAt(context.Background(), []string{base}, true); !errors.Is(err, os.ErrPermission) || cards != nil {
		t.Fatalf("permission failure: cards=%v err=%v", cards, err)
	}
}

func TestObserveSourceRejectsReplacementAndInvalidDCIM(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "card")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	source, err := fsutil.IdentifySource(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ObserveSource(context.Background(), source); !errors.Is(err, fsutil.ErrInvalidSource) {
		t.Fatalf("missing DCIM=%v", err)
	}
	if err := os.Mkdir(filepath.Join(path, "DCIM"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(path, "DCIM"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := ObserveSource(context.Background(), source); !errors.Is(err, fsutil.ErrSourceChanged) {
		t.Fatalf("replaced source=%v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := listCardsAt(ctx, []string{filepath.Dir(path)}, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled list=%v", err)
	}
}
