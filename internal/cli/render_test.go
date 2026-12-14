package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dbrmbota/excaly/internal/server"
	"github.com/dbrmbota/excaly/internal/session"
)

const (
	renderSceneA = `{"type":"excalidraw","version":2,"elements":[{"id":"a","type":"rectangle","index":"a0","x":0,"y":0,"width":10,"height":10}],"appState":{},"files":{}}`
	renderSceneB = `{"type":"excalidraw","version":2,"elements":[{"id":"b","type":"rectangle","index":"a0","x":5,"y":5,"width":10,"height":10,"unknownField":{"keep":true}}],"appState":{},"files":{}}`
	renderSceneC = `{"type":"excalidraw","version":2,"elements":[{"id":"c","type":"rectangle","index":"a0","x":9,"y":9,"width":10,"height":10}],"appState":{},"files":{}}`
)

type simTab struct {
	srv    *server.Server
	client *http.Client
	reader *bufio.Reader
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func connectSimTab(t *testing.T, srv *server.Server) *simTab {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Timeout: openTestTimeout}
	boot, err := client.Get(srv.AuthURL())
	if err != nil {
		t.Fatalf("auth bootstrap: %v", err)
	}
	_ = boot.Body.Close()

	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL()+"api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := (&http.Client{Jar: jar}).Do(req)
	if err != nil {
		t.Fatalf("GET /api/events: %v", err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	reader := bufio.NewReader(resp.Body)
	if line, err := reader.ReadString('\n'); err != nil || !strings.HasPrefix(line, ": connected") {
		t.Fatalf("SSE handshake %q, %v", line, err)
	}
	return &simTab{srv: srv, client: client, reader: reader, cancel: cancel}
}

func (tab *simTab) serve(t *testing.T, handle func(tab *simTab, requestID string)) {
	t.Helper()
	tab.wg.Add(1)
	// Handlers outlive the render call that triggered them; join them before the test ends.
	t.Cleanup(func() {
		tab.cancel()
		tab.wg.Wait()
	})
	go func() {
		defer tab.wg.Done()
		var event string
		for {
			line, err := tab.reader.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\n")
			switch {
			case strings.HasPrefix(line, "event: "):
				event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: ") && event == "render":
				var body struct {
					RequestID string `json:"requestId"`
				}
				if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &body) == nil {
					tab.wg.Add(1)
					go func() {
						defer tab.wg.Done()
						handle(tab, body.RequestID)
					}()
				}
			case line == "":
				event = ""
			}
		}
	}()
}

func (tab *simTab) input(t *testing.T, id string) []byte {
	t.Helper()
	resp, err := tab.client.Get(tab.srv.URL() + "api/render/" + id + "/input")
	if err != nil {
		t.Errorf("GET input: %v", err)
		return nil
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET input status = %d", resp.StatusCode)
	}
	return body
}

func (tab *simTab) post(t *testing.T, id, contentType, width, height string, body []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, tab.srv.URL()+"api/render/"+id+"/result", bytes.NewReader(body))
	if err != nil {
		t.Errorf("new request: %v", err)
		return
	}
	req.Header.Set("Origin", "http://"+tab.srv.Addr())
	req.Header.Set("Content-Type", contentType)
	if width != "" {
		req.Header.Set("X-Excaly-Width", width)
		req.Header.Set("X-Excaly-Height", height)
	}
	resp, err := tab.client.Do(req)
	if err != nil {
		t.Errorf("POST result: %v", err)
		return
	}
	_ = resp.Body.Close()
}

func (tab *simTab) postPNG(t *testing.T, id string, body []byte) {
	t.Helper()
	tab.post(t, id, "image/png", "800", "600", body)
}

func (tab *simTab) postFailure(t *testing.T, id, message string) {
	t.Helper()
	payload, _ := json.Marshal(map[string]string{"error": message})
	tab.post(t, id, "application/json", "", "", payload)
}

type renderEnv struct {
	scene string
	srv   *server.Server
	tab   *simTab
	deps  openDeps
	dir   string
}

