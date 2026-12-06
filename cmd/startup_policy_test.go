package cmd

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"github.com/wdphoto/cardBot/app"
	"github.com/wdphoto/cardBot/cblog"
	"github.com/wdphoto/cardBot/config"
	"github.com/wdphoto/cardBot/term"
)

func clearRuntimeEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"CARDBOT_DESTINATION", "CARDBOT_NAMING", "CARDBOT_LOG_FILE", "CARDBOT_VERIFY_MODE"} {
		t.Setenv(key, "")
	}
	t.Setenv("TERM", "dumb")
	t.Setenv("NO_COLOR", "1")
	t.Setenv("CI", "")
}

func TestDryRunStartupDoesNotWriteHostStateOrCheckUpdates(t *testing.T) {
	for _, saved := range []bool{false, true} {
		name := "fresh"
		if saved {
			name = "saved"
		}
		t.Run(name, func(t *testing.T) {
			path := isolatedDaemonConfigPath(t)
			clearRuntimeEnv(t)
			var before []byte
			if saved {
				cfg := config.Defaults()
				cfg.Meta.LastSeenVersion = "older"
				if err := config.Save(cfg, path); err != nil {
					t.Fatal(err)
				}
				var err error
				before, err = os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
			}
			var out, errs bytes.Buffer
			v, flags := testOverrideViperAndFlags()
			dest := filepath.Join(t.TempDir(), "destination")
			if err := flags.Set("dest", dest); err != nil {
				t.Fatal(err)
			}
			started := false
			deps := startupDeps{
				folder: func(_ context.Context, path string) (string, error) {
					t.Error("dry run started setup")
					return path, nil
				},
				other:         func(context.Context, string, int) (bool, error) { return false, nil },
				openLog:       func(string) (*cblog.Logger, error) { t.Fatal("unexpected log open"); return nil, nil },
				recordVersion: func(string, string) error { t.Fatal("unexpected version write"); return nil },
				checkUpdate: func(context.Context, *cblog.Logger, string) (string, error) {
					t.Error("dry run checked network")
					return "", nil
				},
				session: func(_ context.Context, c app.Config, _ string) error {
					started = true
					if !c.DryRun || c.Cfg.Destination.Path != dest || c.Logger != nil {
						t.Errorf("dry-run config=%+v logger=%v", c.Cfg, c.Logger != nil)
					}
					return nil
				},
			}
			streams := commandStreams{in: strings.NewReader("\n\n"), out: &out, errOut: &errs}
			if code := runInteractiveWith(context.Background(), BuildInfo{Version: "test"}, v, flags, interactiveOptions{DryRun: true}, streams, deps); code != 0 || !started {
				t.Fatalf("code=%d started=%v stderr=%q", code, started, errs.String())
			}
			if saved {
				got, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(got, before) {
					t.Fatalf("dry run changed config: %v", err)
				}
			} else if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("dry run created config: %v", err)
			}
			if _, err := os.Stat(filepath.Join(os.Getenv("HOME"), ".cardbot", "cardbot.log")); !os.IsNotExist(err) {
				t.Fatalf("dry run created log: %v", err)
			}
			if out.Len() != 0 || !strings.Contains(errs.String(), "Dry-run mode") {
				t.Fatalf("stdout=%q stderr=%q", out.String(), errs.String())
			}
		})
	}
}

