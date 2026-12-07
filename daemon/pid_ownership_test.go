package daemon

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPIDPublicationAndCleanupOwnOnlyPublishedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cardbot.pid")
	target := filepath.Join(dir, "unrelated")
	if err := os.WriteFile(target, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skip(err)
	}
	if _, err := publishPID(path, 123); err == nil {
		t.Fatal("published through symlink")
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "keep" {
		t.Fatalf("unrelated modified: %q %v", got, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	cleanup, err := publishPID(path, 123)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "123" {
		t.Fatalf("pid %q %v", got, err)
	}
	if err := os.Rename(path, path+".replaced"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("456"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := cleanup(); err == nil {
		t.Fatal("ownership change not reported")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "456" {
		t.Fatalf("other pid modified: %q %v", got, err)
	}
}
