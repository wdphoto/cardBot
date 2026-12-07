//go:build darwin || linux

package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"github.com/wdphoto/cardBot/detect"
	"github.com/wdphoto/cardBot/term"
)

func fixtureCard(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "Card ")
	dir := filepath.Join(path, "DCIM", "100NIKON")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	date := time.Date(2025, 3, 2, 10, 20, 30, 0, time.Local)
	for name, data := range map[string]string{"A.JPG": "photo", "A.XMP": `<xmp:Rating>4</xmp:Rating>`, "B.MOV": "movie!"} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, date, date); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func TestCardListUsesOneObservation(t *testing.T) {
	path := isolatedDaemonConfigPath(t)
	for _, tc := range []struct {
		name  string
		cards []*detect.Card
		err   error
	}{
		{name: "empty"},
		{name: "card", cards: []*detect.Card{{Path: "/fixture/Card ", Name: "Card ", Brand: "Nikon", TotalBytes: 100, UsedBytes: 40}}},
		{name: "failed", err: os.ErrPermission},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			root := newRootCommand(BuildInfo{}, rootRuntime{
				listCards: func(context.Context) ([]*detect.Card, error) { calls++; return tc.cards, tc.err },
				detect: func(io.Reader, io.Writer, io.Writer) term.Capabilities {
					t.Fatal("list queried terminal capabilities")
					return term.Capabilities{}
				},
				start: func(context.Context, BuildInfo, *viper.Viper, *pflag.FlagSet, interactiveOptions, commandStreams) int {
					t.Fatal("list started watcher")
					return 1
				},
			})
			code, out, errs := invokeCLI(context.Background(), root, "card", "list", "--json")
			if calls != 1 {
				t.Fatalf("list calls=%d", calls)
			}
			if tc.err != nil {
				requireJSONError(t, code, out, errs, 3, "permission_denied")
				return
			}
			var got []cardSummary
			if code != 0 || errs != "" || json.Unmarshal([]byte(out), &got) != nil || got == nil || len(got) != len(tc.cards) {
				t.Fatalf("list exit=%d stdout=%q stderr=%q", code, out, errs)
			}
			if len(got) > 0 && (got[0].Path != tc.cards[0].Path || got[0].UsedBytes != 40 || got[0].TotalBytes != 100) {
				t.Fatalf("summary=%+v", got)
			}
		})
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("listing created config: %v", err)
	}
}

func TestNestedCardListTimeout(t *testing.T) {
	root := newRootCommand(BuildInfo{}, rootRuntime{listCards: func(ctx context.Context) ([]*detect.Card, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}})
	code, out, errs := invokeCLI(context.Background(), root, "card", "list", "--timeout=10ms", "--json")
	requireJSONError(t, code, out, errs, 1, "timeout")
}

func TestFiniteCommandGroupHelpAndUnknownVerbs(t *testing.T) {
	for _, group := range []string{"card", "config"} {
		code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), group)
		if code != 0 || out == "" || errs != "" {
			t.Fatalf("%s: exit=%d stdout=%q stderr=%q", group, code, out, errs)
		}
		code, out, errs = invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), group, "bogus")
		if code != 2 || out != "" || errs == "" {
			t.Fatalf("unknown verb: exit=%d stdout=%q stderr=%q", code, out, errs)
		}
		code, out, errs = invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), "help", group, "bogus", "--json")
		requireJSONError(t, code, out, errs, 2, "usage")
	}
}

