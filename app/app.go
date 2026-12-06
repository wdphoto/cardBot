// Package app runs the foreground session. Detector events and typed commands
// meet here; analyze inspects the card and cardcopy copies the selected files.
package app

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/briandowns/spinner"
	"github.com/wdphoto/cardBot/analyze"
	"github.com/wdphoto/cardBot/cblog"
	"github.com/wdphoto/cardBot/config"
	"github.com/wdphoto/cardBot/detect"
	"github.com/wdphoto/cardBot/term"
)

// UX delays — gives the user time to read each startup line before the next appears.
const (
	removalDelay = 2 * time.Second // Pause after card removal so message is visible
)

// App holds one foreground session, not one card. Run can advance through
// several cards in cardQueue; lastResult and copiedModes belong only to the
// current card and are cleared when that card leaves the session.
type App struct {
	ctx         context.Context
	detector    cardDetector
	currentCard *detect.Card
	lastResult  *analyze.Result // analysis result for currentCard
	cardQueue   []*detect.Card
	mu          sync.Mutex
	printMu     sync.Mutex // groups copy progress and completion output; not a lock on all terminal output
	cfg         *config.Config
	logger      *cblog.Logger
	ui          *term.Presentation
	input       io.Reader
	inputChan   chan string // buffered input from the session reader
	dryRun      bool
	copiedModes map[string]bool    // modes completed this session
	cardInvalid bool               // true when current card has no DCIM directory
	scanID      uint64             // generation of the most recently acquired scan
	scanWG      sync.WaitGroup     // all scan-owned directory handles close before shutdown
	scanCancel  context.CancelFunc // cancels the current displayCard goroutine
	copyCancel  context.CancelFunc // cancels the active copy worker
	copyRemoved bool               // active copy was cancelled by card removal
	copyID      uint64             // monotonic id of the active copy worker (0 = none)
	copySeq     uint64             // monotonic counter for copy ids
	copyDone    chan copyOutcome   // one slot lets the sole worker report even while Run waits on copyWG at shutdown
	copyWG      sync.WaitGroup     // lets shutdown wait for the active copy worker
	spinner     *spinner.Spinner   // scanner spinner
	version     string             // app version for display and dotfile
	phase       appPhase           // explicit runtime phase
	targetPath  string             // optional: analyze this path without waiting for an arrival
	lastTS      string             // last printed timestamp for indentation
	tsMu        sync.Mutex         // protects lastTS without re-entering a.mu from print paths

	newDetector  detectorFactory
	newAnalyzer  analyzerFactory
	runCopy      copyRunner
	writeDotfile dotfileWriter
}

// Config wires a foreground session. Cfg contains the effective user
// settings; DryRun and TargetPath belong to this invocation, not config.json.
type Config struct {
	Cfg        *config.Config
	Logger     *cblog.Logger
	DryRun     bool
	Version    string
	TargetPath string             // analyze this path first; the detector still monitors removals
	Input      io.Reader          // nil for callers that supply events directly
	UI         *term.Presentation // nil for callers without a terminal presentation

	// Optional dependency overrides for tests.
	newDetector  detectorFactory
	newAnalyzer  analyzerFactory
	runCopy      copyRunner
	writeDotfile dotfileWriter
}

// New creates a new App instance.
func New(c Config) *App {
	inputChan := make(chan string, 10)

	newDetector := c.newDetector
	if newDetector == nil {
		newDetector = defaultDetectorFactory
	}
	newAnalyzer := c.newAnalyzer
	if newAnalyzer == nil {
		newAnalyzer = defaultAnalyzerFactory
	}
	runCopy := c.runCopy
	if runCopy == nil {
		runCopy = defaultCopyRunner
	}
	writeDotfile := c.writeDotfile
	if writeDotfile == nil {
		writeDotfile = defaultDotfileWriter
	}
	return &App{
		ctx:          context.Background(), // default; overridden by Run()
		cardQueue:    make([]*detect.Card, 0),
		cfg:          c.Cfg,
		logger:       c.Logger,
		ui:           c.UI,
		input:        c.Input,
		inputChan:    inputChan,
		dryRun:       c.DryRun,
		copiedModes:  make(map[string]bool),
		version:      c.Version,
		phase:        phaseScanning,
		targetPath:   normalizeCardPath(c.TargetPath),
		copyDone:     make(chan copyOutcome, 1),
		newDetector:  newDetector,
		newAnalyzer:  newAnalyzer,
		runCopy:      runCopy,
		writeDotfile: writeDotfile,
	}
}