func newRenderEnv(t *testing.T, content string) *renderEnv {
	t.Helper()
	isolateCacheDir(t)
	scene := writeInspectScene(t, content)
	srv, _ := startRealServerForInspect(t, scene)
	return &renderEnv{
		scene: scene,
		srv:   srv,
		tab:   connectSimTab(t, srv),
		deps:  openTestDeps(&fakeBrowser{}),
		dir:   filepath.Dir(scene),
	}
}

func (e *renderEnv) out(name string) string { return filepath.Join(e.dir, name) }

func (e *renderEnv) run(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	return executeCLISync(t, e.deps, append([]string{"render", e.scene}, args...)...)
}

func executeCLIWithContext(t *testing.T, ctx context.Context, deps openDeps, args ...string) (string, string, error) {
	t.Helper()
	root := newRootCmd(BuildInfo{}, deps)
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs(args)
	err := root.ExecuteContext(ctx)
	return stdout.String(), stderr.String(), err
}

func readOutput(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path) //nolint:gosec // G304: test-owned path
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", path, err)
	}
	return string(data)
}

func requireAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Lstat(%q) = %v, want not exist", path, err)
	}
}

func requireRenderFailure(t *testing.T, stdout, stderr string, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("render succeeded")
	}
	if code := ExitCode(err); code != 1 {
		t.Fatalf("ExitCode = %d, want 1 (err %v)", code, err)
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want empty", stdout)
	}
	if strings.Count(stderr, "Error:") != 1 || strings.Count(strings.TrimSpace(stderr), "\n") != 0 {
		t.Errorf("stderr = %q, want one error line", stderr)
	}
}

func TestRenderCommandRegistered(t *testing.T) {
	for _, sub := range NewRootCmd(BuildInfo{}).Commands() {
		if sub.Name() == "render" {
			return
		}
	}
	t.Fatal("root has no render subcommand")
}

func TestRenderPNGTextAndJSONOutput(t *testing.T) {
	env := newRenderEnv(t, renderSceneB)
	env.tab.serve(t, func(tab *simTab, id string) {
		tab.input(t, id)
		tab.postPNG(t, id, []byte("png-bytes"))
	})

	stdout, stderr, err := env.run(t, "-o", env.out("arch.png"))
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if want := env.out("arch.png") + " (800 × 600)\n"; stdout != want || stderr != "" {
		t.Errorf("stdout = %q (want %q), stderr = %q", stdout, want, stderr)
	}
	if got := readOutput(t, env.out("arch.png")); got != "png-bytes" {
		t.Errorf("image = %q", got)
	}

	stdout, _, err = env.run(t, "-o", env.out("arch.png"), "--json")
	if err != nil {
		t.Fatalf("render --json: %v", err)
	}
	want := `{"path":"` + env.out("arch.png") + `","format":"png","width":800,"height":600}` + "\n"
	if stdout != want {
		t.Errorf("json stdout = %q, want %q", stdout, want)
	}
}

func TestRenderSVGFractionalDimensionsAndSuppliedPathSpelling(t *testing.T) {
	env := newRenderEnv(t, renderSceneB)
	env.tab.serve(t, func(tab *simTab, id string) {
		tab.post(t, id, "image/svg+xml", "123.5", "67.25", []byte("<svg/>"))
	})
	t.Chdir(env.dir)

	stdout, _, err := env.run(t, "-o", "./sub/../OUT.SVG", "--json")
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	want := `{"path":"./sub/../OUT.SVG","format":"svg","width":123.5,"height":67.25}` + "\n"
	if stdout != want {
		t.Errorf("stdout = %q, want %q", stdout, want)
	}
	text, _, err := env.run(t, "-o", "out.svg")
	if err != nil || text != "out.svg (123.5 × 67.25)\n" {
		t.Errorf("text = %q, err %v", text, err)
	}
}

