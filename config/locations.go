package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const DefaultLogFile = "~/.cardbot/cardbot.log"

func absoluteHome() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(home) || strings.ContainsAny(home, "\r\n") {
		return "", fmt.Errorf("home directory must be an absolute single-line path")
	}
	return filepath.Clean(home), nil
}

// StateDir deliberately remains in the legacy home namespace. Moving only
// one invocation to XDG_STATE_HOME could allow two watchers to own locks.
func StateDir() (string, error) {
	home, err := absoluteHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".cardbot"), nil
}

// InstallRecordPath matches the standalone installer. CARDBOT_STATE_DIR
// has always scoped its record, not the daemon lock or runtime logs.
func InstallRecordPath() (string, error) {
	dir := os.Getenv("CARDBOT_STATE_DIR")
	if dir == "" {
		var err error
		dir, err = StateDir()
		if err != nil {
			return "", err
		}
	}
	if !filepath.IsAbs(dir) || strings.ContainsAny(dir, "\r\n") {
		return "", fmt.Errorf("CARDBOT_STATE_DIR must be an absolute single-line directory")
	}
	return filepath.Join(dir, "install-path"), nil
}

type Locations struct {
	ConfigPath          string   `json:"config_path"`
	RuntimeDir          string   `json:"runtime_dir"`
	PIDFile             string   `json:"pid_file"`
	LockFile            string   `json:"lock_file"`
	DefaultLog          string   `json:"default_log"`
	DefaultLogOld       string   `json:"default_log_old"`
	InstallRecord       string   `json:"install_record"`
	LegacyInstallRecord string   `json:"legacy_install_record"`
	PurgeConfigPaths    []string `json:"purge_config_paths"`
}

// ResolveLocations is a pure lookup; no directories or files are initialized.
func ResolveLocations() (Locations, error) {
	var r Locations
	home, err := absoluteHome()
	if err != nil {
		return r, err
	}
	r.ConfigPath, err = Path()
	if err != nil {
		return r, err
	}
	r.RuntimeDir, err = StateDir()
	if err != nil {
		return r, err
	}
	r.InstallRecord, err = InstallRecordPath()
	if err != nil {
		return r, err
	}
	r.PIDFile = filepath.Join(r.RuntimeDir, "cardbot.pid")
	r.LockFile = r.PIDFile + ".lock"
	r.DefaultLog = filepath.Join(r.RuntimeDir, "cardbot.log")
	r.DefaultLogOld = r.DefaultLog + ".old"
	r.LegacyInstallRecord = filepath.Join(r.RuntimeDir, "install-path")
	r.PurgeConfigPaths = []string{}
	for _, p := range []string{r.ConfigPath, filepath.Join(home, "Library", "Application Support", "cardbot", "config.json"), filepath.Join(home, ".config", "cardbot", "config.json")} {
		found := false
		for _, seen := range r.PurgeConfigPaths {
			if p == seen {
				found = true
				break
			}
		}
		if !found {
			r.PurgeConfigPaths = append(r.PurgeConfigPaths, p)
		}
	}
	return r, nil
}
