package cmd

import (
	"bufio"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"github.com/wdphoto/cardBot/app"
	"github.com/wdphoto/cardBot/config"
	"github.com/wdphoto/cardBot/term"
)

func newCommandGroup(name, short string) *cobra.Command {
	// Cobra otherwise shows help before validating an unknown verb on a
	// non-runnable group. Only a bare group invocation is successful help.
	return &cobra.Command{Use: name, Short: short, Args: func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return nil
		}
		if suggestions := cmd.SuggestionsFor(args[0]); len(suggestions) > 0 {
			return invocationError(cmd, fmt.Errorf("unknown command %q; did you mean %q?", args[0], suggestions[0]))
		}
		return invocationError(cmd, fmt.Errorf("unknown command %q under %s", args[0], cmd.CommandPath()))
	}, RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() }}
}

func addIngestFlags(flags *pflag.FlagSet) {
	flags.String("dest", "", "destination path for copied cards")
	flags.String("naming", "", "file naming: original or timestamp")
	flags.String("verify-mode", "", "verification: size or full")
}

func validPath(value string) bool {
	return strings.TrimSpace(value) != "" && !strings.ContainsRune(value, '\x00')
}

func validateIngestFlags(cmd *cobra.Command) error {
	flags := cmd.Flags()
	if flags.Changed("dest") {
		value, _ := flags.GetString("dest")
		if !validPath(value) {
			return invocationError(cmd, fmt.Errorf("--dest requires a non-empty path with no NUL bytes"))
		}
	}
	for _, choice := range []struct {
		flag, choices string
		parse         func(string) (string, bool)
	}{{"naming", "original or timestamp", config.ParseNamingMode}, {"verify-mode", "size or full", config.ParseVerifyMode}} {
		if flags.Changed(choice.flag) {
			value, _ := flags.GetString(choice.flag)
			if _, ok := choice.parse(value); !ok {
				return invocationError(cmd, fmt.Errorf("--%s must be %s, got %q", choice.flag, choice.choices, value))
			}
		}
	}
	return nil
}

func ingestFlagsChanged(flags *pflag.FlagSet) bool {
	return flags.Changed("dest") || flags.Changed("naming") || flags.Changed("verify-mode")
}

// The overlay is deliberately limited to the documented settings. The
// saved file is loaded separately by config, never by Viper's cwd search.
// Viper supplies the flag/environment winner; provenance comes from the
// same explicit bindings. Empty environment values mean no override.
func applySettingsOverrides(cfg *config.Config, v *viper.Viper, flags *pflag.FlagSet, sources map[string]string, strict bool) ([]string, error) {
	if cfg == nil {
		return nil, nil
	}
	if v == nil {
		v = newCommandViper()
	}
	bindRootFlags(v, flags)
	var warnings []string
	for _, setting := range []struct {
		key, flag, path, env string
		value                *string
		parse                func(string) (string, bool)
	}{
		{"destination", "dest", "destination.path", "CARDBOT_DESTINATION", &cfg.Destination.Path, func(s string) (string, bool) { return s, validPath(s) }},
		{"naming", "naming", "naming.mode", "CARDBOT_NAMING", &cfg.Naming.Mode, config.ParseNamingMode},
		{"verify-mode", "verify-mode", "advanced.verify_mode", "CARDBOT_VERIFY_MODE", &cfg.Advanced.VerifyMode, config.ParseVerifyMode},
		{"log-file", "", "advanced.log_file", "CARDBOT_LOG_FILE", &cfg.Advanced.LogFile, func(s string) (string, bool) { return s, validPath(s) }},
	} {
		if !v.IsSet(setting.key) {
			continue
		}
		source, label := "environment", setting.env
		if flags != nil && setting.flag != "" && flags.Changed(setting.flag) {
			source, label = "flag", "--"+setting.flag
		}
		raw := v.GetString(setting.key)
		value, ok := setting.parse(raw)
		if !ok && strict {
			return nil, commandError{code: 2, err: fmt.Errorf("invalid %s value %q", label, raw), hint: "Set a valid path or supported naming/verification choice."}
		}
		if !ok {
			warnings = append(warnings, fmt.Sprintf("%s %q is invalid, using %q", label, raw, value))
		} else if value != raw {
			warnings = append(warnings, fmt.Sprintf("%s %q normalized, using %q", label, raw, value))
		}
		*setting.value = value
		if sources != nil {
			sources[setting.path] = source
		}
	}
	return warnings, nil
}

