package cmd

import (
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"
	"github.com/wdphoto/cardBot/config"
	"github.com/wdphoto/cardBot/launch"
)

type locationsReport struct {
	config.Locations
	EffectiveLog string   `json:"effective_log"`
	LaunchAgent  string   `json:"launch_agent,omitempty"`
	Warnings     []string `json:"warnings"`
}

func newConfigPathsCommand() *cobra.Command {
	c := &cobra.Command{Use: "paths", Short: "Show owned state paths and purge scope without creating state", Args: noArgs("config paths"), RunE: func(cmd *cobra.Command, _ []string) error {
		locations, err := config.ResolveLocations()
		if err != nil {
			return err
		}
		settings, err := effectiveSettings(cmd, false)
		if err != nil {
			return err
		}
		logPath, err := config.ExpandPath(settings.Settings.Advanced.LogFile)
		if err != nil {
			return err
		}
		if logPath != "" {
			logPath, err = filepath.Abs(logPath)
			if err != nil {
				return err
			}
		}
		r := locationsReport{Locations: locations, EffectiveLog: logPath, Warnings: settings.Warnings}
		if runtime.GOOS == "darwin" {
			r.LaunchAgent, err = launch.AgentPath()
			if err != nil {
				return err
			}
		}
		return renderResult(cmd, r, func(w io.Writer) error {
			var text strings.Builder
			for _, entry := range []struct{ label, value string }{{"Config", r.ConfigPath}, {"Runtime state", r.RuntimeDir}, {"Daemon PID", r.PIDFile}, {"Daemon lock (retained)", r.LockFile}, {"Default log", r.DefaultLog}, {"Default rotated log", r.DefaultLogOld}, {"Effective log", r.EffectiveLog}, {"Install record", r.InstallRecord}, {"Legacy install record", r.LegacyInstallRecord}, {"LaunchAgent", r.LaunchAgent}} {
				if entry.value != "" {
					fmt.Fprintf(&text, "%s: %q\n", entry.label, entry.value)
				}
			}
			for _, p := range r.PurgeConfigPaths {
				fmt.Fprintf(&text, "Purge config candidate: %q\n", p)
			}
			for _, warning := range r.Warnings {
				fmt.Fprintf(&text, "Warning: %s\n", warning)
			}
			_, err := io.WriteString(w, text.String())
			return err
		})
	}}
	addJSONFlag(c)
	return c
}
