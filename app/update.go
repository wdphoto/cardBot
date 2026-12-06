package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/wdphoto/cardBot/cblog"
	"github.com/wdphoto/cardBot/term"
	"github.com/wdphoto/cardBot/update"
)

const (
	updateCheckTimeout = 5 * time.Second
	selfUpdateTimeout  = 60 * time.Second
)

// MaybeCheckForUpdate looks up a version for the foreground startup banner.
// An offline check need not stop ingest; only RunSelfUpdate requests installation.
func MaybeCheckForUpdate(logger *cblog.Logger, version string, checker updateChecker) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), updateCheckTimeout)
	defer cancel()
	res, err := checker(ctx, nil, update.DefaultAPIBase, update.DefaultRepo, version)
	if err != nil {
		if logger != nil {
			logger.Printf("Update check failed: %v", err)
		}
		return "", err
	}

	if res.Update {
		if logger != nil {
			logger.Printf("Update available: %s (current %s)", res.Latest, version)
		}
		return res.Latest, nil
	}
	if logger != nil {
		logger.Printf("Up to date (%s)", version)
	}
	return "", nil
}

// RunSelfUpdate performs a self-update to the latest version.
func RunSelfUpdate(version string, out io.Writer, ui *term.Presentation) int {
	execPath, err := os.Executable()
	if err != nil {
		ui.Printf("Error: could not determine executable path: %s\n", term.FriendlyErr(err))
		return 1
	}

	ui.Printf("%s Downloading update…\n", ui.Timestamp(term.Ts()))
	ctx, cancel := context.WithTimeout(context.Background(), selfUpdateTimeout)
	defer cancel()

	installed, err := update.SelfUpdate(ctx, nil, update.DefaultAPIBase, update.DefaultRepo, version, execPath)
	if err == nil {
		fmt.Fprintf(out, "[%s] Updated to %s\n", term.Ts(), installed)
		fmt.Fprintf(out, "[%s] Restart cardBot to use the new version.\n", term.Ts())
		return 0
	}

	if errors.Is(err, update.ErrAlreadyUpToDate) {
		fmt.Fprintf(out, "[%s] Already up to date (%s)\n", term.Ts(), version)
		return 0
	}

	ui.Printf("Error: %s\n", term.FriendlyErr(err))
	if isPermissionErr(err) {
		ui.Printf("Try: sudo %q self-update\n", execPath)
	}
	return 1
}

func isPermissionErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrPermission) {
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "permission denied")
}