func TestEffectiveOfflineAndSavedUpdatePreference(t *testing.T) {
	for _, tc := range []struct {
		name                           string
		offline, savedCheck, wantCheck bool
	}{
		{"offline", true, true, false}, {"disabled", false, false, false}, {"default", false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := isolatedDaemonConfigPath(t)
			clearRuntimeEnv(t)
			cfg := config.Defaults()
			cfg.Advanced.CheckUpdates = tc.savedCheck
			cfg.Advanced.LogFile = ""
			cfg.Meta.LastSeenVersion = "older"
			if err := config.Save(cfg, path); err != nil {
				t.Fatal(err)
			}
			checks := 0
			started := false
			var errs bytes.Buffer
			deps := startupDeps{
				folder:        func(context.Context, string) (string, error) { t.Fatal("unexpected setup"); return "", nil },
				other:         func(context.Context, string, int) (bool, error) { return false, nil },
				openLog:       func(string) (*cblog.Logger, error) { t.Fatal("unexpected log"); return nil, nil },
				recordVersion: config.RecordVersion,
				checkUpdate:   func(context.Context, *cblog.Logger, string) (string, error) { checks++; return "", nil },
				session: func(_ context.Context, c app.Config, _ string) error {
					started = true
					if c.Cfg.Advanced.CheckUpdates != tc.wantCheck {
						t.Fatal("effective update preference wrong")
					}
					return nil
				},
			}
			streams := commandStreams{in: strings.NewReader(""), out: io.Discard, errOut: &errs}
			wantChecks := 0
			if tc.wantCheck {
				wantChecks = 1
			}
			if code := runInteractiveWith(context.Background(), BuildInfo{Version: "test"}, nil, nil, interactiveOptions{Offline: tc.offline, Verbose: true}, streams, deps); code != 0 || !started || checks != wantChecks {
				t.Fatalf("code=%d started=%v checks=%d output=%q", code, started, checks, errs.String())
			}
			loaded, _, err := config.Load(path)
			if err != nil || loaded.Advanced.CheckUpdates != tc.savedCheck || !loaded.Output.Color || loaded.Meta.LastSeenVersion != "test" {
				t.Fatalf("saved settings=%+v err=%v", loaded, err)
			}
			if !tc.wantCheck && !strings.Contains(errs.String(), "skipped (") {
				t.Fatalf("missing skip reason: %q", errs.String())
			}
		})
	}
}

func TestFirstRunSetupKeepsOneRunSettingsOutOfSavedConfig(t *testing.T) {
	path := isolatedDaemonConfigPath(t)
	clearRuntimeEnv(t)
	v, flags := testOverrideViperAndFlags()
	chosen := filepath.Join(t.TempDir(), "chosen")
	once := filepath.Join(t.TempDir(), "once")
	if err := flags.Set("dest", once); err != nil {
		t.Fatal(err)
	}
	deps := startupDeps{
		folder:        func(context.Context, string) (string, error) { return chosen, nil },
		other:         func(context.Context, string, int) (bool, error) { return false, nil },
		openLog:       cblog.Open,
		recordVersion: config.RecordVersion,
		checkUpdate: func(context.Context, *cblog.Logger, string) (string, error) {
			t.Fatal("offline checked network")
			return "", nil
		},
		session: func(_ context.Context, c app.Config, _ string) error {
			if c.Cfg.Destination.Path != once || c.Cfg.Naming.Mode != config.NamingTimestamp || c.Cfg.Advanced.CheckUpdates || c.Logger == nil {
				t.Fatalf("effective settings=%+v", c.Cfg)
			}
			return nil
		},
	}
	var errs bytes.Buffer
	if code := runInteractiveWith(context.Background(), BuildInfo{Version: "test"}, v, flags, interactiveOptions{Offline: true}, commandStreams{in: strings.NewReader("2\n"), out: io.Discard, errOut: &errs}, deps); code != 0 {
		t.Fatalf("first run code=%d stderr=%q", code, errs.String())
	}
	loaded, _, err := config.Load(path)
	if err != nil || loaded.Destination.Path != config.ContractPath(chosen) || loaded.Naming.Mode != config.NamingTimestamp || !loaded.Advanced.CheckUpdates || loaded.Meta.LastSeenVersion != "test" {
		t.Fatalf("saved settings=%+v err=%v", loaded, err)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("HOME"), ".cardbot", "cardbot.log")); err != nil {
		t.Fatalf("normal session log: %v", err)
	}
}