func TestRenderSendsOptionsAndPreservedSceneToTab(t *testing.T) {
	env := newRenderEnv(t, renderSceneB)
	inputs := make(chan []byte, 1)
	env.tab.serve(t, func(tab *simTab, id string) {
		inputs <- tab.input(t, id)
		tab.postPNG(t, id, []byte("x"))
	})

	_, _, err := env.run(t, "-o", env.out("o.png"), "--elements", " a, b ,a", "--elements", "c", "--scale", "2.5", "--background", "transparent")
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	var got struct {
		Scene   json.RawMessage `json:"scene"`
		Options map[string]any  `json:"options"`
	}
	if err := json.Unmarshal(<-inputs, &got); err != nil {
		t.Fatal(err)
	}
	wantOpts := map[string]any{
		"format": "png", "scale": 2.5, "background": "transparent",
		"elementIds": []any{"a", "b", "c"},
	}
	if !reflect.DeepEqual(got.Options, wantOpts) {
		t.Errorf("options = %v, want %v", got.Options, wantOpts)
	}
	var sent, disk any
	if err := json.Unmarshal(got.Scene, &sent); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(renderSceneB), &disk); err != nil || !reflect.DeepEqual(sent, disk) {
		t.Errorf("scene = %s, want disk scene with indices and unknown fields", got.Scene)
	}
}

func TestRenderFrameOptionReachesTab(t *testing.T) {
	env := newRenderEnv(t, renderSceneB)
	inputs := make(chan []byte, 1)
	env.tab.serve(t, func(tab *simTab, id string) {
		inputs <- tab.input(t, id)
		tab.postPNG(t, id, []byte("x"))
	})
	if _, _, err := env.run(t, "-o", env.out("f.png"), "--frame", "Auth"); err != nil {
		t.Fatalf("render: %v", err)
	}
	var got struct {
		Options map[string]any `json:"options"`
	}
	if err := json.Unmarshal(<-inputs, &got); err != nil {
		t.Fatal(err)
	}
	if got.Options["frame"] != "Auth" || got.Options["elementIds"] != nil {
		t.Errorf("options = %v", got.Options)
	}
}

func TestRenderCapturesDiskOnceNotTabOrLaterDisk(t *testing.T) {
	isolateCacheDir(t)
	scene := writeInspectScene(t, renderSceneA)
	srv, _ := startRealServerForInspect(t, scene)
	tab := connectSimTab(t, srv)
	if err := os.WriteFile(scene, []byte(renderSceneB), 0o600); err != nil {
		t.Fatal(err)
	}
	inputs := make(chan []byte, 1)
	tab.serve(t, func(tab *simTab, id string) {
		if err := os.WriteFile(scene, []byte(renderSceneC), 0o600); err != nil {
			t.Errorf("rewrite scene: %v", err)
		}
		inputs <- tab.input(t, id)
		tab.postPNG(t, id, []byte("x"))
	})
	output := filepath.Join(filepath.Dir(scene), "o.png")

	if _, _, err := executeCLISync(t, openTestDeps(&fakeBrowser{}), "render", scene, "-o", output); err != nil {
		t.Fatalf("render: %v", err)
	}
	var got struct {
		Scene struct {
			Elements []struct {
				ID string `json:"id"`
			} `json:"elements"`
		} `json:"scene"`
	}
	if err := json.Unmarshal(<-inputs, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Scene.Elements) != 1 || got.Scene.Elements[0].ID != "b" {
		t.Errorf("input scene elements = %+v, want disk B", got.Scene.Elements)
	}
	if disk := readOutput(t, scene); disk != renderSceneC {
		t.Errorf("source file = %q, want untouched C", disk)
	}
}

