//go:build darwin || linux

package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/wdphoto/cardBot/cardcopy"
	"github.com/wdphoto/cardBot/dotfile"
	"github.com/wdphoto/cardBot/fsutil"
)

func TestFiniteExecutePreviewParityAndRetry(t *testing.T) {
	settings := isolatedDaemonConfigPath(t)
	clearRuntimeEnv(t)
	card := fixtureCard(t)
	dest := filepath.Join(t.TempDir(), "new")
	base := []string{"card", "copy", card, "--dest", dest, "--select", "photos", "--verify-mode", "full", "--json"}
	plan := readPreview(t, append(append([]string{}, base...), "--preview")...)
	if plan.Totals.FilesToCopy < 1 {
		t.Fatal(plan)
	}
	for attempt := 0; attempt < 2; attempt++ {
		code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{Version: "fixture"}), append(append([]string{}, base...), "--execute")...)
		var r struct {
			Status       string `json:"status"`
			FilesCopied  int    `json:"files_copied"`
			FilesSkipped int    `json:"files_skipped"`
			ReceiptState string `json:"receipt_state"`
			VerifyMode   string `json:"verify_mode"`
		}
		if err := json.Unmarshal([]byte(out), &r); code != 0 || errs != "" || err != nil || r.Status != "complete" || r.ReceiptState != "written" || r.VerifyMode != "full" {
			t.Fatalf("execute %d: %d %s %s %+v %v", attempt, code, out, errs, r, err)
		}
		if attempt == 0 && r.FilesCopied != plan.Totals.FilesToCopy || attempt == 1 && (r.FilesCopied != 0 || r.FilesSkipped != plan.Totals.Files) {
			t.Fatalf("attempt %d: %+v", attempt, r)
		}
	}
	for _, f := range plan.Files {
		data, err := os.ReadFile(f.DestinationPath)
		want, srcErr := os.ReadFile(f.SourcePath)
		if err != nil || srcErr != nil || string(data) != string(want) {
			t.Fatalf("destination %s: %q %v / %q %v", f.DestinationPath, data, err, want, srcErr)
		}
	}
	h := dotfile.Read(card)
	if !h.Copied || len(h.Entries) != 1 || h.Entries[0].FilesCopied != plan.Totals.Files || h.Entries[0].VerificationMethod != "full" {
		t.Fatalf("receipt %+v", h)
	}
	if _, err := os.Stat(settings); !os.IsNotExist(err) {
		t.Fatalf("config changed: %v", err)
	}
}

