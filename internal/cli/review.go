package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dbrmbota/excaly/internal/inspect"
	"github.com/dbrmbota/excaly/internal/review"
	"github.com/dbrmbota/excaly/internal/session"
)

type reviewWaitOptions struct {
	timeout time.Duration
	jsonOut bool
}

type reviewWaitJSONOutput struct {
	Notice string `json:"notice"`
	File   string `json:"file"`
	review.Result
}

func newReviewCmd(deps openDeps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "review",
		Short: "Coordinate human canvas reviews",
	}
	cmd.AddCommand(newReviewWaitCmd(deps))
	return cmd
}

func newReviewWaitCmd(deps openDeps) *cobra.Command {
	var opts reviewWaitOptions
	cmd := &cobra.Command{
		Use:   "wait <file>",
		Short: "Wait for a human review verdict from the browser",
	}
	flags := cmd.Flags()
	flags.DurationVar(&opts.timeout, "timeout", review.DefaultWaitTimeout, "Maximum time to wait for a verdict (1ms to 24h)")
	flags.BoolVar(&opts.jsonOut, "json", false, "Emit indented JSON instead of Markdown")
	cmd.Args = func(c *cobra.Command, args []string) error {
		c.SilenceErrors = false
		if err := cobra.ExactArgs(1)(c, args); err != nil {
			return newInvocationError(err)
		}
		return nil
	}
	cmd.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		c.SilenceErrors = false
		return newInvocationError(err)
	})
	cmd.RunE = func(c *cobra.Command, args []string) error {
		return runReviewWait(c, deps, args[0], opts)
	}
	return cmd
}

func runReviewWait(cmd *cobra.Command, deps openDeps, filePath string, opts reviewWaitOptions) error {
	ctx := cmd.Context()
	if err := review.ValidateWaitTimeout(opts.timeout); err != nil {
		return newInvocationError(err)
	}
	if opts.timeout%time.Millisecond != 0 {
		return newInvocationError(fmt.Errorf("%w: must be whole milliseconds", review.ErrInvalidWaitTimeout))
	}
	if err := ctx.Err(); err != nil {
		return newInvocationError(err)
	}

	reg, err := deps.registry()
	if err != nil {
		return newInvocationError(err)
	}
	desc, _, err := reg.Lookup(ctx, filePath)
	if err != nil {
		if errors.Is(err, session.ErrNotFound) {
			return newInvocationError(fmt.Errorf("no active session for %s (run: excaly open %s)", filePath, filePath))
		}
		if errors.Is(err, session.ErrStale) {
			return newInvocationError(fmt.Errorf("stale session for %s (run: excaly open %s)", filePath, filePath))
		}
		return newInvocationError(err)
	}

	res, err := deps.sessionClient().WaitReview(ctx, desc, opts.timeout)
	if err != nil {
		if errors.Is(err, review.ErrWaitTimeout) {
			return fmt.Errorf("review wait timed out after %s", opts.timeout)
		}
		return newInvocationError(err)
	}

	if res.Notes == nil {
		res.Notes = []review.Note{}
	}
	if res.Elements == nil {
		res.Elements = []inspect.Target{}
	}
	if res.UnresolvedIDs == nil {
		res.UnresolvedIDs = []string{}
	}

	var buf bytes.Buffer
	if opts.jsonOut {
		err = writeIndentedJSON(&buf, reviewWaitJSONOutput{
			Notice: inspect.PromptInjectionNotice,
			File:   filePath,
			Result: res,
		})
	} else {
		err = writeReviewWaitMarkdown(&buf, filePath, res)
	}
	if err != nil {
		return newInvocationError(err)
	}
	if _, err := io.Copy(cmd.OutOrStdout(), &buf); err != nil {
		return newInvocationError(err)
	}
	return nil
}

func writeReviewWaitMarkdown(w io.Writer, filePath string, res review.Result) error {
	var b strings.Builder
	fmt.Fprintf(&b, "NOTE: %s\n", inspect.PromptInjectionNotice)
	fmt.Fprintf(&b, "# Review Verdict: %s\n\n", safeCLIToken(res.Verdict))
	fmt.Fprintf(&b, "- File: %s\n", safeCLIToken(filePath))
	fmt.Fprintf(&b, "- Revision: %d\n", res.Revision)

	b.WriteString("\n## Global Note\n\n")
	if res.GlobalNote == "" {
		b.WriteString("None\n")
	} else {
		fmt.Fprintf(&b, "%s\n", strconv.Quote(res.GlobalNote))
	}

	if res.ContextError != "" {
		b.WriteString("\n## Context Warning\n\n")
		fmt.Fprintf(&b, "- Warning: %s\n", strconv.Quote(res.ContextError))
	}

	fmt.Fprintf(&b, "\n## Notes (%d)\n\n", len(res.Notes))
	if len(res.Notes) == 0 {
		b.WriteString("None\n")
	} else {
		for _, n := range res.Notes {
			fmt.Fprintf(&b, "- %s targets=[%s]", safeCLIToken(n.ID), formatCLITokenList(n.ElementIDs))
			if n.CreatedAt != "" {
				fmt.Fprintf(&b, " createdAt=%s", safeCLIToken(n.CreatedAt))
			}
			fmt.Fprintf(&b, " body=%s\n", strconv.Quote(n.Body))
		}
	}

	fmt.Fprintf(&b, "\n## Elements (%d)\n\n", len(res.Elements))
	if len(res.Elements) == 0 {
		b.WriteString("None\n")
	} else {
		for _, el := range res.Elements {
			fmt.Fprintf(&b, "- %s (%s)", safeCLIToken(el.ID), safeCLIToken(el.Type))
			if el.ContainerID != "" {
				fmt.Fprintf(&b, " container=%s", safeCLIToken(el.ContainerID))
			}
			if el.Label != "" {
				fmt.Fprintf(&b, " label=%s", strconv.Quote(el.Label))
			}
			b.WriteByte('\n')
		}
	}

	if len(res.UnresolvedIDs) > 0 {
		b.WriteString("\n## Unresolved Targets\n\n")
		fmt.Fprintf(&b, "- IDs: [%s]\n", formatCLITokenList(res.UnresolvedIDs))
	}

	_, err := io.WriteString(w, b.String())
	return err
}
