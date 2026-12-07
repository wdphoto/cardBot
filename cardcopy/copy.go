// Package cardcopy turns a DCIM tree into a destination plan and executes it.
// It writes destination files and reports counts; the caller owns card history.
package cardcopy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/wdphoto/cardBot/config"
	"github.com/wdphoto/cardBot/fsutil"
)

// ErrDestinationConflict is returned when a planned destination already exists
// but cannot be safely treated as the same file.
var ErrDestinationConflict = errors.New("destination conflict")

var ErrInvalidCopyOptions = errors.New("invalid copy options")

// ProgressFunc is called periodically during the copy with current stats.
type ProgressFunc func(stats Progress)

// Progress holds real-time copy stats for the callback.
type Progress struct {
	FilesDone     int
	FilesTotal    int
	BytesDone     int64 // Completed files, including accepted skips.
	BytesInFlight int64 // Read from the current file; not yet published.
	BytesTotal    int64
	CurrentFile   string       // relative destination path being copied
	SourceFile    string       // relative source path (for dry-run rename preview)
	Preview       *PlannedFile // exact planned file, only during dry-run; a callback-owned copy
	SmoothedBPS   float64      // EMA-smoothed progress in bytes per second; starts at zero
	ETASeconds    float64      // estimated seconds remaining (-1 if not yet available)
}

// Result holds the final outcome of a copy operation.
// On a cancelled or failed copy, FilesCopied/BytesCopied reflect files that
// completed successfully before the interruption.
type Result struct {
	FilesCopied  int
	FilesSkipped int
	BytesCopied  int64
	BytesSkipped int64
	Elapsed      time.Duration
	DestPath     string
	Warnings     []string // Advisory diagnostics only; inventory errors are fatal.
	VerifyMethod string   // Verification method used: "size" or "full"
	EmptyReason  string   // empty_card or no_matches, for an empty successful plan.
	DryRun       bool     // plan counts, not actual completed publications.
}

// Options configures the copy operation.
type Options struct {
	Source        *fsutil.Source                        // Optional identity from analysis; otherwise acquire at planning.
	CardPath      string                                // Source card mount point
	DestBase      string                                // Base destination directory (e.g. ~/Pictures/cardBot)
	BufferKB      int                                   // Copy buffer size in KB (default 256)
	DryRun        bool                                  // If true, walk and report but don't copy
	FileDates     map[string]string                     // EXIF dates: relative path from DCIM → "YYYY-MM-DD"
	FileDateTimes map[string]time.Time                  // EXIF capture times: relative path from DCIM → timestamp
	Filter        func(relPath string, ext string) bool // Initial selection; a sidecar follows its primary's selection.
	NamingMode    string                                // "original" (default) or "timestamp"
	VerifyMode    string                                // "size" (default) or "full" (byte-level read-back)
}

// Plan describes the copy work to be performed after walking the card and
// resolving destination paths. TotalBytes includes planned skips (work to
// account for); BytesRequired counts only bytes that need new space.
// Planning may read existing payloads in full verification mode but never writes.
type Plan struct {
	source         *fsutil.Source
	destination    destinationLocation
	Options        Options
	Files          []PlannedFile
	InventoryFiles int // all regular DCIM files before selection
	TotalBytes     int64
	BytesRequired  int64
	Warnings       []string
	VerifyMethod   string
}

// PlannedFile is one source file and its resolved destination. SourceRelPath
// starts below DCIM. DestRelPath is the name below the date folder (used in
// rename previews); DestPath includes the base directory and date folder.
type PlannedFile struct {
	SourcePath    string
	SourceRelPath string
	DestRelPath   string
	DestPath      string
	Size          int64
	Date          string
	CaptureTime   time.Time
	Action        PlannedAction
}

// PlannedAction describes how Execute should handle a planned file.
type PlannedAction string

const (
	ActionCopy          PlannedAction = "copy"
	ActionSkipSizeMatch PlannedAction = "skip-size-match"
	ActionSkipIdentical PlannedAction = "skip-identical"
)

