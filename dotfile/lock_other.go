//go:build !darwin && !linux

package dotfile

import (
	"fmt"
	"os"
)

func lockReceipt(_ *os.Root) (*os.File, error) {
	return nil, fmt.Errorf("ingest receipt locking is unsupported on this platform")
}
