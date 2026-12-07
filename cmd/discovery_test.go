package cmd

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestFiniteOutputFormatContract(t *testing.T) {
	for _, args := range [][]string{{"version", "--format", "json"}, {"version", "--json", "--format=json"}, {"version", "--format=json", "--json"}} {
		code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{Version: "fixture"}), args...)
		var got versionReport
		if err := json.Unmarshal([]byte(out), &got); code != 0 || errs != "" || err != nil || got.Version != "fixture" {
			t.Fatalf("%v: %d %s %s %v", args, code, out, errs, err)
		}
	}
	for _, args := range [][]string{{"version", "--json", "--format=text"}, {"version", "--format=text", "--json"}, {"version", "--json=false", "--format=json"}, {"version", "--format=json", "--json=false"}, {"version", "--format=invalid", "--json"}} {
		code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), args...)
		requireJSONError(t, code, out, errs, 2, "usage")
	}
}

func TestInvalidJSONBooleanForcesPlainDiagnostic(t *testing.T) {
	for _, args := range [][]string{{"version", "--format=json", "--json=maybe"}, {"version", "--json=maybe", "--format=json"}} {
		code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), args...)
		if code != 2 || out != "" || json.Valid([]byte(errs)) || !strings.Contains(errs, "json") {
			t.Fatalf("%v: %d %q %q", args, code, out, errs)
		}
	}
}

func TestInvalidFormatAndProgressConflictsAreUsage(t *testing.T) {
	for _, args := range [][]string{{"version", "--format=xml"}, {"card", "copy", "/fixture", "--execute", "--quiet", "--verbose"}, {"card", "copy", "/fixture", "--preview", "--verbose"}} {
		code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), args...)
		if code != 2 || out != "" || errs == "" {
			t.Fatalf("%v: %d %q %q", args, code, out, errs)
		}
	}
	code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), "card", "copy", "/fixture", "--execute", "--format=json", "--verbose")
	requireJSONError(t, code, out, errs, 2, "usage")
}

func TestCommandHelpExamplesAndCompletions(t *testing.T) {
	root := finiteTestRoot(t, BuildInfo{})
	for _, path := range [][]string{{"daemon", "run"}, {"daemon", "status"}, {"config", "paths"}, {"card", "copy"}, {"card", "inspect"}, {"version"}, {"self-update"}, {"daemon-debug"}} {
		cmd, _, err := root.Find(path)
		if err != nil || cmd.Example == "" || !strings.Contains(cmd.Long, "https://github.com/wdphoto/cardBot") {
			t.Fatalf("missing help metadata for %v: %v %q %q", path, err, cmd.Example, cmd.Long)
		}
	}
	c, _, _ := root.Find([]string{"card", "copy"})
	complete, ok := c.GetFlagCompletionFunc("select")
	if !ok {
		t.Fatal("missing selection completion")
	}
	values, dir := complete(c, nil, "ph")
	if !strings.Contains(strings.Join(values, " "), "photos") || dir&cobra.ShellCompDirectiveNoFileComp == 0 {
		t.Fatalf("completion %v %v", values, dir)
	}
	_, dir = c.ValidArgsFunction(c, nil, "")
	if dir&cobra.ShellCompDirectiveFilterDirs == 0 {
		t.Fatalf("path completion directive %v", dir)
	}
	code, _, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), "card", "inspec")
	if code != 2 || !strings.Contains(errs, "inspect") {
		t.Fatalf("missing command suggestion: %d %s", code, errs)
	}
	code, _, errs = invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), "card", "copy", "--prview")
	if code != 2 || !strings.Contains(errs, "--preview") {
		t.Fatalf("missing flag suggestion: %d %s", code, errs)
	}
}
