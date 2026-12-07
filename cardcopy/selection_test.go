package cardcopy

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wdphoto/cardBot/analyze"
)

func TestSelectionModesAndAliases(t *testing.T) {
	t.Parallel()
	at := time.Date(2025, 3, 2, 23, 59, 59, 0, time.Local)
	result := &analyze.Result{FileDates: map[string]string{"A.JPG": "2025-03-02", "B.JPG": "2025-03-01", "C.MOV": "2025-03-02", "D.JPG": "2025-03-03"}, FileRatings: map[string]int{"B.JPG": 4}}
	for _, tc := range []struct {
		input    string
		mode     SelectionMode
		day      string
		matching []string
	}{
		{"all", SelectAll, "", nil}, {"a", SelectAll, "", nil},
		{"p", SelectPhotos, "", []string{"A.JPG", "B.JPG", "D.JPG"}},
		{" V ", SelectVideos, "", []string{"C.MOV"}},
		{"starred", SelectStarred, "", []string{"B.JPG"}},
		{"today", SelectToday, "2025-03-02", []string{"A.JPG"}},
		{"y", SelectYesterday, "2025-03-01", []string{"B.JPG"}},
	} {
		s, err := ResolveSelection(tc.input, at)
		if err != nil || s.Mode() != tc.mode || s.Date() != tc.day {
			t.Fatalf("%q selection=%+v err=%v", tc.input, s, err)
		}
		var opts Options
		if err := s.ApplyTo(&opts, result); err != nil {
			t.Fatal(err)
		}
		if (opts.Filter == nil) != (tc.mode == SelectAll) {
			t.Fatalf("%q filter presence", tc.input)
		}
		if opts.Filter != nil {
			for rel := range result.FileDates {
				ext := rel[len(rel)-3:]
				want := false
				for _, match := range tc.matching {
					if rel == match {
						want = true
					}
				}
				if got := opts.Filter(rel, ext); got != want {
					t.Fatalf("%q filter(%s)=%t want %t", tc.input, rel, got, want)
				}
			}
		}
	}
	for _, bad := range []string{"", "unknown", "everything"} {
		if _, err := ResolveSelection(bad, at); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	if err := (Selection{}).ApplyTo(&Options{}, result); err == nil {
		t.Fatal("zero selection accidentally means all")
	}
}

func TestPlanValidatesCopyModes(t *testing.T) {
	t.Parallel()
	card := createTestCard(t, map[string]testFileSpec{"A.NEF": {data: []byte("fixture"), mtime: date(2025, 3, 2)}})
	for _, opts := range []Options{{NamingMode: "unknown"}, {VerifyMode: "unknown"}} {
		opts.CardPath, opts.DestBase = card, t.TempDir()
		if _, err := PlanCopy(context.Background(), opts); !errors.Is(err, ErrInvalidCopyOptions) {
			t.Fatalf("invalid options error=%v", err)
		}
	}
	p, err := PlanCopy(context.Background(), Options{CardPath: card, DestBase: t.TempDir(), NamingMode: " TIMESTAMP ", VerifyMode: "checksum"})
	if err != nil || p.Options.NamingMode != "timestamp" || p.VerifyMethod != "full" {
		t.Fatalf("normalized plan=%+v err=%v", p, err)
	}
}