// tsIndent is whitespace matching the width of a "[2006-01-02T15:04:05]" timestamp.
const tsIndent = "                     "

// TsPrefix returns a bracketed timestamp prefix for the current second.
// If the current second matches the last printed timestamp, it returns
// whitespace of the same width so subsequent lines stay aligned.
func (a *App) TsPrefix() string {
	now := term.Ts()
	a.tsMu.Lock()
	defer a.tsMu.Unlock()
	if now == a.lastTS {
		return tsIndent
	}
	a.lastTS = now
	return a.ui.Timestamp(now)
}

// SetLastTS records a timestamp so that TsPrefix can deduplicate it.
// The CLI uses it to carry the last startup timestamp into the session.
func (a *App) SetLastTS(t string) {
	a.tsMu.Lock()
	defer a.tsMu.Unlock()
	a.lastTS = t
}

// logf writes to the log file if logging is enabled, and is a no-op otherwise.
func (a *App) logf(format string, args ...any) {
	if a.logger != nil {
		a.logger.Printf(format, args...)
	}
}

// Printf renders a session diagnostic and mirrors it to the log file.
func (a *App) Printf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	a.ui.Print(msg)
	if a.logger != nil {
		// Mirrored diagnostics may include the renderer's dim timestamp.
		// A file is not a terminal; keep its ordinary log lines unstyled.
		plain := strings.ReplaceAll(strings.ReplaceAll(msg, "\033[2m", ""), term.Reset, "")
		a.logger.Raw(strings.TrimRight(plain, "\n"))
	}
}

// drainInput discards any buffered input keystrokes.
// Called after blocking operations to prevent queued commands from firing on
// the next prompt.
func (a *App) drainInput() {
	for {
		select {
		case <-a.inputChan:
		default:
			return
		}
	}
}

// Run handles detector events and input until ctx is cancelled. displayCard
// scans a card and sets its ready state under mu. A copy worker instead sends
// an outcome to this loop: removal, cancellation and copy completion must be
// handled together before advancing to the next card.
func (a *App) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer a.stopScanning()
	a.ctx = ctx
	if err := ctx.Err(); err != nil {
		return err
	}
	a.detector = a.newDetector()
	if err := a.detector.Start(); err != nil {
		return err
	}
	defer a.detector.Stop()

	if a.input != nil {
		go func() {
			readInput(ctx, a.input, a.inputChan)
			// EOF is a request to leave the human session, not to keep an
			// unattended watcher running with no way to enter commands.
			cancel()
		}()
	}

	// If a target path was specified, synthesize a card event immediately.
	if a.targetPath != "" {
		a.launchTargetPath(a.targetPath)
	}

	for {
		select {
		case event := <-a.detector.Events():
			if ctx.Err() != nil {
				continue
			}
			if event.Card != nil {
				a.handleCardEvent(event.Card)
			} else {
				a.handleRemoval(event.RemovedPath)
			}

		case input := <-a.inputChan:
			if ctx.Err() == nil {
				a.handleInput(input)
			}

		case out := <-a.copyDone:
			a.handleCopyDone(out)

		case <-ctx.Done():
			a.setPhase(phaseShuttingDown)
			a.mu.Lock()
			if a.copyCancel != nil {
				a.copyCancel()
			}
			a.mu.Unlock()
			a.copyWG.Wait()
			a.scanWG.Wait()
			a.stopScanning()
			a.ui.Println("\nShutting down...")
			a.logf("Shutting down")
			return nil
		}
	}
}

// StartScanning starts the scanning spinner.
func (a *App) StartScanning() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.startScanningLocked()
}

func (a *App) startScanningLocked() {
	if a.spinner != nil {
		a.spinner.Stop()
	}
	a.spinner = a.ui.StartSpinner(fmt.Sprintf("%s Scanning ", a.ui.Timestamp(term.Ts())))
	if a.spinner == nil {
		a.ui.Printf("%s Scanning…\n", a.ui.Timestamp(term.Ts()))
	}
	a.setPhaseLocked(phaseScanning)
}

// stopScanning stops and clears the scanning spinner.
func (a *App) stopScanning() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stopScanningLocked()
}

func (a *App) stopScanningLocked() {
	if a.spinner != nil {
		a.spinner.Stop()
		a.spinner = nil
	}
}

// Input is line-oriented: a menu key arrives after Enter. Cancellation can
// interrupt the channel send, not an outstanding read from the terminal.
func readInput(ctx context.Context, in io.Reader, ch chan<- string) {
	reader := bufio.NewReader(in)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		select {
		case ch <- strings.TrimSpace(line):
		case <-ctx.Done():
			return
		}
	}
}
