package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/spf13/cobra"

	"github.com/dbrmbota/excaly/internal/precheck"
	"github.com/dbrmbota/excaly/internal/session"
)

const (
	verifyCleanScene     = `{"elements":[{"id":"n1","type":"rectangle","x":0,"y":0,"width":10,"height":10}]}`
	verifyDuplicateScene = `{"elements":[{"id":"n1"},{"id":"n1"}]}`
	verifyBadIndexScene  = `{"elements":[{"id":"n1","index":"1"}]}`
	verifyMalformedScene = `{"elements":`
	verifyUnorderedScene = `{"elements":[{"id":"a","index":"a1"},{"id":"b","index":"a0"}]}`
)

type verifyRun struct {
	stdout string
	stderr string
	err    error
}

func (r verifyRun) exitCode() int { return ExitCode(r.err) }

func failOnUseDeps(t *testing.T) openDeps {
	t.Helper()
	return openDeps{
		openBrowser: func(string, *slog.Logger) error {
			t.Fatal("verify must not open a browser")
			return nil
		},
		newRegistry: func() (*session.Registry, error) {
			t.Fatal("verify must not access the session registry")
			return nil, nil
		},
	}
}

func runVerifyCLI(t *testing.T, root *cobra.Command, stdin io.Reader, args ...string) verifyRun {
	t.Helper()
	var stdout, stderr bytes.Buffer
	root.SetIn(stdin)
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs(args)
	err := root.Execute()
	return verifyRun{stdout: stdout.String(), stderr: stderr.String(), err: err}
}

func freshVerifyRoot(t *testing.T) *cobra.Command {
	t.Helper()
	return newRootCmd(BuildInfo{}, failOnUseDeps(t))
}

func verifyFixture(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func failOnReadReader(t *testing.T) io.Reader {
	t.Helper()
	return readerFunc(func([]byte) (int, error) {
		t.Fatal("stdin must not be read")
		return 0, io.EOF
	})
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + "\n"
}

func TestVerifyCommandRegistered(t *testing.T) {
	root := NewRootCmd(BuildInfo{})
	cmd, _, err := root.Find([]string{"verify"})
	if err != nil || cmd.Name() != "verify" {
		t.Fatalf("Find(verify) = %v, %v", cmd, err)
	}
	if cmd.Flags().Lookup("json") == nil {
		t.Error("verify has no --json flag")
	}
	for _, name := range []string{"offline", "strict"} {
		if cmd.Flags().Lookup(name) != nil {
			t.Errorf("verify registers --%s, want none", name)
		}
	}
}

func TestVerifyCleanScene(t *testing.T) {
	path := verifyFixture(t, verifyCleanScene)
	tests := []struct {
		name   string
		args   []string
		stdin  string
		stdout string
	}{
		{"file text", []string{"verify", path}, "", ""},
		{"stdin text", []string{"verify", "-"}, verifyCleanScene, ""},
		{"file json", []string{"verify", path, "--json"}, "", "{\"diagnostics\":[]}\n"},
		{"stdin json", []string{"verify", "--json", "-"}, verifyCleanScene, "{\"diagnostics\":[]}\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := runVerifyCLI(t, freshVerifyRoot(t), strings.NewReader(tt.stdin), tt.args...)
			if got.exitCode() != 0 || got.err != nil {
				t.Errorf("err = %v, want nil", got.err)
			}
			if got.stdout != tt.stdout {
				t.Errorf("stdout = %q, want %q", got.stdout, tt.stdout)
			}
			if got.stderr != "" {
				t.Errorf("stderr = %q, want empty", got.stderr)
			}
		})
	}
}

func TestVerifyReportsFindingsLikePrecheck(t *testing.T) {
	scenes := map[string]string{
		"malformed":   verifyMalformedScene,
		"empty":       "",
		"duplicate":   verifyDuplicateScene,
		"bad index":   verifyBadIndexScene,
		"unordered":   verifyUnorderedScene,
		"not object":  "[]",
		"no elements": "{}",
	}
	for name, scene := range scenes {
		t.Run(name, func(t *testing.T) {
			want := precheck.Check([]byte(scene))
			if !want.HasErrors() {
				t.Fatalf("fixture has no precheck errors: %+v", want)
			}
			path := verifyFixture(t, scene)

			for _, source := range []string{"file", "stdin"} {
				args := []string{"verify", path, "--json"}
				stdin := ""
				if source == "stdin" {
					args = []string{"verify", "-", "--json"}
					stdin = scene
				}
				got := runVerifyCLI(t, freshVerifyRoot(t), strings.NewReader(stdin), args...)
				if got.exitCode() != 1 {
					t.Errorf("%s: exit = %d, want 1 (err %v)", source, got.exitCode(), got.err)
				}
				if got.stderr != "" {
					t.Errorf("%s: stderr = %q, want empty", source, got.stderr)
				}
				if wantJSON := jsonOf(t, want); got.stdout != wantJSON {
					t.Errorf("%s: stdout = %q, want %q", source, got.stdout, wantJSON)
				}
			}
		})
	}
}

