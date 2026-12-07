package cmd

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"github.com/wdphoto/cardBot/term"
)

func TestDaemonRunGroupSharesHeadlessDispatch(t *testing.T) {
	for _, args := range [][]string{{"--daemon"}, {"daemon", "run"}} {
		called := false
		root := newRootCommand(BuildInfo{}, rootRuntime{detect: func(io.Reader, io.Writer, io.Writer) term.Capabilities { return term.Capabilities{} }, start: func(ctx context.Context, _ BuildInfo, _ *viper.Viper, _ *pflag.FlagSet, opts interactiveOptions, _ commandStreams) int {
			called = true
			if !opts.Daemon {
				t.Fatal("not daemon")
			}
			if _, ok := ctx.Deadline(); ok {
				t.Fatal("watcher default deadline")
			}
			return 0
		}})
		code, _, errs := invokeCLI(context.Background(), root, args...)
		if code != 0 || !called {
			t.Fatalf("%v: %d %s called=%v", args, code, errs, called)
		}
	}
}

func TestDaemonRunGroupRejectsMismatchedFlags(t *testing.T) {
	for _, args := range [][]string{{"daemon", "run", "--offline"}, {"daemon", "run", "--setup"}, {"daemon", "run", "/card"}} {
		code, _, _ := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), args...)
		if code != 2 {
			t.Fatalf("%v exit %d", args, code)
		}
	}
}

func TestGroupDebugAndLegacyStatusAreReadOnly(t *testing.T) {
	isolatedDaemonConfigPath(t)
	for _, args := range [][]string{{"daemon", "debug", "status"}, {"daemon-debug", "status"}} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		code, out, errs := invokeCLI(ctx, finiteTestRoot(t, BuildInfo{}), args...)
		cancel()
		if code != 0 || out != "Daemon debug logging: disabled\n" || errs != "" {
			t.Fatalf("%v: %d %q %q", args, code, out, errs)
		}
	}
}
