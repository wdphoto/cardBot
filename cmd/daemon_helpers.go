package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/wdphoto/cardBot/config"
	"github.com/wdphoto/cardBot/launch"
	"github.com/wdphoto/cardBot/term"
)

// validateDaemonConfig keeps headless startup out of interactive setup and
// prevents a broken saved configuration from silently becoming defaults.
func validateDaemonConfig(path string, status config.LoadStatus) error {
	if path == "" || status != config.LoadValid {
		return fmt.Errorf("daemon requires a valid saved config at %q; run cardbot --setup interactively, or repair the existing config first", path)
	}
	return nil
}

func normalizeDaemonTerminalAppForLaunch(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "Terminal"
	}

	switch strings.ToLower(name) {
	case "terminal.app", "terminal":
		return "Terminal"
	case "default", "macos default", "system default":
		return "Default"
	case "ghostty":
		return "Ghostty"
	default:
		return name
	}
}

func daemonTerminalAppLabel(name string) string {
	if strings.EqualFold(strings.TrimSpace(name), "default") {
		return "Default (macOS)"
	}
	return name
}

// The destination doubles as Ghostty's initial working directory. Expand ~
// here because launchd does not start a shell to expand it for the child.
func resolveDaemonWorkingDirectory(raw string) string {
	if strings.TrimSpace(raw) == "" {
		raw = "~"
	}
	expanded, err := config.ExpandPath(raw)
	if err != nil || strings.TrimSpace(expanded) == "" {
		if home, homeErr := os.UserHomeDir(); homeErr == nil && strings.TrimSpace(home) != "" {
			return home
		}
		return raw
	}
	return expanded
}

func daemonWorkingDirectoryLabel(configValue, resolved string) string {
	if strings.TrimSpace(configValue) == "" {
		configValue = "~"
	}
	if strings.TrimSpace(resolved) == "" {
		return configValue
	}
	if config.ContractPath(resolved) == configValue {
		return configValue
	}
	return fmt.Sprintf("%s (%s)", configValue, resolved)
}

func daemonLaunchHint(err error) string {
	if err == nil {
		return ""
	}
	s := strings.ToLower(err.Error())

	automationMarkers := []string{
		"not authorized to send apple events",
		"not authorised to send apple events",
		"automation",
		"-1743",
		"erraeeventnotpermitted",
	}
	if containsAny(s, automationMarkers...) {
		return "Grant Automation permission in macOS System Settings → Privacy & Security → Automation for your terminal app."
	}

	fullDiskAccessMarkers := []string{
		"operation not permitted",
		"permission denied",
		" eperm",
	}
	if containsAny(s, fullDiskAccessMarkers...) {
		return "Grant Full Disk Access to cardBot and your terminal app in macOS System Settings → Privacy & Security → Full Disk Access."
	}
	return ""
}

func syncDaemonAutoStartFromConfig(ctx context.Context, cfg *config.Config, ui *term.Presentation) {
	if runtime.GOOS != "darwin" || ctx.Err() != nil {
		return
	}

	if cfg == nil {
		return
	}

	if cfg.Daemon.Enabled && cfg.Daemon.StartAtLogin {
		// Always (re)install from setup to keep LaunchAgent ProgramArguments
		// aligned with the current cardbot binary path and avoid stale wrappers.
		exe, err := os.Executable()
		if err != nil {
			ui.Printf("Warning: could not determine executable path for launch agent install: %v\n", err)
			return
		}
		if _, err := launch.Install(ctx, exe); err != nil {
			ui.Printf("Warning: could not install launch agent: %v\n", err)
			return
		}
		ui.Printf("%s Start-at-login enabled\n", ui.Timestamp(term.Ts()))
		return
	}

	if st, err := launch.CurrentStatus(ctx); err == nil && !st.Installed && !st.Loaded {
		ui.Printf("%s Start-at-login already disabled\n", ui.Timestamp(term.Ts()))
		return
	}

	if _, err := launch.Uninstall(ctx); err != nil {
		ui.Printf("Warning: could not uninstall launch agent: %v\n", err)
		return
	}
	ui.Printf("%s Start-at-login disabled\n", ui.Timestamp(term.Ts()))
}

var errNoDaemonPrefs = errors.New("no saved daemon preferences")

func updateSavedDaemonPrefs(mutator func(cfg *config.Config)) error {
	if mutator == nil {
		return nil
	}

	cfgPath, err := config.Path()
	if err != nil {
		return fmt.Errorf("locating daemon preferences: %w", err)
	}

	cfg, _, status, err := config.LoadWithStatus(cfgPath)
	if err != nil {
		return fmt.Errorf("reading daemon preferences: %w", err)
	}
	if status == config.LoadMissing {
		return errNoDaemonPrefs
	}
	if err := validateDaemonConfig(cfgPath, status); err != nil {
		return err
	}

	mutator(cfg)
	if !cfg.Daemon.Enabled {
		cfg.Daemon.StartAtLogin = false
	}
	if strings.TrimSpace(cfg.Daemon.TerminalApp) == "" {
		cfg.Daemon.TerminalApp = "Terminal"
	}

	return config.Save(cfg, cfgPath)
}
