// Package cli defines the excaly command-line interface.
package cli

import (
	"context"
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
	return newRootCmd(info, defaultOpenDeps())
}

// Execute runs the excaly root command with the given build metadata. Cobra prints
// returned errors, except verify findings already written to stdout, so callers must
// not print them again. Use ExitCode for the process status.
func Execute(info BuildInfo) error {
	return ExecuteContext(context.Background(), info)
}

// ExecuteContext stops a running open gracefully when ctx is cancelled.
func ExecuteContext(ctx context.Context, info BuildInfo) error {
	return newRootCmd(info, defaultOpenDeps()).ExecuteContext(ctx)
}

func newRootCmd(info BuildInfo, deps openDeps) *cobra.Command {
	root := &cobra.Command{
		Use:          "excaly",
		Short:        "Edit .excalidraw files in your browser, in sync with disk",
		SilenceUsage: true,
	}
	root.AddCommand(newVersionCmd(info), newOpenCmd(deps), newCloseCmd(deps), newInspectCmd(deps), newVerifyCmd(), newRenderCmd(deps), newNotesCmd(deps), newReviewCmd(deps))
	return root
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
