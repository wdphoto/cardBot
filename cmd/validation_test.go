package cmd

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func requireUsageError(t *testing.T, err error) {
	t.Helper()
	var e commandError
	if !errors.As(err, &e) || e.code != 2 {
		t.Fatalf("error = %v (%T), want usage exit 2", err, err)
	}
}

func TestInvalidInvocationNeverDispatches(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte("/fixture/Card "))
	for _, args := range [][]string{
		{"--reset", "--dry-run"},
		{"--setup", "--reset"},
		{"--setup", "--dry-run"},
		{"--daemon", "--dry-run"},
		{"--daemon", "--setup"},
		{"--daemon", "--reset"},
		{"--daemon", "/fixture/card"},
		{"--daemon", "--target-path-b64", encoded},
		{"--target-path-b64", encoded, "/fixture/other"},
		{"--target-path-b64", "not base64"},
		{"--target-path-b64", ""},
		{"--target-path-b64", base64.StdEncoding.EncodeToString([]byte("\x00"))},
		{"--version", "--reset"},
		{"--reset", "/fixture/card"},
		{"--yes"},
		{"--dest", ""},
		{"--naming", "invalid"},
		{"--verify-mode", "invalid"},
		{"--version", "--naming", "timestamp"},
		{"--reset", "--yes", "--verify-mode", "full"},
		{""},
		{"/fixture/one", "/fixture/two"},
		{"daemon-statuz"},
		{"--bogus"},
		{"daemon-status", "--bogus"},
		{"self-update", "extra"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			root := NewRootCommand(BuildInfo{Version: "test"})
			never := func(*cobra.Command, []string) error {
				t.Fatal("invalid invocation reached an operation")
				return nil
			}
			root.RunE = never
			for _, child := range root.Commands() {
				child.RunE = never
			}
			root.SetArgs(args)
			root.SetOut(io.Discard)
			root.SetErr(io.Discard)
			requireUsageError(t, root.Execute())
		})
	}
}

func TestResetRequiresExplicitIntentAndNeverWinsOverPreview(t *testing.T) {
	path := isolatedDaemonConfigPath(t)
	const fixture = `{"destination":{"path":"fixture-destination"}}`
	for _, args := range [][]string{{"--reset", "--dry-run"}, {"--reset"}, {"--reset", "--yes", "--dry-run"}} {
		if err := os.WriteFile(path, []byte(fixture), 0600); err != nil {
			t.Fatal(err)
		}
		requireUsageError(t, executeTestRoot(args...))
		if got, err := os.ReadFile(path); err != nil || string(got) != fixture {
			t.Fatalf("%v changed fixture: %q, %v", args, got, err)
		}
	}
	if err := executeTestRoot("--reset", "--yes"); err != nil {
		t.Fatalf("confirmed reset: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("confirmed reset left fixture: %v", err)
	}
}

func TestResetRefusesNonFileConfig(t *testing.T) {
	path := isolatedDaemonConfigPath(t)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := executeTestRoot("--reset", "--yes"); err == nil {
		t.Fatal("removed a non-file config")
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		t.Fatalf("config directory changed: %v", err)
	}
}

func TestEncodedTargetPreservesWhitespace(t *testing.T) {
	const target = "/fixture/Card "
	opts := interactiveOptions{TargetPathB64: base64.StdEncoding.EncodeToString([]byte(target))}
	root := NewRootCommand(BuildInfo{})
	if err := root.Flags().Set("target-path-b64", opts.TargetPathB64); err != nil {
		t.Fatal(err)
	}
	if err := validateRootInvocation(root, nil, &opts); err != nil || opts.TargetPath != target {
		t.Fatalf("target=%q, err=%v", opts.TargetPath, err)
	}
}

func TestValidInvocationReachesDispatch(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte("/fixture/Card "))
	for _, args := range [][]string{
		{}, {"--daemon"}, {"--daemon", "--setup=false"}, {"--setup"},
		{"--dry-run", "/fixture/Card "}, {"--target-path-b64", encoded},
		{"--", "-card"}, {"--", "missing-card"}, {"--version"},
		{"--version=false"}, {"--reset", "--yes"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			root := NewRootCommand(BuildInfo{Version: "test"})
			called := false
			root.RunE = func(*cobra.Command, []string) error { called = true; return nil }
			root.SetArgs(args)
			root.SetOut(io.Discard)
			root.SetErr(io.Discard)
			if err := root.Execute(); err != nil || !called {
				t.Fatalf("dispatch called=%v, error=%v", called, err)
			}
		})
	}
}

func TestEndOfFlagsTreatsCommandNameAsTarget(t *testing.T) {
	root := NewRootCommand(BuildInfo{})
	called := false
	root.RunE = func(_ *cobra.Command, args []string) error {
		called = len(args) == 1 && args[0] == "self-update"
		return nil
	}
	for _, child := range root.Commands() {
		child.RunE = func(*cobra.Command, []string) error { t.Fatal("token after -- dispatched a subcommand"); return nil }
	}
	root.SetArgs([]string{"--", "self-update"})
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	if err := root.Execute(); err != nil || !called {
		t.Fatalf("target dispatch=%v err=%v", called, err)
	}
}

func TestVersionAndHelpAreReadOnly(t *testing.T) {
	path := isolatedDaemonConfigPath(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--version"}, "cardbot test\n"},
		{[]string{"--help"}, "Camera memory-card ingest"},
		{[]string{"--help", "--reset", "--dry-run"}, "Camera memory-card ingest"},
	} {
		root := NewRootCommand(BuildInfo{Version: "test", Commit: "none", Date: "unknown"})
		var out, errs bytes.Buffer
		root.SetArgs(tc.args)
		root.SetOut(&out)
		root.SetErr(&errs)
		if err := root.Execute(); err != nil || !strings.Contains(out.String(), tc.want) || errs.Len() != 0 {
			t.Fatalf("%v: stdout=%q stderr=%q error=%v", tc.args, out.String(), errs.String(), err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%v created config: %v", tc.args, err)
		}
	}
}
