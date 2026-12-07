package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSetupObservationRejectsChangedFileAndUnsafeTypes(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"edited", "replaced", "appeared", "disappeared", "symlink", "duplicate"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			old := `{"destination":{"path":"old"}}`
			if name == "duplicate" {
				old = `{"destination":{"path":"old","keep":true},"Destination":{}}`
			}
			if name != "appeared" {
				if err := os.WriteFile(path, []byte(old), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if name == "symlink" {
				target := path + ".target"
				if err := os.Rename(path, target); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, path); err != nil {
					t.Skipf("symlink: %v", err)
				}
			}
			o, err := Observe(path)
			if err != nil {
				t.Fatal(err)
			}
			switch name {
			case "edited", "appeared":
				if err := os.WriteFile(path, []byte(`{"other":1}`), 0600); err != nil {
					t.Fatal(err)
				}
			case "replaced":
				if err := os.WriteFile(path+".new", []byte(old), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(path+".new", path); err != nil {
					t.Fatal(err)
				}
			case "disappeared":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			before, readErr := os.ReadFile(path)
			if _, err := o.SaveSetup(context.Background(), SetupValues{DestinationPath: "/new", NamingMode: "timestamp"}); !errors.Is(err, ErrConfigConflict) {
				t.Fatalf("save error = %v, want conflict", err)
			}
			after, err := os.ReadFile(path)
			if (readErr == nil) != (err == nil) || string(after) != string(before) {
				t.Fatalf("conflicting save changed settings: %q %v", after, err)
			}
			if name == "symlink" {
				if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink == 0 {
					t.Fatalf("symlink replaced: %v", err)
				}
			}
			files, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".config.json.tmp-*"))
			if err != nil || len(files) != 0 {
				t.Fatalf("left setup temp files: %v %v", files, err)
			}
		})
	}
}

func TestSetupObservationCancellationBeforePublication(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.json")
	o, err := Observe(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := o.SaveSetup(ctx, SetupValues{DestinationPath: "/new", NamingMode: "original"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled save: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("cancelled save published: %v", err)
	}
}

func TestSetupObservationPatchesCaseInsensitiveFields(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"Destination":{"Path":"old","custom":5},"Naming":{"Mode":"original"},"Advanced":{"Verify_Mode":"size","custom":6}}`), 0600); err != nil {
		t.Fatal(err)
	}
	o, err := Observe(path)
	if err != nil {
		t.Fatal(err)
	}
	next, err := o.SaveSetup(context.Background(), SetupValues{DestinationPath: "/new ", NamingMode: "timestamp", VerifyMode: "checksum"})
	if err != nil {
		t.Fatal(err)
	}
	loaded, _, err := Load(path)
	if err != nil || loaded.Destination.Path != next.Destination.Path || loaded.Destination.Path != "/new " || loaded.Naming.Mode != "timestamp" || loaded.Advanced.VerifyMode != "full" {
		t.Fatalf("loaded=%+v next=%+v err=%v", loaded, next, err)
	}
}
