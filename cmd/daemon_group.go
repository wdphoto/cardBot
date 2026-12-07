package cmd

import (
	"github.com/spf13/cobra"
)

// Keep the same constructors for old and new spellings. Installed plists
// still invoke --daemon; manual callers can use the grouped grammar.
func newDaemonCommand(info BuildInfo, runtime rootRuntime) *cobra.Command {
	group := newCommandGroup("daemon", "Run or manage the card watcher and login agent")
	opts := interactiveOptions{Daemon: true}
	v := newCommandViper()
	run := &cobra.Command{
		Use: "run", Short: "Run the headless card watcher until stopped",
		Args: func(cmd *cobra.Command, args []string) error {
			if err := noArgs("daemon run")(cmd, args); err != nil {
				return err
			}
			opts.Offline, _ = cmd.Flags().GetBool("offline")
			return validateRootInvocation(cmd, args, &opts)
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			code := runtime.start(cmd.Context(), info, v, cmd.Flags(), opts, runtime.streams(cmd))
			if code != 0 {
				return silentExit(code)
			}
			return nil
		},
	}
	addIngestFlags(run.Flags())
	run.Flags().BoolVar(&opts.NoInput, "no-input", false, "never read input (watcher is already headless)")
	group.AddCommand(run, newDaemonStatusCommand(info, "status"), newInstallDaemonCommand("install"), newUninstallDaemonCommand("uninstall"), newDaemonDebugCommand("debug"))
	return group
}
