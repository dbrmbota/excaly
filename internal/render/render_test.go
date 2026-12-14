package render_test

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dbrmbota/excaly/internal/atomicfile"
	"github.com/dbrmbota/excaly/internal/render"
)

const sceneJSON = `{
  "type": "excalidraw",
  "custom": {"keep": true},
  "elements": [{"id": "a", "type": "rectangle", "index": "a0", "unknown": 1}],
  "appState": {},
  "files": {}
}
`

type fakeExecutor struct {
	mu       sync.Mutex
	calls    []render.Input
	deadline []time.Time
	run      func(ctx context.Context, in render.Input) (render.Image, error)
}

func (f *fakeExecutor) Execute(ctx context.Context, in render.Input) (render.Image, error) {
	f.mu.Lock()
	f.calls = append(f.calls, in)
	deadline, _ := ctx.Deadline()
	f.deadline = append(f.deadline, deadline)
	f.mu.Unlock()
	return f.run(ctx, in)
}

func okImage(format render.Format) func(context.Context, render.Input) (render.Image, error) {
	return func(context.Context, render.Input) (render.Image, error) {
		return render.Image{Bytes: []byte("image-bytes"), Format: format, Width: 800, Height: 600.5}, nil
	}
}

type fixture struct {
	dir    string
	source string
	output string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	dir := t.TempDir()
	source := filepath.Join(dir, "scene.excalidraw")
	writeFile(t, source, sceneJSON, 0o644)
	return fixture{dir: dir, source: source, output: filepath.Join(dir, "out.png")}
}

func (f fixture) request() render.Request {
	return render.Request{
		Source:  f.source,
		Output:  f.output,
		Options: render.Options{Scale: 1},
		Timeout: 5 * time.Second,
	}
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatalf("WriteFile(%q): %v", path, err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("Chmod(%q): %v", path, err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path) //nolint:gosec // G304: test-controlled path
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", path, err)
	}
	return string(data)
}

func requireMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Lstat(%q) error = %v, want not exist", path, err)
	}
}

func requireNoTempFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), atomicfile.TempFilePrefix) {
			t.Fatalf("leftover temp file %q", e.Name())
		}
	}
}

func run(t *testing.T, svc render.Service, req render.Request) (render.Report, error) {
	t.Helper()
	return svc.Run(context.Background(), req)
}

func TestRunWritesImageAndReports(t *testing.T) {
	fx := newFixture(t)
	live := &fakeExecutor{run: okImage(render.FormatPNG)}

	report, err := run(t, render.Service{Live: live}, fx.request())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := render.Report{Path: fx.output, Format: render.FormatPNG, Width: 800, Height: 600.5}
	if report != want {
		t.Fatalf("report = %+v, want %+v", report, want)
	}
	if got := readFile(t, fx.output); got != "image-bytes" {
		t.Fatalf("output = %q", got)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(fx.output)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("mode = %o, want 600", info.Mode().Perm())
		}
	}
	requireNoTempFiles(t, fx.dir)
}

func TestRunPreservesSuppliedOutputSpelling(t *testing.T) {
	fx := newFixture(t)
	t.Chdir(fx.dir)
	req := fx.request()
	req.Output = filepath.Join(".", "out.png")

	report, err := run(t, render.Service{Live: &fakeExecutor{run: okImage(render.FormatPNG)}}, req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if report.Path != req.Output {
		t.Fatalf("Path = %q, want %q", report.Path, req.Output)
	}
}

func TestRunPreservesExistingOutputPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions")
	}
	fx := newFixture(t)
	writeFile(t, fx.output, "old", 0o640)

	if _, err := run(t, render.Service{Live: &fakeExecutor{run: okImage(render.FormatPNG)}}, fx.request()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	info, err := os.Stat(fx.output)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %o, want 640", info.Mode().Perm())
	}
}

func TestRunInfersFormatFromExtension(t *testing.T) {
	for _, tc := range []struct {
		name string
		want render.Format
	}{
		{"out.png", render.FormatPNG},
		{"OUT.PNG", render.FormatPNG},
		{"out.svg", render.FormatSVG},
		{"out.SvG", render.FormatSVG},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture(t)
			req := fx.request()
			req.Output = filepath.Join(fx.dir, tc.name)
			live := &fakeExecutor{run: okImage(tc.want)}

			report, err := run(t, render.Service{Live: live}, req)
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if report.Format != tc.want || live.calls[0].Payload.Options.Format != tc.want {
				t.Fatalf("format = %q / %q, want %q", report.Format, live.calls[0].Payload.Options.Format, tc.want)
			}
		})
	}
}

