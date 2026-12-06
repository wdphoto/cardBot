// Package cmd translates command-line arguments into a foreground card session,
// a headless watcher, or a one-shot operation such as self-update.
package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/briandowns/spinner"
	"github.com/spf13/cobra"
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

// BuildInfo holds values stamped at build time and assets embedded by main.
type BuildInfo struct {
	Version   string
	Commit    string
	Date      string
	Changelog string
}

type interactiveOptions struct {
	Version       bool
	Verbose       bool
	Dest          string
	DryRun        bool
	Reset         bool
	Yes           bool
	Setup         bool
	Daemon        bool
	Interactive   bool
	NoInput       bool
	TargetPathB64 string
	TargetPath    string
}

// Execute prints a returned error once. Handlers that already printed a
// diagnostic use silentExit to carry just their exit code back to main.
type commandError struct {
	code   int
	err    error
	silent bool
}

func (e commandError) Error() string {
	if e.err == nil {
		return ""
	}
	return e.err.Error()
}

func (e commandError) Unwrap() error {
	return e.err
}

func usageError(err error) error {
	return commandError{code: 2, err: err}
}

func silentExit(code int) error {
	return commandError{code: code, silent: true}
}

// Execute builds and runs the cardbot command tree, returning a process exit code.
func Execute(info BuildInfo) int {
	root := NewRootCommand(info)
	if err := root.Execute(); err != nil {
		var cmdErr commandError
		if errors.As(err, &cmdErr) {
			if !cmdErr.silent && cmdErr.err != nil {
				fmt.Fprintln(root.ErrOrStderr(), cmdErr.err)
			}
			return cmdErr.code
		}
		fmt.Fprintln(root.ErrOrStderr(), err)
		return 1
	}
	return 0
}

// NewRootCommand creates a fresh Cobra command tree.
// Tests should use this instead of mutating package-level command state.
func NewRootCommand(info BuildInfo) *cobra.Command {
	return newRootCommand(info, rootRuntime{detect: term.Detect, start: runInteractive})
}

func newRootCommand(info BuildInfo, runtime rootRuntime) *cobra.Command {
	var opts interactiveOptions
	v := newCommandViper()

	root := &cobra.Command{
		Use:           "cardbot [card path]",
		Short:         "Camera memory-card ingest",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args: func(cmd *cobra.Command, args []string) error {
			return validateRootInvocation(cmd, args, &opts)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.Version {
				printVersion(cmd.OutOrStdout(), info)
				return nil
			}
			if opts.Reset {
				return runReset(cmd.OutOrStdout())
			}
			streams := runtime.streams(cmd)
			allowed, err := sessionAllowed(cmd, opts, streams.capabilities)
			if err != nil {
				return err
			}
			if !allowed {
				return cmd.Help()
			}
			code := runtime.start(cmd.Context(), info, v, cmd.Flags(), opts, streams)
			if code != 0 {
				return silentExit(code)
			}
			return nil
		},
	}
	root.SetFlagErrorFunc(invocationError)

	flags := root.Flags()
	flags.BoolVar(&opts.Version, "version", false, "print version and exit")
	flags.BoolVar(&opts.Verbose, "verbose", false, "verbose startup output")
	flags.StringVar(&opts.Dest, "dest", "", "destination path for copied cards")
	flags.BoolVar(&opts.DryRun, "dry-run", false, "scan cards but do not copy files")
	flags.BoolVar(&opts.Reset, "reset", false, "clear saved config and exit (requires --yes)")
	flags.BoolVarP(&opts.Yes, "yes", "y", false, "confirm deletion of saved settings with --reset")
	flags.BoolVar(&opts.Setup, "setup", false, "re-run first-time setup (destination, naming)")
	flags.BoolVar(&opts.Daemon, "daemon", false, "run as background daemon watching for cards")
	flags.BoolVar(&opts.Interactive, "interactive", false, "request a terminal session even in CI (requires a terminal)")
	flags.BoolVar(&opts.NoInput, "no-input", false, "never prompt or read menu input")
	flags.StringVar(&opts.TargetPathB64, "target-path-b64", "", "internal: base64-encoded target card path")
	_ = flags.MarkHidden("target-path-b64")
	bindRootFlags(v, flags)

	root.AddCommand(newSelfUpdateCommand(info))
	root.AddCommand(newInstallDaemonCommand())
	root.AddCommand(newUninstallDaemonCommand())
	root.AddCommand(newDaemonStatusCommand(info))
	root.AddCommand(newDaemonDebugCommand())

	return root
}

