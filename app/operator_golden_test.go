package app

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/wdphoto/cardBot/analyze"
	"github.com/wdphoto/cardBot/cardcopy"
	"github.com/wdphoto/cardBot/config"
	"github.com/wdphoto/cardBot/dotfile"
	"github.com/wdphoto/cardBot/fsutil"
	"github.com/wdphoto/cardBot/term"
)

var updateOperatorGolden = flag.Bool("update", false, "update operator-view golden files")

type snapshotAnalyzer struct {
	*fakeAnalyzer
	progress analyze.ProgressFunc
}

func (a *snapshotAnalyzer) OnProgress(fn analyze.ProgressFunc) { a.progress = fn }
func (a *snapshotAnalyzer) Analyze(ctx context.Context) (*analyze.Result, error) {
	a.progress(a.result.FileCount)
	return a.fakeAnalyzer.Analyze(ctx)
}

// The snapshot records real render calls with fixture scan/copy results.
// A quoted line preserves ANSI, CR, newlines and spacing without interpreting
// control bytes in the source file. The separate PTY test covers real spinners.
func TestOperatorViewGolden(t *testing.T) {
	const stamp = "2026-01-02T03:04:05"
	const totalBytes = 16 * 1024 * 1024
	for _, color := range []bool{false, true} {
		name := "plain"
		if color {
			name = "color"
		}
		t.Run(name, func(t *testing.T) {
			a, _, card := newLifecycleApp(t, func(_ context.Context, _ cardcopy.Options, progress cardcopy.ProgressFunc) (*cardcopy.Result, error) {
				progress(cardcopy.Progress{FilesDone: 100, FilesTotal: 100, BytesDone: totalBytes, BytesTotal: totalBytes, SmoothedBPS: totalBytes / 2})
				return &cardcopy.Result{FilesCopied: 100, BytesCopied: totalBytes, Elapsed: 2 * time.Second, VerifyMethod: config.VerifyFull}, nil
			})
			var out outputBuffer
			a.ui = term.NewPresentation(&out, term.Style{Color: color, Animate: color})
			a.dryRun = false
			a.cfg.Advanced.VerifyMode = config.VerifyFull
			a.writeDotfile = func(context.Context, dotfile.WriteOptions) error { return nil }
			card.Brand = "Nikon"
			card.TotalBytes, card.UsedBytes = 32*1024*1024, totalBytes
			result := &analyze.Result{
				FileCount: 100, PhotoCount: 98, VideoCount: 2, Starred: 3, TotalSize: totalBytes,
				Bodies: []string{"NIKON Z 9"}, Lenses: []string{"NIKKOR Z 24-70mm f/2.8 S"},
				Groups: []analyze.DateGroup{
					{Date: "2026-03-08", FileCount: 98, Size: 12 * 1024 * 1024, Extensions: []string{"NEF", "JPG"}},
					{Date: "2026-03-09", FileCount: 2, Size: 4 * 1024 * 1024, Extensions: []string{"MOV"}},
				},
			}
			a.newAnalyzer = func(*fsutil.Source) cardAnalyzer {
				return &snapshotAnalyzer{fakeAnalyzer: &fakeAnalyzer{result: result}}
			}
			a.StartScanning()
			a.phase = phaseAnalyzing
			scanned, err := a.analyzeCard(context.Background(), card.Source, a.ui.Timestamp(stamp))
			if err != nil {
				t.Fatal(err)
			}
			a.SetLastTS("")
			a.applyScan(context.Background(), card, a.scanID, scanned, nil, 350*time.Millisecond)
			a.SetLastTS("")
			a.handleCopyCmd(card, "all")
			a.handleCopyDone(waitOutcome(t, a))
			a.copyWG.Wait()

			// Normalize only host paths and the clock. The second copy-start
			// line may have a fresh timestamp if the wall clock ticked; keep
			// the continuation slot canonical but check either valid prefix.
			got := strings.ReplaceAll(out.String(), card.Path, "<CARD>")
			got = strings.ReplaceAll(got, a.cfg.Destination.Path, "<DEST>")
			got = strings.ReplaceAll(got, config.ContractPath(a.cfg.Destination.Path), "<DEST>")
			got = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}`).ReplaceAllString(got, stamp)
			var snapshot bytes.Buffer
			for _, line := range strings.SplitAfter(got, "\n") {
				const continuation = " Press [\\] to cancel\n"
				if strings.HasSuffix(line, continuation) {
					prefix := strings.TrimSuffix(line, continuation)
					if prefix != tsIndent && prefix != a.ui.Timestamp(stamp) {
						t.Fatalf("invalid copy continuation prefix: %q", prefix)
					}
					line = tsIndent + continuation
				}
				if line != "" {
					fmt.Fprintf(&snapshot, "%q\n", line)
				}
			}
			path := filepath.Join("testdata", "operator_"+name+".golden")
			if *updateOperatorGolden {
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, snapshot.Bytes(), 0644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(string(want), snapshot.String()); diff != "" {
				t.Errorf("operator view changed (-want +got):\n%s", diff)
			}
		})
	}
}