// fileEntry holds a file to be copied.
type fileEntry struct {
	srcPath     string // absolute source path on card
	relPath     string // relative path from DCIM (e.g. "100NIKON/DSC_0001.NEF")
	size        int64
	date        string    // YYYY-MM-DD for folder grouping
	captureTime time.Time // EXIF capture time (fallback: mtime)
	selected    bool      // selected by the requested copy filter
	ext         string    // uppercase extension without the leading dot
	assetKey    string    // normalized directory + basename without extension
}

var sidecarExts = map[string]bool{
	"XMP": true, "WAV": true, "THM": true, "LRV": true, "AAE": true,
}

// Run is the entry point for both previews and real ingests: they use the
// same PlanCopy, so filters and names are resolved by the same code. If a
// transfer fails, the accompanying Result counts files completed before it stopped.
func Run(ctx context.Context, opts Options, onProgress ProgressFunc) (*Result, error) {
	plan, err := PlanCopy(ctx, opts)
	if err != nil {
		return &Result{DestPath: strings.TrimSpace(opts.DestBase)}, err
	}
	return Execute(ctx, plan, onProgress)
}

// PlanCopy walks the card, applies filters and naming rules, and resolves every
// destination path before any file is written.
func PlanCopy(ctx context.Context, opts Options) (*Plan, error) {
	if opts.BufferKB <= 0 {
		opts.BufferKB = 256
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if opts.NamingMode == "" {
		opts.NamingMode = config.NamingOriginal
	}
	if opts.VerifyMode == "" {
		opts.VerifyMode = config.VerifySize
	}
	naming, ok := config.ParseNamingMode(opts.NamingMode)
	if !ok {
		return nil, fmt.Errorf("%w: unsupported naming mode %q", ErrInvalidCopyOptions, opts.NamingMode)
	}
	verify, ok := config.ParseVerifyMode(opts.VerifyMode)
	if !ok {
		return nil, fmt.Errorf("%w: unsupported verify mode %q", ErrInvalidCopyOptions, opts.VerifyMode)
	}
	opts.NamingMode, opts.VerifyMode = naming, verify
	cardPath, destBase, err := normalizeCopyRoots(opts.CardPath, opts.DestBase)
	if err != nil {
		return nil, err
	}
	opts.CardPath = cardPath
	opts.DestBase = destBase

	// Planning must not create the destination. When it exists, inspect it
	// through a directory handle so descendant symlinks cannot escape it.
	source := opts.Source
	if source == nil {
		source, err = fsutil.IdentifySource(cardPath)
		if err != nil {
			return nil, err
		}
	}
	sourceRoot, err := source.Open()
	if err != nil {
		return nil, err
	}
	defer sourceRoot.Close()
	sourceInfo, err := sourceRoot.Stat(".")
	if err != nil {
		return nil, fmt.Errorf("inspecting source card: %w", err)
	}
	destination, destRoot, err := planDestination(destBase, sourceInfo)
	if err != nil {
		return nil, err
	}
	if destRoot != nil {
		defer destRoot.Close()
	}

	// Build EXIF lookups from analyze result if available.
	var exifDates map[string]string
	var exifDateTimes map[string]time.Time
	exifDates = opts.FileDates
	exifDateTimes = opts.FileDateTimes

	// --- Phase 1: Collect files ---
	var files []fileEntry
	var totalBytes int64
	var selectedFiles int

	err = fsutil.WalkDCIM(ctx, sourceRoot, func(path, rel string, info fs.FileInfo) error {

		// Record selective-copy eligibility, but retain every file in the list.
		// Timestamp sequence assignment is based on the complete card so a file
		// receives the same name in all/photos/videos/selects modes.
		ext := strings.ToUpper(strings.TrimPrefix(filepath.Ext(rel), "."))
		selected := true
		if opts.Filter != nil {
			if !opts.Filter(rel, ext) {
				selected = false
			}
		}

		// Use EXIF date/time if available, fall back to mtime.
		captureTime := info.ModTime()
		if exifDateTime, ok := exifDateTimes[rel]; ok && !exifDateTime.IsZero() {
			captureTime = exifDateTime
		}
		date := captureTime.Format("2006-01-02")
		if exifDate, ok := exifDates[rel]; ok {
			date = exifDate
		}

		files = append(files, fileEntry{
			srcPath:     filepath.Join(sourceRoot.Name(), path),
			relPath:     rel,
			size:        info.Size(),
			date:        date,
			captureTime: captureTime,
			selected:    selected,
			ext:         ext,
			assetKey:    assetKey(rel),
		})
		return nil
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("walking DCIM: %w", err)
	}

	// Promote sidecars into the selection and metadata of their primary media.
	// RAW+JPEG pairs and their companions intentionally share one asset key.
	type assetState struct {
		selected    bool
		captureTime time.Time
		date        string
		hasPrimary  bool
	}
	assets := make(map[string]*assetState)
	for i := range files {
		f := &files[i]
		if sidecarExts[f.ext] {
			continue
		}
		state := assets[f.assetKey]
		if state == nil {
			state = &assetState{}
			assets[f.assetKey] = state
		}
		state.selected = state.selected || f.selected
		if !state.hasPrimary || f.captureTime.Before(state.captureTime) {
			state.captureTime = f.captureTime
			state.date = f.date
		}
		state.hasPrimary = true
	}
	for i := range files {
		f := &files[i]
		// Every member uses the earliest primary's date/stem, even when
		// that primary is filtered out. Only sidecars inherit selection.
		if state := assets[f.assetKey]; state != nil {
			f.captureTime = state.captureTime
			f.date = state.date
			if sidecarExts[f.ext] {
				f.selected = state.selected
			}
		}
		if f.selected {
			selectedFiles++
			totalBytes += f.size
		}
	}

	// Number assets in capture-time order. For tied timestamps (common in a
	// burst), path order is reproducible even when actual shot order is unknown.
	sortFilesByCaptureTime(files)

	fullVerify := opts.VerifyMode == "full"
	verifyMethod := "size"
	if fullVerify {
		verifyMethod = "full"
	}

	plan := &Plan{
		source:         source,
		destination:    destination,
		Options:        opts,
		Files:          make([]PlannedFile, 0, len(files)),
		InventoryFiles: len(files),
		TotalBytes:     totalBytes,
		VerifyMethod:   verifyMethod,
	}
	if selectedFiles == 0 {
		if err := source.Check(); err != nil {
			return nil, err
		}
		return plan, nil
	}

	// Compute rename mappings for progress reporting and dry-run preview.
	namingMode := isTimestampMode(opts.NamingMode)
	assetSequence := make(map[string]int, len(files))
	for i := range files {
		key := files[i].assetKey
		if _, ok := assetSequence[key]; !ok {
			assetSequence[key] = len(assetSequence) + 1
		}
	}
	// Pre-compute all destination paths for dry-run and progress reporting.
	seenDest := make(map[string]string, len(files))
	for i := range files {
		f := &files[i]
		seq := assetSequence[f.assetKey]
		if !f.selected {
			continue
		}
		destRelPath := f.relPath
		if namingMode {
			destRelPath = renamedRelativePath(f.relPath, f.captureTime, seq, SequenceDigits)
		}
		destPath, err := safeDestPath(opts.DestBase, f.date, destRelPath)
		if err != nil {
			return nil, err
		}
		if other, ok := seenDest[destPath]; ok {
			return nil, fmt.Errorf("%w: duplicate destination path %s for %s and %s", ErrDestinationConflict, destPath, other, f.relPath)
		}
		seenDest[destPath] = f.relPath

		planned := PlannedFile{
			SourcePath:    f.srcPath,
			SourceRelPath: f.relPath,
			DestRelPath:   destRelPath,
			DestPath:      destPath,
			Size:          f.size,
			Date:          f.date,
			CaptureTime:   f.captureTime,
			Action:        ActionCopy,
		}
		action, actionErr := classifyDestination(ctx, sourceRoot, destRoot, planned, fullVerify, opts.BufferKB)
		if actionErr != nil {
			return nil, actionErr
		}
		planned.Action = action
		if planned.Action == ActionCopy {
			plan.BytesRequired += f.size
		}
		plan.Files = append(plan.Files, planned)
	}

	if err := source.Check(); err != nil {
		return nil, err
	}
	return plan, nil
}

func assetKey(relPath string) string {
	ext := filepath.Ext(relPath)
	stem := strings.TrimSuffix(filepath.Clean(relPath), ext)
	return strings.ToLower(stem)
}

// Execute previews the plan or applies it one file at a time. Publication is
// per file, not per card: cancellation leaves earlier completed files in place.
// On a retry, planning can classify those destinations as skips.
func Execute(ctx context.Context, plan *Plan, onProgress ProgressFunc) (*Result, error) {
	return execute(ctx, plan, onProgress, time.Now)
}

func execute(ctx context.Context, plan *Plan, onProgress ProgressFunc, now func() time.Time) (*Result, error) {
	if plan == nil {
		return nil, fmt.Errorf("copy plan is required")
	}
	opts := plan.Options
	if err := ctx.Err(); err != nil {
		return &Result{DestPath: opts.DestBase}, err
	}
	if plan.source == nil {
		return nil, fmt.Errorf("source must be resolved by PlanCopy before execution")
	}
	sourceRoot, err := plan.source.Open()
	if err != nil {
		return nil, err
	}
	defer sourceRoot.Close()
	if len(plan.Files) == 0 {
		if err := plan.source.Check(); err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		reason := "no_matches"
		if plan.InventoryFiles == 0 {
			reason = "empty_card"
		}
		return &Result{DestPath: opts.DestBase, Warnings: plan.Warnings, VerifyMethod: plan.VerifyMethod, EmptyReason: reason, DryRun: opts.DryRun}, nil
	}

	if opts.DryRun {
		// Report all mappings via progress callback for dry-run preview.
		if onProgress != nil {
			for i, f := range plan.Files {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				preview := f
				onProgress(Progress{
					FilesDone:   i,
					FilesTotal:  len(plan.Files),
					BytesDone:   0,
					BytesTotal:  plan.TotalBytes,
					CurrentFile: f.DestRelPath,
					SourceFile:  f.SourceRelPath,
					Preview:     &preview,
				})
			}
		}
		filesCopied, filesSkipped := 0, 0
		var bytesCopied, bytesSkipped int64
		for _, f := range plan.Files {
			if f.Action == ActionCopy {
				filesCopied++
				bytesCopied += f.Size
			} else {
				filesSkipped++
				bytesSkipped += f.Size
			}
		}
		if err := plan.source.Check(); err != nil {
			return nil, err
		}
		return &Result{
			FilesCopied:  filesCopied,
			FilesSkipped: filesSkipped,
			BytesCopied:  bytesCopied,
			BytesSkipped: bytesSkipped,
			DestPath:     opts.DestBase,
			Warnings:     plan.Warnings,
			VerifyMethod: plan.VerifyMethod,
			DryRun:       true,
		}, nil
	}

	if opts.DestBase != plan.destination.basePath {
		return nil, fmt.Errorf("destination path changed after planning")
	}
	destRoot, err := plan.destination.open()
	if err != nil {
		return nil, err
	}
	defer destRoot.Close()

	// --- Disk space check ---
	// If we can query free space and it's clearly insufficient, fail fast.
	// Only count files that will actually be written; existing same-size files
	// are skipped during copy and do not require additional destination space.
	if free, ok := diskFreeBytes(opts.DestBase); ok && free < plan.BytesRequired {
		return nil, fmt.Errorf("not enough space on destination: need %s, only %s free",
			fsutil.FormatBytes(plan.BytesRequired), fsutil.FormatBytes(free))
	}

	// --- Phase 2: Copy ---
	fullVerify := opts.VerifyMode == "full"
	verifyMethod := "size"
	if fullVerify {
		verifyMethod = "full"
	}
	buf := make([]byte, opts.BufferKB*1024)
	var bytesDone int64
	var filesDone int
	var filesSkipped int
	var bytesSkipped int64
	start := time.Now()

	// The copy worker owns all callbacks. Only update bytesDone/filesDone
	// after publication (or an accepted skip); stream samples are provisional.
	tracker := newThroughputTracker()
	tracker.start(now(), 0)
	report := func(at time.Time, name string, inFlight int64) {
		observed := bytesDone + inFlight
		bps := tracker.sample(at, observed)
		onProgress(Progress{FilesDone: filesDone, FilesTotal: len(plan.Files),
			BytesDone: bytesDone, BytesInFlight: inFlight, BytesTotal: plan.TotalBytes,
			CurrentFile: name, SmoothedBPS: bps, ETASeconds: tracker.eta(plan.TotalBytes - observed)})
	}

	for i := range plan.Files {
		// Check for cancellation before each file.
		select {
		case <-ctx.Done():
			return partialResult(filesDone, filesSkipped, bytesDone, bytesSkipped, start, opts.DestBase, verifyMethod), ctx.Err()
		default:
		}

		if err := plan.source.Check(); err != nil {
			return partialResult(filesDone, filesSkipped, bytesDone, bytesSkipped, start, opts.DestBase, verifyMethod), err
		}
		f := &plan.Files[i]
		if f.Action != ActionCopy {
			// A plan is a snapshot, not proof that the destination is still
			// present, contained, or identical when execution reaches it.
			action, err := classifyDestination(ctx, sourceRoot, destRoot, *f, fullVerify, opts.BufferKB)
			if err == nil && action != f.Action {
				err = fmt.Errorf("%w: %s changed after planning", ErrDestinationConflict, f.DestPath)
			}
			if err != nil {
				return partialResult(filesDone, filesSkipped, bytesDone, bytesSkipped, start, opts.DestBase, verifyMethod), err
			}
			filesSkipped++
			bytesSkipped += f.Size
			bytesDone += f.Size
			filesDone++
			continue
		}

		var onRead func(int64)
		if onProgress != nil {
			at := now()
			report(at, f.DestRelPath, 0)
			onRead = sampleReads(at, now, func(at time.Time, n int64) {
				report(at, f.DestRelPath, min(n, f.Size))
			})
		}

		if err := copyFileCtx(ctx, sourceRoot, destRoot, *f, buf, onRead, fullVerify); err != nil {
			return partialResult(filesDone, filesSkipped, bytesDone, bytesSkipped, start, opts.DestBase, verifyMethod),
				fmt.Errorf("copying %s: %w", f.SourceRelPath, err)
		}

		bytesDone += f.Size
		filesDone++
	}

	if err := plan.source.Check(); err != nil {
		return partialResult(filesDone, filesSkipped, bytesDone, bytesSkipped, start, opts.DestBase, verifyMethod), err
	}
	// Final progress is sent only after every file was accounted for.
	if onProgress != nil {
		report(now(), "", 0)
	}

	return &Result{
		FilesCopied:  filesDone - filesSkipped,
		FilesSkipped: filesSkipped,
		BytesCopied:  bytesDone - bytesSkipped,
		BytesSkipped: bytesSkipped,
		Elapsed:      time.Since(start),
		DestPath:     opts.DestBase,
		Warnings:     plan.Warnings,
		VerifyMethod: verifyMethod,
	}, nil
}

func normalizeCopyRoots(cardPath, destBase string) (string, string, error) {
	// Reject blank input without stripping significant spaces from filesystem names.
	if strings.TrimSpace(cardPath) == "" {
		return "", "", fmt.Errorf("card path is required")
	}
	if strings.TrimSpace(destBase) == "" {
		return "", "", fmt.Errorf("destination path is required")
	}

	cardRoot, err := pathForComparison(cardPath)
	if err != nil {
		return "", "", fmt.Errorf("resolving card path: %w", err)
	}
	destRoot, err := pathForComparison(destBase)
	if err != nil {
		return "", "", fmt.Errorf("resolving destination path: %w", err)
	}

	if isSameOrWithin(cardRoot, destRoot) {
		return "", "", fmt.Errorf("%w: destination %s is inside source card %s", ErrDestinationConflict, destRoot, cardRoot)
	}
	return cardRoot, destRoot, nil
}

func pathForComparison(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return resolveSymlinksBestEffort(filepath.Clean(abs)), nil
}

func resolveSymlinksBestEffort(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return filepath.Clean(resolved)
	}

	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			rel, relErr := filepath.Rel(dir, path)
			if relErr != nil {
				return filepath.Clean(resolved)
			}
			return filepath.Clean(filepath.Join(resolved, rel))
		}
		next := filepath.Dir(dir)
		if next == dir {
			return filepath.Clean(path)
		}
	}
}

