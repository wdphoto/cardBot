package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"github.com/wdphoto/cardBot/cardcopy"
	"github.com/wdphoto/cardBot/term"
)

func finiteTestRoot(t *testing.T, info BuildInfo) *cobra.Command {
	t.Helper()
	return newRootCommand(info, rootRuntime{
		detect: func(io.Reader, io.Writer, io.Writer) term.Capabilities {
			return term.Capabilities{}
		},
		start: func(context.Context, BuildInfo, *viper.Viper, *pflag.FlagSet, interactiveOptions, commandStreams) int {
			t.Fatal("finite command entered interactive startup")
			return 1
		},
	})
}

func invokeCLI(ctx context.Context, root *cobra.Command, args ...string) (int, string, string) {
	var out, errs bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errs)
	code := executeRoot(ctx, root, args)
	return code, out.String(), errs.String()
}

func requireJSONError(t *testing.T, code int, out, errs string, wantExit int, wantCode string) {
	t.Helper()
	if code != wantExit || out != "" {
		t.Fatalf("exit=%d stdout=%q stderr=%q, want exit=%d and empty stdout", code, out, errs, wantExit)
	}
	var got struct {
		Code     string `json:"code"`
		ExitCode int    `json:"exit_code"`
		Message  string `json:"message"`
	}
	if err := json.Unmarshal([]byte(errs), &got); err != nil || got.Code != wantCode || got.ExitCode != wantExit || got.Message == "" {
		t.Fatalf("error report=%q (%v), want %s/%d", errs, err, wantCode, wantExit)
	}
}