func newCommandViper() *viper.Viper {
	v := viper.New()
	v.SetEnvPrefix("cardbot")
	v.SetEnvKeyReplacer(strings.NewReplacer("-", "_", ".", "_"))
	v.AutomaticEnv()
	_ = v.BindEnv("destination", "CARDBOT_DESTINATION")
	_ = v.BindEnv("naming", "CARDBOT_NAMING")
	_ = v.BindEnv("log-file", "CARDBOT_LOG_FILE")
	_ = v.BindEnv("verify-mode", "CARDBOT_VERIFY_MODE")
	return v
}

func bindRootFlags(v *viper.Viper, flags *pflag.FlagSet) {
	// Of root flags, only --dest participates in applyConfigOverrides;
	// dry-run/setup/daemon are consumed via opts.*. Keep their Viper keys unread
	// so AutomaticEnv cannot activate behavior through this function.
	_ = v.BindPFlag("destination", flags.Lookup("dest"))
}

func newSelfUpdateCommand(info BuildInfo) *cobra.Command {
	return &cobra.Command{
		Use:           "self-update",
		Short:         "Update cardbot to the latest release",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          noArgs("self-update"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if code := app.RunSelfUpdate(info.Version); code != 0 {
				return silentExit(code)
			}
			return nil
		},
	}
}

func newInstallDaemonCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "install-daemon",
		Short: "Install the LaunchAgent daemon",
		Args:  noArgs("install-daemon"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if code := runInstallDaemonCommand(); code != 0 {
				return silentExit(code)
			}
			return nil
		},
	}
}

func newUninstallDaemonCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "uninstall-daemon",
		Short: "Uninstall the LaunchAgent daemon",
		Args:  noArgs("uninstall-daemon"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if code := runUninstallDaemonCommand(); code != 0 {
				return silentExit(code)
			}
			return nil
		},
	}
}

func newDaemonStatusCommand(info BuildInfo) *cobra.Command {
	var opts daemonStatusOptions
	c := &cobra.Command{
		Use:   "daemon-status",
		Short: "Show daemon and LaunchAgent status",
		Args:  noArgs("daemon-status"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.RecentLaunches < 0 {
				return invocationError(cmd, fmt.Errorf("--recent-launches must be >= 0"))
			}
			if code := runDaemonStatus(opts, info.Version); code != 0 {
				return silentExit(code)
			}
			return nil
		},
	}
	c.Flags().BoolVar(&opts.JSON, "json", false, "output daemon status as JSON")
	c.Flags().IntVar(&opts.RecentLaunches, "recent-launches", 0, "include last N launcher exec log lines")
	return c
}

func newDaemonDebugCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "daemon-debug [status|on|off]",
		Short: "View or change daemon debug logging",
		Args: func(cmd *cobra.Command, args []string) error {
			if _, err := parseDaemonDebugMode(args); err != nil {
				return invocationError(cmd, err)
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if code := runDaemonDebugCommand(args); code != 0 {
				return silentExit(code)
			}
			return nil
		},
	}
}

func noArgs(name string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return nil
		}
		return invocationError(cmd, fmt.Errorf("%s does not accept arguments: %s", name, strings.Join(args, " ")))
	}
}