func TestRunRejectsUnsupportedOutputExtension(t *testing.T) {
	for _, name := range []string{"out", "out.jpg", "out.png.bak"} {
		t.Run(name, func(t *testing.T) {
			fx := newFixture(t)
			req := fx.request()
			req.Output = filepath.Join(fx.dir, name)
			live := &fakeExecutor{run: okImage(render.FormatPNG)}
			if _, err := run(t, render.Service{Live: live}, req); err == nil {
				t.Fatal("Run succeeded")
			}
			if len(live.calls) != 0 {
				t.Fatal("executor called")
			}
		})
	}
}

func TestRunPassesCanonicalFileAndPinnedPayload(t *testing.T) {
	fx := newFixture(t)
	link := filepath.Join(fx.dir, "link.excalidraw")
	if err := os.Symlink(fx.source, link); err != nil {
		t.Skipf("symlink: %v", err)
	}
	canonical, err := filepath.EvalSymlinks(fx.source)
	if err != nil {
		t.Fatal(err)
	}
	req := fx.request()
	req.Source = link
	req.Options = render.Options{Scale: 2, Background: render.BackgroundTransparent, ElementIDs: []string{"a", "b"}}
	live := &fakeExecutor{run: func(context.Context, render.Input) (render.Image, error) {
		writeFile(t, fx.source, `{"elements":[]}`, 0o644)
		return render.Image{Bytes: []byte("x"), Format: render.FormatPNG}, nil
	}}

	if _, err := run(t, render.Service{Live: live}, req); err != nil {
		t.Fatalf("Run: %v", err)
	}
	in := live.calls[0]
	if in.File != canonical {
		t.Fatalf("File = %q, want %q", in.File, canonical)
	}
	if string(in.Payload.Scene) != sceneJSON {
		t.Fatalf("Scene = %q, want original bytes with index and unknown fields", in.Payload.Scene)
	}
	wantOpts := render.Options{Format: render.FormatPNG, Scale: 2, Background: render.BackgroundTransparent, ElementIDs: []string{"a", "b"}}
	got := in.Payload.Options
	if got.Format != wantOpts.Format || got.Scale != 2 || got.Background != wantOpts.Background || strings.Join(got.ElementIDs, ",") != "a,b" {
		t.Fatalf("options = %+v, want %+v", got, wantOpts)
	}
}

func TestRunDefaultsBackgroundToScene(t *testing.T) {
	fx := newFixture(t)
	live := &fakeExecutor{run: okImage(render.FormatPNG)}
	if _, err := run(t, render.Service{Live: live}, fx.request()); err != nil {
		t.Fatal(err)
	}
	if got := live.calls[0].Payload.Options.Background; got != render.BackgroundScene {
		t.Fatalf("Background = %q", got)
	}
}

func TestRunRejectsMalformedScenes(t *testing.T) {
	cases := map[string]string{
		"empty":            "",
		"not json":         "nope",
		"array":            "[]",
		"null":             "null",
		"string":           `"x"`,
		"missing elements": `{"type":"excalidraw"}`,
		"null elements":    `{"elements":null}`,
		"object elements":  `{"elements":{}}`,
		"trailing value":   `{"elements":[]} {}`,
		"trailing garbage": `{"elements":[]} x`,
		"truncated":        `{"elements":[`,
		"elements as text": `{"elements":"[]"}`,
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			fx := newFixture(t)
			writeFile(t, fx.source, content, 0o644)
			live := &fakeExecutor{run: okImage(render.FormatPNG)}
			if _, err := run(t, render.Service{Live: live}, fx.request()); err == nil {
				t.Fatal("Run succeeded")
			}
			if len(live.calls) != 0 {
				t.Fatal("executor called")
			}
			requireMissing(t, fx.output)
		})
	}
}