func TestRenderInvocationFailuresExitOne(t *testing.T) {
	env := newRenderEnv(t, renderSceneB)
	out := env.out("o.png")
	cases := map[string][]string{
		"missing output":      {},
		"unsupported ext":     {"-o", env.out("o.jpg")},
		"no extension":        {"-o", env.out("o")},
		"frame and elements":  {"-o", out, "--frame", "f", "--elements", "a"},
		"blank frame":         {"-o", out, "--frame", "  "},
		"empty frame":         {"-o", out, "--frame", ""},
		"empty element token": {"-o", out, "--elements", "a,,b"},
		"empty elements":      {"-o", out, "--elements", ""},
		"scale zero":          {"-o", out, "--scale", "0"},
		"scale negative":      {"-o", out, "--scale", "-1"},
		"scale nan":           {"-o", out, "--scale", "NaN"},
		"scale inf":           {"-o", out, "--scale", "Inf"},
		"scale text":          {"-o", out, "--scale", "big"},
		"bad background":      {"-o", out, "--background", "dark"},
		"timeout zero":        {"-o", out, "--timeout", "0s"},
		"timeout too small":   {"-o", out, "--timeout", "1us"},
		"timeout too large":   {"-o", out, "--timeout", "6m"},
		"timeout text":        {"-o", out, "--timeout", "soon"},
		"unknown flag":        {"-o", out, "--bogus"},
		"missing parent":      {"-o", env.out("nope/o.png")},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			stdout, stderr, err := env.run(t, append(args, "--json")...)
			requireRenderFailure(t, stdout, stderr, err)
		})
	}
	requireAbsent(t, out)

	for _, args := range [][]string{{"render"}, {"render", "a.excalidraw", "b.excalidraw", "-o", out}} {
		stdout, stderr, err := executeCLISync(t, env.deps, args...)
		requireRenderFailure(t, stdout, stderr, err)
	}
	stdout, stderr, err := executeCLISync(t, env.deps, "render", filepath.Join(env.dir, "missing.excalidraw"), "-o", out)
	requireRenderFailure(t, stdout, stderr, err)
	stdout, stderr, err = executeCLISync(t, env.deps, "render", "-", "-o", out)
	requireRenderFailure(t, stdout, stderr, err)
	requireAbsent(t, filepath.Join(env.dir, "missing.excalidraw"))
}

