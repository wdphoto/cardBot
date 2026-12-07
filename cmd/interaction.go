package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"github.com/wdphoto/cardBot/detect"
	"github.com/wdphoto/cardBot/term"
)

type commandStreams struct {
	in           io.Reader
	out, errOut  io.Writer
	capabilities term.Capabilities
	noColor      bool
}

type rootRuntime struct {
	listCards func(context.Context) ([]*detect.Card, error)
	detect    func(io.Reader, io.Writer, io.Writer) term.Capabilities
	start     func(context.Context, BuildInfo, *viper.Viper, *pflag.FlagSet, interactiveOptions, commandStreams) int
}

func (r rootRuntime) streams(cmd *cobra.Command) commandStreams {
	in, out, errOut := cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr()
	noColor, _ := cmd.Flags().GetBool("no-color")
	return commandStreams{in: in, out: out, errOut: errOut, capabilities: r.detect(in, out, errOut), noColor: noColor}
}

func (s commandStreams) presentation(preferColor, unattended bool) *term.Presentation {
	return term.NewPresentation(s.errOut, term.StyleFor(s.capabilities.Stderr, preferColor, s.noColor, unattended || inCI()))
}

// Finite commands do not need to load saved UI preferences or animate.
func commandPresentation(cmd *cobra.Command) *term.Presentation {
	return term.NewPresentation(cmd.ErrOrStderr(), term.Style{})
}

func inCI() bool {
	value := strings.TrimSpace(os.Getenv("CI"))
	return strings.EqualFold(value, "true") || value == "1"
}

// Prompts live on stderr. Redirecting data on stdout alone must not turn a
// human session into an unattended one. Explicit interaction may override CI
// but cannot manufacture a terminal or override --no-input.
func sessionAllowed(cmd *cobra.Command, opts interactiveOptions, caps term.Capabilities) (bool, error) {
	if opts.Daemon {
		return true, nil // the daemon never reads menu or setup input
	}
	if caps.Stdin && caps.Stderr && !opts.NoInput && (!inCI() || opts.Interactive) {
		return true, nil
	}
	if opts.Interactive || opts.Setup || opts.DryRun || opts.TargetPath != "" || opts.Verbose || ingestFlagsChanged(cmd.Flags()) {
		return false, invocationError(cmd, fmt.Errorf("interactive card sessions require terminal stdin and stderr (and no --no-input); run in a terminal or use an explicit non-interactive command"))
	}
	// With no operation requested, automation gets help, not a watcher.
	return false, nil
}
