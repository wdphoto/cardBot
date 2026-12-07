package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const documentationURL = "https://github.com/wdphoto/cardBot/blob/main/docs/cli-reference.md"

// Configure help and completions from the actual registered command tree.
// Completion functions return local enum/dir directives, never scan cards
// or enter a command handler that could mount, prompt or write state.
func configureDiscoverability(root *cobra.Command) {
	examples := map[string]string{
		"cardbot":                  "cardbot\ncardbot card list\ncardbot card copy /Volumes/Card --preview --dest ~/Pictures/Job",
		"cardbot version":          "cardbot version --json",
		"cardbot help":             "cardbot help card copy --json",
		"cardbot config":           "cardbot config show\ncardbot config paths",
		"cardbot config show":      "cardbot config show --json",
		"cardbot config setup":     "cardbot config setup --dest ~/Pictures/Job --naming original --yes",
		"cardbot config paths":     "cardbot config paths --json",
		"cardbot card":             "cardbot card list\ncardbot card inspect /Volumes/Card",
		"cardbot card list":        "cardbot card list --json",
		"cardbot card inspect":     "cardbot card inspect /Volumes/Card --json",
		"cardbot card copy":        "cardbot card copy /Volumes/Card --preview --select photos --dest ~/Pictures/Job\ncardbot card copy /Volumes/Card --execute --select photos --dest ~/Pictures/Job --verify-mode full --json",
		"cardbot daemon":           "cardbot daemon status\ncardbot daemon run",
		"cardbot daemon run":       "cardbot daemon run",
		"cardbot daemon status":    "cardbot daemon status --json",
		"cardbot daemon install":   "cardbot daemon install",
		"cardbot daemon uninstall": "cardbot daemon uninstall",
		"cardbot daemon debug":     "cardbot daemon debug status\ncardbot daemon debug on",
		"cardbot daemon-status":    "cardbot daemon-status --json",
		"cardbot install-daemon":   "cardbot install-daemon",
		"cardbot uninstall-daemon": "cardbot uninstall-daemon",
		"cardbot daemon-debug":     "cardbot daemon-debug status",
		"cardbot self-update":      "cardbot self-update",
		"cardbot completion":       "cardbot completion zsh",
	}
	enumFlags := map[string][]string{"naming": {"original", "timestamp"}, "verify-mode": {"size", "full"}, "select": {"all", "photos", "videos", "selects", "today", "yesterday"}, "format": {"text", "json"}}
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		if c.Hidden {
			return
		}
		if c.Long == "" {
			c.Long = c.Short
		}
		c.Long += "\n\nDocumentation: " + documentationURL
		if e := examples[c.CommandPath()]; e != "" {
			c.Example = e
		}
		for flag, values := range enumFlags {
			if c.Flags().Lookup(flag) != nil {
				_ = c.RegisterFlagCompletionFunc(flag, completeEnum(values))
			}
		}
		if c.Flags().Lookup("dest") != nil {
			_ = c.MarkFlagDirname("dest")
		}
		switch c.CommandPath() {
		case "cardbot", "cardbot card inspect", "cardbot card copy":
			c.ValidArgsFunction = completeDirectory
		case "cardbot daemon debug", "cardbot daemon-debug":
			c.ValidArgsFunction = func(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
				if len(args) > 0 {
					return nil, cobra.ShellCompDirectiveNoFileComp
				}
				return completeEnum([]string{"status", "on", "off"})(cmd, args, prefix)
			}
		case "cardbot help":
			c.ValidArgsFunction = func(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
				target, err := helpTarget(cmd.Root(), args)
				if err != nil {
					return nil, cobra.ShellCompDirectiveNoFileComp
				}
				var names []string
				for _, child := range target.Commands() {
					if !child.Hidden && strings.HasPrefix(child.Name(), prefix) {
						names = append(names, child.Name())
					}
				}
				return names, cobra.ShellCompDirectiveNoFileComp
			}
		}
		if c.ValidArgsFunction == nil && c.Name() != "completion" {
			c.ValidArgsFunction = func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
		}
		for _, child := range c.Commands() {
			walk(child)
		}
	}
	walk(root)
}

func completeEnum(values []string) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(_ *cobra.Command, _ []string, prefix string) ([]string, cobra.ShellCompDirective) {
		var matches []string
		for _, value := range values {
			if strings.HasPrefix(value, prefix) {
				matches = append(matches, value)
			}
		}
		return matches, cobra.ShellCompDirectiveNoFileComp
	}
}
func completeDirectory(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return nil, cobra.ShellCompDirectiveFilterDirs
}

func flagError(cmd *cobra.Command, err error) error {
	if name, ok := strings.CutPrefix(err.Error(), "unknown flag: --"); ok {
		suggestion := ""
		best := 3
		cmd.InheritedFlags()
		cmd.Flags().VisitAll(func(f *pflag.Flag) {
			if f.Hidden {
				return
			}
			d := editDistance(name, f.Name)
			if d < best {
				best, suggestion = d, f.Name
			}
		})
		if suggestion != "" {
			err = fmt.Errorf("%w; did you mean --%s?", err, suggestion)
		}
	}
	return invocationError(cmd, err)
}

// Flags are short ASCII names. Bound suggestions to edits of at most two.
func editDistance(a, b string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := range len(a) {
		prev := row[0]
		row[0] = i + 1
		for j := range len(b) {
			old := row[j+1]
			cost := 1
			if a[i] == b[j] {
				cost = 0
			}
			row[j+1] = min(row[j+1]+1, row[j]+1, prev+cost)
			prev = old
		}
	}
	return row[len(b)]
}
