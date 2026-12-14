package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dbrmbota/excaly/internal/headless"
	"github.com/dbrmbota/excaly/internal/render"
	"github.com/dbrmbota/excaly/internal/session"
)

const defaultRenderTimeout = 15 * time.Second

type renderFlags struct {
	output     string
	frame      string
	elements   []string
	scale      float64
	background string
	timeout    time.Duration
	jsonOut    bool
}

func newRenderCmd(deps openDeps) *cobra.Command {
	var flags renderFlags
	cmd := &cobra.Command{
		Use:   "render <file> -o <image.png|image.svg>",
		Short: "Render a saved .excalidraw file to PNG or SVG",
		Long: `Render the saved scene of an .excalidraw file to a PNG or SVG image.

The scene is read once from disk and exported by an open "excaly open"
browser tab when available, or by a one-shot headless local Chrome or Chromium
browser otherwise (set EXCALY_BROWSER to override discovery). Unsaved browser
edits are not included. The output format follows the extension of -o. The
destination directory must exist; an existing image is replaced only after a
successful render.

Any failure exits with status 1 and one message on stderr.`,
		Example: `  excaly render arch.excalidraw -o arch.png
  excaly render arch.excalidraw -o auth.svg --frame Auth --background transparent
  excaly render arch.excalidraw -o crop.png --elements a1,b2 --scale 2 --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRender(cmd, deps, args[0], flags)
		},
	}
	f := cmd.Flags()
	f.StringVarP(&flags.output, "output", "o", "", "Image path; .png or .svg selects the format")
	f.StringVar(&flags.frame, "frame", "", "Render one frame, by ID or case-insensitive name")
	f.StringArrayVar(&flags.elements, "elements", nil, "Render only these element IDs (comma-separated, repeatable)")
	f.Float64Var(&flags.scale, "scale", 1, "Scale factor, a finite number above 0")
	f.StringVar(&flags.background, "background", string(render.BackgroundScene), "Background: scene or transparent")
	f.DurationVar(&flags.timeout, "timeout", defaultRenderTimeout, "Time budget for the whole render, from 1ms to 5m")
	f.BoolVar(&flags.jsonOut, "json", false, "Emit the result as JSON instead of text")
	_ = cmd.MarkFlagRequired("output")
	cmd.MarkFlagsMutuallyExclusive("frame", "elements")
	return cmd
}

func runRender(cmd *cobra.Command, deps openDeps, source string, flags renderFlags) error {
	opts, err := flags.options(cmd)
	if err != nil {
		return err
	}
	reg, err := deps.registry()
	if err != nil {
		return err
	}
	fallback := deps.renderFallback
	if fallback == nil {
		fallback = headless.Executor{
			Warn: func(err error) {
				writeRenderWarning(cmd, err)
			},
		}
	}
	service := render.Service{
		Live:     session.LiveExecutor{Registry: reg, Client: deps.sessionClient()},
		Fallback: fallback,
	}
	report, err := service.Run(cmd.Context(), render.Request{
		Source:  source,
		Output:  flags.output,
		Options: opts,
		Timeout: flags.timeout,
	})
	if err != nil {
		return err
	}
	return writeRenderReport(cmd, report, flags.jsonOut)
}

func (f renderFlags) options(cmd *cobra.Command) (render.Options, error) {
	opts := render.Options{
		Scale:      f.scale,
		Background: render.Background(f.background),
	}
	if cmd.Flags().Changed("frame") {
		if strings.TrimSpace(f.frame) == "" {
			return opts, errors.New("--frame must not be blank")
		}
		opts.Frame = f.frame
	}
	if cmd.Flags().Changed("elements") {
		ids, err := splitElementIDs(f.elements)
		if err != nil {
			return opts, err
		}
		opts.ElementIDs = ids
	}
	return opts, nil
}

func splitElementIDs(values []string) ([]string, error) {
	seen := make(map[string]struct{})
	var ids []string
	for _, value := range values {
		for token := range strings.SplitSeq(value, ",") {
			id := strings.TrimSpace(token)
			if id == "" {
				return nil, fmt.Errorf("--elements has an empty element ID in %q", value)
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func writeRenderReport(cmd *cobra.Command, report render.Report, jsonOut bool) error {
	out := cmd.OutOrStdout()
	if jsonOut {
		enc := json.NewEncoder(out)
		enc.SetEscapeHTML(false)
		return enc.Encode(report)
	}
	_, err := fmt.Fprintf(out, "%s (%s × %s)\n", report.Path, formatDimension(report.Width), formatDimension(report.Height))
	return err
}

func writeRenderWarning(cmd *cobra.Command, err error) {
	_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %v\n", err)
}

func formatDimension(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}
