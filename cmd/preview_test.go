//go:build darwin || linux

package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// This fixture schema is deliberately independent of the command's Go type.
type previewFixture struct {
	CardPath        string `json:"card_path"`
	DestinationBase string `json:"destination_base"`
	Selection       string `json:"selection"`
	SelectionDate   string `json:"selection_date"`
	NamingMode      string `json:"naming_mode"`
	VerifyMode      string `json:"verify_mode"`
	Files           []struct {
		SourcePath         string `json:"source_path"`
		SourceRelativePath string `json:"source_relative_path"`
		DestinationPath    string `json:"destination_path"`
		Date               string `json:"date"`
		SizeBytes          int64  `json:"size_bytes"`
		Action             string `json:"action"`
	} `json:"files"`
	Totals struct {
		Files         int   `json:"files"`
		FilesToCopy   int   `json:"files_to_copy"`
		FilesToSkip   int   `json:"files_to_skip"`
		TotalBytes    int64 `json:"total_bytes"`
		BytesRequired int64 `json:"bytes_required"`
		BytesSkipped  int64 `json:"bytes_skipped"`
	} `json:"totals"`
	Warnings []string `json:"warnings"`
}

func readPreview(t *testing.T, args ...string) previewFixture {
	t.Helper()
	code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), args...)
	var r previewFixture
	if err := json.Unmarshal([]byte(out), &r); code != 0 || errs != "" || err != nil || r.Files == nil || r.Warnings == nil {
		t.Fatalf("%v exit=%d stdout=%q stderr=%q error=%v", args, code, out, errs, err)
	}
	return r
}

func TestCardCopyPreviewOnly(t *testing.T) {
	path := isolatedDaemonConfigPath(t)
	clearRuntimeEnv(t)
	card := fixtureCard(t)
	dest := filepath.Join(t.TempDir(), "not-created")
	for _, args := range [][]string{
		{"card", "copy", card, "--dest", dest, "--json"},
		{"card", "copy", card, "--preview=false", "--dest", dest, "--json"},
		{"card", "copy", card, "--preview", "--select", "typo", "--dest", dest, "--json"},
		{"card", "copy", card, "--preview", "--select", "", "--dest", dest, "--json"},
		{"card", "copy", card, "--preview", "--naming", "typo", "--json"},
	} {
		code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), args...)
		requireJSONError(t, code, out, errs, 2, "usage")
	}
	for _, p := range []string{path, dest, filepath.Join(card, ".cardbot")} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("invalid preview changed %s: %v", p, err)
		}
	}
}

func TestCardCopyPreviewConcretePathsAndSkipReasons(t *testing.T) {
	settings := isolatedDaemonConfigPath(t)
	clearRuntimeEnv(t)
	card := fixtureCard(t)
	dest := filepath.Join(t.TempDir(), "Destination ")
	folder := filepath.Join(dest, "2025-03-02", "100NIKON")
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(folder, "A.JPG")
	if err := os.WriteFile(existing, []byte("photo"), 0600); err != nil {
		t.Fatal(err)
	}
	base, err := filepath.EvalSymlinks(dest)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ verify, action string }{{"size", "skip-size-match"}, {"full", "skip-identical"}} {
		r := readPreview(t, "card", "copy", card, "--preview", "--select", "photos", "--dest", dest, "--verify-mode", tc.verify, "--json")
		if r.DestinationBase != base || r.Selection != "photos" || r.NamingMode != "original" || r.VerifyMode != tc.verify || len(r.Files) != 2 || r.Totals.Files != 2 || r.Totals.FilesToCopy != 1 || r.Totals.FilesToSkip != 1 || r.Totals.BytesSkipped != 5 || r.Totals.BytesRequired != int64(len(`<xmp:Rating>4</xmp:Rating>`)) || r.Totals.TotalBytes != r.Totals.BytesRequired+5 {
			t.Fatalf("preview=%+v", r)
		}
		found := map[string]string{}
		for _, f := range r.Files {
			name := filepath.Base(f.SourceRelativePath)
			if f.SourcePath != filepath.Join(card, "DCIM", "100NIKON", name) || f.DestinationPath != filepath.Join(base, "2025-03-02", "100NIKON", name) || f.Date != "2025-03-02" {
				t.Fatalf("planned file=%+v", f)
			}
			found[name] = f.Action
		}
		if found["A.JPG"] != tc.action || found["A.XMP"] != "copy" {
			t.Fatalf("planned actions=%v", found)
		}
	}
	if data, err := os.ReadFile(existing); err != nil || string(data) != "photo" {
		t.Fatalf("preview changed destination: %q %v", data, err)
	}
	for _, p := range []string{settings, filepath.Join(folder, "A.XMP"), filepath.Join(card, ".cardbot")} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("preview created %s: %v", p, err)
		}
	}
}

