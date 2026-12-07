package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/wdphoto/cardBot/cblog"
	"github.com/wdphoto/cardBot/config"
	"github.com/wdphoto/cardBot/daemon"
	"github.com/wdphoto/cardBot/instance"
	"github.com/wdphoto/cardBot/launch"
	"github.com/wdphoto/cardBot/term"
)

// runDaemonCommand starts the background daemon that watches for card
// insertions and launches a terminal window with cardbot targeting the
// detected card.
func runDaemonCommand(ctx context.Context, cfg *config.Config, logger *cblog.Logger, ui *term.Presentation) int {
	if ctx.Err() != nil {
		return 1
	}
	if cfg == nil {
		cfg = config.Defaults()
	}

	cardbotBinary, err := os.Executable()
	if err != nil {
		ui.Printf("Error: could not determine executable path: %v\n", err)
		return 1
	}

	logf := func(format string, args ...any) {
		if logger != nil {
			logger.Printf(format, args...)
		}
	}
	debugEnabled := cfg.Daemon.Debug
	debugf := func(format string, args ...any) {
		if !debugEnabled {
			return
		}
		msg := fmt.Sprintf(format, args...)
		ui.Printf("%s Debug: %s\n", ui.Timestamp(term.Ts()), msg)
		logf("Debug: %s", msg)
	}

	appName := normalizeDaemonTerminalAppForLaunch(cfg.Daemon.TerminalApp)
	workingDir := resolveDaemonWorkingDirectory(cfg.Destination.Path)
	ui.Printf("%s Daemon terminal app: %s\n", ui.Timestamp(term.Ts()), daemonTerminalAppLabel(appName))
	ui.Printf("%s Daemon working directory: %s\n", ui.Timestamp(term.Ts()), daemonWorkingDirectoryLabel(cfg.Destination.Path, workingDir))
	if len(cfg.Daemon.LaunchArgs) > 0 {
		ui.Printf("%s Daemon custom launch args enabled\n", ui.Timestamp(term.Ts()))
	}
	if debugEnabled {
		ui.Printf("%s Daemon debug logging: enabled\n", ui.Timestamp(term.Ts()))
	}
	processName := filepath.Base(cardbotBinary)
	debugf("daemon startup: binary=%q process=%q terminal=%q working_dir=%q custom_launch_args=%d", cardbotBinary, processName, appName, workingDir, len(cfg.Daemon.LaunchArgs))

	d := daemon.New(daemon.Config{
		Output: ui,
		OnCardInserted: func(path string) {
			if ctx.Err() != nil {
				return
			}
			debugf("card insert callback: mount=%q", path)

			// Avoid opening a second terminal when another cardbot is visible.
			// This process-list check is advisory (even a lookup error only
			// warns); the lock in daemon.Run protects the watcher itself.
			hasOther, checkErr := instance.HasOtherProcess(ctx, processName, os.Getpid())
			if checkErr != nil {
				ui.Printf("%s Warning: single-instance check failed (%v)\n", ui.Timestamp(term.Ts()), checkErr)
				logf("Single-instance check failed: %v", checkErr)
			} else if hasOther {
				debugf("single-instance guard blocked launch for %q", path)
				ui.Printf("%s cardBot already running in another process — skipping auto-launch\n", ui.Timestamp(term.Ts()))
				logf("Auto-launch skipped for %s: another cardbot process is running", path)
				return
			}

			if ctx.Err() != nil {
				return
			}
			debugf("launch attempt: terminal=%q mount=%q", appName, path)
			err := launch.Open(ctx, launch.Options{
				TerminalApp:      appName,
				WorkingDirectory: workingDir,
				LaunchArgs:       cfg.Daemon.LaunchArgs,
				CardBotBinary:    cardbotBinary,
				MountPath:        path,
				Debugf:           debugf,
				Logf:             logf,
			})
			if err != nil {
				ui.Printf("%s Launch failed: %v\n", ui.Timestamp(term.Ts()), err)
				if hint := daemonLaunchHint(err); hint != "" {
					ui.Printf("%s Hint: %s\n", ui.Timestamp(term.Ts()), hint)
					logf("Launch hint for %s: %s", path, hint)
				}
				logf("Launch failed for %s: %v", path, err)
				return
			}
			ui.Printf("%s Launched %s for %s\n", ui.Timestamp(term.Ts()), appName, path)
			logf("Launched terminal app %q for %s", appName, path)
		},
	})

	if err := d.Run(ctx); err != nil {
		ui.Printf("Error: %v\n", err)
		return 1
	}
	return 0
}

func runInstallDaemonCommand(ctx context.Context, out, errOut io.Writer) int {
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(errOut, "Error: could not determine executable path: %v\n", err)
		return 1
	}

	plist, err := installDaemonWith(ctx, exe, func(binary string) (string, error) { return launch.Install(ctx, binary) })
	if err != nil {
		fmt.Fprintf(errOut, "Error: %v\n", err)
		return 1
	}

	fmt.Fprintf(out, "Installed LaunchAgent: %s\n", plist)
	fmt.Fprintln(out, "cardBot daemon will start at login.")
	return 0
}

func installDaemonWith(ctx context.Context, exe string, install func(string) (string, error)) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	path, err := config.Path()
	if err != nil {
		return "", err
	}
	observation, err := config.Observe(path)
	if err != nil {
		return "", err
	}
	if err := validateDaemonConfig(path, observation.Status); err != nil {
		return "", err
	}
	if err := observation.CheckWritable(); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	plist, err := install(exe)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return plist, fmt.Errorf("LaunchAgent installed at %s but login preferences were not saved: %w", plist, err)
	}
	// Read the settings again rather than overwriting a config that may have
	// changed during login installation.
	enabled := true
	err = updateSavedDaemonPrefs(ctx, config.DaemonPatch{Enabled: &enabled, StartAtLogin: &enabled})
	if err != nil {
		return plist, fmt.Errorf("LaunchAgent installed at %s but login preferences were not saved: %w", plist, err)
	}
	return plist, nil
}

func runUninstallDaemonCommand(ctx context.Context, out, errOut io.Writer) int {
	plist, err := launch.Uninstall(ctx)
	if err != nil {
		fmt.Fprintf(errOut, "Error: %v\n", err)
		return 1
	}

	if err := ctx.Err(); err != nil {
		fmt.Fprintf(errOut, "Error: LaunchAgent removed but login preferences were not saved: %v\n", err)
		return 1
	}
	disabled := false
	if err := updateSavedDaemonPrefs(ctx, config.DaemonPatch{StartAtLogin: &disabled}); err != nil && !errors.Is(err, errNoDaemonPrefs) {
		fmt.Fprintf(errOut, "Error: LaunchAgent removed but login preferences were not saved: %v\n", err)
		return 1
	}

	fmt.Fprintf(out, "Uninstalled LaunchAgent: %s\n", plist)
	fmt.Fprintln(out, "cardBot daemon will no longer start at login.")
	return 0
}
