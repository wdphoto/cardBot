//go:build linux

package instance

import (
	"fmt"
	"os"
)

// procfs supplies the executable path independently of ps's flattened argv.
func resolveExecutablePath(pid int) (string, error) {
	return os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
}
