//go:build darwin || linux

package dotfile

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestWriteRefusesConcurrentReceiptAndMergesOnRetry(t *testing.T) {
	card := t.TempDir()
	if err := Write(WriteOptions{CardPath: card, Mode: "photos"}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(card, fileName))
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(card)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if err := Write(WriteOptions{CardPath: card, Mode: "videos"}); err == nil {
		t.Fatal("another receipt write entered the locked transaction")
	}
	after, err := os.ReadFile(filepath.Join(card, fileName))
	if err != nil || string(before) != string(after) {
		t.Fatalf("receipt changed on conflict: %v", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if err := Write(WriteOptions{CardPath: card, Mode: "videos"}); err != nil {
		t.Fatal(err)
	}
	if got := Read(card); len(got.Entries) != 2 {
		t.Fatalf("receipt merge lost entries: %+v", got)
	}
}

func TestInvalidReceiptSelectionDate(t *testing.T) {
	for _, value := range []string{"2026-02-31", "2026-2-3", "2026-02-03\x1b"} {
		t.Run(value, func(t *testing.T) {
			card := t.TempDir()
			data, err := json.Marshal(dotfileSchemaV2{Schema: schemaV2, Copies: []CopyEntry{{Mode: "today", RawTimestamp: "2026-02-04T00:01:00Z", SelectionDate: value}}})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(card, fileName), data, 0600); err != nil {
				t.Fatal(err)
			}
			if got := FormatStatus(Read(card)); got != "Last recorded ingest: 2026-02-04T00:01:00Z — Photos selected as today (date not recorded)" {
				t.Fatalf("invalid date rendered: %q", got)
			}
			if err := Write(WriteOptions{CardPath: card, Mode: "today", SelectionDate: value}); err == nil {
				t.Fatal("invalid date persisted")
			}
			after, err := os.ReadFile(filepath.Join(card, fileName))
			if err != nil || string(after) != string(data) {
				t.Fatalf("history changed: %v", err)
			}
		})
	}
}

func TestDatedReceiptCompletionClockAndCancelledPublication(t *testing.T) {
	card := t.TempDir()
	date := time.Date(2026, 2, 4, 0, 1, 0, 0, time.UTC)
	opts := WriteOptions{CardPath: card, Mode: "today", SelectionDate: "2026-02-03", FilesCopied: 2, VerificationMethod: "full"}
	// Fixed crossing-midnight dates: the timestamp is not the selection day.
	if err := writeContext(context.Background(), opts, func() time.Time { return date }); err != nil {
		t.Fatal(err)
	}
	h := Read(card)
	if len(h.Entries) != 1 || h.Entries[0].SelectionDate != "2026-02-03" || !h.Entries[0].Timestamp.Equal(date) || FormatStatus(h) != "Last recorded ingest: 2026-02-04T00:01:00Z — Photos from 2026-02-03" {
		t.Fatalf("history %+v: %s", h, FormatStatus(h))
	}
	old, err := os.ReadFile(filepath.Join(card, fileName))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opts.Mode = "photos"
	err = writeContext(ctx, opts, func() time.Time { cancel(); return date })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	after, err := os.ReadFile(filepath.Join(card, fileName))
	if err != nil || string(old) != string(after) {
		t.Fatalf("cancel changed receipt: %v", err)
	}
	entries, err := os.ReadDir(card)
	if err != nil || len(entries) != 1 {
		t.Fatalf("cancel left temporaries: %v %v", entries, err)
	}
}
