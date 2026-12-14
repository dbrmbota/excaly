package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/dbrmbota/excaly/internal/inspect"
	"github.com/dbrmbota/excaly/internal/session"
)

type inspectOptions struct {
	frame    string
	selected bool
	jsonOut  bool
}

func newInspectCmd(deps openDeps) *cobra.Command {
	var opts inspectOptions
	cmd := &cobra.Command{
		Use:   "inspect <file>",
		Short: "Inspect an .excalidraw file semantically",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runInspect(cmd, deps, args[0], opts)
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&opts.frame, "frame", "", "Scope output to one frame by ID or case-insensitive name")
	flags.BoolVar(&opts.selected, "selected", false, "Focus output on the active browser selection and viewport")
	flags.BoolVar(&opts.jsonOut, "json", false, "Emit indented JSON instead of text")
	return cmd
}

func runInspect(cmd *cobra.Command, deps openDeps, filePath string, opts inspectOptions) error {
	var liveSel *inspect.LiveSelection
	if opts.selected {
		reg, err := deps.registry()
		if err != nil {
			return err
		}
		ctx := cmd.Context()
		desc, health, err := reg.Lookup(ctx, filePath)
		if errors.Is(err, session.ErrNotFound) {
			return fmt.Errorf("no active session for %s (run: excaly open %s)", filePath, filePath)
		}
		if errors.Is(err, session.ErrStale) {
			return fmt.Errorf("stale session for %s (run: excaly open %s)", filePath, filePath)
		}
		if err != nil {
			return err
		}
		if health.Tabs < 1 {
			return fmt.Errorf("no open browser tab for %s (open the diagram in a browser first)", filePath)
		}
		sel, err := deps.sessionClient().Selection(ctx, desc)
		if err != nil {
			return err
		}
		var vp *inspect.Viewport
		if sel.Viewport != nil {
			vp = &inspect.Viewport{
				X:      sel.Viewport.X,
				Y:      sel.Viewport.Y,
				Width:  sel.Viewport.Width,
				Height: sel.Viewport.Height,
				Zoom:   sel.Viewport.Zoom,
			}
		}
		liveSel = &inspect.LiveSelection{
			SelectedElementIDs: sel.SelectedElementIDs,
			Viewport:           vp,
		}
	}

	summary, err := inspect.InspectFile(filePath, inspect.Options{
		DisplayPath: filePath,
		Frame:       opts.frame,
		Selection:   liveSel,
	})
	if err != nil {
		return err
	}

	if opts.jsonOut {
		return inspect.FormatJSON(cmd.OutOrStdout(), summary)
	}
	return inspect.FormatText(cmd.OutOrStdout(), summary)
}