func TestFiniteVersionAndHelp(t *testing.T) {
	path := isolatedDaemonConfigPath(t)
	info := BuildInfo{Version: "0.0.12-dev", Commit: "abc-dirty", Date: "2026-12-07", Changelog: "not API data"}
	ctx := context.Background()
	for _, args := range [][]string{{"--version"}, {"version"}} {
		code, out, errs := invokeCLI(ctx, finiteTestRoot(t, info), args...)
		if code != 0 || out != "cardbot 0.0.12-dev (commit: abc-dirty, built: 2026-12-07)\n" || errs != "" {
			t.Fatalf("%v: exit=%d stdout=%q stderr=%q", args, code, out, errs)
		}
	}
	code, out, errs := invokeCLI(ctx, finiteTestRoot(t, info), "version", "--json")
	var version map[string]string
	if err := json.Unmarshal([]byte(out), &version); code != 0 || errs != "" || err != nil || len(version) != 3 || version["version"] != info.Version || version["commit"] != info.Commit || version["date"] != info.Date {
		t.Fatalf("version: exit=%d stdout=%q stderr=%q err=%v", code, out, errs, err)
	}
	code, out, errs = invokeCLI(ctx, finiteTestRoot(t, info), "help", "daemon-status", "--json")
	var help struct {
		Command string `json:"command"`
		Flags   []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"flags"`
	}
	if err := json.Unmarshal([]byte(out), &help); code != 0 || errs != "" || err != nil || help.Command != "cardbot daemon-status" {
		t.Fatalf("help: exit=%d stdout=%q stderr=%q err=%v", code, out, errs, err)
	}
	want := map[string]string{"json": "bool", "recent-launches": "int", "timeout": "duration", "help": "bool"}
	for _, flag := range help.Flags {
		if typ, ok := want[flag.Name]; ok {
			if flag.Type != typ {
				t.Fatalf("help flag %s type=%s, want %s", flag.Name, flag.Type, typ)
			}
			delete(want, flag.Name)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing help flags: %v", want)
	}
	code, out, errs = invokeCLI(ctx, finiteTestRoot(t, info), "help", "--json")
	if code != 0 || errs != "" || !json.Valid([]byte(out)) || strings.Contains(out, "target-path-b64") || !strings.Contains(out, `"name": "version"`) {
		t.Fatalf("root help: exit=%d stdout=%q stderr=%q", code, out, errs)
	}
	code, out, errs = invokeCLI(ctx, finiteTestRoot(t, info), "version", "--json", "--help")
	if code != 0 || errs != "" || !strings.Contains(out, "Usage:") || json.Valid([]byte(out)) {
		t.Fatalf("explicit --help: exit=%d stdout=%q stderr=%q", code, out, errs)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("version/help created settings: %v", err)
	}
}

func TestJSONUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"version", "extra", "--json"},
		{"version", "--bogus", "--json"},
		{"version", "--timeout=bogus", "--json"},
		{"version", "--json", "--timeout=-1s"},
		{"daemon-status", "--recent-launches", "-1", "--json"},
		{"daemon-status", "--recent-launches=no", "--json"},
		{"help", "no-such-command", "--json"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), args...)
			requireJSONError(t, code, out, errs, 2, "usage")
		})
	}
	for _, args := range [][]string{
		{"version", "--json=false", "extra"},
		{"version", "--json=invalid"},
		{"version", "--", "--json"},
		{"version", "--timeout", "--json"},
		{"--json"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), args...)
			if code != 2 || out != "" || errs == "" || json.Valid([]byte(errs)) {
				t.Fatalf("exit=%d stdout=%q stderr=%q, want plain usage error", code, out, errs)
			}
		})
	}
}

func TestOutputIntentLeavesFlagValuesUntouched(t *testing.T) {
	root := finiteTestRoot(t, BuildInfo{})
	args := []string{"version", "--timeout=3s", "--json"}
	if !outputIntent(root, args) {
		t.Fatal("did not detect requested JSON")
	}
	version, _, err := root.Find(args)
	if err != nil || version.Flags().Changed("json") || jsonRequested(version) || root.PersistentFlags().Changed("timeout") {
		t.Fatalf("intent probe changed flags: %v", err)
	}
	if timeout, _ := root.PersistentFlags().GetDuration("timeout"); timeout != 0 {
		t.Fatalf("intent probe changed timeout: %s", timeout)
	}
}

func TestJSONInterruptReportsCommittedWork(t *testing.T) {
	for _, tc := range []struct {
		sig  os.Signal
		exit int
		code string
	}{{os.Interrupt, 130, "interrupted"}, {syscall.SIGTERM, 143, "terminated"}} {
		ctx, cancel := context.WithCancelCause(context.Background())
		root := finiteTestRoot(t, BuildInfo{})
		fixture := &cobra.Command{Use: "fixture", RunE: func(cmd *cobra.Command, _ []string) error {
			recordCommittedWork(cmd.Context(), partialWork{ConfigFilesSaved: 1, ConfigPath: "/fixture/config.json"})
			fmt.Fprintln(cmd.OutOrStdout(), "a result not yet published")
			cancel(interrupted{tc.sig})
			return nil
		}}
		addJSONFlag(fixture)
		root.AddCommand(fixture)
		code, out, errs := invokeCLI(ctx, root, "fixture", "--json")
		requireJSONError(t, code, out, errs, tc.exit, tc.code)
		var report errorReport
		if err := json.Unmarshal([]byte(errs), &report); err != nil || report.Partial == nil || report.Partial.ConfigFilesSaved != 1 || report.Partial.ConfigPath != "/fixture/config.json" {
			t.Fatalf("lost committed work: %q %v", errs, err)
		}
	}
}

func TestJSONErrorsClassifyTypedCauses(t *testing.T) {
	for _, tc := range []struct {
		err  error
		exit int
		code string
	}{
		{errors.New("fixture failure"), 1, "runtime_error"},
		{fmt.Errorf("reading: %w", fs.ErrPermission), 3, "permission_denied"},
		{fmt.Errorf("reading internal entry: %w", fs.ErrNotExist), 1, "runtime_error"},
		{targetNotFound(fmt.Errorf("reading target: %w", fs.ErrNotExist)), 4, "not_found"},
		{fmt.Errorf("planning: %w", cardcopy.ErrDestinationConflict), 5, "precondition_failed"},
		{context.DeadlineExceeded, 1, "timeout"},
		{context.Canceled, 1, "cancelled"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			root := finiteTestRoot(t, BuildInfo{})
			fixture := &cobra.Command{Use: "fixture", RunE: func(cmd *cobra.Command, _ []string) error {
				fmt.Fprintln(cmd.OutOrStdout(), "not a completed result")
				return tc.err
			}}
			fixture.Flags().Bool("json", false, "JSON")
			root.AddCommand(fixture)
			code, out, errs := invokeCLI(context.Background(), root, "fixture", "--json")
			requireJSONError(t, code, out, errs, tc.exit, tc.code)
		})
	}
}
