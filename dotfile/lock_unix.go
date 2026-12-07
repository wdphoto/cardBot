//go:build darwin || linux

package dotfile

import (
	"fmt"
	"os"
	"syscall"
)

// Lock the acquired directory inode, not the replaceable receipt file.
// Other cooperating writers cannot read stale history during publication.
func lockReceipt(root *os.Root) (*os.File, error) {
	f, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("cannot lock ingest receipt: %w", err)
	}
	return f, nil // Closing the descriptor releases the lock.
}
