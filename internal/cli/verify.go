package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dbrmbota/excaly/internal/precheck"
)

const verifyStdinSource = "-"

var errVerifyFindings = errors.New("verification found errors")

func newVerifyCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "verify <file|->",
		Short: "Check the structure of an .excalidraw scene offline",
		Long: `Check the structure of an .excalidraw scene without a session or browser.

Pass a file path to check a saved file, or - to read one complete scene from
stdin, for example before writing it. The check is structural only: JSON shape,
the elements array, unique IDs, finite geometry and fractional indices. It does
not judge layout or visuals; use "excaly render" for that.

Findings are written to stdout, as text or as JSON with --json.

Exit status:
  0  no errors found
  1  errors found; the report is on stdout
  2  invalid invocation or unreadable input; one message on stderr`,
		Example: `  excaly verify arch.excalidraw
  excaly verify - --json < proposed.excalidraw`,
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Emit the report as JSON instead of text")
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
		return runVerify(c, args[0], jsonOut)
	}
	return cmd
}

func runVerify(cmd *cobra.Command, source string, jsonOut bool) error {
	var (
		result precheck.Result
		err    error
	)
	if source == verifyStdinSource {
		var raw []byte
		raw, err = io.ReadAll(cmd.InOrStdin())
		if err != nil {
			return newInvocationError(fmt.Errorf("read stdin: %w", err))
		}
		result = precheck.Check(raw)
	} else {
		result, err = precheck.CheckFile(source)
		if err != nil {
			return newInvocationError(err)
		}
	}

	if jsonOut {
		err = json.NewEncoder(cmd.OutOrStdout()).Encode(result)
	} else {
		err = writeVerifyText(cmd.OutOrStdout(), result)
	}
	if err != nil {
		return newInvocationError(fmt.Errorf("write report: %w", err))
	}
	if result.HasErrors() {
		cmd.SilenceErrors = true
		return errVerifyFindings
	}
	return nil
}

func writeVerifyText(w io.Writer, result precheck.Result) error {
	for _, d := range result.Diagnostics {
		var ids string
		if len(d.ElementIDs) > 0 {
			quoted := make([]string, len(d.ElementIDs))
			for i, id := range d.ElementIDs {
				quoted[i] = fmt.Sprintf("%q", id)
			}
			ids = " [" + strings.Join(quoted, ", ") + "]"
		}
		if _, err := fmt.Fprintf(w, "%s %s%s: %s\n", d.Severity, d.Rule, ids, d.Message); err != nil {
			return err
		}
		if d.Hint == "" {
			continue
		}
		if _, err := fmt.Fprintf(w, "  hint: %s\n", d.Hint); err != nil {
			return err
		}
	}
	return nil
}
