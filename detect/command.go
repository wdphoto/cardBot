//go:build darwin || linux

package detect

import (
	"context"
	"os/exec"
	"time"
)

const ejectTimeout = 15 * time.Second

func runDeviceCommand(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}
