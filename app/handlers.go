package app

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wdphoto/cardBot/analyze"
	"github.com/wdphoto/cardBot/cardcopy"
	"github.com/wdphoto/cardBot/config"
	"github.com/wdphoto/cardBot/detect"
	"github.com/wdphoto/cardBot/fsutil"
	"github.com/wdphoto/cardBot/term"
)

const (
	minScanVisualDuration = 350 * time.Millisecond

	targetNoDCIMRetryDelay       = 350 * time.Millisecond
	targetNoDCIMRetryMaxAttempts = 8
)

// handleCardEvent starts analysis for the active card or queues the arrival.
// Other cards can be detected while this card is being scanned or copied.
func (a *App) handleCardEvent(card *detect.Card) {
	if card == nil {
		return
	}
	path := normalizeCardPath(card.Path)
	if path == "" {
		return
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	// Ignore if already being processed or queued.
	if a.isTracked(path) {
		return
	}
	if !a.acquireCard(card, path) {
		return
	}

	a.stopScanningLocked()

	// While a copy worker is active (including the wind-down after a removal),
	// new cards are queued; the event loop advances to them once the worker's
	// outcome has been processed. This gate is independent of the phase value.
	if a.currentCard == nil && a.copyID == 0 {
		a.ui.Printf("%s Scanning ✓\n", a.TsPrefix())
		hw := card.HW()
		diskID := ""
		if hw != nil {
			diskID = hw.DiskID()
		}
		a.ui.Printf("%s %s\n", a.TsPrefix(), formatDetectedVolume(card.Path, diskID))
		a.logf("Card detected: %s", card.Path)
		scanTS := a.ui.Timestamp(term.Ts())
		a.startScanLocked(card, scanTS)
	} else {
		a.cardQueue = append(a.cardQueue, card)
		a.printQueueNotice(card)
	}
}

// Acquire before queueing: a queued card must not become a different volume
// merely because its mount path was reused while another card was active.
func (a *App) acquireCard(card *detect.Card, path string) bool {
	var err error
	if card.Source == nil {
		card.Source, err = fsutil.IdentifySource(path)
	} else {
		err = card.Source.Check()
	}
	if err != nil {
		a.Printf("%s Cannot acquire card %s: %v\n", a.TsPrefix(), path, err)
		return false
	}
	if card.Path != path {
		card.Path = path
	}
	return true
}

func (a *App) startScanLocked(card *detect.Card, scanTS string) {
	a.currentCard = card
	a.setPhaseLocked(phaseAnalyzing)
	ctx, cancel := context.WithCancel(a.ctx)
	a.scanCancel = cancel
	a.scanID++
	id := a.scanID
	a.scanWG.Add(1)
	go func() {
		defer a.scanWG.Done()
		a.displayCard(ctx, card, id, scanTS)
	}()
}

func (a *App) isTracked(path string) bool {
	path = normalizeCardPath(path)
	if path == "" {
		return false
	}
	if a.currentCard != nil && sameCardPath(a.currentCard.Path, path) {
		return true
	}
	for _, c := range a.cardQueue {
		if sameCardPath(c.Path, path) {
			return true
		}
	}
	return false
}

func formatDetectedVolume(path, diskID string) string {
	path = strings.TrimSpace(path)
	diskID = strings.TrimSpace(diskID)
	if diskID == "" {
		return fmt.Sprintf("\"%s\" detected", path)
	}
	return fmt.Sprintf("\"%s\" (%s) detected", path, diskID)
}

func (a *App) printQueueNotice(card *detect.Card) {
	plural := ""
	if len(a.cardQueue) > 1 {
		plural = "s"
	}
	a.ui.Printf("\n%s %s detected (%d card%s in queue)\n",
		a.TsPrefix(),
		card.Brand,
		len(a.cardQueue),
		plural)
	a.logf("%s detected (%d card%s in queue)", card.Brand, len(a.cardQueue), plural)
}

// A launched target can reach the app before its DCIM is visible. Unlike
// a targeted launch, automatic detection already checked for DCIM; don't
// delay every missing-directory error on that path.
func (a *App) shouldRetryMissingDCIM(path string, attempt int) bool {
	if attempt >= targetNoDCIMRetryMaxAttempts {
		return false
	}
	if a.targetPath == "" {
		return false
	}
	return sameCardPath(a.targetPath, path)
}

func (a *App) analyzeCard(ctx context.Context, source *fsutil.Source, scanTS string) (*analyze.Result, error) {
	for attempt := 1; ; attempt++ {
		analyzer := a.newAnalyzer(source)
		analyzer.SetWorkers(a.cfg.Advanced.ExifWorkers)
		analyzer.OnProgress(func(count int) {
			if ctx.Err() == nil && count%100 == 0 {
				a.ui.Redraw("%s Scanning %s files", scanTS, term.FormatCount(count))
			}
		})

		result, err := analyzer.Analyze(ctx)
		if err == nil {
			return result, nil
		}
		if !os.IsNotExist(err) || !a.shouldRetryMissingDCIM(source.Path(), attempt) {
			return nil, err
		}

		a.logf("Target path not ready yet (missing DCIM), retrying %d/%d: %s", attempt, targetNoDCIMRetryMaxAttempts, source.Path())
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(targetNoDCIMRetryDelay):
		}
	}
}

