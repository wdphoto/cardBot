package app

import (
	"context"
	"errors"
	"time"

	"github.com/wdphoto/cardBot/analyze"
	"github.com/wdphoto/cardBot/cardcopy"
	"github.com/wdphoto/cardBot/detect"
	"github.com/wdphoto/cardBot/dotfile"
	"github.com/wdphoto/cardBot/fsutil"
	"github.com/wdphoto/cardBot/term"
)

const dryRunPreviewLimit = 200

// copyOutcome reports the result of a copy worker to the event loop. The event
// loop (App.Run) is the sole owner of copy lifecycle state: phase transitions,
// copiedModes, copyCancel, and the next-card flow. id identifies the copy
// session; outcomes whose id does not match the active copy are stale and are
// ignored entirely.
type copyOutcome struct {
	id            uint64
	cardPath      string
	mode          string
	selection     cardcopy.Selection
	ctx           context.Context
	cancel        context.CancelFunc
	destBase      string
	result        *cardcopy.Result
	err           error
	isDryRun      bool
	previewHidden int
}

// copyFiltered runs one copy worker and sends its outcome to App.Run, which
// handles completion and any receipt. The outcome transfers ownership of
// the child context to the event loop through receipt publication.
func (a *App) copyFiltered(ctx context.Context, cancel context.CancelFunc, card *detect.Card, selection cardcopy.Selection, destBase string, analyzeResult *analyze.Result, copyID uint64) {
	mode := string(selection.Mode())
	isDryRun := a.dryRun

	// If the copy was already cancelled before the worker ran (e.g. the card
	// was removed immediately after the command), report the cancellation
	// without touching the card: no permission probe, no source access.
	if ctx.Err() != nil {
		a.copyDone <- copyOutcome{
			id:        copyID,
			cardPath:  card.Path,
			mode:      mode,
			selection: selection, ctx: ctx, cancel: cancel,
			err: ctx.Err(),
		}
		return
	}

	opts := cardcopy.Options{
		Source: card.Source, CardPath: card.Path, DestBase: destBase,
		BufferKB: a.cfg.Advanced.BufferSizeKB, DryRun: isDryRun,
		NamingMode: a.cfg.Naming.Mode, VerifyMode: a.cfg.Advanced.VerifyMode,
	}
	if err := selection.ApplyTo(&opts, analyzeResult); err != nil {
		a.copyDone <- copyOutcome{id: copyID, cardPath: card.Path, mode: mode, selection: selection, ctx: ctx, cancel: cancel, err: err}
		return
	}

	// Human-readable mode label for output.
	var modeLabel string
	switch mode {
	case "all":
		modeLabel = "all files"
	case "selects":
		modeLabel = "starred files"
	case "photos":
		modeLabel = "photos"
	case "videos":
		modeLabel = "videos"
	case "today":
		modeLabel = "today's photos"
	case "yesterday":
		modeLabel = "yesterday's photos"
	default:
		modeLabel = mode + " files"
	}
	if selection.Date() != "" {
		modeLabel += " (" + selection.Date() + ")"
	}
	if isDryRun {
		a.ui.Printf("\n%s Dry-run: would copy %s to %s\n", a.TsPrefix(), modeLabel, a.cfg.Destination.Path)
	} else {
		a.ui.Printf("\n%s Copying %s to %s\n", a.TsPrefix(), modeLabel, a.cfg.Destination.Path)
		a.ui.Printf("%s Press [\\] to cancel\n", a.TsPrefix())
	}
	a.logf("Copy %s starting: %s → %s", mode, card.Path, destBase)

	lastUpdate := time.Now()
	previewPrinted := 0
	previewHidden := 0

	result, copyErr := a.runCopy(ctx, opts, func(p cardcopy.Progress) {
		if isDryRun {
			if p.Preview == nil {
				return
			}
			a.printMu.Lock()
			if previewPrinted < dryRunPreviewLimit {
				f := p.Preview
				a.ui.Printf("  %s  %q → %q (%s)\n", f.Action, f.SourcePath, f.DestPath, fsutil.FormatBytes(f.Size))
				previewPrinted++
			} else {
				previewHidden++
			}
			a.printMu.Unlock()
			return
		}
		now := time.Now()
		if now.Sub(lastUpdate) < 2*time.Second && p.FilesDone < p.FilesTotal {
			return
		}
		lastUpdate = now
		a.printMu.Lock()
		a.ui.Redraw("%s %s    ", a.ui.Timestamp(term.Ts()), cardcopy.FormatProgressLine(p))
		a.printMu.Unlock()
	})

	if result != nil {
		for _, w := range result.Warnings {
			a.logf("Copy warning: %s", w)
		}
	}

	a.copyDone <- copyOutcome{
		id:        copyID,
		cardPath:  card.Path,
		mode:      mode,
		selection: selection, ctx: ctx, cancel: cancel,
		destBase:      destBase,
		result:        result,
		err:           copyErr,
		isDryRun:      isDryRun,
		previewHidden: previewHidden,
	}
}

