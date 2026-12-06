package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wdphoto/cardBot/analyze"
	"github.com/wdphoto/cardBot/cardcopy"
	"github.com/wdphoto/cardBot/config"
	"github.com/wdphoto/cardBot/detect"
	"github.com/wdphoto/cardBot/fsutil"
	"github.com/wdphoto/cardBot/term"
)

// Exercise the actual app event loop, copy engine and presentation together.
// Normally we capture the colored renderer in memory. The optional PTY QA
// script puts stderr on a real synthetic terminal so the same test also
// exercises cursor hide/show and the real scanning spinner.
func TestCopyLifecycle_InterruptOwnsCleanup(t *testing.T) {
	for _, verify := range []string{config.VerifySize, config.VerifyFull} {
		t.Run(verify, func(t *testing.T) {
			var captured outputBuffer
			var out io.Writer = &captured
			style := term.Style{Color: true, Animate: true}
			pty := os.Getenv("CARDBOT_TEST_TERMINAL_FIXTURE") == "1"
			if pty {
				if !term.Detect(nil, nil, os.Stderr).Stderr {
					t.Fatal("terminal fixture requires a PTY on stderr")
				}
				out = os.Stderr
				style = term.StyleFor(true, true, false, false)
			}
			const day = "2026-03-08"
			first := []byte("completed fixture photo")
			// For size verification, cancel while streaming a file larger
			// than the reader's cancellation threshold. For full mode, the
			// last source read has finished but read-back has not yet begun.
			second := bytes.Repeat([]byte("b"), 5*1024*1024)
			if verify == config.VerifyFull {
				second = []byte("fixture pending full read-back")
			}
			cardPath, destination := t.TempDir(), t.TempDir()
			if err := os.Mkdir(filepath.Join(cardPath, "DCIM"), 0700); err != nil {
				t.Fatal(err)
			}
			for name, data := range map[string][]byte{"first.JPG": first, "second.JPG": second} {
				if err := os.WriteFile(filepath.Join(cardPath, "DCIM", name), data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			destDir := filepath.Join(destination, day)
			if err := os.Mkdir(destDir, 0700); err != nil {
				t.Fatal(err)
			}
			const unrelated = "another operation owns this partial"
			otherPart := filepath.Join(destDir, "unrelated.JPG.part")
			if err := os.WriteFile(otherPart, []byte(unrelated), 0600); err != nil {
				t.Fatal(err)
			}
			ownPart := filepath.Join(destDir, "second.JPG.part")
			cfg := config.Defaults()
			cfg.Destination.Path = destination
			cfg.Advanced.VerifyMode = verify
			cfg.Advanced.BufferSizeKB = 64
			fd := newFakeDetector()
			scanStarted := make(chan struct{})
			captureTime := time.Date(2026, 3, 8, 12, 0, 0, 0, time.Local)
			analysis := &analyze.Result{
				FileCount: 2, PhotoCount: 2, TotalSize: int64(len(first) + len(second)),
				FileDates:     map[string]string{"first.JPG": day, "second.JPG": day},
				FileDateTimes: map[string]time.Time{"first.JPG": captureTime, "second.JPG": captureTime.Add(time.Second)},
				Groups:        []analyze.DateGroup{{Date: day, FileCount: 2, Size: int64(len(first) + len(second)), Extensions: []string{"JPG"}}},
			}
			inFlight := make(chan error, 1)
			type outcome struct {
				result *cardcopy.Result
				err    error
			}
			returned := make(chan outcome, 1)
			a := New(Config{
				Cfg: cfg, UI: term.NewPresentation(out, style),
				newDetector: func() cardDetector { return fd },
				newAnalyzer: func(*fsutil.Source) cardAnalyzer {
					close(scanStarted)
					return &fakeAnalyzer{result: analysis}
				},
				runCopy: func(ctx context.Context, opts cardcopy.Options, progress cardcopy.ProgressFunc) (*cardcopy.Result, error) {
					delayed, interrupted := false, false
					result, err := cardcopy.Run(ctx, opts, func(p cardcopy.Progress) {
						progress(p)
						if p.FilesDone != 1 || p.CurrentFile != "second.JPG" {
							return
						}
						if p.BytesInFlight == 0 && !delayed {
							delayed = true
							// Pass both real progress sampling intervals before
							// the first read of the second file. The channel below,
							// not a timing race, controls the interruption point.
							timer := time.NewTimer(2 * time.Second)
							defer timer.Stop()
							select {
							case <-ctx.Done():
							case <-timer.C:
							}
						}
						if p.BytesInFlight > 0 && !interrupted {
							interrupted = true
							info, statErr := os.Stat(ownPart)
							if statErr == nil && !info.Mode().IsRegular() {
								statErr = fmt.Errorf("copy does not own a regular partial")
							}
							if statErr == nil && verify == config.VerifyFull && p.BytesInFlight != int64(len(second)) {
								statErr = fmt.Errorf("cancel before read-back at %d of %d bytes", p.BytesInFlight, len(second))
							}
							inFlight <- statErr
							<-ctx.Done()
						}
					})
					returned <- outcome{result, err}
					return result, err
				},
			})
			ctx, cancel := context.WithCancel(context.Background())
			finished := make(chan struct{})
			var runErr error
			defer cancel()
			t.Cleanup(a.stopScanning)
			a.StartScanning()
			if pty && style.Animate && (a.spinner == nil || !a.spinner.Active()) {
				t.Fatal("fixture did not start the real terminal spinner")
			}
			go func() {
				runErr = a.Run(ctx)
				close(finished)
			}()
			t.Cleanup(func() {
				cancel()
				select {
				case <-finished:
				case <-time.After(10 * time.Second):
					t.Error("fixture session did not stop")
				}
			})
			fd.events <- detect.Event{Card: &detect.Card{Path: cardPath, Name: "FIXTURE", Brand: "Nikon"}}
			select {
			case <-scanStarted:
			case <-time.After(5 * time.Second):
				t.Fatal("fixture scan did not start")
			}
			a.scanWG.Wait()
			a.inputChan <- "a"
			select {
			case err := <-inFlight:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("fixture did not reach the owned partial")
			}
			cancel()
			select {
			case <-finished:
				if runErr != nil {
					t.Fatal(runErr)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("session did not stop after copy cancellation")
			}
			select {
			case got := <-returned:
				if !errors.Is(got.err, context.Canceled) || got.result == nil || got.result.FilesCopied != 1 || got.result.BytesCopied != int64(len(first)) {
					t.Fatalf("copy result=%+v err=%v", got.result, got.err)
				}
				if verify == config.VerifyFull && !strings.Contains(got.err.Error(), "verification failed") {
					t.Fatalf("expected cancellation at read-back, got %v", got.err)
				}
			default:
				t.Fatal("shutdown returned before copy worker completed")
			}
			for path, want := range map[string][]byte{
				filepath.Join(destDir, "first.JPG"):           first,
				otherPart:                                     []byte(unrelated),
				filepath.Join(cardPath, "DCIM", "first.JPG"):  first,
				filepath.Join(cardPath, "DCIM", "second.JPG"): second,
			} {
				got, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(got, want) {
					t.Fatalf("fixture changed: %s (%v)", path, err)
				}
			}
			for _, path := range []string{ownPart, filepath.Join(destDir, "second.JPG"), filepath.Join(cardPath, ".cardbot")} {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("cancelled operation left %s: %v", path, err)
				}
			}
			if a.currentPhase() != phaseShuttingDown || a.spinner != nil || !fd.stopped.Load() {
				t.Fatal("session did not restore its terminal/detector lifecycle")
			}
			if !pty {
				got := captured.String()
				if !strings.Contains(got, "\r") || !strings.Contains(got, "Copying  1/2") || !strings.HasSuffix(got, "\nShutting down...\n") {
					t.Fatalf("missing progress or final shutdown: %q", got)
				}
			}
		})
	}
}
