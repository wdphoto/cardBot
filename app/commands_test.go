package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/wdphoto/cardBot/cardcopy"
	"github.com/wdphoto/cardBot/detect"
	"github.com/wdphoto/cardBot/dotfile"
	"github.com/wdphoto/cardBot/fsutil"
)

func TestHandleCopySuccess_DryRun_NoSideEffects(t *testing.T) {
	t.Parallel()

	cardPath := t.TempDir()
	a := &App{copiedModes: make(map[string]bool)}
	card := &detect.Card{Path: cardPath}

	a.handleCopySuccess(context.Background(), card, testSelection("all"), t.TempDir(), &cardcopy.Result{
		FilesCopied: 42,
		BytesCopied: 1024,
		Elapsed:     2 * time.Second,
	}, true, 10)

	if a.copiedModes["all"] {
		t.Fatal("dry-run must not mark mode as copied")
	}

	dotPath := filepath.Join(cardPath, ".cardbot")
	if _, err := os.Stat(dotPath); !os.IsNotExist(err) {
		t.Fatalf("dry-run must not write dotfile, got err=%v", err)
	}
}

func TestHandleCopySuccess_RealCopy_WritesDotfileAndMarksMode(t *testing.T) {
	t.Parallel()

	cardPath := t.TempDir()
	a := &App{copiedModes: make(map[string]bool), writeDotfile: defaultDotfileWriter}
	source, err := fsutil.IdentifySource(cardPath)
	if err != nil {
		t.Fatal(err)
	}
	card := &detect.Card{Path: cardPath, Source: source}
	dest := t.TempDir()

	a.handleCopySuccess(context.Background(), card, testSelection("all"), dest, &cardcopy.Result{
		FilesCopied: 7,
		BytesCopied: 2048,
		Elapsed:     3 * time.Second,
	}, false, 0)

	if !a.copiedModes["all"] {
		t.Fatal("real copy should mark mode as copied")
	}

	status := dotfile.Read(cardPath)
	if !status.Copied {
		t.Fatal("expected dotfile copied status")
	}
	if len(status.Entries) == 0 {
		t.Fatal("expected at least one dotfile entry")
	}
	if status.Entries[0].Mode != "all" {
		t.Fatalf("dotfile mode = %q, want %q", status.Entries[0].Mode, "all")
	}
	if status.Entries[0].Destination != dest {
		t.Fatalf("dotfile destination = %q, want %q", status.Entries[0].Destination, dest)
	}
}

func TestHandleCopySuccess_UsesInjectedDotfileWriter(t *testing.T) {
	t.Parallel()

	cardPath := t.TempDir()
	a := &App{copiedModes: make(map[string]bool)}
	source, err := fsutil.IdentifySource(cardPath)
	if err != nil {
		t.Fatal(err)
	}
	card := &detect.Card{Path: cardPath, Source: source}

	called := 0
	var got dotfile.WriteOptions
	a.writeDotfile = func(_ context.Context, opts dotfile.WriteOptions) error {
		called++
		got = opts
		return nil
	}

	a.handleCopySuccess(context.Background(), card, testSelection("photos"), "/dest/path", &cardcopy.Result{
		FilesCopied: 5,
		BytesCopied: 4096,
		Elapsed:     time.Second,
	}, false, 0)

	if called != 1 {
		t.Fatalf("dotfile writer called %d times, want 1", called)
	}
	if got.Mode != "photos" {
		t.Fatalf("mode = %q, want %q", got.Mode, "photos")
	}
	if got.Destination != "/dest/path" {
		t.Fatalf("destination = %q, want %q", got.Destination, "/dest/path")
	}
}

func TestCopyFiltered_ReportsActualStatusWriteFailureWithoutProbe(t *testing.T) {
	for _, writeErr := range []error{os.ErrPermission, syscall.EROFS, errors.New("metadata write failed")} {
		t.Run(writeErr.Error(), func(t *testing.T) {
			a, _, card := newLifecycleApp(t, func(context.Context, cardcopy.Options, cardcopy.ProgressFunc) (*cardcopy.Result, error) {
				return &cardcopy.Result{FilesCopied: 11653}, nil
			})
			a.dryRun = false
			// The injected runner does not need a real source. A speculative
			// permission probe here would produce a false read-only warning.
			card.Path = filepath.Join(t.TempDir(), "unprobed-card")
			writes := 0
			a.writeDotfile = func(context.Context, dotfile.WriteOptions) error {
				writes++
				return writeErr
			}
			out := captureAppOutput(t, a, func() {
				a.handleCopyCmd(card, "all")
				outcome := waitOutcome(t, a)
				a.copyWG.Wait()
				a.handleCopyDone(outcome)
			})
			if strings.Contains(out, "appears to be write-protected") {
				t.Fatalf("unexpected speculative permission warning:\n%s", out)
			}
			if !strings.Contains(out, "ingest completed, but could not save .cardbot on card: "+writeErr.Error()) {
				t.Fatalf("missing actual status-write failure:\n%s", out)
			}
			if writes != 1 || !a.copiedModes["all"] {
				t.Fatalf("metadata failure lost completed copy: writes=%d modes=%v", writes, a.copiedModes)
			}
			if !strings.Contains(out, "11,653 files") {
				t.Fatalf("missing grouped copy count:\n%s", out)
			}
		})
	}
}

