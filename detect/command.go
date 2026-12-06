//go:build darwin || linux

package detect

import (
	"context"
	"os/exec"
	"time"
)

const ejectTimeout = 15 * time.Second

// Hardware enrichment is advisory and may outlive a single card session.
// Bound each external query, including when a reader or device disappears.
func queryHardware(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	return out, err
}

func runDeviceCommand(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}
