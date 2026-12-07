package app

import (
	"context"
	"testing"
	"time"

	"github.com/wdphoto/cardBot/cardcopy"
	"github.com/wdphoto/cardBot/dotfile"
)

func testSelection(mode string) cardcopy.Selection {
	s, _ := cardcopy.ResolveSelection(mode, time.Now())
	return s
}

func TestEmptyCopyDoesNotComplete(t *testing.T) {
	a, _, card := newLifecycleApp(t, func(context.Context, cardcopy.Options, cardcopy.ProgressFunc) (*cardcopy.Result, error) {
		return &cardcopy.Result{VerifyMethod: "size"}, nil
	})
	a.dryRun = false
	writes := 0
	a.writeDotfile = func(context.Context, dotfile.WriteOptions) error { writes++; return nil }
	a.handleCopyCmd(card, "all")
	a.handleCopyDone(waitOutcome(t, a))
	if writes != 0 || a.copiedModes["all"] {
		t.Fatalf("empty ingest certified: writes=%d modes=%v", writes, a.copiedModes)
	}
}

func TestCancelAfterCopyReportBeforeCompletion(t *testing.T) {
	a, _, card := newLifecycleApp(t, func(context.Context, cardcopy.Options, cardcopy.ProgressFunc) (*cardcopy.Result, error) {
		return &cardcopy.Result{FilesCopied: 1, VerifyMethod: "size"}, nil
	})
	a.dryRun = false
	writes := 0
	a.writeDotfile = func(context.Context, dotfile.WriteOptions) error { writes++; return nil }
	a.handleCopyCmd(card, "all")
	outcome := waitOutcome(t, a)
	a.copyCancel()
	a.handleCopyDone(outcome)
	if writes != 0 || a.copiedModes["all"] {
		t.Fatalf("cancelled ingest certified: writes=%d modes=%v", writes, a.copiedModes)
	}
}

func TestDatedCompletionUsesSelectedDay(t *testing.T) {
	a, _, card := newLifecycleApp(t, cardcopy.Run)
	at := time.Date(2026, 2, 3, 23, 59, 0, 0, time.Local)
	selection, _ := cardcopy.ResolveSelection("today", at)
	next, _ := cardcopy.ResolveSelection("today", at.Add(2*time.Minute))
	a.dryRun = false
	var got dotfile.WriteOptions
	a.writeDotfile = func(_ context.Context, opts dotfile.WriteOptions) error { got = opts; return nil }
	a.handleCopySuccess(context.Background(), card, selection, a.cfg.Destination.Path, &cardcopy.Result{FilesCopied: 1, VerifyMethod: "size"}, false, 0)
	if a.copiedModes[next.CompletionKey()] || !a.copiedModes[selection.CompletionKey()] || got.SelectionDate != selection.Date() || got.Mode != "today" {
		t.Fatalf("dated mode incorrectly keyed: %v (receipt %+v)", a.copiedModes, got)
	}
}