func TestRenderRejectsMalformedSceneBeforeAnyRequest(t *testing.T) {
	env := newRenderEnv(t, renderSceneB)
	rendered := make(chan struct{}, 1)
	env.tab.serve(t, func(*simTab, string) { rendered <- struct{}{} })
	if err := os.WriteFile(env.scene, []byte(`{"elements":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := env.run(t, "-o", env.out("o.png"))
	requireRenderFailure(t, stdout, stderr, err)
	select {
	case <-rendered:
		t.Fatal("tab was asked to render an invalid scene")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestRenderNoTabCasesAdviseOpenAndKeepPriorOutput(t *testing.T) {
	isolateCacheDir(t)
	scene := writeInspectScene(t, renderSceneB)
	output := filepath.Join(filepath.Dir(scene), "o.png")
	if err := os.WriteFile(output, []byte("prior"), 0o600); err != nil {
		t.Fatal(err)
	}
	deps := openTestDeps(&fakeBrowser{})
	check := func(label string) {
		t.Helper()
		stdout, stderr, err := executeCLISync(t, deps, "render", scene, "-o", output)
		requireRenderFailure(t, stdout, stderr, err)
		if want := "excaly open " + scene; !strings.Contains(stderr, want) {
			t.Errorf("%s: stderr = %q, want %q", label, stderr, want)
		}
		if got := readOutput(t, output); got != "prior" {
			t.Errorf("%s: output = %q, want prior", label, got)
		}
	}

	check("no session")

	reg, canonical, _ := descriptorPathForScene(t, scene)
	dead := deadAddrCLI(t)
	writeDescriptorCLI(t, reg, canonical, session.Descriptor{
		Version: 1, PID: os.Getpid(), FilePath: canonical,
		Addr: dead, URL: "http://" + dead + "/", Token: "dead", StartedAt: time.Now().UTC(),
	})
	check("stale session")

	startRealServerForInspect(t, scene)
	check("zero tabs")
}

func TestRenderBusyReportsOverlapAndFirstStillCompletes(t *testing.T) {
	env := newRenderEnv(t, renderSceneB)
	held := make(chan string, 1)
	release := make(chan struct{})
	env.tab.serve(t, func(tab *simTab, id string) {
		held <- id
		<-release
		tab.postPNG(t, id, []byte("first"))
	})

	first := make(chan error, 1)
	go func() {
		_, _, err := env.run(t, "-o", env.out("first.png"))
		first <- err
	}()
	<-held

	stdout, stderr, err := env.run(t, "-o", env.out("second.png"))
	requireRenderFailure(t, stdout, stderr, err)
	if !strings.Contains(stderr, "already in progress") {
		t.Errorf("stderr = %q, want busy advice", stderr)
	}
	requireAbsent(t, env.out("second.png"))

	close(release)
	if err := <-first; err != nil {
		t.Fatalf("first render: %v", err)
	}
	if got := readOutput(t, env.out("first.png")); got != "first" {
		t.Errorf("first image = %q", got)
	}
}

func TestRenderBrowserFailureKeepsPriorOutput(t *testing.T) {
	env := newRenderEnv(t, renderSceneB)
	env.tab.serve(t, func(tab *simTab, id string) { tab.postFailure(t, id, "frame \"Auth\" not found") })
	if err := os.WriteFile(env.out("o.png"), []byte("prior"), 0o600); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := env.run(t, "-o", env.out("o.png"), "--frame", "Auth", "--json")
	requireRenderFailure(t, stdout, stderr, err)
	if !strings.Contains(stderr, `browser export failed: frame "Auth" not found`) {
		t.Errorf("stderr = %q", stderr)
	}
	if got := readOutput(t, env.out("o.png")); got != "prior" {
		t.Errorf("output = %q, want prior", got)
	}
}

func TestRenderTimeoutAndCancellationKeepPriorOutputAndFreeSlot(t *testing.T) {
	env := newRenderEnv(t, renderSceneB)
	requests := make(chan string, 4)
	var seen atomic.Int32
	env.tab.serve(t, func(tab *simTab, id string) {
		requests <- id
		if seen.Add(1) > 2 {
			tab.postPNG(t, id, []byte("ok"))
		}
	})
	if err := os.WriteFile(env.out("o.png"), []byte("prior"), 0o600); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := env.run(t, "-o", env.out("o.png"), "--timeout", "150ms")
	requireRenderFailure(t, stdout, stderr, err)
	if !strings.Contains(stderr, "timed out after 150ms") {
		t.Errorf("stderr = %q", stderr)
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, _, err := executeCLIWithContext(t, ctx, env.deps, "render", env.scene, "-o", env.out("o.png"))
		done <- err
	}()
	<-requests // the earlier, timed-out request
	<-requests
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) || ExitCode(err) != 1 {
		t.Errorf("canceled error = %v (exit %d)", err, ExitCode(err))
	}
	if got := readOutput(t, env.out("o.png")); got != "prior" {
		t.Errorf("output = %q, want prior", got)
	}

	// The retired request frees the slot: a third render completes.
	deadline := time.Now().Add(openTestTimeout)
	for {
		_, _, err := env.run(t, "-o", env.out("o.png"))
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("slot never freed: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := readOutput(t, env.out("o.png")); got != "ok" {
		t.Errorf("output = %q, want ok", got)
	}
}

func TestRenderRefusesSymlinkAndSourceDestinations(t *testing.T) {
	env := newRenderEnv(t, renderSceneB)
	rendered := make(chan struct{}, 1)
	env.tab.serve(t, func(*simTab, string) { rendered <- struct{}{} })
	victim := env.out("victim.png")
	if err := os.WriteFile(victim, []byte("victim"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := env.out("link.png")
	if err := os.Symlink(victim, link); err != nil {
		t.Skipf("symlink: %v", err)
	}

	stdout, stderr, err := env.run(t, "-o", link)
	requireRenderFailure(t, stdout, stderr, err)
	if got := readOutput(t, victim); got != "victim" {
		t.Errorf("victim = %q", got)
	}

	alias := env.out("scene.png")
	if err := os.Rename(env.scene, alias); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, err = executeCLISync(t, env.deps, "render", alias, "-o", alias)
	requireRenderFailure(t, stdout, stderr, err)
	if got := readOutput(t, alias); got != renderSceneB {
		t.Errorf("source overwritten: %q", got)
	}
	select {
	case <-rendered:
		t.Fatal("tab rendered despite an invalid destination")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestRenderStdoutFailureDoesNotRollBackCommittedImage(t *testing.T) {
	env := newRenderEnv(t, renderSceneB)
	env.tab.serve(t, func(tab *simTab, id string) { tab.postPNG(t, id, []byte("committed")) })

	root := newRootCmd(BuildInfo{}, env.deps)
	root.SetOut(failingWriter{})
	root.SetErr(io.Discard)
	root.SetArgs([]string{"render", env.scene, "-o", env.out("o.png")})
	err := root.ExecuteContext(t.Context())

	if err == nil || ExitCode(err) != 1 {
		t.Fatalf("error = %v, want exit 1", err)
	}
	if got := readOutput(t, env.out("o.png")); got != "committed" {
		t.Errorf("image = %q, want committed", got)
	}
}