// displayCard bridges detection and selection: the detector knows the mount
// path, but copy commands need the per-file dates and ratings from Analyze.
// lastResult holds that index for the current card, not a list of copy jobs.
func (a *App) displayCard(ctx context.Context, card *detect.Card, id uint64, scanTS string) {
	if ctx.Err() != nil {
		return
	}
	a.logf("Reading %s", card.Path)
	start := time.Now()
	result, err := a.analyzeCard(ctx, card.Source, scanTS)
	if err == nil {
		if wait := minScanVisualDuration - time.Since(start); a.ui.Animated() && wait > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
		err = card.Source.Check()
	}
	a.applyScan(ctx, card, id, result, err, time.Since(start))
}

// Check ownership and change state under the same lock, including the failure
// path that advances the queue. A pathname is not a scan generation.
func (a *App) applyScan(ctx context.Context, card *detect.Card, id uint64, result *analyze.Result, err error, elapsed time.Duration) {
	a.mu.Lock()
	if ctx.Err() != nil || a.currentCard != card || id != a.scanID || a.phase == phaseShuttingDown {
		a.mu.Unlock()
		return
	}
	if err != nil {
		if os.IsNotExist(err) {
			a.cardInvalid = true
			a.setPhaseLocked(phaseReady)
			a.mu.Unlock()
			a.ui.CompleteLine("%s Card is invalid (no DCIM found)", a.TsPrefix())
			a.logf("Card invalid: no DCIM at %s", card.Path)
			a.printInvalidCardInfo(card)
		} else {
			a.Printf("%s Error scanning card: %s\n", a.TsPrefix(), term.FriendlyErr(err))
			a.finishCardLocked()
			a.mu.Unlock()
		}
		return
	}
	a.lastResult = result
	a.setPhaseLocked(phaseReady)
	a.mu.Unlock()

	total := 0
	if result != nil {
		total = result.FileCount
		for _, w := range result.Warnings {
			a.logf("Scan warning: %s: %s", card.Path, w)
		}
	}
	durStr := formatElapsed(elapsed)
	a.ui.CompleteLine("%s Scanned %s files in %s ✓", a.TsPrefix(), term.FormatCount(total), durStr)
	a.logf("Scan completed: %s — %d files in %s", card.Path, total, durStr)
	a.ui.Println()
	a.printCardInfo(card, result)
}

func (a *App) finishCard() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.finishCardLocked()
}

func (a *App) finishCardLocked() {
	if a.scanCancel != nil {
		a.scanCancel()
		a.scanCancel = nil
	}
	a.currentCard = nil
	a.lastResult = nil
	a.copiedModes = make(map[string]bool)
	a.cardInvalid = false
	a.setPhaseLocked(phaseAfterFinish(len(a.cardQueue)))

	if len(a.cardQueue) > 0 {
		nextCard := a.cardQueue[0]
		a.cardQueue = a.cardQueue[1:]
		a.startScanLocked(nextCard, a.ui.Timestamp(term.Ts()))
		return
	}
	a.startScanningLocked()
}

// resumeScanningIfIdle starts the scanning spinner only if
// no current card is active, no queued cards are waiting, no copy worker is
// active, and the app is not shutting down.
func (a *App) resumeScanningIfIdle() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if shouldResumeScanning(a.currentCard == nil, len(a.cardQueue)) &&
		a.copyID == 0 && a.phase != phaseShuttingDown && (a.ctx == nil || a.ctx.Err() == nil) {
		a.startScanningLocked()
	}
}

