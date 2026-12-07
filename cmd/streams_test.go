package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/wdphoto/cardBot/app"
	"github.com/wdphoto/cardBot/cblog"
	"github.com/wdphoto/cardBot/config"
	"github.com/wdphoto/cardBot/term"
)

func TestDaemonDebugUsesCommandWriters(t *testing.T) {
	path := isolatedDaemonConfigPath(t)
	root := NewRootCommand(BuildInfo{})
	var out, errs bytes.Buffer
	root.SetArgs([]string{"daemon-debug", "status"})
	root.SetOut(&out)
	root.SetErr(&errs)
	if err := root.Execute(); err != nil || out.String() != "Daemon debug logging: disabled\n" || errs.Len() != 0 {
		t.Fatalf("stdout=%q stderr=%q err=%v", out.String(), errs.String(), err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("status created config: %v", err)
	}
}

func TestDaemonStatusJSONHasNoDiagnosticChrome(t *testing.T) {
	var out bytes.Buffer
	report := daemonStatusReport{Version: "test", PID: 123, Daemon: daemonStatusDaemonReport{LaunchArgs: []string{}}}
	if err := writeJSON(&out, report); err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("testdata/daemon_status.json")
	if err != nil || !bytes.Equal(out.Bytes(), fixture) {
		t.Fatalf("daemon status schema changed: %v\n%s", err, out.String())
	}
	var got daemonStatusReport
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.Version != report.Version || got.PID != report.PID {
		t.Fatalf("JSON report=%q err=%v", out.String(), err)
	}
}

func TestStartupPresentationUsesOnlyDiagnosticStream(t *testing.T) {
	path := isolatedDaemonConfigPath(t)
	cfg := config.Defaults()
	cfg.Advanced.LogFile = ""
	cfg.Meta.LastSeenVersion = "test"
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("NO_COLOR", "")
	t.Setenv("CI", "")
	for _, key := range []string{"CARDBOT_DESTINATION", "CARDBOT_NAMING", "CARDBOT_LOG_FILE", "CARDBOT_VERIFY_MODE"} {
		t.Setenv(key, "")
	}
	for _, tc := range []struct {
		name, noColorEnv, terminal, ci string
		caps                           term.Capabilities
		noColor, preferColor           bool
		wantColor, wantRedraw          bool
	}{
		{"piped", "", "xterm", "", term.Capabilities{}, false, true, false, false},
		{"stdout pipe, stderr tty", "", "xterm", "", term.Capabilities{Stdin: true, Stderr: true}, false, true, true, true},
		{"NO_COLOR", "1", "xterm", "", term.Capabilities{Stdin: true, Stderr: true}, false, true, false, false},
		{"dumb", "", "dumb", "", term.Capabilities{Stdin: true, Stdout: true, Stderr: true}, false, true, false, false},
		{"flag", "", "xterm", "", term.Capabilities{Stdin: true, Stderr: true}, true, true, false, false},
		{"saved plain", "", "xterm", "", term.Capabilities{Stdin: true, Stderr: true}, false, false, false, false},
		{"CI", "", "xterm", "true", term.Capabilities{Stdin: true, Stderr: true}, false, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("NO_COLOR", tc.noColorEnv)
			t.Setenv("TERM", tc.terminal)
			t.Setenv("CI", tc.ci)
			cfg.Output.Color = tc.preferColor
			if err := config.Save(cfg, path); err != nil {
				t.Fatal(err)
			}
			var out, errs bytes.Buffer
			deps := startupDeps{
				folder:        func(context.Context, string) (string, error) { t.Fatal("unexpected picker"); return "", nil },
				other:         func(context.Context, string, int) (bool, error) { return false, nil },
				openLog:       func(string) (*cblog.Logger, error) { t.Fatal("unexpected log open"); return nil, nil },
				recordVersion: func(string, string) error { t.Fatal("unexpected version write"); return nil },
				checkUpdate:   func(context.Context, *cblog.Logger, string) (string, error) { return "", nil },
				session: func(_ context.Context, c app.Config, _ string) error {
					c.UI.Printf("%s Fixture card ready\n", c.UI.Timestamp("fixture"))
					c.UI.Redraw("progress")
					return nil
				},
			}
			streams := commandStreams{in: strings.NewReader(""), out: &out, errOut: &errs, capabilities: tc.caps, noColor: tc.noColor}
			if code := runInteractiveWith(context.Background(), BuildInfo{Version: "test"}, nil, nil, interactiveOptions{}, streams, deps); code != 0 {
				t.Fatalf("startup code=%d stderr=%q", code, errs.String())
			}
			got := errs.String()
			if out.Len() != 0 || strings.Contains(got, "\x1b[") != tc.wantColor || strings.Contains(got, "\r") != tc.wantRedraw {
				t.Fatalf("stream policy: stdout=%q stderr=%q", out.String(), got)
			}
			for _, want := range []string{"Starting cardBot vtest", "Checking for updates", "Fixture card ready"} {
				if !strings.Contains(got, want) {
					t.Fatalf("missing %q: %s", want, got)
				}
			}
		})
	}
}

func TestNoColorIsAcceptedOnReadOnlyCommands(t *testing.T) {
	isolatedDaemonConfigPath(t)
	root := NewRootCommand(BuildInfo{Version: "test", Commit: "none", Date: "unknown"})
	var out, errs bytes.Buffer
	root.SetArgs([]string{"--no-color", "--version"})
	root.SetOut(&out)
	root.SetErr(&errs)
	if err := root.Execute(); err != nil || strings.Contains(out.String(), "\x1b") || out.String() != "cardbot test\n" || errs.Len() != 0 {
		t.Fatalf("stdout=%q stderr=%q err=%v", out.String(), errs.String(), err)
	}
}
