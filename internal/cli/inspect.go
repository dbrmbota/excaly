package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/dbrmbota/excaly/internal/inspect"
	"github.com/dbrmbota/excaly/internal/session"
)

type inspectOptions struct {
	frame        string
	selected     bool
	jsonOut      bool
	notesFile    string
	hasNotesFile bool
}

func newInspectCmd(deps openDeps) *cobra.Command {
	var opts inspectOptions
	cmd := &cobra.Command{
		Use:   "inspect <file>",
		Short: "Inspect an .excalidraw file semantically",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.hasNotesFile = cmd.Flags().Changed("notes-file")
			return runInspect(cmd, deps, args[0], opts)
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&opts.frame, "frame", "", "Scope output to one frame by ID or case-insensitive name")
	flags.BoolVar(&opts.selected, "selected", false, "Focus output on the active browser selection and viewport")
	flags.BoolVar(&opts.jsonOut, "json", false, "Emit indented JSON instead of text")
	flags.StringVar(&opts.notesFile, "notes-file", "", "override the notes sidecar JSON path")
	return cmd
}

func runInspect(cmd *cobra.Command, deps openDeps, filePath string, opts inspectOptions) error {
	store, err := openNotesStore(filePath, notesFileFlag{path: opts.notesFile, set: opts.hasNotesFile})
	if err != nil {
		return err
	}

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

	var noteInputs []inspect.NoteInput
	var notesErr string
	doc, notesReadErr := store.Read()
	if notesReadErr != nil {
		notesErr = "notes unavailable"
	} else if len(doc.Notes) > 0 {
		noteInputs = make([]inspect.NoteInput, len(doc.Notes))
		for i, n := range doc.Notes {
			noteInputs[i] = inspect.NoteInput{
				ID:         n.ID,
				ElementIDs: n.ElementIDs,
				Body:       n.Body,
				CreatedAt:  n.CreatedAt,
			}
		}
	}

	summary, err := inspect.InspectFile(filePath, inspect.Options{
		DisplayPath: filePath,
		Frame:       opts.frame,
		Selection:   liveSel,
		Notes:       noteInputs,
		NotesError:  notesErr,
	})
	if err != nil {
		return err
	}
	if notesReadErr != nil {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warning: notes unavailable: %v\n", notesReadErr)
	}

	if opts.jsonOut {
		return inspect.FormatJSON(cmd.OutOrStdout(), summary)
	}
	return inspect.FormatText(cmd.OutOrStdout(), summary)
}
