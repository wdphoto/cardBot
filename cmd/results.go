package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/wdphoto/cardBot/cardcopy"
	"github.com/wdphoto/cardBot/config"
	"github.com/wdphoto/cardBot/fsutil"
)

// commandError carries an explicit exit class. Legacy handlers that already
// printed a diagnostic can use silentExit; finite commands return causes.
type commandError struct {
	code   int
	err    error
	hint   string
	silent bool
}

func (e commandError) Error() string {
	if e.err == nil {
		return ""
	}
	return e.err.Error()
}

func (e commandError) Unwrap() error { return e.err }

func silentExit(code int) error { return commandError{code: code, silent: true} }

// A missing resource is exit 4 only when the command was asked for that
// resource. A disappearing internal inventory entry is a runtime failure.
func targetNotFound(err error) error { return commandError{code: 4, err: err} }

type errorReport struct {
	Code     string       `json:"code"`
	ExitCode int          `json:"exit_code"`
	Message  string       `json:"message"`
	Hint     string       `json:"hint,omitempty"`
	Partial  *partialWork `json:"partial,omitempty"`
}

// Keep effects of an explicitly mutating finite action separate from its
// rendered result. A late interrupt or output failure cannot undo a save.
type partialWork struct {
	ConfigFilesSaved int         `json:"config_files_saved,omitempty"`
	ConfigPath       string      `json:"config_path,omitempty"`
	DestinationPath  string      `json:"destination_path,omitempty"`
	NamingMode       string      `json:"naming_mode,omitempty"`
	VerifyMode       string      `json:"verify_mode,omitempty"`
	Copy             *copyReport `json:"copy,omitempty"`
}

type outcomeKey struct{}
type invocationOutcome struct{ partial *partialWork }

func recordCommittedWork(ctx context.Context, work partialWork) {
	if outcome, ok := ctx.Value(outcomeKey{}).(*invocationOutcome); ok {
		outcome.partial = &work
	}
}

func classifyError(err error) errorReport {
	r := errorReport{Code: "runtime_error", ExitCode: 1, Message: err.Error()}
	var signal interrupted
	var explicit commandError
	switch {
	case errors.As(err, &signal):
		r.ExitCode, r.Code = signal.exitCode(), "interrupted"
		if r.ExitCode == 143 {
			r.Code = "terminated"
		}
	case errors.Is(err, context.DeadlineExceeded):
		r.Code = "timeout"
	case errors.Is(err, context.Canceled):
		r.Code = "cancelled"
	case errors.As(err, &explicit):
		r.ExitCode, r.Hint = explicit.code, explicit.hint
	case errors.Is(err, fs.ErrPermission):
		r.ExitCode = 3
	case errors.Is(err, fsutil.ErrSourceChanged), errors.Is(err, fsutil.ErrInvalidSource), errors.Is(err, cardcopy.ErrDestinationConflict), errors.Is(err, cardcopy.ErrInvalidCopyOptions), errors.Is(err, config.ErrConfigConflict):
		r.ExitCode = 5
	}
	switch r.ExitCode {
	case 2:
		r.Code = "usage"
	case 3:
		r.Code = "permission_denied"
	case 4:
		r.Code = "not_found"
	case 5:
		r.Code = "precondition_failed"
	}
	if r.Message == "" {
		r.Message = "operation failed"
	}
	if r.Hint == "" {
		switch r.Code {
		case "permission_denied":
			r.Hint = "Check access to the requested path."
		case "not_found":
			r.Hint = "Check the requested path or resource."
		case "precondition_failed":
			r.Hint = "Resolve the conflict or failed precondition before retrying."
		case "timeout":
			r.Hint = "Retry with an appropriate --timeout if needed."
		}
	}
	return r
}

func jsonRequested(cmd *cobra.Command) bool {
	value, _ := cmd.Flags().GetBool("json")
	format, _ := cmd.Flags().GetString("format")
	return value || format == "json"
}

func validateOutputMode(cmd *cobra.Command) error {
	flags := cmd.Flags()
	if flags.Lookup("json") == nil || flags.Lookup("format") == nil {
		return nil
	}
	format, _ := flags.GetString("format")
	if format != "text" && format != "json" {
		return invocationError(cmd, fmt.Errorf("--format must be text or json"))
	}
	machine, _ := flags.GetBool("json")
	if flags.Changed("format") && flags.Changed("json") && machine != (format == "json") {
		return invocationError(cmd, fmt.Errorf("--json and --format request different output formats"))
	}
	return nil
}

