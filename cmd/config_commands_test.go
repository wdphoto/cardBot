package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"github.com/wdphoto/cardBot/config"
	"github.com/wdphoto/cardBot/term"
)

func TestConfigShowPrecedence(t *testing.T) {
	path := isolatedDaemonConfigPath(t)
	clearRuntimeEnv(t)
	ctx := context.Background()
	check := func(args []string, status, dest, naming, verify string, sources map[string]string) {
		t.Helper()
		code, out, errs := invokeCLI(ctx, finiteTestRoot(t, BuildInfo{}), args...)
		var report struct {
			ConfigPath   string            `json:"config_path"`
			ConfigStatus string            `json:"config_status"`
			Settings     config.Config     `json:"settings"`
			Sources      map[string]string `json:"sources"`
			Warnings     []string          `json:"warnings"`
		}
		if err := json.Unmarshal([]byte(out), &report); err != nil || code != 0 || errs != "" || report.ConfigPath != path || report.ConfigStatus != status {
			t.Fatalf("%v: exit=%d stdout=%q stderr=%q err=%v", args, code, out, errs, err)
		}
		if report.Settings.Destination.Path != dest || report.Settings.Naming.Mode != naming || report.Settings.Advanced.VerifyMode != verify {
			t.Fatalf("effective settings: %+v", report.Settings)
		}
		if len(report.Sources) != 13 || report.Warnings == nil {
			t.Fatalf("source/diagnostic fields: %+v", report)
		}
		for key, want := range sources {
			if report.Sources[key] != want {
				t.Errorf("source for %s = %q, want %q", key, report.Sources[key], want)
			}
		}
	}
	check([]string{"config", "show", "--json"}, "missing", config.Defaults().Destination.Path, "original", "size", map[string]string{"destination.path": "default", "advanced.check_updates": "default"})
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("query created settings: %v", err)
	}
	const saved = `{"Destination":{"Path":"saved "},"output":{"color":true},"advanced":{"verify_mode":"checksum","exif_workers":null},"unknown":42}`
	if err := os.WriteFile(path, []byte(saved), 0600); err != nil {
		t.Fatal(err)
	}
	check([]string{"config", "show", "--json"}, "valid", "saved ", "original", "full", map[string]string{"destination.path": "file", "output.color": "file", "naming.mode": "default", "advanced.exif_workers": "default", "advanced.verify_mode": "file"})
	t.Setenv("CARDBOT_DESTINATION", "env ")
	t.Setenv("CARDBOT_NAMING", " TIMESTAMP ")
	t.Setenv("CARDBOT_VERIFY_MODE", "sha256")
	check([]string{"config", "show", "--json"}, "valid", "env ", "timestamp", "full", map[string]string{"destination.path": "environment", "naming.mode": "environment", "advanced.verify_mode": "environment"})
	check([]string{"config", "show", "--dest", "flag ", "--naming", "original", "--verify-mode", "size", "--json"}, "valid", "flag ", "original", "size", map[string]string{"destination.path": "flag", "naming.mode": "flag", "advanced.verify_mode": "flag"})
	if got, err := os.ReadFile(path); err != nil || string(got) != saved {
		t.Fatalf("show modified configuration: %q, %v", got, err)
	}
}

func TestConfigShowLaunchArgsNullProvenance(t *testing.T) {
	path := isolatedDaemonConfigPath(t)
	clearRuntimeEnv(t)
	check := func(want string) {
		t.Helper()
		code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), "config", "show", "--json")
		var r settingsReport
		if err := json.Unmarshal([]byte(out), &r); err != nil || code != 0 || errs != "" || r.Sources["daemon.launch_args"] != want {
			t.Fatalf("launch args source: want %q, exit=%d stdout=%q stderr=%q err=%v", want, code, out, errs, err)
		}
	}
	for _, tc := range []struct{ raw, want string }{
		{`{"daemon":{}}`, "default"},
		{`{"daemon":{"launch_args":null}}`, "default"},
		{`{"daemon":{"launch_args":[]}}`, "file"},
		{`{"daemon":{"launch_args":["custom"]}}`, "file"},
	} {
		if err := os.WriteFile(path, []byte(tc.raw), 0600); err != nil {
			t.Fatal(err)
		}
		check(tc.want)
	}
	if err := config.Save(config.Defaults(), path); err != nil {
		t.Fatal(err)
	}
	check("default")
}

