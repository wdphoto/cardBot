package cmd

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"github.com/wdphoto/cardBot/app"
	"github.com/wdphoto/cardBot/cblog"
	"github.com/wdphoto/cardBot/config"
	"github.com/wdphoto/cardBot/instance"
	"github.com/wdphoto/cardBot/pick"
	"github.com/wdphoto/cardBot/term"
	"github.com/wdphoto/cardBot/update"
)

// The startup seams keep the actual stream/setting order testable without a
// picker, process-list lookup, network connection or attached card.
type startupDeps struct {
	folder        func(context.Context, string) (string, error)
	other         func(context.Context, string, int) (bool, error)
	checkUpdate   func(context.Context, *cblog.Logger, string) (string, error)
	openLog       func(string) (*cblog.Logger, error)
	recordVersion func(string, string) error
	session       func(context.Context, app.Config, string) error
}

func defaultStartupDeps() startupDeps {
	return startupDeps{
		folder: pick.Folder,
		other:  instance.HasOtherInteractiveProcess,
		checkUpdate: func(ctx context.Context, logger *cblog.Logger, version string) (string, error) {
			return app.MaybeCheckForUpdate(ctx, logger, version, update.CheckLatest)
		},
		openLog:       cblog.Open,
		recordVersion: config.RecordVersion,
		session: func(ctx context.Context, settings app.Config, lastTS string) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			a := app.New(settings)
			a.SetLastTS(lastTS)
			if settings.TargetPath == "" {
				a.StartScanning()
			}
			return a.Run(ctx)
		},
	}
}

func runInteractive(ctx context.Context, info BuildInfo, v *viper.Viper, flags *pflag.FlagSet, opts interactiveOptions, streams commandStreams) int {
	return runInteractiveWith(ctx, info, v, flags, opts, streams, defaultStartupDeps())
}