func TestSetupPreservesLoginPreferencesWithoutInvokingLaunchctl(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fake is for supported runtime platforms")
	}
	path := isolatedDaemonConfigPath(t)
	clearRuntimeEnv(t)
	fakeBin := t.TempDir()
	trace := filepath.Join(t.TempDir(), "launchctl-called")
	t.Setenv("PATH", fakeBin)
	t.Setenv("FIXTURE_TRACE", trace)
	if err := os.WriteFile(filepath.Join(fakeBin, "launchctl"), []byte("#!/bin/sh\nprintf called > \"$FIXTURE_TRACE\"\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.Daemon.Enabled = true
	cfg.Daemon.StartAtLogin = true
	cfg.Daemon.TerminalApp = "Ghostty"
	cfg.Advanced.LogFile = ""
	cfg.Advanced.CheckUpdates = false
	cfg.Meta.LastSeenVersion = "test"
	if err := config.Save(cfg, path); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "saved-destination")
	var errs bytes.Buffer
	deps := startupDeps{
		folder:        func(context.Context, string) (string, error) { return dest, nil },
		other:         func(context.Context, string, int) (bool, error) { return false, nil },
		openLog:       func(string) (*cblog.Logger, error) { t.Fatal("unexpected log"); return nil, nil },
		recordVersion: func(string, string) error { t.Fatal("unexpected stamp"); return nil },
		checkUpdate: func(context.Context, *cblog.Logger, string) (string, error) {
			t.Fatal("unexpected network")
			return "", nil
		},
		session: func(context.Context, app.Config, string) error { return nil },
	}
	if code := runInteractiveWith(context.Background(), BuildInfo{Version: "test"}, nil, nil, interactiveOptions{Setup: true}, commandStreams{in: strings.NewReader("2\n"), out: io.Discard, errOut: &errs}, deps); code != 0 {
		t.Fatalf("setup code=%d stderr=%q", code, errs.String())
	}
	loaded, _, err := config.Load(path)
	if err != nil || !loaded.Daemon.Enabled || !loaded.Daemon.StartAtLogin || loaded.Daemon.TerminalApp != "Ghostty" || loaded.Destination.Path != config.ContractPath(dest) || loaded.Naming.Mode != config.NamingTimestamp {
		t.Fatalf("saved settings=%+v err=%v", loaded, err)
	}
	if _, err := os.Stat(trace); !os.IsNotExist(err) {
		t.Fatalf("setup invoked launchctl: %v", err)
	}
	if !strings.Contains(errs.String(), "Setup saved.") {
		t.Fatalf("missing setup success: %q", errs.String())
	}
}

func TestOfflineConflictsNeverReachMutatingCommands(t *testing.T) {
	for _, args := range [][]string{{"self-update", "--offline"}, {"--offline", "self-update"}, {"--daemon", "--offline"}} {
		root := NewRootCommand(BuildInfo{})
		never := func(*cobra.Command, []string) error { t.Fatal("offline conflict dispatched"); return nil }
		root.RunE = never
		for _, child := range root.Commands() {
			child.RunE = never
		}
		root.SetArgs(args)
		root.SetOut(io.Discard)
		root.SetErr(io.Discard)
		requireUsageError(t, root.Execute())
	}
}

func TestReadSavedSettingsIsReadOnly(t *testing.T) {
	path := isolatedDaemonConfigPath(t)
	s := readSavedSettings()
	if s.status != config.LoadMissing || s.cfg == nil || !s.cfg.Advanced.CheckUpdates || s.loadErr != nil {
		t.Fatalf("fresh settings=%+v", s)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("read created config: %v", err)
	}
	const malformed = "{"
	if err := os.WriteFile(path, []byte(malformed), 0600); err != nil {
		t.Fatal(err)
	}
	s = readSavedSettings()
	if s.status != config.LoadMalformed || len(s.warnings) == 0 {
		t.Fatalf("malformed settings=%+v", s)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != malformed {
		t.Fatalf("read changed malformed config: %q %v", got, err)
	}
}

func TestOfflineFlagIsAcceptedForLocalSession(t *testing.T) {
	t.Setenv("CI", "")
	started := false
	root := newRootCommand(BuildInfo{}, rootRuntime{
		detect: func(io.Reader, io.Writer, io.Writer) term.Capabilities {
			return term.Capabilities{Stdin: true, Stderr: true}
		},
		start: func(_ context.Context, _ BuildInfo, _ *viper.Viper, _ *pflag.FlagSet, opts interactiveOptions, _ commandStreams) int {
			started = true
			if !opts.Offline {
				t.Fatal("offline flag lost")
			}
			return 0
		},
	})
	root.SetArgs([]string{"--offline"})
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	if err := root.Execute(); err != nil || !started {
		t.Fatalf("offline dispatch: started=%v err=%v", started, err)
	}
}