func TestRunAcceptsEmptyElementsAndWhitespace(t *testing.T) {
	fx := newFixture(t)
	writeFile(t, fx.source, "\n  {\"elements\" : [ ]}\n", 0o644)
	if _, err := run(t, render.Service{Live: &fakeExecutor{run: okImage(render.FormatPNG)}}, fx.request()); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

func TestRunRejectsBadSources(t *testing.T) {
	fx := newFixture(t)
	for name, source := range map[string]string{
		"missing":   filepath.Join(fx.dir, "missing.excalidraw"),
		"directory": fx.dir,
		"empty":     "",
	} {
		t.Run(name, func(t *testing.T) {
			req := fx.request()
			req.Source = source
			live := &fakeExecutor{run: okImage(render.FormatPNG)}
			if _, err := run(t, render.Service{Live: live}, req); err == nil {
				t.Fatal("Run succeeded")
			}
			if len(live.calls) != 0 {
				t.Fatal("executor called")
			}
		})
	}
	requireMissing(t, filepath.Join(fx.dir, "missing.excalidraw"))
}

func TestRunRejectsInvalidRequests(t *testing.T) {
	nan, inf := math.NaN(), math.Inf(1)
	cases := map[string]func(*render.Request){
		"timeout zero":       func(r *render.Request) { r.Timeout = 0 },
		"timeout negative":   func(r *render.Request) { r.Timeout = -time.Second },
		"timeout below min":  func(r *render.Request) { r.Timeout = time.Microsecond },
		"timeout above max":  func(r *render.Request) { r.Timeout = render.MaxTimeout + time.Nanosecond },
		"scale zero":         func(r *render.Request) { r.Options.Scale = 0 },
		"scale negative":     func(r *render.Request) { r.Options.Scale = -1 },
		"scale nan":          func(r *render.Request) { r.Options.Scale = nan },
		"scale inf":          func(r *render.Request) { r.Options.Scale = inf },
		"blank frame":        func(r *render.Request) { r.Options.Frame = "  " },
		"frame and elements": func(r *render.Request) { r.Options.Frame = "f"; r.Options.ElementIDs = []string{"a"} },
		"empty element ID":   func(r *render.Request) { r.Options.ElementIDs = []string{"a", ""} },
		"bad background":     func(r *render.Request) { r.Options.Background = "dark" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			fx := newFixture(t)
			req := fx.request()
			mutate(&req)
			live := &fakeExecutor{run: okImage(render.FormatPNG)}
			if _, err := run(t, render.Service{Live: live}, req); err == nil {
				t.Fatal("Run succeeded")
			}
			if len(live.calls) != 0 {
				t.Fatal("executor called")
			}
		})
	}
}

func TestRunAcceptsTimeoutBounds(t *testing.T) {
	for _, timeout := range []time.Duration{render.MinTimeout, render.MaxTimeout} {
		fx := newFixture(t)
		req := fx.request()
		req.Timeout = timeout
		live := &fakeExecutor{run: okImage(render.FormatPNG)}
		if _, err := run(t, render.Service{Live: live}, req); err != nil {
			t.Fatalf("timeout %s: %v", timeout, err)
		}
	}
}

func TestRunRequiresLiveExecutor(t *testing.T) {
	fx := newFixture(t)
	if _, err := run(t, render.Service{}, fx.request()); err == nil {
		t.Fatal("Run succeeded without executor")
	}
}

func TestRunRejectsDestinationProblems(t *testing.T) {
	cases := map[string]func(t *testing.T, fx fixture) (output string){
		"missing parent": func(t *testing.T, fx fixture) string {
			return filepath.Join(fx.dir, "nope", "out.png")
		},
		"parent is file": func(t *testing.T, fx fixture) string {
			return filepath.Join(fx.source, "out.png")
		},
		"directory": func(t *testing.T, fx fixture) string {
			out := filepath.Join(fx.dir, "dir.png")
			if err := os.Mkdir(out, 0o750); err != nil {
				t.Fatal(err)
			}
			return out
		},
		"symlink": func(t *testing.T, fx fixture) string {
			victim := filepath.Join(fx.dir, "victim.png")
			writeFile(t, victim, "victim", 0o644)
			out := filepath.Join(fx.dir, "link.png")
			if err := os.Symlink(victim, out); err != nil {
				t.Skipf("symlink: %v", err)
			}
			return out
		},
		"dangling symlink": func(t *testing.T, fx fixture) string {
			out := filepath.Join(fx.dir, "dangling.png")
			if err := os.Symlink(filepath.Join(fx.dir, "gone.png"), out); err != nil {
				t.Skipf("symlink: %v", err)
			}
			return out
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			fx := newFixture(t)
			req := fx.request()
			req.Output = setup(t, fx)
			live := &fakeExecutor{run: okImage(render.FormatPNG)}
			if _, err := run(t, render.Service{Live: live}, req); err == nil {
				t.Fatal("Run succeeded")
			}
			if len(live.calls) != 0 {
				t.Fatal("executor called")
			}
			requireNoTempFiles(t, fx.dir)
		})
	}
}