// Independent placeholder storage makes the intent probe unable to change
// any real pflag.Value, even if its parsing implementation changes.
type intentValue string

func (v intentValue) Type() string   { return string(v) }
func (intentValue) String() string   { return "" }
func (intentValue) Set(string) error { return nil }

// outputIntent uses the command's actual flag arities, even if normal flag
// parsing will stop at a bad value or an unknown option. It never sets a flag.
// In particular, a path value or anything after -- is not a format request.
func outputIntent(root *cobra.Command, args []string) bool {
	root.InitDefaultHelpCmd()
	cmd, remaining, err := root.Find(args)
	if err != nil || cmd == nil || cmd.Flags().Lookup("json") == nil {
		return false
	}
	cmd.InitDefaultHelpFlag()
	cmd.InheritedFlags()
	probe := pflag.NewFlagSet("output format", pflag.ContinueOnError)
	probe.SetOutput(io.Discard)
	probe.ParseErrorsAllowlist.UnknownFlags = true
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		copy := *f
		copy.Value = intentValue(f.Value.Type())
		probe.AddFlag(&copy)
	})
	machine := false
	invalidJSON := false
	format := ""
	// The real parser validates values and conflicts. If either explicit
	// output choice requests JSON, even a conflict gets a JSON diagnostic.
	_ = probe.ParseAll(remaining, func(f *pflag.Flag, value string) error {
		switch f.Name {
		case "json":
			var err error
			machine, err = strconv.ParseBool(value)
			invalidJSON = invalidJSON || err != nil
		case "format":
			format = value
		}
		return nil
	})
	return !invalidJSON && (machine || format == "json")
}

func executeRoot(ctx context.Context, root *cobra.Command, args []string) int {
	if args == nil {
		args = []string{}
	}
	root.SetArgs(args)
	machine := outputIntent(root, args)
	out := root.OutOrStdout()
	var result bytes.Buffer
	if machine {
		// Never publish a success document if cancellation or validation fails
		// after a handler has rendered it. Only the final write can be partial.
		root.SetOut(&result)
		defer root.SetOut(out)
	}
	var outcome invocationOutcome
	ctx = context.WithValue(ctx, outcomeKey{}, &outcome)
	_, err := root.ExecuteContextC(ctx)
	var signal interrupted
	if errors.As(context.Cause(ctx), &signal) {
		err = signal
	} else if err == nil && machine {
		err = ctx.Err()
	}
	if err == nil && machine {
		if _, writeErr := result.WriteTo(out); writeErr != nil {
			err = fmt.Errorf("writing result: %w", writeErr)
		}
	}
	if err == nil {
		return 0
	}
	r := classifyError(err)
	r.Partial = outcome.partial
	if machine {
		_ = writeJSON(root.ErrOrStderr(), r)
	} else {
		var explicit commandError
		if !errors.As(err, &explicit) || !explicit.silent {
			fmt.Fprintln(root.ErrOrStderr(), r.Message)
			if r.Hint != "" {
				fmt.Fprintln(root.ErrOrStderr(), r.Hint)
			}
			if r.Partial != nil && r.Partial.ConfigFilesSaved > 0 {
				fmt.Fprintf(root.ErrOrStderr(), "Settings were saved at %s before the failure.\n", r.Partial.ConfigPath)
			}
			if r.Partial != nil && r.Partial.Copy != nil {
				_ = writeCopyReport(root.ErrOrStderr(), *r.Partial.Copy)
			}
		}
	}
	return r.ExitCode
}

func writeJSON(w io.Writer, value any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(value); err != nil {
		return fmt.Errorf("writing JSON: %w", err)
	}
	return nil
}

// Both human and machine output consume the same command result. Neither
// renderer starts a session, loads host preferences, or writes diagnostics.
func renderResult(cmd *cobra.Command, value any, plain func(io.Writer) error) error {
	if err := cmd.Context().Err(); err != nil {
		return err
	}
	if jsonRequested(cmd) {
		return writeJSON(cmd.OutOrStdout(), value)
	}
	return plain(cmd.OutOrStdout())
}

func addJSONFlag(cmd *cobra.Command) {
	cmd.Flags().Bool("json", false, "output machine-readable JSON")
	cmd.Flags().String("format", "text", "output format: text or json")
}