func isSameOrWithin(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func safeDestPath(destBase, date, relPath string) (string, error) {
	destPath := filepath.Clean(filepath.Join(destBase, date, relPath))
	if !isSameOrWithin(destBase, destPath) {
		return "", fmt.Errorf("%w: refusing to write outside destination: %s", ErrDestinationConflict, destPath)
	}
	return destPath, nil
}

// partialResult builds a Result from in-progress counters.
func partialResult(files, skipped int, bytes, bytesSkipped int64, start time.Time, dest, verifyMethod string) *Result {
	return &Result{
		FilesCopied:  files - skipped,
		FilesSkipped: skipped,
		BytesCopied:  bytes - bytesSkipped,
		BytesSkipped: bytesSkipped,
		Elapsed:      time.Since(start),
		DestPath:     dest,
		VerifyMethod: verifyMethod,
	}
}

// destinationRelative rejects paths outside the configured root even if a caller
// supplies or modifies a Plan directly. os.Root enforces filesystem containment.
func destinationRelative(root *os.Root, path string) (string, error) {
	rel, err := filepath.Rel(root.Name(), path)
	if err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("%w: refusing to access outside destination: %s", ErrDestinationConflict, path)
	}
	return rel, nil
}

func classifyDestination(ctx context.Context, sourceRoot, root *os.Root, f PlannedFile, fullVerify bool, bufferKB int) (PlannedAction, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if root == nil {
		return ActionCopy, nil // destination does not exist yet
	}
	rel, err := destinationRelative(root, f.DestPath)
	if err != nil {
		return "", err
	}
	info, err := root.Lstat(rel)
	if err != nil {
		if os.IsNotExist(err) {
			return ActionCopy, nil
		}
		return "", fmt.Errorf("inspecting destination %s: %w", f.DestPath, destinationPathError(err))
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%w: %s is not a regular file", ErrDestinationConflict, f.DestPath)
	}
	if info.Size() != f.Size {
		return "", fmt.Errorf("%w: %s exists with size %d; source size is %d", ErrDestinationConflict, f.DestPath, info.Size(), f.Size)
	}
	// Do not credit a stale size match from the plan. Lstat also rejects a
	// source that has become a symlink. Size mode never reads the payload.
	if !fullVerify {
		source, err := sourceRoot.Lstat(filepath.Join("DCIM", f.SourceRelPath))
		if err != nil {
			return "", fmt.Errorf("checking source for size skip %s: %w", f.SourceRelPath, err)
		}
		if !source.Mode().IsRegular() || source.Size() != f.Size {
			return "", fmt.Errorf("source %s changed since planning; cannot skip", f.SourceRelPath)
		}
		return ActionSkipSizeMatch, nil
	}
	src, err := sourceRoot.Open(filepath.Join("DCIM", f.SourceRelPath))
	if err != nil {
		return "", fmt.Errorf("opening source: %w", err)
	}
	defer src.Close()
	dst, err := root.Open(rel)
	if err != nil {
		return "", fmt.Errorf("opening destination: %w", err)
	}
	defer dst.Close()
	buf := make([]byte, bufferKB*1024)
	if err := verifyBytes(ctx, src, dst, buf); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("%w: could not verify %s against source: %w", ErrDestinationConflict, f.DestPath, err)
	}
	return ActionSkipIdentical, nil
}

