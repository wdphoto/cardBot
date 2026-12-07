package cmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestPathsReadOnlyLegacyWatcherNamespace(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "new-state"))
	t.Setenv("CARDBOT_STATE_DIR", filepath.Join(home, "records"))
	t.Setenv("CARDBOT_LOG_FILE", filepath.Join(home, "custom.log"))
	code, out, errs := invokeCLI(context.Background(), finiteTestRoot(t, BuildInfo{}), "config", "paths", "--json")
	var got struct {
		PID          string `json:"pid_file"`
		Lock         string `json:"lock_file"`
		Record       string `json:"install_record"`
		DefaultLog   string `json:"default_log"`
		EffectiveLog string `json:"effective_log"`
	}
	if err := json.Unmarshal([]byte(out), &got); code != 0 || errs != "" || err != nil || got.PID != filepath.Join(home, ".cardbot", "cardbot.pid") || got.Lock != got.PID+".lock" || got.Record != filepath.Join(home, "records", "install-path") || got.DefaultLog != filepath.Join(home, ".cardbot", "cardbot.log") || got.EffectiveLog != filepath.Join(home, "custom.log") {
		t.Fatalf("paths: %d %s %s %+v %v", code, out, errs, got, err)
	}
	entries, err := os.ReadDir(home)
	if err != nil || len(entries) != 0 {
		t.Fatalf("paths created state: %v %v", entries, err)
	}
}
