package cmd

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"github.com/wdphoto/cardBot/app"
	"github.com/wdphoto/cardBot/cblog"
	"github.com/wdphoto/cardBot/config"
	"github.com/wdphoto/cardBot/term"
)

func TestSignalsClassifiedAfterHandlerCleanup(t *testing.T) {
	for _, tc := range []struct {
		sig  os.Signal
		code int
	}{{os.Interrupt, 130}, {syscall.SIGTERM, 143}} {
		t.Run(tc.sig.String(), func(t *testing.T) {
			signals := make(chan os.Signal, 1)
			ctx, stop := signalChannelContext(context.Background(), signals)
			defer stop()
			started := make(chan struct{})
			cleaned := make(chan struct{})
			root := &cobra.Command{Use: "fixture", SilenceUsage: true, SilenceErrors: true, RunE: func(c *cobra.Command, _ []string) error {
				close(started)
				defer close(cleaned)
				<-c.Context().Done()
				return nil // daemon/session cleanup can finish normally
			}}
			var errs bytes.Buffer
			root.SetArgs([]string{})
			root.SetErr(&errs)
			done := make(chan int, 1)
			go func() { done <- executeRoot(ctx, root, nil) }()
			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("command did not start")
			}
			signals <- tc.sig
			select {
			case code := <-done:
				if code != tc.code || !strings.Contains(errs.String(), "Interrupted") {
					t.Fatalf("exit=%d stderr=%q", code, errs.String())
				}
				select {
				case <-cleaned:
				default:
					t.Fatal("exit before cleanup")
				}
			case <-time.After(time.Second):
				t.Fatal("signal did not cancel command")
			}
		})
	}
}

func TestCommandTimeoutCancelsSessionAndReportsFailure(t *testing.T) {
	t.Setenv("CI", "")
	root := newRootCommand(BuildInfo{}, rootRuntime{
		detect: func(io.Reader, io.Writer, io.Writer) term.Capabilities {
			return term.Capabilities{Stdin: true, Stderr: true}
		},
		start: func(ctx context.Context, _ BuildInfo, _ *viper.Viper, _ *pflag.FlagSet, _ interactiveOptions, _ commandStreams) int {
			<-ctx.Done()
			return 0
		},
	})
	var errs bytes.Buffer
	root.SetArgs([]string{"--timeout", "10ms"})
	root.SetOut(io.Discard)
	root.SetErr(&errs)
	if code := executeRoot(context.Background(), root, []string{"--timeout", "10ms"}); code != 1 || !strings.Contains(errs.String(), "timed out") {
		t.Fatalf("timeout code=%d stderr=%q", code, errs.String())
	}
	root = NewRootCommand(BuildInfo{})
	root.SetArgs([]string{"--timeout=-1s", "--daemon"})
	root.RunE = func(*cobra.Command, []string) error { t.Fatal("negative timeout dispatched"); return nil }
	requireUsageError(t, root.Execute())
}

func TestStartupCancellationStopsBeforeSession(t *testing.T) {
	path := isolatedDaemonConfigPath(t)
	for _, key := range []string{"CARDBOT_DESTINATION", "CARDBOT_NAMING", "CARDBOT_LOG_FILE", "CARDBOT_VERIFY_MODE"} {
		t.Setenv(key, "")
	}
	cfg := config.Defaults()
	cfg.Advanced.LogFile = ""
	cfg.Meta.LastSeenVersion = "test"
	if err := config.Save(cfg, path); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var out bytes.Buffer
	deps := startupDeps{
		folder:        func(context.Context, string) (string, error) { t.Fatal("unexpected picker"); return "", nil },
		other:         func(context.Context, string, int) (bool, error) { return false, nil },
		openLog:       func(string) (*cblog.Logger, error) { t.Fatal("unexpected log open"); return nil, nil },
		recordVersion: func(string, string) error { t.Fatal("unexpected version write"); return nil },
		checkUpdate: func(c context.Context, _ *cblog.Logger, _ string) (string, error) {
			cancel()
			return "", c.Err()
		},
		session: func(context.Context, app.Config, string) error {
			t.Error("cancelled startup entered session")
			return nil
		},
	}
	streams := commandStreams{in: strings.NewReader(""), out: io.Discard, errOut: &out}
	if code := runInteractiveWith(ctx, BuildInfo{Version: "test"}, nil, nil, interactiveOptions{}, streams, deps); code == 0 {
		t.Fatal("cancelled startup reported success")
	}
}

type blockedInput struct {
	started chan struct{}
	release chan struct{}
}

func (b *blockedInput) Read([]byte) (int, error) {
	close(b.started)
	<-b.release
	return 0, io.EOF
}

func TestSetupReadCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b := &blockedInput{started: make(chan struct{}), release: make(chan struct{})}
	defer close(b.release)
	done := make(chan error, 1)
	go func() {
		_, err := promptDestinationWithIO(ctx, "/default", bufio.NewReader(b), io.Discard,
			func(context.Context, string) (string, error) { return "", errors.New("picker unavailable") })
		done <- err
	}()
	select {
	case <-b.started:
	case <-time.After(time.Second):
		t.Fatal("setup did not start reading")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("setup cancellation: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled setup waited on blocked input")
	}
}