func TestRunNeverWritesThroughSymlinkDestination(t *testing.T) {
	fx := newFixture(t)
	victim := filepath.Join(fx.dir, "victim.png")
	writeFile(t, victim, "victim", 0o644)
	gone := filepath.Join(fx.dir, "gone.png")
	for name, target := range map[string]string{"existing": victim, "dangling": gone} {
		link := filepath.Join(fx.dir, name+".png")
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("symlink: %v", err)
		}
		req := fx.request()
		req.Output = link
		if _, err := run(t, render.Service{Live: &fakeExecutor{run: okImage(render.FormatPNG)}}, req); err == nil {
			t.Fatalf("%s: Run succeeded", name)
		}
	}
	if got := readFile(t, victim); got != "victim" {
		t.Fatalf("symlink target modified: %q", got)
	}
	requireMissing(t, gone)
}

func TestRunRejectsSourceAliases(t *testing.T) {
	cases := map[string]func(t *testing.T, fx fixture, source string) string{
		"same path": func(_ *testing.T, _ fixture, source string) string { return source },
		"dotdot spelling": func(_ *testing.T, fx fixture, source string) string {
			return filepath.Join(fx.dir, "..", filepath.Base(fx.dir), filepath.Base(source))
		},
		"hard link": func(t *testing.T, fx fixture, source string) string {
			out := filepath.Join(fx.dir, "hard.png")
			if err := os.Link(source, out); err != nil {
				t.Skipf("link: %v", err)
			}
			return out
		},
	}
	for name, alias := range cases {
		t.Run(name, func(t *testing.T) {
			fx := newFixture(t)
			source := filepath.Join(fx.dir, "scene.png")
			writeFile(t, source, sceneJSON, 0o644)
			req := fx.request()
			req.Source = source
			req.Output = alias(t, fx, source)
			live := &fakeExecutor{run: okImage(render.FormatPNG)}
			if _, err := run(t, render.Service{Live: live}, req); err == nil {
				t.Fatal("Run succeeded")
			}
			if len(live.calls) != 0 {
				t.Fatal("executor called")
			}
			if got := readFile(t, source); got != sceneJSON {
				t.Fatalf("source modified: %q", got)
			}
		})
	}
}

func TestRunRechecksDestinationAtCommit(t *testing.T) {
	fx := newFixture(t)
	victim := filepath.Join(fx.dir, "victim.png")
	writeFile(t, victim, "victim", 0o644)
	live := &fakeExecutor{run: func(context.Context, render.Input) (render.Image, error) {
		if err := os.Symlink(victim, fx.output); err != nil {
			t.Skipf("symlink: %v", err)
		}
		return render.Image{Bytes: []byte("x"), Format: render.FormatPNG}, nil
	}}

	if _, err := run(t, render.Service{Live: live}, fx.request()); err == nil {
		t.Fatal("Run succeeded")
	}
	if got := readFile(t, victim); got != "victim" {
		t.Fatalf("symlink target modified: %q", got)
	}
	requireNoTempFiles(t, fx.dir)
}

func TestRunKeepsPriorOutputOnFailure(t *testing.T) {
	cases := map[string]func(ctx context.Context, in render.Input) (render.Image, error){
		"executor error": func(context.Context, render.Input) (render.Image, error) {
			return render.Image{}, errors.New("export failed")
		},
		"empty image": func(context.Context, render.Input) (render.Image, error) {
			return render.Image{Format: render.FormatPNG}, nil
		},
		"format mismatch": func(context.Context, render.Input) (render.Image, error) {
			return render.Image{Bytes: []byte("svg"), Format: render.FormatSVG}, nil
		},
	}
	for name, fn := range cases {
		t.Run(name, func(t *testing.T) {
			fx := newFixture(t)
			writeFile(t, fx.output, "prior", 0o600)
			if _, err := run(t, render.Service{Live: &fakeExecutor{run: fn}}, fx.request()); err == nil {
				t.Fatal("Run succeeded")
			}
			if got := readFile(t, fx.output); got != "prior" {
				t.Fatalf("output = %q, want prior", got)
			}
			requireNoTempFiles(t, fx.dir)
		})
	}
}

func TestRunParentCancellationWins(t *testing.T) {
	fx := newFixture(t)
	writeFile(t, fx.output, "prior", 0o600)
	ctx, cancel := context.WithCancel(context.Background())
	live := &fakeExecutor{run: func(ctx context.Context, _ render.Input) (render.Image, error) {
		cancel()
		<-ctx.Done()
		return render.Image{Bytes: []byte("late"), Format: render.FormatPNG}, nil
	}}

	_, err := render.Service{Live: live}.Run(ctx, fx.request())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if got := readFile(t, fx.output); got != "prior" {
		t.Fatalf("output = %q, want prior", got)
	}
}

