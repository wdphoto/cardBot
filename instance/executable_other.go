//go:build !linux

package instance

import "fmt"

func resolveExecutablePath(_ int) (string, error) {
	return "", fmt.Errorf("executable path probe unavailable")
}