// runInteractive is the startup path for the root command (including --daemon).
// Config files are decoded by config, not Viper: Viper supplies flag/environment
// overrides. The daemon requires saved settings instead of prompting; only
// the foreground path builds an App and hands it a signal-cancellable context.
func runInteractive(ctx context.Context, info BuildInfo, v *viper.Viper, flags *pflag.FlagSet, opts interactiveOptions, streams commandStreams) int {
	// --- Load config ---
	cfgPath, err := config.Path()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not determine config path: %v\n", err)
		cfgPath = ""
	}

	var cfg *config.Config
	var cfgWarnings []string
	var cfgStatus config.LoadStatus

	if cfgPath != "" {
		cfg, cfgWarnings, cfgStatus, err = config.LoadWithStatus(cfgPath)
		if err != nil {
			if opts.Daemon || opts.Setup {
				fmt.Fprintf(os.Stderr, "Error: could not load saved config: %v\n", err)
				return 1
			}
			fmt.Fprintf(os.Stderr, "Warning: %s — using defaults\n", term.FriendlyErr(err))
			cfg = config.Defaults()
		}
	} else {
		cfg = config.Defaults()
	}

	// A login daemon has no interactive setup session. Fail before prompts,
	// logging, detection, or autosaves if its saved configuration is unusable.
	if opts.Daemon {
		if err := validateDaemonConfig(cfgPath, cfgStatus); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			return 1
		}
	}

	// Reuse the reader after setup so buffered input is not lost. The
	// dispatcher has already required a terminal for foreground sessions.
	input := bufio.NewReader(streams.in)
	// First-run and explicit setup operate on saved settings only. A failed
	// read is not evidence that a config is missing.
	if opts.Setup || (cfgPath != "" && cfgStatus == config.LoadMissing) {
		setupPrompter := app.NewSetupPrompter(input, streams.errOut)
		promptDestinationFn := func(defaultPath string) (string, error) {
			return promptDestinationWithIO(ctx, defaultPath, input, streams.errOut, pick.Folder)
		}
		if err := persistSetup(cfg, cfgPath, cfgStatus, promptDestinationFn, setupPrompter.PromptNamingMode, syncDaemonAutoStartFromConfig, streams.errOut); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			return 1
		}
		cfgStatus = config.LoadValid
	}

	// From here cfg is the effective configuration for this invocation. Never
	// save it back wholesale just to record a version.
	applyConfigOverrides(cfg, v, flags)

	// --- Set up logger ---
	var logger *cblog.Logger
	if cfg.Advanced.LogFile != "" {
		logPath, expandErr := config.ExpandPath(cfg.Advanced.LogFile)
		if expandErr != nil {
			fmt.Fprintf(os.Stderr, "Warning: could not expand log path: %s\n", term.FriendlyErr(expandErr))
		} else {
			logger, err = cblog.Open(logPath)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Warning: could not open log file: %s\n", term.FriendlyErr(err))
			} else {
				defer func() {
					if closeErr := logger.Close(); closeErr != nil {
						fmt.Fprintf(os.Stderr, "Warning: log write failed: %v\n", closeErr)
					}
				}()
			}
		}
	}

	// --- Daemon mode (manages its own signal handling) ---
	if opts.Daemon {
		return runDaemonCommand(cfg, logger)
	}

	// Dispatch already validated and decoded the single target, if supplied.
	targetPath := opts.TargetPath

	// Only a session waiting for arrivals checks for another interactive
	// process here. A session started for a specific mount skips this guard.
	if strings.TrimSpace(targetPath) == "" {
		exePath, exeErr := os.Executable()
		processName := "cardbot"
		if exeErr == nil {
			processName = filepath.Base(exePath)
		}
		hasOther, checkErr := instance.HasOtherInteractiveProcess(processName, os.Getpid())
		if checkErr != nil {
			fmt.Fprintf(os.Stderr, "Warning: could not verify running instances: %v\n", checkErr)
		} else if hasOther {
			fmt.Printf("%s cardBot is already running — skipping duplicate instance\n", term.DimTS(term.Ts()))
			if logger != nil {
				logger.Printf("Duplicate interactive launch skipped: another %s process is already running", processName)
			}
			return 0
		}
	}

	runCtx := ctx
	if runCtx == nil {
		runCtx = context.Background()
	}
	runCtx, stop := signal.NotifyContext(runCtx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	a := app.New(app.Config{
		Cfg:        cfg,
		Logger:     logger,
		DryRun:     opts.DryRun,
		Version:    info.Version,
		TargetPath: targetPath,
		Input:      input,
	})

	// Print any config warnings now that logging is ready.
	for _, w := range cfgWarnings {
		a.Printf("%s Warning: %s\n", term.DimTS(term.Ts()), w)
	}

	// Checklist bootup — shared by normal and verbose modes.
	clearEOL := "\033[K"
	const tsWidth = 21 // "[2006-01-02T15:04:05]" = 21 chars
	indent := strings.Repeat(" ", tsWidth)

	// Print logo header.
	printLogo()

	// Step 1: Starting cardBot.
	ts1 := term.Ts()
	s := spinner.New(spinner.CharSets[9], 100*time.Millisecond)
	s.Prefix = fmt.Sprintf("%s %s ", term.DimTS(ts1), startupMessage(info.Version))
	s.Start()
	time.Sleep(300 * time.Millisecond)
	s.Stop()
	fmt.Printf("\r%s %s ✓%s\n", term.DimTS(ts1), startupMessage(info.Version), clearEOL)

	// What's new: show changelog on first run of a new version.
	if last := cfg.Meta.LastSeenVersion; last != info.Version {
		if last != "" {
			if bullets := parseChangelogSection(info.Changelog, info.Version); len(bullets) > 0 {
				fprintChangelog(os.Stdout, bullets)
			}
		}
		if cfgStatus == config.LoadValid {
			if err := config.RecordVersion(cfgPath, info.Version); err != nil {
				fmt.Fprintf(os.Stderr, "Warning: could not record current version: %v\n", err)
			}
		}
	}

	// Verbose mode: show settings before the update check.
	if opts.Verbose {
		fprintVerboseSettings(os.Stdout, cfg, cfgPath)
	}

	// Step 2: Checking for updates (network call runs during spinner).
	ts2 := term.Ts()
	s = spinner.New(spinner.CharSets[9], 100*time.Millisecond)
	if ts2 == ts1 {
		s.Prefix = indent + " Checking for updates "
	} else {
		s.Prefix = fmt.Sprintf("%s Checking for updates ", term.DimTS(ts2))
	}
	s.Start()
	latest, updateErr := app.MaybeCheckForUpdate(logger, info.Version, update.CheckLatest)
	s.Stop()
	updateMark := "✓"
	if updateErr != nil {
		updateMark = "✗ NO SIGNAL"
	}
	if ts2 == ts1 {
		fmt.Printf("\r%s Checking for updates %s%s\n", indent, updateMark, clearEOL)
	} else {
		fmt.Printf("\r%s Checking for updates %s%s\n", term.DimTS(ts2), updateMark, clearEOL)
	}

	// Update notification.
	if latest != "" && updateErr == nil {
		fmt.Printf("%s UPDATE AVAILABLE (v%s)\n", indent, latest)
		fmt.Printf("%s Run 'cardbot self-update'\n", indent)
	}

	// Sync last printed timestamp with app for dedup in scanning output.
	if ts2 != ts1 {
		a.SetLastTS(ts2)
	} else {
		a.SetLastTS(ts1)
	}

	if opts.DryRun {
		a.Printf("%s Dry-run mode — no files will be copied\n", term.DimTS(term.Ts()))
	}

	if targetPath == "" {
		a.StartScanning()
	}

	if err := a.Run(runCtx); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	return 0
}

