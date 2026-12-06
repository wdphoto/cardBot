//go:build darwin

package pick

import (
	"context"
	"os/exec"
	"strings"
)

// Folder opens the native macOS picker. User cancellation is distinct from
// an unavailable picker, and a cancelled command must not fall back to stdin.
func Folder(ctx context.Context, defaultPath string) (string, error) {
	out, err := exec.CommandContext(ctx, "osascript", "-e", folderPickerScript(defaultPath)).Output()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", err
	}
	path := strings.TrimSuffix(string(out), "\n")
	if path == "" {
		return "", ErrCancelled
	}
	return path, nil
}