// handleCopyDone processes a copy worker's completion report. It runs in the
// event loop, which is the sole owner of copy lifecycle state. Outcomes whose
// id does not match the active copy are stale and are ignored entirely.
func (a *App) handleCopyDone(out copyOutcome) {
	if out.cancel != nil {
		defer out.cancel()
	}
	ctx := out.ctx
	if ctx == nil {
		ctx = a.ctx
	}
	if ctx == nil {
		ctx = context.Background()
	}
	a.mu.Lock()
	if out.id == 0 || out.id != a.copyID {
		// Stale outcome from a previous copy session — ignore entirely.
		a.mu.Unlock()
		return
	}
	sameCard := a.currentCard != nil && a.currentCard.Path == out.cardPath
	// The removal marker is owned by the event loop: it is authoritative even
	// if the removal was processed after the worker enqueued its completion.
	removed := a.copyRemoved
	var card *detect.Card
	if sameCard {
		card = a.currentCard
	}
	a.copyID = 0
	a.copyCancel = nil
	a.copyRemoved = false
	a.mu.Unlock()

	a.finishCopyPhase(out.cardPath)

	copied := 0
	if out.result != nil {
		copied = out.result.FilesCopied
	}

	if out.err == nil {
		out.err = ctx.Err()
	}
	if !removed && sameCard && out.err == nil && card.Source != nil {
		out.err = card.Source.Check()
	}
	switch {
	case removed:
		if errors.Is(out.err, context.Canceled) {
			a.printMu.Lock()
			a.ui.Printf("\n%s Copy stopped — card removed. %s files copied.\n", a.ui.Timestamp(term.Ts()), term.FormatCount(copied))
			a.printMu.Unlock()
			a.logf("Copy stopped: card removed. %d files copied.", copied)
		} else if out.err != nil {
			a.logf("Copy failed before card removal: %v", out.err)
		}
	case errors.Is(out.err, context.Canceled):
		if sameCard {
			a.printMu.Lock()
			a.ui.Printf("\n%s Copy cancelled — %s files copied.\n", a.ui.Timestamp(term.Ts()), term.FormatCount(copied))
			a.printMu.Unlock()
			a.logf("Copy cancelled. %d files copied.", copied)
			a.drainInput()
			a.printPrompt()
		}
	case out.err != nil:
		a.printMu.Lock()
		a.ui.Printf("\n%s Copy failed: %s\n", a.ui.Timestamp(term.Ts()), term.FriendlyErr(out.err))
		if out.result != nil && out.result.FilesCopied > 0 {
			a.ui.Printf("%s %s files copied before failure.\n", a.ui.Timestamp(term.Ts()), term.FormatCount(out.result.FilesCopied))
		}
		a.printMu.Unlock()
		a.logf("Copy failed: %v", out.err)
		a.drainInput()
		a.printPrompt()
	default:
		if sameCard {
			a.handleCopySuccess(ctx, card, out.selection, out.destBase, out.result, out.isDryRun, out.previewHidden)
			a.ui.Println()
			a.drainInput()
			a.printPrompt()
		}
	}

	// If the card was removed during the copy, the removal handler deferred the
	// next-card flow until the worker finished. Advance now that it is done.
	a.mu.Lock()
	advance := removed && a.currentCard == nil && a.phase != phaseShuttingDown
	a.mu.Unlock()
	if advance {
		a.finishCard()
	}
}