func TestLegacyDryRunShowsConcreteDestinationAndSkip(t *testing.T) {
	a, _, card := newLifecycleApp(t, cardcopy.Run)
	at := time.Date(2025, 3, 2, 10, 0, 0, 0, time.Local)
	source := filepath.Join(card.Path, "DCIM", "A.NEF")
	if err := os.WriteFile(source, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(source, at, at); err != nil {
		t.Fatal(err)
	}
	base, err := filepath.EvalSymlinks(a.cfg.Destination.Path)
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(base, "2025-03-02", "A.NEF")
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	output := captureAppOutput(t, a, func() {
		a.handleCopyCmd(card, "all")
		out := waitOutcome(t, a)
		a.copyWG.Wait()
		a.handleCopyDone(out)
	})
	for _, want := range []string{source, dest, "skip-size-match", "0 files,", "1 files,", "would be skipped", "size verification"} {
		if !strings.Contains(output, want) {
			t.Fatalf("missing %q in preview:\n%s", want, output)
		}
	}
	if _, err := os.Stat(filepath.Join(card.Path, ".cardbot")); !os.IsNotExist(err) {
		t.Fatalf("dry-run saved history: %v", err)
	}
}

func TestUnknownSelectionNeverStartsCopy(t *testing.T) {
	calls := 0
	a, _, card := newLifecycleApp(t, func(context.Context, cardcopy.Options, cardcopy.ProgressFunc) (*cardcopy.Result, error) {
		calls++
		return &cardcopy.Result{}, nil
	})
	out := captureAppOutput(t, a, func() {
		a.handleCopyCmd(card, "unknown-selection")
		a.copyWG.Wait()
	})
	if calls != 0 || a.copyID != 0 || !strings.Contains(out, "selection") {
		t.Fatalf("unknown selection entered copy: calls=%d id=%d output=%q", calls, a.copyID, out)
	}
}

func TestIncompleteInventoryLeavesModeRetryable(t *testing.T) {
	for _, dryRun := range []bool{false, true} {
		t.Run(fmt.Sprintf("dryRun=%v", dryRun), func(t *testing.T) {
			// Simulate a directory becoming unavailable between reading its
			// parent listing and enumerating it. Works even for privileged users.
			var hide, restore string
			var renameErr error
			run := func(ctx context.Context, opts cardcopy.Options, progress cardcopy.ProgressFunc) (*cardcopy.Result, error) {
				opts.Filter = func(rel, _ string) bool {
					if rel == "A.JPG" && hide != "" {
						renameErr = os.Rename(hide, restore)
					}
					return true
				}
				return cardcopy.Run(ctx, opts, progress)
			}
			a, _, card := newLifecycleApp(t, run)
			a.dryRun = dryRun
			dcim := filepath.Join(card.Path, "DCIM")
			hide, restore = filepath.Join(dcim, "B"), filepath.Join(card.Path, "off-line")
			if err := os.Mkdir(hide, 0700); err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{filepath.Join(dcim, "A.JPG"), filepath.Join(hide, "B.JPG")} {
				if err := os.WriteFile(path, []byte("photo"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			writes := 0
			a.writeDotfile = func(context.Context, dotfile.WriteOptions) error { writes++; return nil }
			copyAll := func() {
				a.handleCopyCmd(card, "all")
				out := waitOutcome(t, a)
				a.copyWG.Wait()
				a.handleCopyDone(out)
			}
			output := captureAppOutput(t, a, copyAll)
			if renameErr != nil {
				t.Fatal(renameErr)
			}
			if !strings.Contains(output, "incomplete DCIM inventory") || strings.Contains(output, "complete ✓") ||
				writes != 0 || a.copiedModes["all"] || a.currentPhase() != phaseReady {
				t.Fatalf("incomplete run: writes=%d modes=%v output=%s", writes, a.copiedModes, output)
			}
			if err := os.Rename(restore, hide); err != nil {
				t.Fatal(err)
			}
			hide = ""
			output = captureAppOutput(t, a, copyAll)
			if !strings.Contains(output, "complete ✓") || (!dryRun && (writes != 1 || !a.copiedModes["all"])) ||
				(dryRun && (writes != 0 || a.copiedModes["all"])) {
				t.Fatalf("retry: writes=%d modes=%v output=%s", writes, a.copiedModes, output)
			}
		})
	}
}

func TestIsPermissionErr(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"os.ErrPermission", os.ErrPermission, true},
		{"wrapped ErrPermission", fmt.Errorf("op: %w", os.ErrPermission), true},
		{"permission denied string", errors.New("permission denied"), true},
		{"other error", errors.New("something else"), false},
	}

	for _, tt := range tests {
		if got := isPermissionErr(tt.err); got != tt.want {
			t.Fatalf("%s: isPermissionErr(%v) = %v, want %v", tt.name, tt.err, got, tt.want)
		}
	}
}