func TestVerifyTextFormat(t *testing.T) {
	tests := []struct {
		name  string
		scene string
		want  string
	}{
		{
			name:  "duplicate id",
			scene: verifyDuplicateScene,
			want: "error duplicate-id [\"n1\"]: elements[1] reuses duplicate id \"n1\"\n" +
				"  hint: Assign a unique \"id\" to every element.\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := runVerifyCLI(t, freshVerifyRoot(t), strings.NewReader(tt.scene), "verify", "-")
			if got.exitCode() != 1 || got.stderr != "" {
				t.Errorf("exit = %d, stderr = %q, want 1 and empty", got.exitCode(), got.stderr)
			}
			if got.stdout != tt.want {
				t.Errorf("stdout = %q, want %q", got.stdout, tt.want)
			}
		})
	}
}

func TestVerifyTextMatchesPrecheckOrderAndIDs(t *testing.T) {
	want := precheck.Check([]byte(verifyUnorderedScene))
	got := runVerifyCLI(t, freshVerifyRoot(t), strings.NewReader(verifyUnorderedScene), "verify", "-")

	var lines []string
	for _, d := range want.Diagnostics {
		prefix := string(d.Severity) + " " + d.Rule
		if len(d.ElementIDs) == 2 {
			prefix += " [\"" + d.ElementIDs[0] + "\", \"" + d.ElementIDs[1] + "\"]"
		}
		lines = append(lines, prefix+": "+d.Message)
		if d.Hint != "" {
			lines = append(lines, "  hint: "+d.Hint)
		}
	}
	if wantText := strings.Join(lines, "\n") + "\n"; got.stdout != wantText {
		t.Errorf("stdout = %q, want %q", got.stdout, wantText)
	}
}

