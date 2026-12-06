package cmd

import (
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

func invocationError(cmd *cobra.Command, err error) error {
	return usageError(fmt.Errorf("%w\nSee '%s --help'.", err, cmd.CommandPath()))
}

// Validate after parsing flags but before any RunE side effects. Use the
// actual boolean values: explicitly setting a mode to false is not a request
// to run it. A target is either positional or the existing launcher handoff.
func validateRootInvocation(cmd *cobra.Command, args []string, opts *interactiveOptions) error {
	invalid := func(format string, a ...any) error {
		return invocationError(cmd, fmt.Errorf(format, a...))
	}
	if len(args) > 1 {
		return invalid("unexpected arguments: %s", strings.Join(args[1:], " "))
	}

	var modes []string
	for _, m := range []struct {
		active bool
		name   string
	}{
		{opts.Version, "--version"}, {opts.Reset, "--reset"},
		{opts.Setup, "--setup"}, {opts.Daemon, "--daemon"}, {opts.DryRun, "--dry-run"},
	} {
		if m.active {
			modes = append(modes, m.name)
		}
	}
	if len(modes) > 1 {
		return invalid("cannot combine %s", strings.Join(modes, ", "))
	}
	if opts.Interactive && opts.NoInput {
		return invalid("cannot combine --interactive and --no-input")
	}
	if opts.Interactive && (opts.Daemon || opts.Reset || opts.Version) {
		return invalid("--interactive is only for a foreground card session")
	}
	if opts.Daemon && opts.Offline {
		return invalid("--offline does not configure daemon-launched sessions; set advanced.check_updates=false in saved settings")
	}
	if opts.Reset && !opts.Yes {
		return invalid("reset deletes saved settings; use --reset --yes to confirm")
	}
	if opts.Yes && !opts.Reset {
		return invalid("--yes requires --reset")
	}
	if cmd.Flags().Changed("dest") && strings.TrimSpace(opts.Dest) == "" {
		return invalid("--dest requires a non-empty destination path")
	}

	hasEncoded := cmd.Flags().Changed("target-path-b64")
	if len(args) > 0 && hasEncoded {
		return invalid("specify either a positional card path or --target-path-b64, not both")
	}
	if (opts.Daemon || opts.Reset || opts.Version) && (len(args) > 0 || hasEncoded) {
		return invalid("%s does not accept a card target", modes[0])
	}
	if (opts.Reset || opts.Version) && (cmd.Flags().Changed("dest") || opts.Verbose) {
		return invalid("%s does not accept session options", modes[0])
	}

	opts.TargetPath = ""
	if hasEncoded {
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(opts.TargetPathB64))
		if err != nil {
			return invalid("invalid --target-path-b64 value: %v", err)
		}
		opts.TargetPath = string(decoded)
	} else if len(args) == 1 {
		// An explicit -- makes the following token a target even when it
		// doesn't exist yet. Otherwise preserve our unknown-command hint.
		if cmd.ArgsLenAtDash() != 0 && looksLikeCommandToken(args[0]) {
			if suggestions := cmd.SuggestionsFor(args[0]); len(suggestions) > 0 {
				return invalid("unknown command %q; did you mean %q?", args[0], suggestions[0])
			}
			return invalid("unknown command %q", args[0])
		}
		opts.TargetPath = args[0]
	}
	if hasEncoded || len(args) > 0 {
		if strings.TrimSpace(opts.TargetPath) == "" || strings.ContainsRune(opts.TargetPath, '\x00') {
			return invalid("card path must be non-empty and contain no NUL bytes")
		}
	}
	return nil
}