// copyFileCtx pins a contained parent directory for every operation on the
// partial/final file, including verification, cleanup, and no-replace commit.
func copyFileCtx(ctx context.Context, sourceRoot, root *os.Root, f PlannedFile, buf []byte, onRead func(int64), fullVerify bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	rel, err := destinationRelative(root, f.DestPath)
	if err != nil {
		return err
	}
	if err := root.MkdirAll(filepath.Dir(rel), 0755); err != nil {
		return err
	}
	dir, err := root.OpenRoot(filepath.Dir(rel))
	if err != nil {
		return err
	}
	defer dir.Close()
	src, err := sourceRoot.Open(filepath.Join("DCIM", f.SourceRelPath))
	if err != nil {
		return err
	}
	defer src.Close()
	return copyToDir(ctx, dir, filepath.Base(rel), src, f.Size, buf, onRead, fullVerify)
}

// copyToDir publishes only a complete, synced, and (in full mode) verified file.
// src is seekable so verification rereads the same open source after copying.
func copyToDir(ctx context.Context, dir *os.Root, dst string, src io.ReadSeeker, srcSize int64, buf []byte, onRead func(int64), fullVerify bool) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Never truncate or remove a pre-existing partial: another copy may own it.
	partPath := dst + ".part"
	df, err := dir.OpenFile(partPath, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%w: partial file already exists: %w", ErrDestinationConflict, err)
		}
		return err
	}
	defer func() {
		if err != nil {
			df.Close()
			dir.Remove(partPath)
		}
	}()

	n, err := copyStream(ctx, df, src, buf, onRead)
	if err != nil {
		return err
	}

	if n != srcSize {
		return fmt.Errorf("size mismatch: wrote %d, expected %d", n, srcSize)
	}

	if err := df.Sync(); err != nil {
		return fmt.Errorf("sync: %w", err)
	}

	if fullVerify {
		if _, err := src.Seek(0, io.SeekStart); err != nil {
			return fmt.Errorf("rewinding source: %w", err)
		}
		if _, err := df.Seek(0, io.SeekStart); err != nil {
			return fmt.Errorf("rewinding partial file: %w", err)
		}
		if err := verifyBytes(ctx, src, df, buf); err != nil {
			return fmt.Errorf("verification failed: %w", err)
		}
	}
	if err := df.Close(); err != nil {
		return fmt.Errorf("close: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	if err := commitNoReplace(dir, partPath, dst); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%w: %s was created after planning", ErrDestinationConflict, dst)
		}
		return fmt.Errorf("committing destination: %w", err)
	}

	return nil
}

