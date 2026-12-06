// Package pick supplies the native folder chooser for setup. The caller in
// cmd/setup.go falls back to a text prompt only when the picker is unavailable.
package pick

import (
	"errors"
	"fmt"
	"strings"
)

// ErrCancelled means the user dismissed the picker; do not start fallback setup.
var ErrCancelled = errors.New("folder selection cancelled")

func escapeAppleScriptPath(path string) string {
	safe := strings.ReplaceAll(path, `\`, `\\`)
	safe = strings.ReplaceAll(safe, `"`, `\"`)
	return safe
}

func folderPickerScript(defaultPath string) string {
	safe := escapeAppleScriptPath(defaultPath)
	return fmt.Sprintf(
		`try
    return POSIX path of (choose folder with prompt "Where should cardBot copy your work?" default location POSIX file "%s")
on error errMsg number errNum
    if errNum is -128 then return ""
    error errMsg number errNum
end try`,
		safe,
	)
}
