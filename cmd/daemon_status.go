package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/wdphoto/cardBot/config"
	"github.com/wdphoto/cardBot/daemon"
	"github.com/wdphoto/cardBot/instance"
	"github.com/wdphoto/cardBot/launch"
)

type daemonStatusOptions struct {
	RecentLaunches int
}

// daemonStatusReport keeps three observations separate: the requested login
// settings, the process found via the PID file, and launchd's view of the job.
// An installed plist alone doesn't tell us whether a watcher is running.
type daemonStatusReport struct {
	Version                     string                    `json:"version"`
	PID                         int                       `json:"pid"`
	ConfigPath                  string                    `json:"config_path,omitempty"`
	ConfigPathError             string                    `json:"config_path_error,omitempty"`
	ConfigLoadError             string                    `json:"config_load_error,omitempty"`
	ConfigWarnings              []string                  `json:"config_warnings,omitempty"`
	Daemon                      daemonStatusDaemonReport  `json:"daemon"`
	SingleInstanceGuard         daemonStatusSIGuardReport `json:"single_instance_guard"`
	DaemonInstance              daemonStatusDIReport      `json:"daemon_instance"`
	LaunchAgent                 daemonStatusLAReport      `json:"launch_agent"`
	RecentLauncherExecRequested int                       `json:"recent_launcher_exec_requested,omitempty"`
	RecentLauncherExec          []string                  `json:"recent_launcher_exec,omitempty"`
	RecentLauncherExecError     string                    `json:"recent_launcher_exec_error,omitempty"`
}

type daemonStatusDaemonReport struct {
	Enabled          bool     `json:"enabled"`
	StartAtLogin     bool     `json:"start_at_login"`
	TerminalApp      string   `json:"terminal_app"`
	WorkingDirectory string   `json:"working_directory"`
	LaunchArgs       []string `json:"launch_args"`
	Debug            bool     `json:"debug"`
}

type daemonStatusSIGuardReport struct {
	Enabled         bool   `json:"enabled"`
	ProcessName     string `json:"process_name"`
	HasOtherProcess bool   `json:"has_other_process"`
	CheckError      string `json:"check_error,omitempty"`
}

type daemonStatusDIReport struct {
	PIDPath    string `json:"pid_path,omitempty"`
	Running    bool   `json:"running"`
	RunningPID int    `json:"running_pid,omitempty"`
	CheckError string `json:"check_error,omitempty"`
}

type daemonStatusLAReport struct {
	Supported bool   `json:"supported"`
	PlistPath string `json:"plist_path,omitempty"`
	Installed bool   `json:"installed"`
	Loaded    bool   `json:"loaded"`
	Error     string `json:"error,omitempty"`
}

func collectDaemonStatusReport(ctx context.Context, opts daemonStatusOptions, version string) daemonStatusReport {
	return collectDaemonStatusReportWith(ctx, opts, version,
		func(name string, pid int) (bool, error) { return instance.HasOtherProcess(ctx, name, pid) },
		func() daemonStatusDIReport { return collectDaemonInstanceStatus(ctx) },
		func() (launch.Status, error) { return launch.CurrentStatus(ctx) })
}

// Inject host checks so report tests never inspect live processes or launchd.
func collectDaemonStatusReportWith(ctx context.Context, opts daemonStatusOptions, version string,
	checkProcess func(string, int) (bool, error),
	checkDaemon func() daemonStatusDIReport,
	checkLaunchAgent func() (launch.Status, error),
) daemonStatusReport {
	processName := "cardbot"
	if exe, err := os.Executable(); err == nil {
		processName = filepath.Base(exe)
	}
	pid := os.Getpid()
	report := daemonStatusReport{
		Version:             version,
		PID:                 pid,
		SingleInstanceGuard: collectSingleInstanceGuardStatus(processName, pid, checkProcess),
		LaunchAgent:         daemonStatusLAReport{Supported: runtime.GOOS == "darwin"},
	}

	saved := readSavedSettings()
	cfg := saved.cfg
	if saved.pathErr != nil {
		report.ConfigPathError = saved.pathErr.Error()
	} else {
		report.ConfigPath = saved.path
		if saved.loadErr != nil {
			report.ConfigLoadError = saved.loadErr.Error()
		} else {
			report.ConfigWarnings = saved.warnings
		}
	}

	// Runtime behavior honors CARDBOT_* env overrides, so status should too.
	report.ConfigWarnings = append(report.ConfigWarnings, applyConfigOverrides(cfg, nil, nil)...)

	launchArgs := cfg.Daemon.LaunchArgs
	if launchArgs == nil {
		launchArgs = []string{}
	}
	terminalApp := normalizeDaemonTerminalAppForLaunch(cfg.Daemon.TerminalApp)
	report.Daemon = daemonStatusDaemonReport{
		Enabled:          cfg.Daemon.Enabled,
		StartAtLogin:     cfg.Daemon.StartAtLogin,
		TerminalApp:      terminalApp,
		WorkingDirectory: config.ContractPath(resolveDaemonWorkingDirectory(cfg.Destination.Path)),
		LaunchArgs:       launchArgs,
		Debug:            cfg.Daemon.Debug,
	}

	if ctx.Err() != nil {
		return report
	}
	// Check if a daemon is currently running via PID file.
	report.DaemonInstance = checkDaemon()

	if opts.RecentLaunches > 0 {
		report.RecentLauncherExecRequested = opts.RecentLaunches
		logPath, err := config.ExpandPath(cfg.Advanced.LogFile)
		if err != nil {
			report.RecentLauncherExecError = fmt.Sprintf("resolving log path: %v", err)
		} else {
			lines, readErr := readRecentLauncherExecLines(ctx, logPath, opts.RecentLaunches)
			if readErr != nil {
				report.RecentLauncherExecError = readErr.Error()
			} else {
				report.RecentLauncherExec = lines
			}
		}
	}

	if !report.LaunchAgent.Supported || ctx.Err() != nil {
		return report
	}

	st, err := checkLaunchAgent()
	if err != nil {
		report.LaunchAgent.Error = err.Error()
	}
	report.LaunchAgent.PlistPath = st.PlistPath
	report.LaunchAgent.Installed = st.Installed
	report.LaunchAgent.Loaded = st.Loaded
	return report
}

