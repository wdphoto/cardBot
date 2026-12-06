package cardcopy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

type faultWriter func([]byte) (int, error)

func (w faultWriter) Write(p []byte) (int, error) { return w(p) }

func TestCopyStream_WriteFailures(t *testing.T) {
	for _, tc := range []struct {
		name              string
		writeErr, wantErr error
	}{
		{"short write", nil, io.ErrShortWrite},
		{"disk full", syscall.ENOSPC, syscall.ENOSPC},
		{"closed destination", os.ErrClosed, os.ErrClosed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var bytesRead int64
			writer := faultWriter(func(p []byte) (int, error) { return min(2, len(p)), tc.writeErr })
			n, err := copyStream(context.Background(), writer, strings.NewReader("photo"), make([]byte, 32), func(n int64) { bytesRead = n })
			if n != 2 || !errors.Is(err, tc.wantErr) {
				t.Fatalf("copyStream = %d, %v; want 2, %v", n, err, tc.wantErr)
			}
			// Progress counts source reads, not committed/successful bytes.
			if bytesRead != 5 {
				t.Fatalf("bytes read = %d, want 5", bytesRead)
			}
		})
	}
}

type faultSource struct {
	*bytes.Reader
	readErr, seekErr error
	onRead, onSeek   func()
}

func (r *faultSource) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if r.onRead != nil {
		r.onRead()
	}
	if r.readErr != nil {
		err = r.readErr
	}
	return n, err
}
func (r *faultSource) Seek(offset int64, whence int) (int64, error) {
	if r.seekErr != nil {
		return 0, r.seekErr
	}
	if r.onSeek != nil {
		r.onSeek()
	}
	return r.Reader.Seek(offset, whence)
}

func TestCopyToDir_FaultCleanup(t *testing.T) {
	for _, name := range []string{"source error", "short source", "grown source", "seek error", "cancel during copy", "cancel during verification", "late conflict"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dest := t.TempDir()
			root, err := os.OpenRoot(dest)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			const completed = "verified photo"
			if err := copyToDir(context.Background(), root, "completed.NEF", strings.NewReader(completed), int64(len(completed)), make([]byte, 8192), nil, true); err != nil {
				t.Fatal(err)
			}
			const sentinel = "another ingest owns this partial"
			if err := root.WriteFile("unrelated.NEF.part", []byte(sentinel), 0o600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			src := &faultSource{Reader: bytes.NewReader([]byte("photo"))}
			var reader io.ReadSeeker = src
			size := int64(5)
			var wantErr error
			switch name {
			case "source error":
				src.readErr, wantErr = syscall.EIO, syscall.EIO
			case "short source":
				size = 6
			case "grown source":
				size = 4
			case "seek error":
				src.seekErr, wantErr = syscall.EIO, syscall.EIO
			case "cancel during copy":
				src.onRead, wantErr = cancel, context.Canceled
			case "cancel during verification":
				// The rewind happens after writing the partial and before
				// full read-back. Cancel on the subsequent source read.
				src.onSeek = func() { src.onRead = cancel }
				wantErr = context.Canceled
			case "late conflict":
				wantErr = ErrDestinationConflict
				reader = &rewindReader{Reader: src.Reader, onRewind: func() {
					// A competing publisher wins after copying but before commit.
					if err := root.WriteFile("IMG.NEF", []byte("owner"), 0o600); err != nil {
						t.Fatal(err)
					}
				}}
			}
			err = copyToDir(ctx, root, "IMG.NEF", reader, size, make([]byte, 8192), nil, true)
			if err == nil || (wantErr != nil && !errors.Is(err, wantErr)) {
				t.Fatalf("copy error = %v, want %v", err, wantErr)
			}
			if wantErr == nil && !strings.Contains(err.Error(), "size mismatch") {
				t.Fatalf("expected size mismatch, got %v", err)
			}
			got, err := root.ReadFile("unrelated.NEF.part")
			if err != nil || string(got) != sentinel {
				t.Fatalf("unrelated partial changed: %q, %v", got, err)
			}
			got, err = root.ReadFile("completed.NEF")
			if err != nil || string(got) != completed {
				t.Fatalf("completed file changed: %q, %v", got, err)
			}
			wantEntries := 2
			if name == "late conflict" {
				wantEntries++
				got, err := root.ReadFile("IMG.NEF")
				if err != nil || string(got) != "owner" {
					t.Fatalf("competing destination changed: %q, %v", got, err)
				}
			}
			entries, err := os.ReadDir(dest)
			if err != nil || len(entries) != wantEntries {
				t.Fatalf("failure left files: %v, %v", entries, err)
			}
			if _, err := os.Stat(filepath.Join(dest, "IMG.NEF.part")); !os.IsNotExist(err) {
				t.Fatalf("own partial remains: %v", err)
			}
		})
	}
}

func TestVerifyBytes_ReadErrorsCannotPass(t *testing.T) {
	for _, sourceFault := range []bool{false, true} {
		name := "destination"
		if sourceFault {
			name = "source"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			good := strings.NewReader("photo")
			bad := &faultSource{Reader: bytes.NewReader([]byte("photo")), readErr: syscall.EIO}
			var src, dst io.Reader = good, bad
			if sourceFault {
				src, dst = bad, good
			}
			if err := verifyBytes(context.Background(), src, dst, nil); !errors.Is(err, syscall.EIO) {
				t.Fatalf("read failure accepted or lost: %v", err)
			}
		})
	}
}