// sortFilesByCaptureTime sorts files chronologically by capture time.
// Falls back to lexicographic path order if capture times are equal.
func sortFilesByCaptureTime(files []fileEntry) {
	sort.SliceStable(files, func(i, j int) bool {
		if files[i].captureTime.Equal(files[j].captureTime) {
			return files[i].relPath < files[j].relPath
		}
		return files[i].captureTime.Before(files[j].captureTime)
	})
}

// verifyBytes reads source and destination files simultaneously and compares
// them byte-for-byte. Returns nil if identical, an error on any mismatch.
// ReadFull keeps the two streams aligned: a legal short Read on one side
// doesn't mean the other file is longer. Matching short final blocks are
// valid too. No hash is stored; the first difference ends the comparison.
// Cancellation is checked between block reads, not during blocked device I/O.
func verifyBytes(ctx context.Context, src, dst io.Reader, buf []byte) error {
	// Split the buffer for simultaneous reads.
	half := len(buf) / 2
	if half < 4096 {
		half = 4096
		buf = make([]byte, half*2)
	}
	srcBuf := buf[:half]
	dstBuf := buf[half : half*2]

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		sn, sErr := io.ReadFull(src, srcBuf)
		if err := ctx.Err(); err != nil {
			return err
		}
		dn, dErr := io.ReadFull(dst, dstBuf)
		if err := ctx.Err(); err != nil {
			return err
		}

		if sn != dn {
			return fmt.Errorf("byte count mismatch at offset: source read %d, destination read %d", sn, dn)
		}

		// Compare the bytes we read.
		if !bytes.Equal(srcBuf[:sn], dstBuf[:dn]) {
			return fmt.Errorf("content mismatch detected")
		}

		// Both reached EOF — files match.
		if sErr == io.EOF && dErr == io.EOF {
			return nil
		}
		if sErr == io.ErrUnexpectedEOF && dErr == io.ErrUnexpectedEOF {
			// Final partial block matched above; done.
			return nil
		}

		// One EOF'd but the other didn't.
		if sErr != nil && sErr != io.ErrUnexpectedEOF {
			if sErr == io.EOF {
				return fmt.Errorf("source shorter than destination")
			}
			return fmt.Errorf("reading source: %w", sErr)
		}
		if dErr != nil && dErr != io.ErrUnexpectedEOF {
			if dErr == io.EOF {
				return fmt.Errorf("destination shorter than source")
			}
			return fmt.Errorf("reading destination: %w", dErr)
		}
	}
}
