package config

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestLocationsKeepLegacyRuntimeAndHonorConfigAndRecordOverrides(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config A"))
	t.Setenv("CARDBOT_STATE_DIR", filepath.Join(home, "records B"))
	paths, err := ResolveLocations()
	if err != nil {
		t.Fatal(err)
	}
	wantConfig := filepath.Join(home, "config A", "cardbot", "config.json")
	if runtime.GOOS == "darwin" {
		wantConfig = filepath.Join(home, "Library", "Application Support", "cardbot", "config.json")
	}
	if runtime.GOOS == "windows" {
		wantConfig = filepath.Join(home, "AppData", "cardbot", "config.json")
	}
	if paths.ConfigPath != wantConfig || paths.PIDFile != filepath.Join(home, ".cardbot", "cardbot.pid") || paths.InstallRecord != filepath.Join(home, "records B", "install-path") || !slices.Contains(paths.PurgeConfigPaths, wantConfig) || !slices.Contains(paths.PurgeConfigPaths, filepath.Join(home, ".config", "cardbot", "config.json")) {
		t.Fatalf("paths %+v", paths)
	}
	t.Setenv("CARDBOT_STATE_DIR", "relative")
	if _, err := InstallRecordPath(); err == nil {
		t.Fatal("relative record directory accepted")
	}
	if dir, err := StateDir(); err != nil || dir != filepath.Join(home, ".cardbot") {
		t.Fatalf("runtime followed record override: %s %v", dir, err)
	}
	t.Setenv("CARDBOT_STATE_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	fresh, err := ResolveLocations()
	if err != nil {
		t.Fatal(err)
	}
	if fresh.InstallRecord != fresh.LegacyInstallRecord {
		t.Fatal(fresh)
	}
	if files, err := os.ReadDir(home); err != nil || len(files) != 0 {
		t.Fatalf("path lookup created files: %v %v", files, err)
	}
}
