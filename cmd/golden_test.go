package cmd

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/wdphoto/cardBot/app"
	"github.com/wdphoto/cardBot/cblog"
	"github.com/wdphoto/cardBot/config"
	"github.com/wdphoto/cardBot/term"
)

// These files pin the rendered CLI text, not a particular host's settings
// or launchd state. Review the diff when regenerating an expected output.
var updateGolden = flag.Bool("update", false, "update golden files")

// Keep the startup portion of the operator view next to the app package's
// scan/progress/copy snapshots. Use actual startup rendering with fake effects.
func TestStartupOperatorViewGolden(t *testing.T) {
	path := isolatedDaemonConfigPath(t)
	clearRuntimeEnv(t)
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("NO_COLOR", "")
	cfg := config.Defaults()
	cfg.Advanced.LogFile = ""
	cfg.Meta.LastSeenVersion = "fixture"
	if err := config.Save(cfg, path); err != nil {
		t.Fatal(err)
	}
	const stamp = "2026-01-02T03:04:05"
	for _, color := range []bool{false, true} {
		name := "plain"
		if color {
			name = "color"
		}
		t.Run(name, func(t *testing.T) {
			var out, errs bytes.Buffer
			deps := startupDeps{
				folder:        func(context.Context, string) (string, error) { t.Fatal("unexpected picker"); return "", nil },
				other:         func(context.Context, string, int) (bool, error) { return false, nil },
				openLog:       func(string) (*cblog.Logger, error) { t.Fatal("unexpected log"); return nil, nil },
				recordVersion: func(string, string) error { t.Fatal("unexpected stamp"); return nil },
				checkUpdate: func(context.Context, *cblog.Logger, string) (string, error) {
					t.Fatal("offline lookup")
					return "", nil
				},
				session: func(context.Context, app.Config, string) error { return nil },
			}
			streams := commandStreams{in: strings.NewReader(""), out: &out, errOut: &errs, capabilities: term.Capabilities{Stdin: true, Stdout: true, Stderr: true}, noColor: !color}
			if code := runInteractiveWith(context.Background(), BuildInfo{Version: "fixture"}, nil, nil, interactiveOptions{Offline: true}, streams, deps); code != 0 || out.Len() != 0 {
				t.Fatalf("startup code=%d stdout=%q stderr=%q", code, out.String(), errs.String())
			}
			got := regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}`).ReplaceAllString(errs.String(), stamp)
			ui := term.NewPresentation(io.Discard, term.Style{Color: color})
			indent := strings.Repeat(" ", 21)
			var snapshot bytes.Buffer
			for _, line := range strings.SplitAfter(got, "\n") {
				const continuation = " Checking for updates — skipped (offline)\n"
				if strings.HasSuffix(line, continuation) {
					prefix := strings.TrimSuffix(line, continuation)
					if prefix != indent && prefix != ui.Timestamp(stamp) {
						t.Fatalf("invalid update continuation prefix: %q", prefix)
					}
					line = indent + continuation
				}
				if line != "" {
					fmt.Fprintf(&snapshot, "%q\n", line)
				}
			}
			golden := filepath.Join("testdata", "startup_"+name+".golden")
			if *updateGolden {
				if err := os.WriteFile(golden, snapshot.Bytes(), 0644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(string(want), snapshot.String()); diff != "" {
				t.Errorf("startup view changed (-want +got):\n%s", diff)
			}
		})
	}
}

func TestFprintDaemonStatusReport_default(t *testing.T) {
	t.Parallel()

	report := daemonStatusReport{
		Version:    "0.6.1",
		PID:        12345,
		ConfigPath: "~/Library/Application Support/cardbot/config.json",
		Daemon: daemonStatusDaemonReport{
			Enabled:          true,
			StartAtLogin:     true,
			TerminalApp:      "Terminal",
			WorkingDirectory: "~/Pictures/cardBot",
			LaunchArgs:       []string{},
			Debug:            false,
		},
		SingleInstanceGuard: daemonStatusSIGuardReport{
			Enabled:     true,
			ProcessName: "cardbot",
		},
		DaemonInstance: daemonStatusDIReport{
			Running:    true,
			RunningPID: 54321,
		},
		LaunchAgent: daemonStatusLAReport{
			Supported: true,
			PlistPath: "~/Library/LaunchAgents/com.cardbot.daemon.plist",
			Installed: true,
			Loaded:    true,
		},
	}

	var buf bytes.Buffer
	fprintDaemonStatusReport(&buf, report)

	golden := filepath.Join("testdata", t.Name()+".golden")
	if *updateGolden {
		os.MkdirAll("testdata", 0755)
		os.WriteFile(golden, buf.Bytes(), 0644)
		return
	}

	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden file: %v (run with -update to create)", err)
	}

	if diff := cmp.Diff(string(want), buf.String()); diff != "" {
		t.Errorf("output mismatch (-want +got):\n%s", diff)
	}
}

func TestFprintVerboseSettings_defaults(t *testing.T) {
	t.Parallel()

	cfg := config.Defaults()
	cfgPath := "~/Library/Application Support/cardbot/config.json"

	var buf bytes.Buffer
	fprintVerboseSettings(&buf, cfg, cfgPath)

	golden := filepath.Join("testdata", t.Name()+".golden")
	if *updateGolden {
		os.MkdirAll("testdata", 0755)
		os.WriteFile(golden, buf.Bytes(), 0644)
		return
	}

	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden file: %v (run with -update to create)", err)
	}

	if diff := cmp.Diff(string(want), buf.String()); diff != "" {
		t.Errorf("output mismatch (-want +got):\n%s", diff)
	}
}
