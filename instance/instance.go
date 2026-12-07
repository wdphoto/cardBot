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
// exists besides selfPID. Recognized watcher commands are excluded so the interactive guard doesn't block manual
// launches when the background daemon is running.
func HasOtherInteractiveProcess(ctx context.Context, processName string, selfPID int) (bool, error) {
	return hasOtherInteractiveProcessWithResolver(processName, selfPID, processRunner(ctx), resolveExecutablePath)
}

func hasOtherInteractiveProcessWithResolver(processName string, selfPID int, run pgrepRunner, resolve func(int) (string, error)) (bool, error) {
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
		if isDaemonCommand(string(cmdOut), processName) {
			continue // skip daemon processes
		}
		// macOS ps may include spaces in the executable path. Only strip a
		// full path independently supplied by comm, not an arbitrary substring.
		if fields := strings.Fields(string(cmdOut)); len(fields) > 0 && filepath.Base(fields[0]) != processName {
			comm, err := run("ps", "-p", strconv.Itoa(pid), "-o", "comm=")
			if err == nil && daemonWithResolvedExecutable(string(cmdOut), processName, string(comm), pid, resolve) {
				continue
			}
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return false, err
			}
		}
		return true, nil
	}

	return false, nil
}

// ps flattens argv, so ambiguous paths/values are treated conservatively as
// interactive rather than declaring another session to be a watcher.
func isDaemonCommand(line, name string) bool {
	args := strings.Fields(line)
	if len(args) < 2 || filepath.Base(args[0]) != name {
		return false
	}
	daemon := false
	for i := 1; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "--":
			return false
		case "--daemon", "--daemon=true":
			daemon = true
		case "--daemon=false":
			daemon = false
		case "--dest", "--target-path-b64":
			// A free-form value before the role may contain a flattened
			// apparent flag token; do not infer a watcher from it.
			if !daemon {
				return false
			}
			i++
		case "--naming", "--verify-mode", "--timeout":
			i++ // typed value, not an operation flag
		case "daemon":
			return !daemon && i+1 < len(args) && args[i+1] == "run"
		default:
			if !daemon && (strings.HasPrefix(arg, "--dest=") || strings.HasPrefix(arg, "--target-path-b64=")) {
				return false
			}
			if !strings.HasPrefix(arg, "--") {
				return false
			}
		}
	}
	return daemon
}

func daemonWithExecutable(line, name, comm string) bool {
	line, comm = strings.TrimSpace(line), strings.TrimSpace(comm)
	if isDaemonCommand(line, name) {
		return true
	}
	if filepath.IsAbs(comm) && filepath.Base(comm) == name && strings.HasPrefix(line, comm+" ") {
		return isDaemonCommand(name+line[len(comm):], name)
	}
	return false
}

// Linux ps often exposes only the basename in comm. Resolve the executable
// independently when available, never guess a path from flattened argv.
func daemonWithResolvedExecutable(line, name, comm string, pid int, resolve func(int) (string, error)) bool {
	if daemonWithExecutable(line, name, comm) {
		return true
	}
	if filepath.Base(strings.TrimSpace(comm)) != name || resolve == nil {
		return false
	}
	executable, err := resolve(pid)
	return err == nil && daemonWithExecutable(line, name, executable)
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

// WatcherMatches checks both the executable basename and recognized role.
func WatcherMatches(ctx context.Context, pid int, expectedName string) (bool, error) {
	run := processRunner(ctx)
	return watcherMatchesWithResolver(pid, expectedName, run, resolveExecutablePath)
}

func watcherMatchesWithResolver(pid int, expectedName string, run pgrepRunner, resolve func(int) (string, error)) (bool, error) {
	if pid <= 0 {
		return false, fmt.Errorf("pid must be positive")
	}
	name := filepath.Base(expectedName)
	comm, err := run("ps", "-p", strconv.Itoa(pid), "-o", "comm=")
	if err != nil {
		return false, err
	}
	if filepath.Base(strings.TrimSpace(string(comm))) != name {
		return false, nil
	}
	out, err := run("ps", "-p", strconv.Itoa(pid), "-o", "args=")
	if err != nil {
		return false, err
	}
	return daemonWithResolvedExecutable(string(out), name, string(comm), pid, resolve), nil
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
