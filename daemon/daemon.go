// Package daemon provides a headless background mode that watches for
// camera card insertions and invokes a callback (typically launching a
// terminal window with cardbot). The watcher uses the same detector as the
// foreground app but never analyzes or copies media itself.
package daemon

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/wdphoto/cardBot/detect"
	"github.com/wdphoto/cardBot/term"
)

// ErrAlreadyRunning indicates another daemon owns the process lock.
var ErrAlreadyRunning = errors.New("cardbot daemon is already running")

// detector is the consumer-side interface for card detection.
// Matches the subset of detect.Detector that the daemon needs.
type detector interface {
	Start() error
	Stop()
	Events() <-chan detect.Event
	Eject(path string) error
	Remove(path string)
}

// Config holds the settings for creating a new Daemon.
type Config struct {
	Output io.Writer // diagnostics; nil discards output

	// OnCardInserted is called when a new card is detected.
	// Receives the mount path (e.g. "/Volumes/NIKON Z 9"). It runs on the
	// watcher's event loop; the next event or shutdown waits for it to return.
	OnCardInserted func(path string)

	// DuplicateCooldown suppresses rapid repeat launch attempts for the same path
	// after a removal/re-appearance cycle (e.g. during sleep/wake churn).
	DuplicateCooldown time.Duration

	// newDetector creates a detector. If nil, uses detect.NewDetector.
	// Unexported: only overridden by tests.
	newDetector func() detector

	// now is an optional time provider for tests.
	now func() time.Time

	// pidPathFn returns the path for the daemon PID file.
	// If nil, uses the default path (~/.cardbot/cardbot.pid).
	pidPathFn func() (string, error)

	// enforceSingleton is enabled in production. Tests using injected detectors
	// opt in only when specifically exercising singleton behavior.
	enforceSingleton bool
}

// Daemon is a long-running background process that watches for card insertions.
type Daemon struct {
	out               io.Writer
	newDetector       func() detector
	onCardInserted    func(path string)
	tracked           map[string]bool
	recentlyProcessed map[string]time.Time
	duplicateCooldown time.Duration
	now               func() time.Time
	pidPath           string
	pidPathErr        error
	mu                sync.Mutex
	sigChan           chan os.Signal
	enforceSingleton  bool
}

// New creates a new Daemon instance.
func New(c Config) *Daemon {
	newDetector := c.newDetector
	if newDetector == nil {
		newDetector = func() detector { return detect.NewDetector() }
	}
	onCardInserted := c.OnCardInserted
	if onCardInserted == nil {
		onCardInserted = func(path string) {}
	}
	cooldown := c.DuplicateCooldown
	if cooldown <= 0 {
		cooldown = 5 * time.Second
	}
	now := c.now
	if now == nil {
		now = time.Now
	}
	pidPathFn := c.pidPathFn
	if pidPathFn == nil {
		pidPathFn = PidPath
	}
	pidPath, pidPathErr := pidPathFn() // Run reports errors before starting detection.

	sigChan := make(chan os.Signal, 1)
	enforceSingleton := c.enforceSingleton || c.newDetector == nil
	out := c.Output
	if out == nil {
		out = io.Discard
	}
	return &Daemon{
		out:               out,
		newDetector:       newDetector,
		onCardInserted:    onCardInserted,
		tracked:           make(map[string]bool),
		recentlyProcessed: make(map[string]time.Time),
		duplicateCooldown: cooldown,
		now:               now,
		pidPath:           pidPath,
		pidPathErr:        pidPathErr,
		sigChan:           sigChan,
		enforceSingleton:  enforceSingleton,
	}
}

// PidPath returns the default path for the daemon PID file.
func PidPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolving home directory: %w", err)
	}
	return filepath.Join(home, ".cardbot", "cardbot.pid"), nil
}

