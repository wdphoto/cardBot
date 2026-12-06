package launch

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// label is intentionally retained for LaunchAgent upgrade/uninstall stability.
// Changing it would orphan existing agents unless a migration removed both IDs.
const label = "com.illwill.cardbot"

type commandRunner func(name string, args ...string) error
type outputCommandRunner func(name string, args ...string) ([]byte, error)

// Status separates the plist on disk (Installed) from the job in launchd
// (Loaded). Neither field checks a running PID; daemon-status does that
// separately.
type Status struct {
	PlistPath string
	Installed bool
	Loaded    bool
}

// Install creates/updates the cardBot LaunchAgent plist and loads it with launchctl.
// Returns the plist path.
func Install(ctx context.Context, binaryPath string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if runtime.GOOS != "darwin" {
		return "", fmt.Errorf("launch agents are only supported on macOS")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolving home directory: %w", err)
	}
	return installWith(binaryPath, home, os.Getuid(), commandOutput(ctx))
}

// Uninstall unloads and removes the cardBot LaunchAgent plist.
// Returns the plist path.
func Uninstall(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if runtime.GOOS != "darwin" {
		return "", fmt.Errorf("launch agents are only supported on macOS")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolving home directory: %w", err)
	}
	return uninstallWith(home, os.Getuid(), commandOutput(ctx))
}

// CurrentStatus reports whether cardBot's LaunchAgent plist is installed
// and currently loaded in launchd.
func CurrentStatus(ctx context.Context) (Status, error) {
	if err := ctx.Err(); err != nil {
		return Status{}, err
	}
	if runtime.GOOS != "darwin" {
		return Status{}, fmt.Errorf("launch agents are only supported on macOS")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return Status{}, fmt.Errorf("resolving home directory: %w", err)
	}
	return statusWith(home, os.Getuid(), commandOutput(ctx))
}

func installWith(binaryPath, home string, uid int, run outputCommandRunner) (string, error) {
	if strings.TrimSpace(binaryPath) == "" {
		return "", fmt.Errorf("binary path is required")
	}
	absBinary, err := filepath.Abs(binaryPath)
	if err != nil {
		return "", fmt.Errorf("resolving binary path: %w", err)
	}

	plist := plistPath(home)
	if err := os.MkdirAll(filepath.Dir(plist), 0o755); err != nil {
		return "", fmt.Errorf("creating LaunchAgents directory: %w", err)
	}
	domain := fmt.Sprintf("gui/%d", uid)
	if err := unloadService(domain+"/"+label, run); err != nil {
		return "", err
	}
	if err := os.WriteFile(plist, []byte(renderPlist(absBinary)), 0o644); err != nil {
		return "", fmt.Errorf("writing plist: %w", err)
	}

	if _, err := run("launchctl", "bootstrap", domain, plist); err != nil {
		return "", fmt.Errorf("plist saved at %s but could not load launch agent: %w", plist, err)
	}
	if _, err := run("launchctl", "kickstart", "-k", fmt.Sprintf("%s/%s", domain, label)); err != nil {
		return "", fmt.Errorf("launch agent loaded but kickstart failed: %w", err)
	}

	return plist, nil
}

func uninstallWith(home string, uid int, run outputCommandRunner) (string, error) {
	plist := plistPath(home)
	if err := unloadService(fmt.Sprintf("gui/%d/%s", uid, label), run); err != nil {
		return "", err
	}

	if err := os.Remove(plist); err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("removing plist: %w", err)
	}
	return plist, nil
}

func statusWith(home string, uid int, run outputCommandRunner) (Status, error) {
	st := Status{PlistPath: plistPath(home)}

	if _, err := os.Stat(st.PlistPath); err == nil {
		st.Installed = true
	} else if !os.IsNotExist(err) {
		return st, fmt.Errorf("checking plist: %w", err)
	}
	// An agent can remain loaded after its plist was removed.
	var err error
	st.Loaded, err = serviceLoaded(fmt.Sprintf("gui/%d/%s", uid, label), run)
	return st, err
}

func serviceLoaded(service string, run outputCommandRunner) (bool, error) {
	out, err := run("launchctl", "print", service)
	if err == nil {
		return true, nil
	}
	var exitErr *exec.ExitError
	// Unknown domains, denied requests and launchctl failures aren't evidence
	// of absence. Only accept the explicit missing-service diagnostic.
	if errors.As(err, &exitErr) && strings.Contains(string(out), "Could not find service \""+label+"\" in domain") {
		return false, nil
	}
	return false, fmt.Errorf("checking launchctl service %s: %w", service, err)
}

func unloadService(service string, run outputCommandRunner) error {
	_, err := run("launchctl", "bootout", service)
	if err == nil {
		return nil
	}
	loaded, probeErr := serviceLoaded(service, run)
	if probeErr == nil && !loaded {
		return nil
	} // idempotent uninstall
	return fmt.Errorf("could not unload %s; plist retained: %w", service, errors.Join(err, probeErr))
}

func plistPath(home string) string {
	return filepath.Join(home, "Library", "LaunchAgents", label+".plist")
}

func renderPlist(binaryPath string) string {
	var escaped strings.Builder
	_ = xml.EscapeText(&escaped, []byte(binaryPath)) // strings.Builder writes cannot fail.
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key>
    <string>%s</string>
    <key>ProgramArguments</key>
    <array>
        <string>%s</string>
        <string>--daemon</string>
    </array>
    <key>RunAtLoad</key>
    <true/>
    <key>KeepAlive</key>
    <true/>
</dict>
</plist>
`, label, escaped.String())
}

func commandOutput(ctx context.Context) outputCommandRunner {
	return func(name string, args ...string) ([]byte, error) {
		return runCommandOutput(ctx, name, args...)
	}
}

func runCommandOutput(ctx context.Context, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return out, fmt.Errorf("%s: %w", name, ctx.Err())
	}
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			return nil, fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
		}
		return out, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, msg)
	}
	return out, nil
}