func TestConfigShowObservesMalformedAndFutureSettingsWithoutWriting(t *testing.T) {
	path := isolatedDaemonConfigPath(t)
	clearRuntimeEnv(t)
	for _, tc := range []struct{ raw, status string }{{"{broken", "malformed"}, {"null", "malformed"}, {`{"$schema":"future"}`, "unsupported-schema"}} {
		if err := os.WriteFile(path, []byte(tc.raw), 0600); err != nil {
			t.Fatal(err)
		}
		code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), "config", "show", "--json")
		var report settingsReport
		if err := json.Unmarshal([]byte(out), &report); err != nil || code != 0 || errs != "" || string(report.ConfigStatus) != tc.status || report.Settings.Destination.Path != config.Defaults().Destination.Path || report.Sources["destination.path"] != "default" || len(report.Warnings) == 0 {
			t.Fatalf("fallback exit=%d report=%q stderr=%q err=%v", code, out, errs, err)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != tc.raw {
			t.Fatalf("query modified settings: %q %v", got, err)
		}
	}
}

func TestConfigShowRejectsInvalidOverrides(t *testing.T) {
	path := isolatedDaemonConfigPath(t)
	clearRuntimeEnv(t)
	for _, args := range [][]string{
		{"config", "show", "--dest", "", "--json"},
		{"config", "show", "--naming", "nope", "--json"},
		{"config", "show", "--verify-mode", "nope", "--json"},
	} {
		code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), args...)
		requireJSONError(t, code, out, errs, 2, "usage")
	}
	t.Setenv("CARDBOT_VERIFY_MODE", "nope")
	code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), "config", "show", "--json")
	requireJSONError(t, code, out, errs, 2, "usage")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("invalid query wrote settings: %v", err)
	}
}

func TestFiniteConfigSetupOnlySavesAcceptedSettings(t *testing.T) {
	path := isolatedDaemonConfigPath(t)
	clearRuntimeEnv(t)
	t.Setenv("CI", "true")
	t.Setenv("CARDBOT_DESTINATION", "/env-dest")
	t.Setenv("CARDBOT_NAMING", "original")
	t.Setenv("CARDBOT_VERIFY_MODE", "full")
	const old = `{"destination":{"path":"old","extra":true},"naming":{"mode":"original"},"daemon":{"enabled":true,"start_at_login":true,"terminal_app":"Ghostty"},"advanced":{"verify_mode":"size","log_file":"saved-log"},"meta":{"last_seen_version":"old"},"other":{"keep":42}}`
	if err := os.WriteFile(path, []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "destination ")
	for _, args := range [][]string{
		{"config", "setup", "--json"},
		{"config", "setup", "--dest", dest, "--naming", "timestamp", "--json"},
		{"config", "setup", "--dest", dest, "--naming", "invalid", "--yes", "--json"},
		{"config", "setup", "--dest", dest, "--naming", "timestamp", "--yes", "--verify-mode", "invalid", "--json"},
		{"config", "setup", "--dest", dest, "--yes", "--json"},
	} {
		code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), args...)
		requireJSONError(t, code, out, errs, 2, "usage")
		if got, err := os.ReadFile(path); err != nil || string(got) != old {
			t.Fatalf("%v changed settings: %q %v", args, got, err)
		}
	}
	code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), "config", "setup", "--dest", dest, "--naming", "timestamp", "--yes", "--no-input", "--json")
	if code != 0 || !json.Valid([]byte(out)) || errs != "" {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, out, errs)
	}
	cfg, _, err := config.Load(path)
	if err != nil || cfg.Destination.Path != config.ContractPath(dest) || cfg.Naming.Mode != "timestamp" || cfg.Advanced.VerifyMode != "size" || cfg.Advanced.LogFile != "saved-log" || !cfg.Daemon.StartAtLogin || cfg.Meta.LastSeenVersion != "old" {
		t.Fatalf("saved config=%+v err=%v", cfg, err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), `"extra": true`) || !strings.Contains(string(data), `"keep": 42`) {
		t.Fatalf("lost unknown fields: %s %v", data, err)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatalf("setup created destination: %v", err)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("HOME"), ".cardbot")); !os.IsNotExist(err) {
		t.Fatalf("setup created log state: %v", err)
	}
}