// Run starts the daemon event loop. It blocks until SIGINT/SIGTERM.
func (d *Daemon) Run() error {
	if d.enforceSingleton {
		if d.pidPathErr != nil {
			return fmt.Errorf("resolving daemon PID path: %w", d.pidPathErr)
		}
		if d.pidPath == "" {
			return errors.New("daemon PID path is required for singleton enforcement")
		}
	}

	signal.Notify(d.sigChan, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(d.sigChan)

	var lock *processLock
	if d.enforceSingleton && d.pidPath != "" {
		if err := os.MkdirAll(filepath.Dir(d.pidPath), 0o700); err != nil {
			return fmt.Errorf("creating daemon state directory: %w", err)
		}
		var err error
		lock, err = acquireProcessLock(d.pidPath + ".lock")
		if err != nil {
			if errors.Is(err, errProcessLocked) {
				return ErrAlreadyRunning
			}
			return fmt.Errorf("acquiring daemon process lock: %w", err)
		}
		defer lock.Close()
	}

	// The lock above enforces one watcher on supported platforms. The PID file
	// is a separate aid for status and cleanup, not what grants ownership.
	if d.pidPath != "" {
		if err := os.MkdirAll(filepath.Dir(d.pidPath), 0700); err != nil {
			fmt.Fprintf(d.out, "[%s] Warning: could not create PID directory: %v\n", term.Ts(), err)
		} else if err := os.WriteFile(d.pidPath, []byte(strconv.Itoa(os.Getpid())), 0644); err != nil {
			fmt.Fprintf(d.out, "[%s] Warning: could not write PID file: %v\n", term.Ts(), err)
		}
	}

	// Ensure PID file is cleaned up on exit.
	removePID := func() {
		if d.pidPath != "" {
			_ = os.Remove(d.pidPath)
		}
	}

	detector := d.newDetector()
	if err := detector.Start(); err != nil {
		removePID()
		return fmt.Errorf("starting detector: %w", err)
	}
	defer detector.Stop()
	defer removePID()

	fmt.Fprintf(d.out, "[%s] cardBot daemon started — watching for cards...\n", term.Ts())

	for {
		select {
		case event := <-detector.Events():
			if event.Card != nil {
				d.handleCard(event.Card)
			} else {
				d.handleRemoval(event.RemovedPath)
			}

		case <-d.sigChan:
			fmt.Fprintf(d.out, "[%s] Daemon shutting down\n", term.Ts())
			return nil
		}
	}
}

// tracked suppresses another launch for an insertion until removal.
// recentlyProcessed outlives removal: a quick reappearance at the same path
// is suppressed too. The cooldown starts at the accepted insertion.
func (d *Daemon) handleCard(card *detect.Card) {
	if card == nil || card.Path == "" {
		return
	}

	d.mu.Lock()
	if d.tracked[card.Path] {
		d.mu.Unlock()
		return
	}

	now := d.now()
	for path, last := range d.recentlyProcessed {
		if now.Sub(last) >= d.duplicateCooldown {
			delete(d.recentlyProcessed, path)
		}
	}
	if last, ok := d.recentlyProcessed[card.Path]; ok && now.Sub(last) < d.duplicateCooldown {
		d.mu.Unlock()
		fmt.Fprintf(d.out, "[%s] Suppressing duplicate card event for %s (cooldown)\n", term.Ts(), card.Path)
		return
	}

	d.tracked[card.Path] = true
	d.recentlyProcessed[card.Path] = now
	d.mu.Unlock()

	fmt.Fprintf(d.out, "[%s] Card detected: %s (%s)\n", term.Ts(), card.Name, card.Path)
	d.onCardInserted(card.Path)
}

func (d *Daemon) handleRemoval(path string) {
	if path == "" {
		return
	}

	d.mu.Lock()
	if !d.tracked[path] {
		d.mu.Unlock()
		return
	}
	delete(d.tracked, path)
	d.mu.Unlock()

	fmt.Fprintf(d.out, "[%s] Card removed: %s\n", term.Ts(), path)
}
