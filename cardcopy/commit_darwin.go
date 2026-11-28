//go:build darwin

package cardcopy

import (
	"os"

	"golang.org/x/sys/unix"
)

// RENAME_EXCL tests for an existing final name as part of the rename. A
// check in PlanCopy alone couldn't protect a file created during transfer.
func commitNoReplace(root *os.Root, src, dst string) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	return unix.RenameatxNp(int(dir.Fd()), src, int(dir.Fd()), dst, unix.RENAME_EXCL)
}