func TestVerifyTextOmitsEmptyIDsAndHint(t *testing.T) {
	var buf bytes.Buffer
	err := writeVerifyText(&buf, precheck.Result{Diagnostics: []precheck.Diagnostic{
		{Severity: precheck.SeverityWarning, Rule: "r", ElementIDs: []string{}, Message: "m"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := buf.String(), "warning r: m\n"; got != want {
		t.Errorf("text = %q, want %q", got, want)
	}
}

func TestVerifyInvocationFailures(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.excalidraw")
	tests := []struct {
		name  string
		stdin io.Reader
		args  []string
	}{
		{"no args", nil, []string{"verify"}},
		{"no args json", nil, []string{"verify", "--json"}},
		{"extra args", nil, []string{"verify", "a", "b"}},
		{"unknown flag", nil, []string{"verify", "--bogus", "-"}},
		{"offline flag", nil, []string{"verify", "--offline", "-"}},
		{"strict flag", nil, []string{"verify", "--strict", "-"}},
		{"unknown flag json", nil, []string{"verify", "--json", "--bogus", "-"}},
		{"missing file", nil, []string{"verify", missing}},
		{"missing file json", nil, []string{"verify", missing, "--json"}},
		{"directory", nil, []string{"verify", dir, "--json"}},
		{
			"stdin read error",
			io.MultiReader(strings.NewReader(verifyDuplicateScene[:10]), iotest.ErrReader(errors.New("pipe broke"))),
			[]string{"verify", "-", "--json"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdin := tt.stdin
			if stdin == nil {
				stdin = strings.NewReader("")
			}
			got := runVerifyCLI(t, freshVerifyRoot(t), stdin, tt.args...)
			if got.exitCode() != 2 {
				t.Errorf("exit = %d, want 2 (err %v)", got.exitCode(), got.err)
			}
			if got.stdout != "" {
				t.Errorf("stdout = %q, want empty", got.stdout)
			}
			if n := strings.Count(got.stderr, "Error:"); n != 1 || strings.Count(got.stderr, "\n") != 1 {
				t.Errorf("stderr = %q, want one plain error line", got.stderr)
			}
		})
	}
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing path was created or stat failed unexpectedly: %v", err)
	}
}

func TestVerifyHelpSucceeds(t *testing.T) {
	got := runVerifyCLI(t, freshVerifyRoot(t), strings.NewReader(""), "verify", "--help")
	if got.err != nil || got.exitCode() != 0 {
		t.Fatalf("help err = %v, want nil", got.err)
	}
	for _, want := range []string{"verify <file|->", "--json", "stdin", "Exit status", "excaly render"} {
		if !strings.Contains(got.stdout, want) {
			t.Errorf("help missing %q: %q", want, got.stdout)
		}
	}
	if got.stderr != "" {
		t.Errorf("stderr = %q, want empty", got.stderr)
	}
}

func TestVerifyOutputWriteFailure(t *testing.T) {
	for _, jsonFlag := range []bool{false, true} {
		for _, scene := range []string{verifyDuplicateScene, verifyCleanScene} {
			args := []string{"verify", "-"}
			if jsonFlag {
				args = append(args, "--json")
			}
			// Text mode writes nothing for a clean scene, so only invalid scenes fail there.
			if !jsonFlag && scene == verifyCleanScene {
				continue
			}
			root := freshVerifyRoot(t)
			var stderr bytes.Buffer
			root.SetIn(strings.NewReader(scene))
			root.SetOut(failingWriter{})
			root.SetErr(&stderr)
			root.SetArgs(args)

			err := root.Execute()

			if ExitCode(err) != 2 {
				t.Errorf("json=%v scene=%q: exit = %d, want 2 (err %v)", jsonFlag, scene, ExitCode(err), err)
			}
			if n := strings.Count(stderr.String(), "Error:"); n != 1 || !strings.Contains(stderr.String(), "disk full") {
				t.Errorf("json=%v: stderr = %q, want one write error", jsonFlag, stderr.String())
			}
		}
	}
}

func TestVerifyFindingsDoNotSuppressLaterErrors(t *testing.T) {
	root := freshVerifyRoot(t)

	first := runVerifyCLI(t, root, strings.NewReader(verifyDuplicateScene), "verify", "-")
	if first.exitCode() != 1 || first.stderr != "" {
		t.Fatalf("first: exit = %d, stderr = %q, want 1 and empty", first.exitCode(), first.stderr)
	}

	for _, args := range [][]string{{"verify"}, {"verify", "--bogus", "-"}} {
		got := runVerifyCLI(t, root, strings.NewReader(""), args...)
		if got.exitCode() != 2 || strings.Count(got.stderr, "Error:") != 1 {
			t.Errorf("args %v: exit = %d, stderr = %q, want 2 and one error", args, got.exitCode(), got.stderr)
		}
	}

	again := runVerifyCLI(t, root, strings.NewReader(verifyDuplicateScene), "verify", "-")
	if again.exitCode() != 1 || again.stderr != "" {
		t.Errorf("findings again: exit = %d, stderr = %q, want 1 and empty", again.exitCode(), again.stderr)
	}
}

func TestVerifyFileModeNeverReadsStdin(t *testing.T) {
	path := verifyFixture(t, verifyCleanScene)
	got := runVerifyCLI(t, freshVerifyRoot(t), failOnReadReader(t), "verify", path)
	if got.err != nil {
		t.Fatalf("err = %v", got.err)
	}
}

func TestVerifyDotSlashDashIsAFilename(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.WriteFile("-", []byte(verifyDuplicateScene), 0o600); err != nil {
		t.Fatal(err)
	}

	got := runVerifyCLI(t, freshVerifyRoot(t), failOnReadReader(t), "verify", "./-", "--json")

	if got.exitCode() != 1 || got.stderr != "" {
		t.Fatalf("exit = %d, stderr = %q, want 1 and empty", got.exitCode(), got.stderr)
	}
	if want := jsonOf(t, precheck.Check([]byte(verifyDuplicateScene))); got.stdout != want {
		t.Errorf("stdout = %q, want %q", got.stdout, want)
	}
}

func TestVerifyIsReadOnly(t *testing.T) {
	path := verifyFixture(t, verifyBadIndexScene)
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(path)

	runVerifyCLI(t, freshVerifyRoot(t), strings.NewReader(""), "verify", path)

	content, err := os.ReadFile(path) //nolint:gosec // G304: path is a test fixture
	if err != nil || string(content) != verifyBadIndexScene {
		t.Errorf("file content = %q, err = %v, want unchanged", content, err)
	}
	after, err := os.Stat(path)
	if err != nil || !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("file modtime changed: %v -> %v (err %v)", before.ModTime(), after.ModTime(), err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Errorf("dir entries = %v, err = %v, want only the fixture", entries, err)
	}
}