func applyConfigOverrides(cfg *config.Config, v *viper.Viper, flags *pflag.FlagSet) {
	if cfg == nil {
		return
	}

	if v != nil {
		if v.IsSet("destination") {
			cfg.Destination.Path = v.GetString("destination")
		}
		if v.IsSet("naming") {
			cfg.Naming.Mode = config.NormalizeNamingMode(v.GetString("naming"))
		}
		if v.IsSet("log-file") {
			cfg.Advanced.LogFile = v.GetString("log-file")
		}
		if v.IsSet("verify-mode") {
			cfg.Advanced.VerifyMode = config.NormalizeVerifyMode(v.GetString("verify-mode"))
		}
		return
	}

	config.ApplyEnvOverrides(cfg)

	if flags != nil && flags.Changed("dest") {
		dest, _ := flags.GetString("dest")
		cfg.Destination.Path = dest
	}
}

func printVersion(out io.Writer, info BuildInfo) {
	if info.Commit == "none" && info.Date == "unknown" {
		fmt.Fprintf(out, "cardbot %s\n", info.Version)
		return
	}
	fmt.Fprintf(out, "cardbot %s (commit: %s, built: %s)\n", info.Version, info.Commit, info.Date)
}

func runReset(out io.Writer) error {
	cfgPath, err := config.Path()
	if err != nil {
		return fmt.Errorf("could not determine config path: %w", err)
	}
	// Reset is explicitly a settings-file operation, not directory cleanup.
	if info, err := os.Lstat(cfgPath); err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("refusing to reset non-regular config at %s", cfgPath)
	} else if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("checking config: %w", err)
	}
	if err := os.Remove(cfgPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("could not remove config: %w", err)
	}
	fmt.Fprintln(out, "Config cleared. Please restart cardBot.")
	return nil
}

func looksLikeCommandToken(arg string) bool {
	trimmed := strings.TrimSpace(arg)
	if trimmed == "" || strings.HasPrefix(trimmed, "-") {
		return false
	}
	// Classify against the raw arg so significant edge whitespace cannot
	// change the result.
	if isPathLikeArg(arg) {
		return false
	}
	if _, err := os.Stat(arg); err == nil {
		return false
	}
	return true
}

func isPathLikeArg(arg string) bool {
	if strings.HasPrefix(arg, "/") || strings.HasPrefix(arg, "./") || strings.HasPrefix(arg, "../") || strings.HasPrefix(arg, "~/") || arg == "~" {
		return true
	}
	if len(arg) >= 2 && arg[1] == ':' {
		// Windows drive-paths like C:\foo
		return true
	}
	return strings.ContainsRune(arg, os.PathSeparator)
}