func collectSingleInstanceGuardStatus(processName string, selfPID int, checker func(processName string, selfPID int) (bool, error)) daemonStatusSIGuardReport {
	report := daemonStatusSIGuardReport{
		Enabled:     true,
		ProcessName: processName,
	}
	if checker == nil {
		report.CheckError = "no checker configured"
		return report
	}
	hasOther, err := checker(processName, selfPID)
	if err != nil {
		report.CheckError = err.Error()
		return report
	}
	report.HasOtherProcess = hasOther
	return report
}

func collectDaemonInstanceStatus(ctx context.Context) (report daemonStatusDIReport) {

	pidPath, err := daemon.PidPath()
	if err != nil {
		report.CheckError = fmt.Sprintf("resolving PID path: %v", err)
		return report
	}
	report.PIDPath = pidPath
	defer func() {
		if report.Running || ctx.Err() != nil {
			return
		}
		held, err := daemon.LockHeld(pidPath + ".lock")
		msg := ""
		if err != nil {
			msg = "checking daemon lock: " + err.Error()
		} else if held {
			msg = "daemon lock held; watcher PID could not be confirmed"
		}
		if msg != "" {
			if report.CheckError != "" {
				report.CheckError += "; "
			}
			report.CheckError += msg
		}
	}()
	info, err := os.Lstat(pidPath)
	if err == nil && !info.Mode().IsRegular() {
		report.CheckError = "PID file is not a regular file"
		return report
	}
	if err != nil && !os.IsNotExist(err) {
		report.CheckError = fmt.Sprintf("checking PID file: %v", err)
		return report
	}
	pidData, err := os.ReadFile(pidPath)
	if err != nil {
		if os.IsNotExist(err) {
			report.Running = false
			return report
		}
		report.CheckError = fmt.Sprintf("reading PID file: %v", err)
		return report
	}

	pid, err := strconv.Atoi(strings.TrimSpace(string(pidData)))
	if err != nil || pid <= 0 {
		report.CheckError = "PID file contains invalid data"
		return report
	}

	report.RunningPID = pid
	process, err := os.FindProcess(pid)
	if err != nil {
		report.Running = false
		return report
	}

	err = process.Signal(syscall.Signal(0))
	if err != nil {
		if !errors.Is(err, os.ErrProcessDone) && !errors.Is(err, syscall.ESRCH) {
			report.CheckError = fmt.Sprintf("checking PID %d: %v", pid, err)
		}
		return report
	}
	expectedName := "cardbot"
	if exe, exeErr := os.Executable(); exeErr == nil {
		expectedName = filepath.Base(exe)
	}
	matches, matchErr := instance.WatcherMatches(ctx, pid, expectedName)
	if matchErr != nil {
		report.CheckError = fmt.Sprintf("verifying PID process identity: %v", matchErr)
		return report
	}
	if !matches {
		report.CheckError = fmt.Sprintf("PID %d could not be confirmed as the cardbot watcher", pid)
		return report
	}
	report.Running = true
	return report
}

