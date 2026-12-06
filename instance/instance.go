// Package instance inspects the process list to avoid duplicate terminal
// launches and to interpret a saved PID. These are point-in-time checks;
// the daemon package uses a separate lifetime lock for exclusive ownership.
package instance

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type pgrepRunner func(name string, args ...string) ([]byte, error)

// HasOtherProcess reports whether any process with the given name exists
// besides selfPID. Used by the daemon guard to block launches when any
// cardbot instance is running.
func HasOtherProcess(ctx context.Context, processName string, selfPID int) (bool, error) {
	return hasOtherProcessWithRunner(processName, selfPID, processRunner(ctx))
}

func hasOtherProcessWithRunner(processName string, selfPID int, run pgrepRunner) (bool, error) {
	processName = strings.TrimSpace(processName)
	if processName == "" {
		return false, fmt.Errorf("process name is required")
	}

	out, err := run("pgrep", "-x", processName)
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return false, nil
		}
		return false, fmt.Errorf("pgrep -x %s failed: %w", processName, err)
	}

	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		pid, convErr := strconv.Atoi(line)
		if convErr != nil {
			continue
		}
		if pid != selfPID {
			return true, nil
		}
	}

	return false, nil
}

// HasOtherInteractiveProcess reports whether any non-daemon cardbot process
// exists besides selfPID. Daemon processes (those with --daemon in their
// command line) are excluded so the interactive guard doesn't block manual
// launches when the background daemon is running.
func HasOtherInteractiveProcess(ctx context.Context, processName string, selfPID int) (bool, error) {
	return hasOtherInteractiveProcessWithRunner(processName, selfPID, processRunner(ctx))
}

func hasOtherInteractiveProcessWithRunner(processName string, selfPID int, run pgrepRunner) (bool, error) {
	processName = strings.TrimSpace(processName)
	if processName == "" {
		return false, fmt.Errorf("process name is required")
	}

	out, err := run("pgrep", "-x", processName)
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return false, nil
		}
		return false, fmt.Errorf("pgrep -x %s failed: %w", processName, err)
	}

	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		pid, convErr := strconv.Atoi(line)
		if convErr != nil {
			continue
		}
		if pid == selfPID {
			continue
		}
		// Check if this PID is a daemon process.
		cmdOut, cmdErr := run("ps", "-p", strconv.Itoa(pid), "-o", "args=")
		if cmdErr != nil {
			if errors.Is(cmdErr, context.Canceled) || errors.Is(cmdErr, context.DeadlineExceeded) {
				return false, cmdErr
			}
			// Can't inspect — treat as interactive to be safe.
			return true, nil
		}
		cmdLine := strings.TrimSpace(string(cmdOut))
		if strings.Contains(cmdLine, "--daemon") {
			continue // skip daemon processes
		}
		return true, nil
	}

	return false, nil
}

func processRunner(ctx context.Context) pgrepRunner {
	return func(name string, args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.WaitDelay = time.Second
		out, err := cmd.Output()
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		return out, err
	}
}

// ProcessMatches reports whether pid's executable command name matches the
// expected executable. It is used to reject stale PID files whose PID has been
// reused by a differently named process. It checks the basename, not the
// arguments that distinguish a watcher from a foreground cardbot.
func ProcessMatches(ctx context.Context, pid int, expectedName string) (bool, error) {
	return processMatchesWithRunner(pid, expectedName, processRunner(ctx))
}

func processMatchesWithRunner(pid int, expectedName string, run pgrepRunner) (bool, error) {
	if pid <= 0 {
		return false, fmt.Errorf("pid must be positive")
	}
	expectedName = filepath.Base(strings.TrimSpace(expectedName))
	if expectedName == "" || expectedName == "." {
		return false, fmt.Errorf("process name is required")
	}
	out, err := run("ps", "-p", strconv.Itoa(pid), "-o", "comm=")
	if err != nil {
		return false, err
	}
	actual := filepath.Base(strings.TrimSpace(string(out)))
	return actual == expectedName, nil
}