func (a *App) handleRemoval(path string) {
	path = normalizeCardPath(path)
	if path == "" {
		return
	}

	a.mu.Lock()
	wasCurrent := a.currentCard != nil && sameCardPath(a.currentCard.Path, path)

	if wasCurrent {
		copyInProgress := a.copyID != 0
		if copyInProgress && a.copyCancel != nil {
			a.copyRemoved = true
			a.copyCancel()
		}
		if a.scanCancel != nil {
			a.scanCancel()
			a.scanCancel = nil
		}
		a.currentCard = nil
		a.lastResult = nil
		a.copiedModes = make(map[string]bool)
		a.cardInvalid = false

		if copyInProgress {
			// The copy worker is still winding down. Keep the phase at
			// phaseCopying so no new card or copy can start; the copy outcome
			// handler advances to the next card once the worker is done.
			a.mu.Unlock()
			a.ui.Printf("\n%s Card removed: %s\n", a.TsPrefix(), path)
			a.logf("Card removed: %s", path)
			return
		}

		hasQueue := len(a.cardQueue) > 0
		a.setPhaseLocked(phaseAfterFinish(len(a.cardQueue)))
		a.ui.Printf("\n%s Card removed: %s\n", a.TsPrefix(), path)
		a.logf("Card removed: %s", path)
		if hasQueue {
			nextCard := a.cardQueue[0]
			a.cardQueue = a.cardQueue[1:]
			a.startScanLocked(nextCard, a.ui.Timestamp(term.Ts()))
		}
		a.mu.Unlock()
		if !hasQueue {
			if !a.ui.Animated() {
				a.resumeScanningIfIdle()
			} else {
				ctx := a.ctx
				go func() {
					select {
					case <-ctx.Done():
					case <-time.After(removalDelay):
						a.resumeScanningIfIdle()
					}
				}()
			}
		}
		return
	}

	// Check queue
	for i, card := range a.cardQueue {
		if sameCardPath(card.Path, path) {
			a.cardQueue = append(a.cardQueue[:i], a.cardQueue[i+1:]...)
			a.mu.Unlock()
			a.ui.Printf("\n%s Queued card removed: %s\n", a.TsPrefix(), path)
			a.logf("Queued card removed: %s", path)
			return
		}
	}
	a.mu.Unlock()
}

func (a *App) handleInput(input string) {
	a.mu.Lock()
	card := a.currentCard
	hasCard := card != nil
	a.mu.Unlock()

	action := parseInputAction(input, hasCard)

	switch action {
	case actionNone:
		return
	case actionHelp:
		a.showHelp()
		if hasCard {
			a.printPrompt()
		}
		return
	case actionNoCardMessage:
		return
	}

	// Re-read current card to avoid acting on a stale pointer if card state changed.
	a.mu.Lock()
	card = a.currentCard
	a.mu.Unlock()
	if card == nil {
		return
	}

	switch action {
	case actionCopyAll:
		a.handleCopyCmd(card, "all")
	case actionCopySelects:
		a.handleCopyCmd(card, "selects")
	case actionCopyPhotos:
		a.handleCopyCmd(card, "photos")
	case actionCopyVideos:
		a.handleCopyCmd(card, "videos")
	case actionCopyToday:
		a.handleCopyCmd(card, "today")
	case actionCopyYesterday:
		a.handleCopyCmd(card, "yesterday")
	case actionEject:
		if a.copyInProgress() {
			a.ui.Printf("\n%s Copy in progress — press [\\] to cancel first.\n", a.TsPrefix())
			a.printPrompt()
			return
		}
		a.ejectCard(card)
	case actionExitCard:
		if a.copyInProgress() {
			a.ui.Printf("\n%s Copy in progress — press [\\] to cancel first.\n", a.TsPrefix())
			a.printPrompt()
			return
		}
		a.cancelCard()
	case actionHardwareInfo:
		a.showHardwareInfo(card)
	case actionCancelCopy:
		a.mu.Lock()
		cancel := a.copyCancel
		a.mu.Unlock()
		if cancel != nil {
			cancel()
		} else {
			a.ui.Printf("\n%s No copy in progress.\n", a.ui.Timestamp(term.Ts()))
			a.printPrompt()
		}
	case actionUnknown:
		a.ui.Printf("\nUnknown command %q. Press [?] for help.\n", input)
		a.printPrompt()
	}
}

