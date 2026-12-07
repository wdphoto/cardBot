package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadNormalizationDescribesEffectiveModes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ naming, verify, wantNaming, wantVerify string }{
		{" TIMESTAMP ", "checksum", "timestamp", "full"},
		{"TIMESTAMP", "SHA256", "timestamp", "full"},
		{"invalid", "invalid", "original", "size"},
	} {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(fmt.Sprintf(`{"naming":{"mode":%q},"advanced":{"verify_mode":%q}}`, tc.naming, tc.verify)), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, warnings, err := Load(path)
		messages := strings.Join(warnings, "\n")
		if err != nil || cfg.Naming.Mode != tc.wantNaming || cfg.Advanced.VerifyMode != tc.wantVerify || !strings.Contains(messages, fmt.Sprintf("using %q", tc.wantNaming)) || !strings.Contains(messages, fmt.Sprintf("using %q", tc.wantVerify)) {
			t.Fatalf("effective settings=%+v warnings=%v err=%v", cfg, warnings, err)
		}
		if tc.wantNaming == "timestamp" && strings.Contains(messages, "invalid") {
			t.Fatalf("accepted aliases reported invalid: %v", warnings)
		}
	}
}