func TestCardCopyPreviewTimestampStableAndEmpty(t *testing.T) {
	isolatedDaemonConfigPath(t)
	clearRuntimeEnv(t)
	card := fixtureCard(t)
	dest := filepath.Join(t.TempDir(), "not-created")
	all := readPreview(t, "card", "copy", card, "-n", "--dest", dest, "--naming", "timestamp", "--json")
	photos := readPreview(t, "card", "copy", card, "--preview", "--select", "p", "--dest", dest, "--naming", "timestamp", "--json")
	if all.Selection != "all" || len(all.Files) != 3 || photos.Selection != "photos" || len(photos.Files) != 2 {
		t.Fatalf("all=%+v photos=%+v", all, photos)
	}
	for _, p := range photos.Files {
		found := false
		for _, a := range all.Files {
			if a.SourcePath == p.SourcePath && a.DestinationPath == p.DestinationPath {
				found = true
			}
		}
		if !found || !strings.Contains(filepath.Base(p.DestinationPath), "250302T102030_0001.") {
			t.Fatalf("unstable timestamp plan: %+v", p)
		}
	}
	emptyCard := t.TempDir()
	if err := os.Mkdir(filepath.Join(emptyCard, "DCIM"), 0700); err != nil {
		t.Fatal(err)
	}
	empty := readPreview(t, "card", "copy", emptyCard, "--preview", "--select", "today", "--dest", dest, "--json")
	if len(empty.Files) != 0 || empty.Totals.Files != 0 || empty.Totals.BytesRequired != 0 || empty.SelectionDate == "" {
		t.Fatalf("empty dated preview=%+v", empty)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatalf("preview created destination: %v", err)
	}
}

func TestCardCopyPreviewConflictsAreErrors(t *testing.T) {
	settings := isolatedDaemonConfigPath(t)
	clearRuntimeEnv(t)
	card := fixtureCard(t)
	dest := t.TempDir()
	file := filepath.Join(dest, "2025-03-02", "100NIKON", "A.JPG")
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("wrong size"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{dest, filepath.Join(card, "nested"), file} {
		code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), "card", "copy", card, "--preview", "--dest", target, "--json")
		requireJSONError(t, code, out, errs, 5, "precondition_failed")
	}
	if err := os.WriteFile(settings, []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), "card", "copy", card, "--preview", "--dest", t.TempDir(), "--json")
	requireJSONError(t, code, out, errs, 5, "precondition_failed")
	if data, err := os.ReadFile(file); err != nil || string(data) != "wrong size" {
		t.Fatalf("conflict changed destination: %q %v", data, err)
	}
}

func TestCardCopyPreviewHumanCapJSONComplete(t *testing.T) {
	isolatedDaemonConfigPath(t)
	clearRuntimeEnv(t)
	card := t.TempDir()
	if err := os.Mkdir(filepath.Join(card, "DCIM"), 0700); err != nil {
		t.Fatal(err)
	}
	for i := range 205 {
		if err := os.WriteFile(filepath.Join(card, "DCIM", fmt.Sprintf("%03d.MOV", i)), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	dest := filepath.Join(t.TempDir(), "not-created")
	r := readPreview(t, "card", "copy", card, "-n", "--dest", dest, "--json")
	if len(r.Files) != 205 || r.Totals.FilesToCopy != 205 || r.Totals.BytesRequired != 205 {
		t.Fatalf("incomplete JSON plan: %+v", r.Totals)
	}
	code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), "card", "copy", card, "-n", "--dest", dest)
	if code != 0 || errs != "" || strings.Count(out, " -> ") != 200 || !strings.Contains(out, "5 more") || !strings.Contains(out, "205") {
		t.Fatalf("human cap: exit=%d lines=%d stderr=%q", code, strings.Count(out, " -> "), errs)
	}
}
