package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"
)

const (
	localOperationTimeout = 30 * time.Second
	selfUpdateTimeout     = 60 * time.Second
)

type interrupted struct{ sig os.Signal }

func (e interrupted) Error() string { return fmt.Sprintf("Interrupted by %s", e.sig) }
func (e interrupted) exitCode() int {
	if e.sig == syscall.SIGTERM {
		return 143
	}
	return 130
}

// Capture the signal at the process boundary, before dispatch or setup. The
// context carries the reason while handlers finish their normal cleanup.
func notifySignals(parent context.Context) (context.Context, func()) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	ctx, stop := signalChannelContext(parent, signals)
	return ctx, func() {
		signal.Stop(signals)
		stop()
	}
}

func signalChannelContext(parent context.Context, signals <-chan os.Signal) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case sig, ok := <-signals:
			if ok && sig != nil {
				cancel(interrupted{sig})
			} else {
				cancel(context.Canceled)
			}
		case <-ctx.Done():
		}
	}()
	return ctx, func() {
		cancel(context.Canceled)
		<-done
	}
}

// Long-running sessions have no default deadline. Finite operations have a
// bounded budget, and an explicit --timeout can bound either kind of command.
func configureLifetime(root *cobra.Command) {
	root.PersistentFlags().Duration("timeout", 0, "operation deadline (0 uses the command default)")
	root.PersistentPreRunE = func(cmd *cobra.Command, _ []string) error {
		if timeout, _ := root.PersistentFlags().GetDuration("timeout"); timeout < 0 {
			return invocationError(cmd, fmt.Errorf("--timeout must be >= 0"))
		}
		return validateOutputMode(cmd)
	}
	root.RunE = withCommandDeadline(root.RunE, 0)
	for _, child := range root.Commands() {
		configureChildLifetime(child)
	}
}

func configureChildLifetime(cmd *cobra.Command) {
	timeout := localOperationTimeout
	if cmd.Name() == "self-update" {
		timeout = selfUpdateTimeout
	} else if cmd.Name() == "run" && cmd.Parent().Name() == "daemon" {
		timeout = 0 // watcher lifetime, same as --daemon
	} else if cmd.Name() == "setup" && cmd.Parent().Name() == "config" {
		// A human must have time to answer setup prompts. An explicit
		// --timeout still bounds this operation.
		timeout = 0
	}
	if cmd.RunE != nil {
		cmd.RunE = withCommandDeadline(cmd.RunE, timeout)
	}
	for _, child := range cmd.Commands() {
		configureChildLifetime(child)
	}
}

func withCommandDeadline(run func(*cobra.Command, []string) error, defaultTimeout time.Duration) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		timeout, _ := cmd.Root().PersistentFlags().GetDuration("timeout")
		if timeout < 0 {
			return invocationError(cmd, fmt.Errorf("--timeout must be >= 0"))
		}
		if timeout == 0 {
			timeout = defaultTimeout
			// Transfer duration is media-dependent; only preview has a default bound.
			if cmd.Name() == "copy" && cmd.Parent() != nil && cmd.Parent().Name() == "card" {
				if execute, _ := cmd.Flags().GetBool("execute"); execute {
					timeout = 0
				}
			}
		}
		parent := cmd.Context()
		if parent == nil {
			parent = context.Background()
		}
		ctx := parent
		if timeout > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(parent, timeout)
			defer cancel()
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		cmd.SetContext(ctx)
		defer cmd.SetContext(parent)
		err := run(cmd, args)
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("operation timed out: %w", ctx.Err())
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
}
