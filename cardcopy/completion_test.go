package cardcopy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/wdphoto/cardBot/dotfile"
	"github.com/wdphoto/cardBot/fsutil"
)

func TestCompleteAccountedWork(t *testing.T) {
	source, err := fsutil.IdentifySource(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		r         Result
		writeErr  error
		state     string
		empty     bool
		wantCalls int
	}{
		{name: "empty", state: "not_written", empty: true},
		{name: "size skips", r: Result{FilesSkipped: 2, BytesSkipped: 8, VerifyMethod: "size"}, state: "written", wantCalls: 1},
		{name: "full mixed", r: Result{FilesSkipped: 2, FilesCopied: 1, BytesSkipped: 8, BytesCopied: 3, VerifyMethod: "full"}, state: "written", wantCalls: 1},
		{name: "read only", r: Result{FilesCopied: 1, VerifyMethod: "full"}, writeErr: os.ErrPermission, state: "warning", wantCalls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			c, err := Complete(context.Background(), &tc.r, dotfile.WriteOptions{Source: source, Mode: "today", SelectionDate: "2026-02-03"}, func(_ context.Context, o dotfile.WriteOptions) error {
				calls++
				if o.FilesCopied != tc.r.FilesCopied+tc.r.FilesSkipped || o.BytesCopied != tc.r.BytesCopied+tc.r.BytesSkipped || !o.Verified || o.VerificationMethod != tc.r.VerifyMethod || o.SelectionDate != "2026-02-03" {
					t.Fatalf("receipt %+v", o)
				}
				return tc.writeErr
			})
			if err != nil || c.ReceiptState != tc.state || c.Empty != tc.empty || calls != tc.wantCalls || (tc.writeErr != nil) != (c.Warning != "") {
				t.Fatalf("completion %+v, %v, calls=%d", c, err, calls)
			}
		})
	}
}

func TestCompleteRejectsPreviewAndMissingAcquiredSource(t *testing.T) {
	card := t.TempDir()
	if err := os.Mkdir(filepath.Join(card, "DCIM"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(card, "DCIM", "photo.JPG"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	source, err := fsutil.IdentifySource(card)
	if err != nil {
		t.Fatal(err)
	}
	result, err := Run(context.Background(), Options{Source: source, CardPath: card, DestBase: t.TempDir(), DryRun: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	noWrite := func(context.Context, dotfile.WriteOptions) error {
		t.Fatal("invalid completion wrote receipt")
		return nil
	}
	if c, err := Complete(context.Background(), result, dotfile.WriteOptions{Source: source, Mode: "all"}, noWrite); err == nil || c.ReceiptState != "not_written" {
		t.Fatalf("preview: %+v %v", c, err)
	}
	if c, err := Complete(context.Background(), &Result{FilesCopied: 1}, dotfile.WriteOptions{CardPath: card, Mode: "all"}, noWrite); err == nil || c.ReceiptState != "not_written" {
		t.Fatalf("missing identity: %+v %v", c, err)
	}
}

func TestCompleteRefusesCancelledOrReplacedSource(t *testing.T) {
	dir := t.TempDir()
	card := filepath.Join(dir, "card")
	if err := os.Mkdir(card, 0700); err != nil {
		t.Fatal(err)
	}
	source, err := fsutil.IdentifySource(card)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result := &Result{FilesCopied: 1, VerifyMethod: "size"}
	opts := dotfile.WriteOptions{Source: source, Mode: "all"}
	noWrite := func(context.Context, dotfile.WriteOptions) error { t.Fatal("completion wrote receipt"); return nil }
	if c, err := Complete(ctx, result, opts, noWrite); !errors.Is(err, context.Canceled) || c.ReceiptState != "not_written" {
		t.Fatalf("cancel: %+v %v", c, err)
	}
	if err := os.Rename(card, filepath.Join(dir, "old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(card, 0700); err != nil {
		t.Fatal(err)
	}
	if c, err := Complete(context.Background(), result, opts, noWrite); !errors.Is(err, fsutil.ErrSourceChanged) || c.ReceiptState != "not_written" {
		t.Fatalf("replace: %+v %v", c, err)
	}
}
