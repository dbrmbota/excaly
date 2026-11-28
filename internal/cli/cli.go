// Package cli defines the excaly command-line interface.
package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

// BuildInfo holds the build metadata reported by the version command.
type BuildInfo struct {
	Version string
	Commit  string
	Date    string
}

// NewRootCmd returns the excaly root command. It does not register --version or -v;
// use the version subcommand instead.
func NewRootCmd(info BuildInfo) *cobra.Command {
	root := &cobra.Command{
		Use:          "excaly",
		Short:        "Edit .excalidraw files in your browser, in sync with disk",
		SilenceUsage: true,
	}
	root.AddCommand(newVersionCmd(info))
	return root
}

// Execute runs the excaly root command with the given build metadata. Cobra prints
// any returned error, so callers must not print it again.
func Execute(info BuildInfo) error {
	return NewRootCmd(info).Execute()
}

func newVersionCmd(info BuildInfo) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the excaly version",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fields := [3]string{info.Version, info.Commit, info.Date}
			for i := range fields {
				if fields[i] == "" {
					fields[i] = "dev"
				}
			}
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "excaly %s\ncommit: %s\ndate: %s\n", fields[0], fields[1], fields[2])
			return err
		},
	}
}
