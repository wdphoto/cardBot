//go:build !darwin

package pick

import (
	"context"
	"errors"
)

// Folder is not supported on this platform.
func Folder(ctx context.Context, defaultPath string) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return "", errors.New("native folder picker not available on this platform")
}
