package dotfile

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/wdphoto/cardBot/fsutil"
)

func TestObserveSourceDistinguishesHistoryStates(t *testing.T) {
	t.Parallel()
	path := t.TempDir()
	source, err := fsutil.IdentifySource(path)
	if err != nil {
		t.Fatal(err)
	}
	if o := ObserveSource(source); o.State != "absent" || o.Warning != "" {
		t.Fatalf("absent=%+v", o)
	}
	for _, tc := range []struct {
		raw, state string
		copied     bool
		valid      int
	}{
		{`{broken`, "invalid", false, 0},
		{`{"$schema":"future"}`, "invalid", false, 0},
		{`{"$schema":"cardbot-dotfile-v2","copies":[]}`, "readable", false, 0},
		{`{"$schema":"cardbot-dotfile-v2","copies":[{"mode":"all","timestamp":"2025-03-01T12:00:00Z"},{"mode":"photos","timestamp":"invalid"}]}`, "invalid", true, 1},
	} {
		p := filepath.Join(path, fileName)
		if err := os.WriteFile(p, []byte(tc.raw), 0600); err != nil {
			t.Fatal(err)
		}
		o := ObserveSource(source)
		valid := 0
		for _, e := range o.Status.Entries {
			if !e.Timestamp.IsZero() {
				valid++
			}
		}
		if o.State != tc.state || o.Status.Copied != tc.copied || valid != tc.valid || (o.Warning != "") != (tc.state == "invalid") {
			t.Fatalf("observation=%+v entries=%+v", o, o.Status.Entries)
		}
		if got, err := os.ReadFile(p); err != nil || string(got) != tc.raw {
			t.Fatalf("history changed: %v %q", err, got)
		}
	}
	if err := os.Remove(filepath.Join(path, fileName)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(path, fileName), 0700); err != nil {
		t.Fatal(err)
	}
	if o := ObserveSource(source); o.State != "unavailable" || o.Warning == "" {
		t.Fatalf("unavailable=%+v", o)
	}
}