func settingsFields(cfg *config.Config) map[string]any {
	return map[string]any{
		"destination.path":        cfg.Destination.Path,
		"naming.mode":             cfg.Naming.Mode,
		"daemon.enabled":          cfg.Daemon.Enabled,
		"daemon.start_at_login":   cfg.Daemon.StartAtLogin,
		"daemon.terminal_app":     cfg.Daemon.TerminalApp,
		"daemon.launch_args":      cfg.Daemon.LaunchArgs,
		"daemon.debug":            cfg.Daemon.Debug,
		"output.color":            cfg.Output.Color,
		"advanced.buffer_size_kb": cfg.Advanced.BufferSizeKB,
		"advanced.exif_workers":   cfg.Advanced.ExifWorkers,
		"advanced.log_file":       cfg.Advanced.LogFile,
		"advanced.verify_mode":    cfg.Advanced.VerifyMode,
		"advanced.check_updates":  cfg.Advanced.CheckUpdates,
	}
}

type settingsReport struct {
	ConfigPath   string            `json:"config_path"`
	ConfigStatus config.LoadStatus `json:"config_status"`
	Settings     config.Config     `json:"settings"`
	Sources      map[string]string `json:"sources"`
	Warnings     []string          `json:"warnings"`
}

func effectiveSettings(cmd *cobra.Command, requireUsable bool) (settingsReport, error) {
	saved := readSavedSettings()
	if err := saved.readError(); err != nil {
		return settingsReport{}, err
	}
	if requireUsable && saved.status != config.LoadMissing && saved.status != config.LoadValid {
		return settingsReport{}, fmt.Errorf("%w: config at %q is %s; repair it before planning", config.ErrConfigConflict, saved.path, saved.status)
	}
	r := settingsReport{
		ConfigPath: saved.path, ConfigStatus: saved.status, Settings: *saved.cfg,
		Sources: make(map[string]string), Warnings: append([]string{}, saved.warnings...),
	}
	for key := range settingsFields(&r.Settings) {
		r.Sources[key] = "default"
		if saved.observation.Present[key] {
			r.Sources[key] = "file"
		}
	}
	warnings, err := applySettingsOverrides(&r.Settings, nil, cmd.Flags(), r.Sources, true)
	r.Warnings = append(r.Warnings, warnings...)
	return r, err
}

func newConfigCommand(runtime rootRuntime) *cobra.Command {
	group := newCommandGroup("config", "Inspect or explicitly save settings")
	group.AddCommand(newConfigShowCommand(), newConfigSetupCommand(runtime), newConfigPathsCommand())
	return group
}

func newConfigShowCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "show",
		Short: "Show effective settings and their sources without saving",
		Args: func(cmd *cobra.Command, args []string) error {
			if err := noArgs("config show")(cmd, args); err != nil {
				return err
			}
			return validateIngestFlags(cmd)
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			r, err := effectiveSettings(cmd, false)
			if err != nil {
				return err
			}
			return renderResult(cmd, r, func(w io.Writer) error {
				var text strings.Builder
				fmt.Fprintf(&text, "Config: %s (%s)\n", r.ConfigPath, r.ConfigStatus)
				fields := settingsFields(&r.Settings)
				keys := make([]string, 0, len(fields))
				for key := range fields {
					keys = append(keys, key)
				}
				slices.Sort(keys)
				for _, key := range keys {
					fmt.Fprintf(&text, "%s: %v [%s]\n", key, fields[key], r.Sources[key])
				}
				for _, warning := range r.Warnings {
					fmt.Fprintf(&text, "Warning: %s\n", warning)
				}
				_, err := io.WriteString(w, text.String())
				return err
			})
		},
	}
	addIngestFlags(c.Flags())
	addJSONFlag(c)
	return c
}

type setupReport struct {
	ConfigPath      string `json:"config_path"`
	DestinationPath string `json:"destination_path"`
	NamingMode      string `json:"naming_mode"`
	VerifyMode      string `json:"verify_mode"`
	Saved           bool   `json:"saved"`
}

