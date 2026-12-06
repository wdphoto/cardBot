// Package cmd translates command-line arguments into a foreground card session,
// a headless watcher, or a one-shot operation such as self-update.
package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"github.com/wdphoto/cardBot/app"
	"github.com/wdphoto/cardBot/config"
	"github.com/wdphoto/cardBot/term"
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
	Offline       bool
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
	ctx, stop := notifySignals(context.Background())
	defer stop()
	return executeRoot(ctx, NewRootCommand(info))
}

func executeRoot(ctx context.Context, root *cobra.Command) int {
	err := root.ExecuteContext(ctx)
	var interruption interrupted
	if errors.As(context.Cause(ctx), &interruption) {
		fmt.Fprintln(root.ErrOrStderr(), interruption)
		return interruption.exitCode()
	}
	if err != nil {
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
				return runReset(cmd.Context(), cmd.OutOrStdout())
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
	root.PersistentFlags().Bool("no-color", false, "disable colors and terminal redraws")
	root.PersistentFlags().BoolVar(&opts.Offline, "offline", false, "skip foreground release checks; local queries need no network")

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
	configureLifetime(root)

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
		Args: func(cmd *cobra.Command, args []string) error {
			if err := noArgs("self-update")(cmd, args); err != nil {
				return err
			}
			if offline, _ := cmd.Flags().GetBool("offline"); offline {
				return invocationError(cmd, fmt.Errorf("self-update needs a network connection; omit --offline"))
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if code := app.RunSelfUpdate(cmd.Context(), info.Version, cmd.OutOrStdout(), commandPresentation(cmd)); code != 0 {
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
			if code := runInstallDaemonCommand(cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr()); code != 0 {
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
			if code := runUninstallDaemonCommand(cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr()); code != 0 {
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
			if code := runDaemonStatus(cmd.Context(), opts, info.Version, cmd.OutOrStdout(), cmd.ErrOrStderr()); code != 0 {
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
			if code := runDaemonDebugCommand(cmd.Context(), args, cmd.OutOrStdout(), cmd.ErrOrStderr()); code != 0 {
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

func runReset(ctx context.Context, out io.Writer) error {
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
	if err := ctx.Err(); err != nil {
		return err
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
