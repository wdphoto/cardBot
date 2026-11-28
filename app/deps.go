package app

import (
	"context"
	"net/http"

	"github.com/wdphoto/cardBot/analyze"
	"github.com/wdphoto/cardBot/cardcopy"
	"github.com/wdphoto/cardBot/detect"
	"github.com/wdphoto/cardBot/dotfile"
	"github.com/wdphoto/cardBot/fsutil"
	"github.com/wdphoto/cardBot/update"
)

// cardDetector is the app-facing detector contract.
// A fake can send arrival/removal events into the real App.Run loop without
// polling host volumes or invoking an OS eject command.
type cardDetector interface {
	Start() error
	Stop()
	Events() <-chan detect.Event
	Eject(path string) error
	Remove(path string)
}

// cardAnalyzer is the app-facing analyzer contract.
type cardAnalyzer interface {
	SetWorkers(n int)
	OnProgress(fn analyze.ProgressFunc)
	Analyze(ctx context.Context) (*analyze.Result, error)
}

type detectorFactory func() cardDetector
type analyzerFactory func(source *fsutil.Source) cardAnalyzer
type copyRunner func(ctx context.Context, opts cardcopy.Options, onProgress cardcopy.ProgressFunc) (*cardcopy.Result, error)
type dotfileWriter func(opts dotfile.WriteOptions) error
type updateChecker func(ctx context.Context, client *http.Client, apiBase, repo, current string) (update.CheckResult, error)

var (
	defaultDetectorFactory detectorFactory = func() cardDetector { return detect.NewDetector() }
	defaultAnalyzerFactory analyzerFactory = func(source *fsutil.Source) cardAnalyzer { return analyze.NewForSource(source) }
	defaultCopyRunner      copyRunner      = cardcopy.Run
	defaultDotfileWriter   dotfileWriter   = dotfile.Write
	defaultUpdateChecker   updateChecker   = update.CheckLatest
)