func (a *App) handleCopySuccess(ctx context.Context, card *detect.Card, selection cardcopy.Selection, destBase string, result *cardcopy.Result, isDryRun bool, previewHidden int) {
	if result == nil {
		a.ui.Printf("%s Copy failed: no result returned.\n", a.TsPrefix())
		return
	}

	elapsed := result.Elapsed.Round(time.Second)
	speed := float64(0)
	if result.Elapsed.Seconds() > 0 {
		speed = float64(result.BytesCopied) / result.Elapsed.Seconds() / (1024 * 1024)
	}

	if isDryRun {
		a.printMu.Lock()
		a.ui.Printf("%s Dry-run complete ✓\n", a.ui.Timestamp(term.Ts()))
		a.ui.Printf("%s %s files, %s would be copied\n",
			a.ui.Timestamp(term.Ts()),
			term.FormatCount(result.FilesCopied),
			fsutil.FormatBytes(result.BytesCopied))
		a.ui.Printf("%s %s files, %s would be skipped (%s verification)\n",
			a.ui.Timestamp(term.Ts()), term.FormatCount(result.FilesSkipped),
			fsutil.FormatBytes(result.BytesSkipped), result.VerifyMethod)
		if previewHidden > 0 {
			a.ui.Printf("%s ... +%s more files (preview capped at %s)\n", a.ui.Timestamp(term.Ts()), term.FormatCount(previewHidden), term.FormatCount(dryRunPreviewLimit))
		}
		a.printMu.Unlock()
		a.logf("Dry-run complete: %d files, %s would be copied", result.FilesCopied, fsutil.FormatBytes(result.BytesCopied))
		return
	}

	// Write through the acquired card identity. A changed source is not the
	// same outcome as a receipt write failure on the correct read-only card.
	// The receipt counts files accounted for (new files + accepted skips),
	// while the speed and "copied" totals below count new transfers only.
	completion, err := cardcopy.Complete(ctx, result, dotfile.WriteOptions{
		Source: card.Source, CardPath: card.Path, Destination: destBase,
		Mode: string(selection.Mode()), SelectionDate: selection.Date(), CardbotVersion: a.version,
	}, a.writeDotfile)
	if err != nil {
		a.Printf("%s %v; %d files copied, no completion receipt recorded.\n", a.TsPrefix(), err, result.FilesCopied)
		return
	}
	if completion.Empty {
		message := "No files match the selection. No ingest recorded."
		if result.EmptyReason == "empty_card" {
			message = "DCIM has no files to ingest. No ingest recorded."
		}
		a.ui.CompleteLine("%s %s", a.ui.Timestamp(term.Ts()), message)
		return
	}

	a.printMu.Lock()
	a.ui.CompleteLine("%s Copy complete ✓", a.ui.Timestamp(term.Ts()))
	if result.FilesSkipped > 0 && result.FilesCopied == 0 {
		a.ui.Printf("%s All %s files already copied. Nothing to do.\n",
			a.ui.Timestamp(term.Ts()),
			term.FormatCount(result.FilesSkipped))
	} else if result.FilesSkipped > 0 {
		a.ui.Printf("%s %s files, %s copied in %s (%.1f MB/s) — %s files skipped\n",
			a.ui.Timestamp(term.Ts()),
			term.FormatCount(result.FilesCopied),
			fsutil.FormatBytes(result.BytesCopied),
			elapsed,
			speed,
			term.FormatCount(result.FilesSkipped))
	} else {
		a.ui.Printf("%s %s files, %s copied in %s (%.1f MB/s)\n",
			a.ui.Timestamp(term.Ts()),
			term.FormatCount(result.FilesCopied),
			fsutil.FormatBytes(result.BytesCopied),
			elapsed,
			speed)
	}
	a.printMu.Unlock()
	a.logf("Copy complete: %d files, %s in %s (%.1f MB/s), %d skipped",
		result.FilesCopied,
		fsutil.FormatBytes(result.BytesCopied),
		elapsed,
		speed,
		result.FilesSkipped)

	if completion.Warning != "" {
		a.ui.Printf("%s Warning: ingest completed, but could not save .cardbot on card: %s\n", a.TsPrefix(), completion.Warning)
		a.logf("Dotfile write failed: %s", completion.Warning)
	} else {
		a.logf("Dotfile written to %s", card.Path)
	}

	a.mu.Lock()
	a.copiedModes[selection.CompletionKey()] = true
	a.mu.Unlock()
}
