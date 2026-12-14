package cli

import (
	"context"
	"errors"
	"net/url"
	"os"

	"github.com/spf13/cobra"

	"github.com/dbrmbota/excaly/internal/paths"
	"github.com/dbrmbota/excaly/internal/session"
)

func newCloseCmd(deps openDeps) *cobra.Command {
	return &cobra.Command{
		Use:   "close <file>",
		Short: "Stop the excaly server for a file",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runClose(cmd, deps, args[0])
		},
	}
}

func runClose(cmd *cobra.Command, deps openDeps, filePath string) error {
	canonical, err := paths.Resolve(filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	reg, err := deps.registry()
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	desc, _, err := reg.Lookup(ctx, filePath)
	if errors.Is(err, session.ErrNotFound) {
		return nil
	}
	if errors.Is(err, session.ErrStale) {
		return reg.ClearStale(ctx, filePath)
	}
	if err != nil {
		return err
	}
	if err := deps.sessionClient().Shutdown(ctx, desc); err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			return reg.ClearStale(ctx, filePath)
		}
		return err
	}
	waitCtx, cancel := context.WithTimeout(ctx, deps.closeWaitTimeout())
	defer cancel()
	return reg.WaitForExit(waitCtx, canonical, desc)
}
