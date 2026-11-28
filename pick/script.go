// Package pick supplies the native folder chooser for setup. The caller in
// cmd/setup.go falls back to a text prompt when Folder fails or returns no path.
package pick

import (
	"fmt"
	"strings"
)

func escapeAppleScriptPath(path string) string {
	safe := strings.ReplaceAll(path, `\`, `\\`)
	safe = strings.ReplaceAll(safe, `"`, `\"`)
	return safe
}

func folderPickerScript(defaultPath string) string {
	safe := escapeAppleScriptPath(defaultPath)
	return fmt.Sprintf(
		`POSIX path of (choose folder with prompt "Where should cardBot copy your work?" default location POSIX file "%s")`,
		safe,
	)
}