// The dispatcher has already validated mode/target and terminal input before
// this stateful session path is reached. Query commands never enter it.
func runInteractiveWith(ctx context.Context, info BuildInfo, v *viper.Viper, flags *pflag.FlagSet, opts interactiveOptions, streams commandStreams, deps startupDeps) int {
	if ctx.Err() != nil {
		return 1
	}
	saved := readSavedSettings()
	cfg, cfgPath, cfgStatus := saved.cfg, saved.path, saved.status
	if saved.pathErr != nil {
		fmt.Fprintf(streams.errOut, "Warning: could not determine config path: %v\n", saved.pathErr)
	}
	if saved.loadErr != nil {
		if opts.Daemon || opts.Setup {
			fmt.Fprintf(streams.errOut, "Error: could not load saved config: %v\n", saved.loadErr)
			return 1
		}
		fmt.Fprintf(streams.errOut, "Warning: %s — using defaults\n", term.FriendlyErr(saved.loadErr))
	}
	if opts.Daemon {
		if err := validateDaemonConfig(cfgPath, cfgStatus); err != nil {
			fmt.Fprintf(streams.errOut, "Error: %v\n", err)
			return 1
		}
	}

	// The UI is one presentation on stderr. stdout remains available for
	// requested data from finite commands; it never carries session chrome.
	if ctx.Err() != nil {
		return 1
	}
	ui := streams.presentation(cfg.Output.Color, opts.Daemon || opts.NoInput)
	var input *bufio.Reader
	if !opts.Daemon {
		input = bufio.NewReader(streams.in)
	}
	// A preview session uses defaults/overrides in memory, even on a fresh
	// install. It never acquires permission to save settings or start logging.
	if !opts.DryRun && (opts.Setup || (cfgPath != "" && cfgStatus == config.LoadMissing)) {
		prompter := app.NewSetupPrompter(ctx, input, ui)
		destination := func(defaultPath string) (string, error) {
			return promptDestinationWithIO(ctx, defaultPath, input, ui, deps.folder)
		}
		if err := persistSetup(ctx, cfg, cfgPath, cfgStatus, destination, prompter.PromptNamingMode, ui); err != nil {
			ui.Printf("Error: %v\n", err)
			return 1
		}
		cfgStatus = config.LoadValid
	}

	if ctx.Err() != nil {
		return 1
	}
	// Effective one-run overrides must never be persisted by version stamping.
	saved.warnings = append(saved.warnings, applyConfigOverrides(cfg, v, flags)...)
	cfg.Output.Color = ui.ColorEnabled()
	if opts.Offline || opts.DryRun {
		cfg.Advanced.CheckUpdates = false
	}
	var logger *cblog.Logger
	if !opts.DryRun && cfg.Advanced.LogFile != "" {
		logPath, expandErr := config.ExpandPath(cfg.Advanced.LogFile)
		if expandErr != nil {
			ui.Printf("Warning: could not expand log path: %s\n", term.FriendlyErr(expandErr))
		} else {
			var err error
			logger, err = deps.openLog(logPath)
			if err != nil {
				ui.Printf("Warning: could not open log file: %s\n", term.FriendlyErr(err))
			} else {
				defer func() {
					if closeErr := logger.Close(); closeErr != nil {
						ui.Printf("Warning: log write failed: %v\n", closeErr)
					}
				}()
			}
		}
	}
	if opts.Daemon {
		return runDaemonCommand(ctx, cfg, logger, ui)
	}

	// Only an untargeted watcher checks for another interactive process.
	if opts.TargetPath == "" {
		exePath, exeErr := os.Executable()
		processName := "cardbot"
		if exeErr == nil {
			processName = filepath.Base(exePath)
		}
		hasOther, checkErr := deps.other(ctx, processName, os.Getpid())
		if ctx.Err() != nil {
			return 1
		}
		if checkErr != nil {
			ui.Printf("Warning: could not verify running instances: %v\n", checkErr)
		} else if hasOther {
			ui.Printf("%s cardBot is already running — skipping duplicate instance\n", ui.Timestamp(term.Ts()))
			if logger != nil {
				logger.Printf("Duplicate interactive launch skipped: another %s process is already running", processName)
			}
			return 0
		}
	}

	if ctx.Err() != nil {
		return 1
	}
	for _, warning := range saved.warnings {
		ui.Printf("%s Warning: %s\n", ui.Timestamp(term.Ts()), warning)
		if logger != nil {
			logger.Printf("Warning: %s", warning)
		}
	}

	const tsWidth = 21
	indent := strings.Repeat(" ", tsWidth)
	printLogo(ui)
	ts1 := term.Ts()
	if s := ui.StartSpinner(fmt.Sprintf("%s %s ", ui.Timestamp(ts1), startupMessage(info.Version))); s != nil {
		timer := time.NewTimer(300 * time.Millisecond)
		select {
		case <-ctx.Done():
		case <-timer.C:
		}
		timer.Stop()
		s.Stop()
	}
	if ctx.Err() != nil {
		return 1
	}
	ui.CompleteLine("%s %s ✓", ui.Timestamp(ts1), startupMessage(info.Version))

	if last := cfg.Meta.LastSeenVersion; !opts.DryRun && last != info.Version {
		if last != "" {
			if bullets := parseChangelogSection(info.Changelog, info.Version); len(bullets) > 0 {
				fprintChangelog(ui, bullets)
			}
		}
		if cfgStatus == config.LoadValid {
			if ctx.Err() != nil {
				return 1
			}
			if err := deps.recordVersion(cfgPath, info.Version); err != nil {
				ui.Printf("Warning: could not record current version: %v\n", err)
			}
		}
	}
	if opts.Verbose {
		fprintVerboseSettings(ui, cfg, cfgPath)
	}

	ts2 := term.Ts()
	prefix := ui.Timestamp(ts2)
	if ts2 == ts1 {
		prefix = indent
	}
	if ctx.Err() != nil {
		return 1
	}
	if !cfg.Advanced.CheckUpdates {
		reason := "disabled in settings"
		if opts.DryRun {
			reason = "dry-run"
		} else if opts.Offline {
			reason = "offline"
		}
		ui.Printf("%s Checking for updates — skipped (%s)\n", prefix, reason)
	} else {
		s := ui.StartSpinner(prefix + " Checking for updates ")
		if s == nil {
			ui.Printf("%s Checking for updates…\n", prefix)
		}
		latest, updateErr := deps.checkUpdate(ctx, logger, info.Version)
		if s != nil {
			s.Stop()
		}
		if ctx.Err() != nil {
			return 1
		}
		mark := "✓"
		if updateErr != nil {
			mark = "✗ NO SIGNAL"
		}
		ui.CompleteLine("%s Checking for updates %s", prefix, mark)
		if latest != "" && updateErr == nil {
			ui.Printf("%s UPDATE AVAILABLE (v%s)\n", indent, latest)
			ui.Printf("%s Run 'cardbot self-update'\n", indent)
		}
	}
	if opts.DryRun {
		ui.Printf("%s Dry-run mode — no files will be copied\n", ui.Timestamp(term.Ts()))
	}

	if err := deps.session(ctx, app.Config{
		Cfg: cfg, Logger: logger, DryRun: opts.DryRun, Version: info.Version,
		TargetPath: opts.TargetPath, Input: input, UI: ui,
	}, ts2); err != nil {
		ui.Printf("Error: %v\n", err)
		return 1
	}
	return 0
}