func (a *App) ejectCard(card *detect.Card) {
	a.ui.Printf("\nEjecting %s...\n", card.Name)
	a.logf("Ejecting %s", card.Path)
	if err := a.detector.Eject(a.ctx, card.Path); err != nil {
		a.ui.Printf("Error: %s\n", term.FriendlyErr(err))
		a.logf("Eject error: %v", err)
		a.printPrompt()
		return
	}
	a.detector.Remove(card.Path)
	a.ui.Printf("\n%s Card ejected: %s\n", a.TsPrefix(), card.Path)
	a.logf("Card ejected: %s", card.Path)
	a.finishCard()
}

func (a *App) cancelCard() {
	a.ui.Println("\nCancelled.")
	a.logf("Card cancelled")
	a.finishCard()
}

func (a *App) handleCopyCmd(card *detect.Card, mode string) {
	selection, err := cardcopy.ResolveSelection(mode, time.Now())
	if err != nil {
		a.ui.Printf("\n%s Error: %v\n", a.TsPrefix(), err)
		a.printPrompt()
		return
	}
	mode = string(selection.Mode())
	a.mu.Lock()
	phase := a.phase
	invalid := a.cardInvalid
	copiedAll := a.copiedModes["all"]
	copiedMode := a.copiedModes[mode]
	analyzeResult := a.lastResult
	a.mu.Unlock()

	if ok, reason := canCopy(selection, phase, invalid, copiedAll, copiedMode, analyzeResult); !ok {
		a.ui.Printf("\n%s %s\n", a.TsPrefix(), reason)
		a.printPrompt()
		return
	}

	destBase, err := config.ExpandPath(a.cfg.Destination.Path)
	if err != nil {
		a.ui.Printf("\n%s Error: %s\n", a.TsPrefix(), term.FriendlyErr(err))
		a.printPrompt()
		return
	}
	if destBase == "" {
		a.ui.Printf("\n%s Error: no destination configured — run cardbot --setup\n", a.TsPrefix())
		a.printPrompt()
		return
	}

	// Snapshot the session before the worker starts: derive a copy context and
	// register it synchronously so removal/eject/shutdown can always cancel an
	// active copy, and pin the analysis result so a later scan cannot change
	// what this worker copies. The explicit worker gate (copyID) refuses new
	// copies while any worker is active, independent of the phase value.
	ctx, cancel := context.WithCancel(a.ctx)
	a.mu.Lock()
	if a.copyID != 0 || a.currentCard == nil || !sameCardPath(a.currentCard.Path, card.Path) || a.phase != phaseReady {
		a.mu.Unlock()
		cancel()
		return
	}
	a.copySeq++
	copyID := a.copySeq
	a.copyID = copyID
	a.copyCancel = cancel
	a.copyRemoved = false
	a.setPhaseLocked(phaseCopying)
	a.mu.Unlock()

	a.copyWG.Add(1)
	go func() {
		defer a.copyWG.Done()
		a.copyFiltered(ctx, cancel, card, selection, destBase, analyzeResult, copyID)
	}()
}

// copyInProgress reports whether a copy worker is currently active.
func (a *App) copyInProgress() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.copyID != 0
}

func formatElapsed(d time.Duration) string {
	if d < time.Second {
		tenths := math.Round(d.Seconds()*10) / 10
		return fmt.Sprintf("%.1fs", tenths)
	}
	return fmt.Sprintf("%ds", int(d.Round(time.Second).Seconds()))
}

// launchTargetPath synthesizes a card from the given path and begins analysis
// immediately, bypassing the normal detector-driven scan-and-wait flow.
// Used when the user invokes `cardbot /path/to/card`.
func (a *App) launchTargetPath(path string) {
	path = normalizeCardPath(path)
	if path == "" {
		return
	}
	a.stopScanning()

	card := detect.CardFromPath(path)
	if a.ctx.Err() != nil {
		return
	}
	if card == nil {
		card = &detect.Card{Path: path, Name: filepath.Base(path), Brand: "Unknown"}
	}

	if !a.acquireCard(card, path) {
		a.resumeScanningIfIdle()
		return
	}
	scanTS := a.ui.Timestamp(term.Ts())
	a.ui.Printf("%s Scanning ✓\n", a.TsPrefix())
	a.ui.Printf("%s \"%s\" (target)\n", tsIndent, path)
	a.logf("Target path: %s", path)

	a.mu.Lock()
	a.startScanLocked(card, scanTS)
	a.mu.Unlock()
}