func TestCardInspectReturnsMediaAndHistoricalReceipt(t *testing.T) {
	settingsPath := isolatedDaemonConfigPath(t)
	clearRuntimeEnv(t)
	card := fixtureCard(t)
	const receipt = `{"$schema":"cardbot-dotfile-v1","last_copied":"2025-03-01T12:00:00Z","mode":"all","destination":"/historical","files_copied":9,"verified":true}`
	if err := os.WriteFile(filepath.Join(card, ".cardbot"), []byte(receipt), 0600); err != nil {
		t.Fatal(err)
	}
	code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), "card", "inspect", card, "--json")
	var report struct {
		Card  struct{ Path, Name, Brand string } `json:"card"`
		Media struct {
			FileCount    int   `json:"file_count"`
			TotalBytes   int64 `json:"total_bytes"`
			PhotoCount   int   `json:"photo_count"`
			VideoCount   int   `json:"video_count"`
			StarredCount int   `json:"starred_count"`
			Dates        []struct {
				Date      string
				FileCount int `json:"file_count"`
			} `json:"dates"`
		} `json:"media"`
		Receipt struct {
			State             string `json:"state"`
			HasRecordedIngest bool   `json:"has_recorded_ingest"`
			Entries           []struct {
				Mode        string
				FilesCopied int `json:"files_copied"`
			} `json:"entries"`
		} `json:"receipt"`
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil || code != 0 || errs != "" {
		t.Fatalf("exit=%d stdout=%q stderr=%q err=%v", code, out, errs, err)
	}
	if report.Card.Path != card || report.Card.Name != "Card " || report.Card.Brand != "Nikon" {
		t.Fatalf("card summary=%+v", report.Card)
	}
	if report.Media.FileCount != 2 || report.Media.PhotoCount != 1 || report.Media.VideoCount != 1 || report.Media.TotalBytes != 11 || report.Media.StarredCount != 1 || len(report.Media.Dates) != 1 || report.Media.Dates[0].Date != "2025-03-02" || report.Media.Dates[0].FileCount != 2 {
		t.Fatalf("media summary=%+v", report.Media)
	}
	if report.Receipt.State != "readable" || !report.Receipt.HasRecordedIngest || len(report.Receipt.Entries) != 1 || report.Receipt.Entries[0].Mode != "all" || report.Receipt.Entries[0].FilesCopied != 9 || report.Warnings == nil {
		t.Fatalf("receipt=%+v warnings=%v", report.Receipt, report.Warnings)
	}
	if data, err := os.ReadFile(filepath.Join(card, ".cardbot")); err != nil || string(data) != receipt {
		t.Fatalf("inspect modified history: %q %v", data, err)
	}
	if _, err := os.Stat(settingsPath); !os.IsNotExist(err) {
		t.Fatalf("inspect created settings: %v", err)
	}
}

func TestCardInspectTargetErrors(t *testing.T) {
	isolatedDaemonConfigPath(t)
	parent := t.TempDir()
	file := filepath.Join(parent, "file")
	if err := os.WriteFile(file, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	invalid := filepath.Join(parent, "invalid")
	if err := os.Mkdir(invalid, 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path string
		exit int
		code string
	}{
		{filepath.Join(parent, "missing"), 4, "not_found"},
		{file, 5, "precondition_failed"},
		{invalid, 5, "precondition_failed"},
		{"", 2, "usage"},
	} {
		code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), "card", "inspect", tc.path, "--json")
		requireJSONError(t, code, out, errs, tc.exit, tc.code)
	}
	code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), "card", "inspect", "--json")
	requireJSONError(t, code, out, errs, 2, "usage")
}

func TestCardInspectUnavailableHistoryAndPermission(t *testing.T) {
	isolatedDaemonConfigPath(t)
	card := fixtureCard(t)
	if err := os.WriteFile(filepath.Join(card, ".cardbot"), []byte(`{"$schema":"future"}`), 0600); err != nil {
		t.Fatal(err)
	}
	code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), "card", "inspect", card, "--json")
	var r inspectReport
	if err := json.Unmarshal([]byte(out), &r); err != nil || code != 0 || errs != "" || r.Receipt.State != "invalid" || len(r.Warnings) == 0 || r.Receipt.HasRecordedIngest {
		t.Fatalf("invalid receipt: exit=%d stdout=%q stderr=%q err=%v", code, out, errs, err)
	}
	media := filepath.Join(card, "DCIM", "100NIKON", "A.JPG")
	if err := os.Chmod(media, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(media, 0600) })
	if _, err := os.ReadFile(media); !errors.Is(err, os.ErrPermission) {
		t.Skip("permission restriction not enforced for this user")
	}
	code, out, errs = invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), "card", "inspect", card, "--json")
	requireJSONError(t, code, out, errs, 3, "permission_denied")
}

func TestCardInspectEndOfFlagsAndEmptyHistory(t *testing.T) {
	path := isolatedDaemonConfigPath(t)
	// Inspect is a direct source observation, not a config-dependent startup.
	if err := os.WriteFile(path, []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	parent := t.TempDir()
	card := filepath.Join(parent, "-card ")
	if err := os.MkdirAll(filepath.Join(card, "DCIM"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(parent)
	code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), "card", "inspect", "--json", "--", "-card ")
	if code != 0 || errs != "" {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, out, errs)
	}
	var report struct {
		Card  struct{ Path string }
		Media struct {
			Dates  []json.RawMessage
			Bodies []string
			Lenses []string
		}
		Receipt struct {
			State   string
			Entries []json.RawMessage
		}
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil || report.Card.Path != card || report.Receipt.State != "absent" || report.Receipt.Entries == nil || len(report.Receipt.Entries) != 0 || report.Media.Dates == nil || report.Media.Bodies == nil || report.Media.Lenses == nil {
		t.Fatalf("empty report=%q err=%v", out, err)
	}
}