func TestFiniteConfigSetupRefusesInvalidSettings(t *testing.T) {
	path := isolatedDaemonConfigPath(t)
	clearRuntimeEnv(t)
	for _, old := range []string{"{", "null", `{"$schema":"future-v2"}`} {
		if err := os.WriteFile(path, []byte(old), 0600); err != nil {
			t.Fatal(err)
		}
		code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), "config", "setup", "--dest", "/new", "--naming", "timestamp", "--yes", "--json")
		requireJSONError(t, code, out, errs, 5, "precondition_failed")
		if got, err := os.ReadFile(path); err != nil || string(got) != old {
			t.Fatalf("invalid config overwritten: %q %v", got, err)
		}
	}
}

func interactiveSetupRoot(t *testing.T) *cobra.Command {
	t.Helper()
	return newRootCommand(BuildInfo{}, rootRuntime{
		detect: func(io.Reader, io.Writer, io.Writer) term.Capabilities {
			return term.Capabilities{Stdin: true, Stderr: true}
		},
		start: func(context.Context, BuildInfo, *viper.Viper, *pflag.FlagSet, interactiveOptions, commandStreams) int {
			t.Fatal("finite setup entered watcher")
			return 1
		},
	})
}

type cancelAfterConfigSave struct {
	context.Context
	cancel context.CancelFunc
	path   string
}

func (c cancelAfterConfigSave) Err() error {
	if _, err := os.Stat(c.path); err == nil {
		c.cancel()
	}
	return c.Context.Err()
}

func TestFiniteSetupLateCancellationReportsSave(t *testing.T) {
	path := isolatedDaemonConfigPath(t)
	clearRuntimeEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	code, out, errs := invokeCLI(cancelAfterConfigSave{Context: ctx, cancel: cancel, path: path}, finiteTestRoot(t, BuildInfo{}), "config", "setup", "--dest", "/accepted", "--naming", "timestamp", "--yes", "--json")
	requireJSONError(t, code, out, errs, 1, "cancelled")
	var report errorReport
	if err := json.Unmarshal([]byte(errs), &report); err != nil || report.Partial == nil || report.Partial.ConfigFilesSaved != 1 || report.Partial.ConfigPath != path || report.Partial.DestinationPath != "/accepted" {
		t.Fatalf("late cancellation lost committed save: %q %v", errs, err)
	}
	cfg, _, err := config.Load(path)
	if err != nil || cfg.Destination.Path != "/accepted" || cfg.Naming.Mode != "timestamp" {
		t.Fatalf("committed config=%+v err=%v", cfg, err)
	}
}

type brokenResultWriter struct{}

func (brokenResultWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestFiniteSetupOutputFailureReportsSave(t *testing.T) {
	path := isolatedDaemonConfigPath(t)
	clearRuntimeEnv(t)
	root := finiteTestRoot(t, BuildInfo{})
	root.SetOut(brokenResultWriter{})
	var errs bytes.Buffer
	root.SetErr(&errs)
	code := executeRoot(context.Background(), root, []string{"config", "setup", "--dest", "/accepted", "--naming", "timestamp", "--yes", "--json"})
	requireJSONError(t, code, "", errs.String(), 1, "runtime_error")
	var report errorReport
	if err := json.Unmarshal(errs.Bytes(), &report); err != nil || report.Partial == nil || report.Partial.ConfigFilesSaved != 1 || report.Partial.ConfigPath != path {
		t.Fatalf("output error lost save: %q %v", errs.String(), err)
	}
}

func TestFiniteSetupConsentAndEOF(t *testing.T) {
	path := isolatedDaemonConfigPath(t)
	clearRuntimeEnv(t)
	t.Setenv("CI", "")
	for _, tc := range []struct {
		input   string
		success bool
	}{
		{"/accepted \n2\n", false},
		{"/accepted \n2\nn\n", false},
		{"/accepted \n2\ny\n", true},
	} {
		root := interactiveSetupRoot(t)
		root.SetIn(strings.NewReader(tc.input))
		code, out, errs := invokeCLI(context.Background(), root, "config", "setup")
		if (code == 0) != tc.success || strings.Contains(out, "Setup saved") != tc.success {
			t.Fatalf("input=%q exit=%d stdout=%q stderr=%q", tc.input, code, out, errs)
		}
		if !tc.success {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("setup without consent saved: %v", err)
			}
		} else if cfg, _, err := config.Load(path); err != nil || cfg.Destination.Path != "/accepted " || cfg.Naming.Mode != "timestamp" {
			t.Fatalf("accepted settings=%+v err=%v", cfg, err)
		}
	}
}
