package cmd

import (
	"fmt"
	"io"
	"slices"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type versionReport struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Date    string `json:"date"`
}

func newVersionCommand(info BuildInfo) *cobra.Command {
	c := &cobra.Command{
		Use:   "version",
		Short: "Print version and build information",
		Args:  noArgs("version"),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return renderResult(cmd, versionReport{Version: info.Version, Commit: info.Commit, Date: info.Date}, func(w io.Writer) error {
				return printVersion(w, info)
			})
		},
	}
	addJSONFlag(c)
	return c
}

type helpReport struct {
	Command       string        `json:"command"`
	Usage         string        `json:"usage"`
	Description   string        `json:"description"`
	Examples      string        `json:"examples,omitempty"`
	Documentation string        `json:"documentation,omitempty"`
	Subcommands   []helpCommand `json:"subcommands"`
	Flags         []helpFlag    `json:"flags"`
}

type helpCommand struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Aliases     []string `json:"aliases,omitempty"`
}

type helpFlag struct {
	Name        string `json:"name"`
	Shorthand   string `json:"shorthand,omitempty"`
	Type        string `json:"type"`
	Default     string `json:"default"`
	Description string `json:"description"`
	Inherited   bool   `json:"inherited"`
}

func describeCommand(cmd *cobra.Command) helpReport {
	cmd.InitDefaultHelpFlag()
	r := helpReport{
		Command: cmd.CommandPath(), Usage: cmd.UseLine(), Description: cmd.Short, Examples: cmd.Example, Documentation: documentationURL,
		Subcommands: []helpCommand{}, Flags: []helpFlag{},
	}
	for _, child := range cmd.Commands() {
		if !child.Hidden {
			r.Subcommands = append(r.Subcommands, helpCommand{Name: child.Name(), Description: child.Short, Aliases: child.Aliases})
		}
	}
	// InheritedFlags merges the parent definitions into Flags.
	inherited := cmd.InheritedFlags()
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		if !f.Hidden {
			r.Flags = append(r.Flags, helpFlag{
				Name: f.Name, Shorthand: f.Shorthand, Type: f.Value.Type(), Default: f.DefValue,
				Description: f.Usage, Inherited: inherited.Lookup(f.Name) != nil,
			})
		}
	})
	return r
}

func helpTarget(root *cobra.Command, args []string) (*cobra.Command, error) {
	current := root
	for _, arg := range args {
		var next *cobra.Command
		for _, child := range current.Commands() {
			if !child.Hidden && (child.Name() == arg || slices.Contains(child.Aliases, arg)) {
				next = child
				break
			}
		}
		if next == nil {
			if suggestions := current.SuggestionsFor(arg); len(suggestions) > 0 {
				return nil, fmt.Errorf("unknown help topic %q under %s; did you mean %q?", arg, current.CommandPath(), suggestions[0])
			}
			return nil, fmt.Errorf("unknown help topic %q under %s", arg, current.CommandPath())
		}
		current = next
	}
	return current, nil
}

func newHelpCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "help [command ...]",
		Short: "Show help or command capabilities",
		Args: func(cmd *cobra.Command, args []string) error {
			if _, err := helpTarget(cmd.Root(), args); err != nil {
				return invocationError(cmd, err)
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			target, err := helpTarget(cmd.Root(), args)
			if err != nil {
				return invocationError(cmd, err)
			}
			return renderResult(cmd, describeCommand(target), func(io.Writer) error { return target.Help() })
		},
	}
	addJSONFlag(c)
	return c
}