func newConfigSetupCommand(runtime rootRuntime) *cobra.Command {
	c := &cobra.Command{
		Use:   "setup",
		Short: "Save destination and naming preferences, then exit",
		Long:  "Save only explicitly accepted settings. For unattended use, provide --dest, --naming and --yes. Optional --verify-mode changes the saved verification choice.",
		Args: func(cmd *cobra.Command, args []string) error {
			if err := noArgs("config setup")(cmd, args); err != nil {
				return err
			}
			return validateIngestFlags(cmd)
		},
		RunE: func(cmd *cobra.Command, _ []string) error { return runConfigSetup(cmd, runtime) },
	}
	addIngestFlags(c.Flags())
	addJSONFlag(c)
	c.Flags().BoolP("yes", "y", false, "confirm saving these settings")
	c.Flags().Bool("no-input", false, "never prompt for missing settings or confirmation")
	return c
}

func runConfigSetup(cmd *cobra.Command, runtime rootRuntime) error {
	ctx, flags := cmd.Context(), cmd.Flags()
	dest, _ := flags.GetString("dest")
	naming, _ := flags.GetString("naming")
	verify, _ := flags.GetString("verify-mode")
	yes, _ := flags.GetBool("yes")
	noInput, _ := flags.GetBool("no-input")
	needsInput := !flags.Changed("dest") || !flags.Changed("naming") || !yes
	if needsInput {
		if noInput || jsonRequested(cmd) || inCI() {
			return invocationError(cmd, fmt.Errorf("unattended setup requires --dest, --naming and --yes"))
		}
		caps := runtime.streams(cmd).capabilities
		if !caps.Stdin || !caps.Stderr {
			return invocationError(cmd, fmt.Errorf("setup requires terminal input and stderr, or --dest, --naming and --yes"))
		}
	}
	saved := readSavedSettings()
	if err := saved.readError(); err != nil {
		return err
	}
	if err := saved.observation.CheckWritable(); err != nil {
		return err
	}
	var in *bufio.Reader
	out := cmd.ErrOrStderr()
	if needsInput {
		in = bufio.NewReader(cmd.InOrStdin())
		if dest == "" {
			var err error
			dest, err = promptDestinationReadlineIO(ctx, saved.cfg.Destination.Path, in, out)
			if err != nil {
				return err
			}
		}
		if naming == "" {
			var err error
			naming, err = app.NewSetupPrompter(ctx, in, out).PromptNamingMode(saved.cfg.Naming.Mode)
			if err != nil {
				return err
			}
		}
	}
	if !validPath(dest) {
		return invocationError(cmd, fmt.Errorf("destination must be a non-empty path with no NUL bytes"))
	}
	if !yes {
		fmt.Fprintf(out, "Save destination %q and naming %s", dest, config.NormalizeNamingMode(naming))
		if verify != "" {
			fmt.Fprintf(out, ", verification %s", config.NormalizeVerifyMode(verify))
		}
		fmt.Fprint(out, "? [y/N]: ")
		line, err := term.ReadLine(ctx, in)
		if err != nil {
			return fmt.Errorf("setup cancelled: %w", err)
		}
		if answer := strings.ToLower(strings.TrimSpace(line)); answer != "y" && answer != "yes" {
			return fmt.Errorf("setup cancelled; settings not saved")
		}
	}
	cfg, err := saved.observation.SaveSetup(ctx, config.SetupValues{DestinationPath: dest, NamingMode: naming, VerifyMode: verify})
	if err != nil {
		return fmt.Errorf("setup not saved: %w", err)
	}
	r := setupReport{ConfigPath: saved.path, DestinationPath: cfg.Destination.Path, NamingMode: cfg.Naming.Mode, VerifyMode: cfg.Advanced.VerifyMode, Saved: true}
	recordCommittedWork(ctx, partialWork{ConfigFilesSaved: 1, ConfigPath: r.ConfigPath, DestinationPath: r.DestinationPath, NamingMode: r.NamingMode, VerifyMode: r.VerifyMode})
	return renderResult(cmd, r, func(w io.Writer) error {
		_, err := fmt.Fprintf(w, "Setup saved at %s.\n- Destination: %s\n- Naming mode: %s\n- Verification: %s\n", r.ConfigPath, r.DestinationPath, r.NamingMode, r.VerifyMode)
		return err
	})
}