func fprintDaemonStatusReport(w io.Writer, report daemonStatusReport) {
	fmt.Fprintln(w, "cardBot Daemon Status")
	fmt.Fprintln(w, "────────────────────────────────────────")
	fmt.Fprintf(w, "Version: %s\n", report.Version)
	fmt.Fprintf(w, "PID: %d\n", report.PID)

	if report.ConfigPathError != "" {
		fmt.Fprintf(w, "Config path: unavailable (%s)\n", report.ConfigPathError)
	} else {
		fmt.Fprintf(w, "Config path: %s\n", report.ConfigPath)
	}
	if report.ConfigLoadError != "" {
		fmt.Fprintf(w, "Config load: error (%s), using defaults\n", report.ConfigLoadError)
	}
	if len(report.ConfigWarnings) > 0 {
		fmt.Fprintf(w, "Config warnings: %d\n", len(report.ConfigWarnings))
	}

	fmt.Fprintf(w, "Daemon enabled: %s\n", boolEnabled(report.Daemon.Enabled))
	fmt.Fprintf(w, "Start at login: %s\n", boolEnabled(report.Daemon.StartAtLogin))
	fmt.Fprintf(w, "Terminal app: %s\n", daemonTerminalAppLabel(report.Daemon.TerminalApp))
	fmt.Fprintf(w, "Working directory: %s\n", report.Daemon.WorkingDirectory)
	fmt.Fprintf(w, "Debug logging: %s\n", boolEnabled(report.Daemon.Debug))
	if len(report.Daemon.LaunchArgs) == 0 {
		fmt.Fprintln(w, "Launch args: (default)")
	} else {
		fmt.Fprintf(w, "Launch args: %v\n", report.Daemon.LaunchArgs)
	}

	fmt.Fprintf(w, "Single-instance guard: %s\n", boolEnabled(report.SingleInstanceGuard.Enabled))
	fmt.Fprintf(w, "Guard process name: %s\n", report.SingleInstanceGuard.ProcessName)
	if report.SingleInstanceGuard.CheckError != "" {
		fmt.Fprintf(w, "Guard check: error (%s)\n", report.SingleInstanceGuard.CheckError)
	} else {
		fmt.Fprintf(w, "Other cardBot process running: %s\n", boolYesNo(report.SingleInstanceGuard.HasOtherProcess))
	}

	// Daemon instance status via PID file.
	if report.DaemonInstance.CheckError != "" {
		fmt.Fprintf(w, "Daemon instance: error (%s)\n", report.DaemonInstance.CheckError)
	} else if report.DaemonInstance.Running {
		fmt.Fprintf(w, "Daemon running: yes (PID %d)\n", report.DaemonInstance.RunningPID)
	} else {
		fmt.Fprintln(w, "Daemon running: no")
	}

	if report.RecentLauncherExecRequested > 0 {
		if report.RecentLauncherExecError != "" {
			fmt.Fprintf(w, "Recent launcher exec: unavailable (%s)\n", report.RecentLauncherExecError)
		} else if len(report.RecentLauncherExec) == 0 {
			fmt.Fprintf(w, "Recent launcher exec (%d): none found\n", report.RecentLauncherExecRequested)
		} else {
			fmt.Fprintf(w, "Recent launcher exec (%d):\n", len(report.RecentLauncherExec))
			for _, line := range report.RecentLauncherExec {
				fmt.Fprintf(w, "  %s\n", line)
			}
		}
	}

	if !report.LaunchAgent.Supported {
		fmt.Fprintln(w, "LaunchAgent: unsupported on this platform")
		return
	}
	if report.LaunchAgent.Error != "" {
		fmt.Fprintf(w, "LaunchAgent status: error (%s)\n", report.LaunchAgent.Error)
		return
	}

	fmt.Fprintf(w, "LaunchAgent plist: %s\n", report.LaunchAgent.PlistPath)
	fmt.Fprintf(w, "LaunchAgent installed: %s\n", boolEnabled(report.LaunchAgent.Installed))
	fmt.Fprintf(w, "LaunchAgent loaded: %s\n", boolEnabled(report.LaunchAgent.Loaded))
}

func readRecentLauncherExecLines(ctx context.Context, logPath string, limit int) ([]string, error) {
	if strings.TrimSpace(logPath) == "" {
		return nil, fmt.Errorf("log path is empty")
	}
	if limit <= 0 {
		return []string{}, nil
	}

	current, err := readRecentMatchingLogLines(ctx, logPath, "Launcher exec:", limit)
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, err
		}
		current = []string{}
	}

	if len(current) >= limit {
		return current, nil
	}

	remaining := limit - len(current)
	older, oldErr := readRecentMatchingLogLines(ctx, logPath+".old", "Launcher exec:", remaining)
	if oldErr != nil {
		if os.IsNotExist(oldErr) {
			return current, nil
		}
		return nil, oldErr
	}

	// Keep chronological order: older log lines first, then current log lines.
	return append(older, current...), nil
}

func readRecentMatchingLogLines(ctx context.Context, path, needle string, limit int) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return []string{}, nil
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)

	// Read forward (log lines vary in length), keeping only the last limit
	// matches. Once full, next points to the oldest match as well as the
	// slot the next match will replace.
	buf := make([]string, limit)
	count := 0
	next := 0

	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		line := strings.TrimSpace(strings.TrimSuffix(scanner.Text(), "\r"))
		if line == "" || !strings.Contains(line, needle) {
			continue
		}
		buf[next] = line
		next = (next + 1) % limit
		if count < limit {
			count++
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}

	if count == 0 {
		return []string{}, nil
	}

	start := 0
	if count == limit {
		start = next
	}

	matches := make([]string, 0, count)
	for i := 0; i < count; i++ {
		idx := (start + i) % limit
		matches = append(matches, buf[idx])
	}
	return matches, nil
}
