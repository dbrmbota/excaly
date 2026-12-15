package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/dbrmbota/excaly/internal/inspect"
	"github.com/dbrmbota/excaly/internal/review"
	"github.com/dbrmbota/excaly/internal/session"
)

type notesFileFlag struct {
	path string
	set  bool
}

type notesListOptions struct {
	notesFile    string
	hasNotesFile bool
	jsonOut      bool
}

type notesClearOptions struct {
	notesFile    string
	hasNotesFile bool
	jsonOut      bool
}

type notesListOutput struct {
	Notice string        `json:"notice"`
	File   string        `json:"file"`
	Notes  []review.Note `json:"notes"`
}

type notesClearOutput struct {
	NotesFile string `json:"notesFile"`
	Cleared   int    `json:"cleared"`
}

func newNotesCmd(deps openDeps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "notes",
		Short: "Inspect or clear canvas review notes",
	}
	cmd.AddCommand(newNotesListCmd(), newNotesClearCmd(deps))
	return cmd
}

func newNotesListCmd() *cobra.Command {
	var opts notesListOptions
	cmd := &cobra.Command{
		Use:   "list <file>",
		Short: "List stored canvas review notes for a diagram",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.hasNotesFile = cmd.Flags().Changed("notes-file")
			return runNotesList(cmd, args[0], opts)
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&opts.notesFile, "notes-file", "", "override the notes sidecar JSON path")
	flags.BoolVar(&opts.jsonOut, "json", false, "Emit indented JSON instead of text")
	return cmd
}

func newNotesClearCmd(deps openDeps) *cobra.Command {
	var opts notesClearOptions
	cmd := &cobra.Command{
		Use:   "clear <file>",
		Short: "Clear stored canvas review notes for a diagram",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.hasNotesFile = cmd.Flags().Changed("notes-file")
			return runNotesClear(cmd, deps, args[0], opts)
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&opts.notesFile, "notes-file", "", "override the notes sidecar JSON path")
	flags.BoolVar(&opts.jsonOut, "json", false, "Emit indented JSON instead of text")
	return cmd
}

func openNotesStore(filePath string, flag notesFileFlag) (*review.Store, error) {
	if flag.set && strings.TrimSpace(flag.path) == "" {
		return nil, errors.New("notes: --notes-file must not be blank")
	}
	override := ""
	if flag.set {
		override = flag.path
	}
	return review.NewStore(filePath, override)
}

func runNotesList(cmd *cobra.Command, filePath string, opts notesListOptions) error {
	store, err := openNotesStore(filePath, notesFileFlag{path: opts.notesFile, set: opts.hasNotesFile})
	if err != nil {
		return err
	}
	doc, err := store.Read()
	if err != nil {
		return err
	}
	notes := doc.Notes
	if notes == nil {
		notes = []review.Note{}
	}
	if opts.jsonOut {
		return writeIndentedJSON(cmd.OutOrStdout(), notesListOutput{
			Notice: inspect.PromptInjectionNotice,
			File:   filePath,
			Notes:  notes,
		})
	}
	return writeNotesListText(cmd.OutOrStdout(), filePath, notes)
}

func runNotesClear(cmd *cobra.Command, deps openDeps, filePath string, opts notesClearOptions) error {
	ctx := cmd.Context()
	store, err := openNotesStore(filePath, notesFileFlag{path: opts.notesFile, set: opts.hasNotesFile})
	if err != nil {
		return err
	}
	if err := verifyClearSessionConfig(ctx, deps, filePath, store.Path()); err != nil {
		return err
	}
	cleared, err := store.Clear(ctx)
	if err != nil {
		return err
	}
	if opts.jsonOut {
		return writeIndentedJSON(cmd.OutOrStdout(), notesClearOutput{
			NotesFile: store.Path(),
			Cleared:   cleared,
		})
	}
	noun := "notes"
	if cleared == 1 {
		noun = "note"
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Cleared %d %s from %s\n", cleared, noun, safeCLIToken(store.Path()))
	return err
}

func verifyClearSessionConfig(ctx context.Context, deps openDeps, filePath, targetNotesPath string) error {
	reg, err := deps.registry()
	if err != nil {
		return err
	}
	desc, _, err := reg.Lookup(ctx, filePath)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if errors.Is(err, session.ErrNotFound) || errors.Is(err, session.ErrStale) {
			return nil
		}
		return err
	}
	cfg, err := deps.sessionClient().NotesConfig(ctx, desc)
	if err != nil {
		return fmt.Errorf("could not verify notes configuration for %q: %w", filePath, err)
	}
	if cfg.NotesFile != targetNotesPath {
		return fmt.Errorf("excaly already running for %q with notes file %q, requested %q", filePath, cfg.NotesFile, targetNotesPath)
	}
	return nil
}

func writeNotesListText(w io.Writer, filePath string, notes []review.Note) error {
	var b strings.Builder
	fmt.Fprintf(&b, "NOTE: %s\n", inspect.PromptInjectionNotice)
	fmt.Fprintf(&b, "File: %s\n", safeCLIToken(filePath))
	if len(notes) == 0 {
		b.WriteString("Notes: none\n")
		_, err := io.WriteString(w, b.String())
		return err
	}
	b.WriteString("Notes:\n")
	for _, n := range notes {
		fmt.Fprintf(&b, "  - %s targets=[%s]", safeCLIToken(n.ID), formatCLITokenList(n.ElementIDs))
		if n.CreatedAt != "" {
			fmt.Fprintf(&b, " createdAt=%s", safeCLIToken(n.CreatedAt))
		}
		fmt.Fprintf(&b, " body=%s\n", strconv.Quote(n.Body))
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func writeIndentedJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func formatCLITokenList(items []string) string {
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = safeCLIToken(item)
	}
	return strings.Join(out, ", ")
}

func safeCLIToken(s string) string {
	if s == "" {
		return `""`
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return strconv.Quote(s)
		}
	}
	return s
}