func TestFiniteExecuteEmptyAndReceiptWarning(t *testing.T) {
	isolatedDaemonConfigPath(t)
	clearRuntimeEnv(t)
	card := t.TempDir()
	if err := os.Mkdir(filepath.Join(card, "DCIM"), 0700); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "new")
	args := []string{"card", "copy", card, "--dest", dest, "--execute", "--json"}
	code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), args...)
	var r struct {
		Status       string   `json:"status"`
		ReceiptState string   `json:"receipt_state"`
		FilesCopied  int      `json:"files_copied"`
		Warnings     []string `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(out), &r); code != 0 || errs != "" || err != nil || r.Status != "empty" || r.ReceiptState != "not_written" {
		t.Fatalf("empty: %d %s %s %v", code, out, errs, err)
	}
	for _, p := range []string{dest, filepath.Join(card, ".cardbot")} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("empty created %s: %v", p, err)
		}
	}
	if err := os.WriteFile(filepath.Join(card, "DCIM", "A.MOV"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(card, ".cardbot"), 0700); err != nil {
		t.Fatal(err)
	}
	code, out, errs = invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), args...)
	if err := json.Unmarshal([]byte(out), &r); code != 0 || errs != "" || err != nil || r.Status != "complete" || r.ReceiptState != "warning" || r.FilesCopied != 1 || len(r.Warnings) == 0 {
		t.Fatalf("receipt warning: %d %s %s %v", code, out, errs, err)
	}
}

func TestCopyExecutionPartialCounts(t *testing.T) {
	for _, fail := range []string{"cancel", "conflict", "partial_conflict"} {
		t.Run(fail, func(t *testing.T) {
			card := fixtureCard(t)
			dest := t.TempDir()
			source, err := fsutil.IdentifySource(card)
			if err != nil {
				t.Fatal(err)
			}
			sel, _ := cardcopy.ResolveSelection("all", time.Now())
			plan, err := cardcopy.PlanCopy(context.Background(), cardcopy.Options{Source: source, CardPath: card, DestBase: dest, VerifyMode: "full"})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			triggered := false
			progress := func(p cardcopy.Progress) {
				if p.FilesDone != 1 || triggered {
					return
				}
				triggered = true
				switch fail {
				case "cancel":
					cancel()
				case "conflict":
					f := plan.Files[1].DestPath
					if err := os.MkdirAll(filepath.Dir(f), 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(f, []byte("unrelated"), 0600); err != nil {
						t.Fatal(err)
					}
				case "partial_conflict":
					f := plan.Files[1].DestPath + ".part"
					if err := os.MkdirAll(filepath.Dir(f), 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(f, []byte("other owner"), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			report, err := executeCopy(ctx, plan, source, sel, "test", nil, progress, func(context.Context, dotfile.WriteOptions) error {
				t.Fatal("partial execution wrote receipt")
				return nil
			})
			if err == nil || !triggered || report.Status != "incomplete" || report.ReceiptState != "not_written" || report.FilesCopied != 1 || report.BytesCopied != plan.Files[0].Size {
				t.Fatalf("partial report %+v, %v", report, err)
			}
			if fail == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if fail != "cancel" && classifyError(err).ExitCode != 5 {
				t.Fatalf("conflict not classified: %v", err)
			}
			if fail == "partial_conflict" {
				data, err := os.ReadFile(plan.Files[1].DestPath + ".part")
				if err != nil || string(data) != "other owner" {
					t.Fatalf("other partial changed: %q %v", data, err)
				}
			}
			if _, err := os.Stat(plan.Files[0].DestPath); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(card, ".cardbot")); !os.IsNotExist(err) {
				t.Fatalf("unexpected receipt: %v", err)
			}
		})
	}
}

type rejectCopyOutput struct{}

func (rejectCopyOutput) Write([]byte) (int, error) { return 0, errors.New("fixture output failed") }

func TestCopyResultOutputFailureKeepsCommittedWork(t *testing.T) {
	isolatedDaemonConfigPath(t)
	clearRuntimeEnv(t)
	card := fixtureCard(t)
	dest := t.TempDir()
	root := finiteTestRoot(t, BuildInfo{})
	var errs bytes.Buffer
	root.SetOut(rejectCopyOutput{})
	root.SetErr(&errs)
	code := executeRoot(context.Background(), root, []string{"card", "copy", card, "--dest", dest, "--execute", "--json"})
	var report errorReport
	if err := json.Unmarshal(errs.Bytes(), &report); code != 1 || err != nil || report.Partial == nil || report.Partial.Copy == nil || report.Partial.Copy.FilesCopied != 3 || report.Partial.Copy.ReceiptState != "written" {
		t.Fatalf("exit %d error %s (%v)", code, errs.String(), err)
	}
	if !dotfile.Read(card).Copied {
		t.Fatal("committed receipt absent")
	}
}

// Cancel after the actual receipt has been renamed, before rendering. Context
// checks earlier in the transfer cannot trigger this fixture.
type cancelAfterReceipt struct {
	context.Context
	cancel context.CancelCauseFunc
	path   string
}

func (c cancelAfterReceipt) Err() error {
	if _, err := os.Stat(c.path); err == nil {
		c.cancel(interrupted{sig: syscall.SIGTERM})
	}
	return c.Context.Err()
}

func TestCopyLateSignalReportsCommittedReceipt(t *testing.T) {
	isolatedDaemonConfigPath(t)
	clearRuntimeEnv(t)
	card := fixtureCard(t)
	dest := t.TempDir()
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	code, out, errs := invokeCLI(cancelAfterReceipt{Context: ctx, cancel: cancel, path: filepath.Join(card, ".cardbot")}, finiteTestRoot(t, BuildInfo{}), "card", "copy", card, "--dest", dest, "--execute", "--json")
	requireJSONError(t, code, out, errs, 143, "terminated")
	var report errorReport
	if err := json.Unmarshal([]byte(errs), &report); err != nil || report.Partial == nil || report.Partial.Copy == nil || report.Partial.Copy.FilesCopied != 3 || report.Partial.Copy.ReceiptState != "written" {
		t.Fatalf("lost late work: %s (%v)", errs, err)
	}
}

func TestFiniteCopyProgressModes(t *testing.T) {
	isolatedDaemonConfigPath(t)
	clearRuntimeEnv(t)
	t.Setenv("CI", "true")
	for _, tc := range []struct {
		name     string
		flags    []string
		progress bool
		machine  bool
	}{{"text default", nil, false, false}, {"text quiet", []string{"--quiet"}, false, false}, {"text verbose", []string{"--verbose"}, true, false}, {"json quiet", []string{"--format=json", "--quiet"}, false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			card := fixtureCard(t)
			dest := t.TempDir()
			args := append([]string{"card", "copy", card, "--execute", "--dest", dest}, tc.flags...)
			code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), args...)
			if code != 0 || strings.Contains(errs, "Copying") != tc.progress || strings.Contains(errs, "\x1b") || out == "" {
				t.Fatalf("progress: %d %q %q", code, out, errs)
			}
			if tc.machine && !json.Valid([]byte(out)) {
				t.Fatalf("invalid JSON: %q", out)
			}
		})
	}
}

func TestCopyWarningsMatchPreviewOrder(t *testing.T) {
	card := fixtureCard(t)
	source, err := fsutil.IdentifySource(card)
	if err != nil {
		t.Fatal(err)
	}
	selection, _ := cardcopy.ResolveSelection("all", time.Now())
	plan, err := cardcopy.PlanCopy(context.Background(), cardcopy.Options{Source: source, CardPath: card, DestBase: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	plan.Warnings = []string{"planner warning"}
	observations := []string{"settings warning", "analysis warning"}
	preview := summarizePreview(plan, selection, observations)
	execution, err := executeCopy(context.Background(), plan, source, selection, "test", observations, nil, dotfile.WriteContext)
	if err != nil || !slices.Equal(preview.Warnings, execution.Warnings) {
		t.Fatalf("warning parity: preview=%v execution=%v err=%v", preview.Warnings, execution.Warnings, err)
	}
}

func TestCopyChangedSourceAfterLastFileDoesNotWriteReceipt(t *testing.T) {
	card := fixtureCard(t)
	dest := t.TempDir()
	old := filepath.Join(t.TempDir(), "old")
	source, err := fsutil.IdentifySource(card)
	if err != nil {
		t.Fatal(err)
	}
	sel, _ := cardcopy.ResolveSelection("all", time.Now())
	plan, err := cardcopy.PlanCopy(context.Background(), cardcopy.Options{Source: source, CardPath: card, DestBase: dest})
	if err != nil {
		t.Fatal(err)
	}
	progress := func(p cardcopy.Progress) {
		if p.FilesDone != p.FilesTotal {
			return
		}
		if err := os.Rename(card, old); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(card, 0700); err != nil {
			t.Fatal(err)
		}
	}
	r, err := executeCopy(context.Background(), plan, source, sel, "test", nil, progress, dotfile.WriteContext)
	if !errors.Is(err, fsutil.ErrSourceChanged) || r.FilesCopied != len(plan.Files) || r.ReceiptState != "not_written" {
		t.Fatalf("replacement: %+v %v", r, err)
	}
	for _, p := range []string{card, old} {
		if _, err := os.Stat(filepath.Join(p, ".cardbot")); !os.IsNotExist(err) {
			t.Fatalf("unexpected history: %v", err)
		}
	}
}