func TestRunTimeoutReportsAndKeepsOutput(t *testing.T) {
	fx := newFixture(t)
	writeFile(t, fx.output, "prior", 0o600)
	req := fx.request()
	req.Timeout = 20 * time.Millisecond
	live := &fakeExecutor{run: func(ctx context.Context, _ render.Input) (render.Image, error) {
		<-ctx.Done()
		return render.Image{}, errors.New("some other failure")
	}}

	_, err := run(t, render.Service{Live: live}, req)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "timed out after 20ms") {
		t.Fatalf("error = %v, want deadline exceeded timeout message", err)
	}
	if got := readFile(t, fx.output); got != "prior" {
		t.Fatalf("output = %q, want prior", got)
	}
}

func TestRunDeadlineBoundsExecutor(t *testing.T) {
	fx := newFixture(t)
	req := fx.request()
	req.Timeout = time.Minute
	live := &fakeExecutor{run: okImage(render.FormatPNG)}
	before := time.Now()

	if _, err := run(t, render.Service{Live: live}, req); err != nil {
		t.Fatal(err)
	}
	deadline := live.deadline[0]
	if deadline.IsZero() || deadline.After(before.Add(time.Minute+time.Second)) || deadline.Before(before.Add(59*time.Second)) {
		t.Fatalf("deadline %v not within one minute of %v", deadline, before)
	}
}

func TestRunFallsBackOnlyOnNoTab(t *testing.T) {
	fx := newFixture(t)
	live := &fakeExecutor{run: func(context.Context, render.Input) (render.Image, error) {
		return render.Image{}, errors.Join(errors.New("detail"), render.ErrNoTab)
	}}
	fallback := &fakeExecutor{run: okImage(render.FormatPNG)}

	if _, err := run(t, render.Service{Live: live, Fallback: fallback}, fx.request()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(live.calls) != 1 || len(fallback.calls) != 1 {
		t.Fatalf("calls live=%d fallback=%d", len(live.calls), len(fallback.calls))
	}
	if string(fallback.calls[0].Payload.Scene) != string(live.calls[0].Payload.Scene) || fallback.calls[0].File != live.calls[0].File {
		t.Fatal("fallback input differs from live input")
	}
	if !live.deadline[0].Equal(fallback.deadline[0]) {
		t.Fatalf("deadlines differ: %v vs %v", live.deadline[0], fallback.deadline[0])
	}
}

func TestRunDoesNotFallBackOnOtherErrors(t *testing.T) {
	fx := newFixture(t)
	live := &fakeExecutor{run: func(context.Context, render.Input) (render.Image, error) {
		return render.Image{}, errors.New("export failed")
	}}
	fallback := &fakeExecutor{run: okImage(render.FormatPNG)}

	if _, err := run(t, render.Service{Live: live, Fallback: fallback}, fx.request()); err == nil {
		t.Fatal("Run succeeded")
	}
	if len(fallback.calls) != 0 {
		t.Fatal("fallback invoked")
	}
	requireMissing(t, fx.output)
}

func TestRunDoesNotFallBackAfterCancellation(t *testing.T) {
	fx := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	live := &fakeExecutor{run: func(context.Context, render.Input) (render.Image, error) {
		cancel()
		return render.Image{}, render.ErrNoTab
	}}
	fallback := &fakeExecutor{run: okImage(render.FormatPNG)}

	_, err := render.Service{Live: live, Fallback: fallback}.Run(ctx, fx.request())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if len(fallback.calls) != 0 {
		t.Fatal("fallback invoked")
	}
}

func TestRunNoTabWithoutFallbackAdvisesOpen(t *testing.T) {
	fx := newFixture(t)
	live := &fakeExecutor{run: func(context.Context, render.Input) (render.Image, error) {
		return render.Image{}, render.ErrNoTab
	}}

	_, err := run(t, render.Service{Live: live}, fx.request())
	if !errors.Is(err, render.ErrNoTab) {
		t.Fatalf("error = %v, want ErrNoTab", err)
	}
	if want := "excaly open " + fx.source; !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q, want %q", err, want)
	}
	requireMissing(t, fx.output)
}

func TestRunNoTabFromFallbackIsStillNoTab(t *testing.T) {
	fx := newFixture(t)
	noTab := &fakeExecutor{run: func(context.Context, render.Input) (render.Image, error) {
		return render.Image{}, render.ErrNoTab
	}}
	_, err := run(t, render.Service{Live: noTab, Fallback: noTab}, fx.request())
	if !errors.Is(err, render.ErrNoTab) {
		t.Fatalf("error = %v, want ErrNoTab", err)
	}
}
