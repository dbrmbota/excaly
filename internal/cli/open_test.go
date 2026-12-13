package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/spf13/cobra"

	"github.com/dbrmbota/excaly/internal/server"
)

const (
	openTestTimeout     = 5 * time.Second
	openTestValidScene  = `{"type":"excalidraw","version":2,"elements":[]}`
	openTestEditedScene = `{"type":"excalidraw","version":2,"elements":[{"id":"edited"}]}`
)

var openTestAuthURL = regexp.MustCompile(`^http://127\.0\.0\.1:[0-9]+/\?token=[A-Za-z0-9_-]+$`)

type fakeBrowser struct {
	mu   sync.Mutex
	urls []string
	err  error
}

func (b *fakeBrowser) open(rawURL string, _ *slog.Logger) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.urls = append(b.urls, rawURL)
	return b.err
}

func (b *fakeBrowser) openedURLs() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.urls)
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func openTestStaticFS() fstest.MapFS {
	return fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>excaly</title>")}}
}

func openTestDeps(fb *fakeBrowser) openDeps {
	return openDeps{
		openBrowser:     fb.open,
		serverOpts:      []server.Option{server.WithStaticFS(openTestStaticFS())},
		shutdownTimeout: openTestTimeout,
	}
}

func openTestScenePath(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	if err := os.WriteFile(path, []byte(openTestValidScene), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func openTestMissingScenePath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "new.excalidraw")
}

func assertNotCreated(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stat(%s) = %v, want not exist", path, err)
	}
}

func replaceOpenTestScene(t *testing.T, path, content string) {
	t.Helper()
	tmp := filepath.Join(filepath.Dir(path), ".excaly-tmp-test")
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

func findOpenCmd(t *testing.T, root *cobra.Command) *cobra.Command {
	t.Helper()
	for _, sub := range root.Commands() {
		if sub.Name() == "open" {
			return sub
		}
	}
	t.Fatal("root has no open subcommand")
	return nil
}

type openRun struct {
	cancel  context.CancelFunc
	done    chan error
	pw      *io.PipeWriter
	drained chan struct{}
	stdout  *syncBuffer
	stderr  *syncBuffer
}

func startOpenRun(t *testing.T, root *cobra.Command, args ...string) *openRun {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	pr, pw := io.Pipe()
	run := &openRun{
		cancel:  cancel,
		done:    make(chan error, 1),
		pw:      pw,
		drained: make(chan struct{}),
		stdout:  &syncBuffer{},
		stderr:  &syncBuffer{},
	}
	go func() {
		_, _ = io.Copy(run.stdout, pr)
		close(run.drained)
	}()
	root.SetOut(pw)
	root.SetErr(run.stderr)
	root.SetArgs(args)
	go func() { run.done <- root.ExecuteContext(ctx) }()
	return run
}

func (r *openRun) authURL(t *testing.T) string {
	t.Helper()
	deadline := time.Now().Add(openTestTimeout)
	for !strings.Contains(r.stdout.String(), "\n") {
		if time.Now().After(deadline) {
			t.Fatalf("no AuthURL on stdout; stderr: %s", r.stderr.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	line, _, _ := strings.Cut(r.stdout.String(), "\n")
	if !openTestAuthURL.MatchString(line) {
		t.Fatalf("AuthURL line = %q, want loopback URL with token", line)
	}
	return line
}

func (r *openRun) stop(t *testing.T) error {
	t.Helper()
	r.cancel()
	var err error
	select {
	case err = <-r.done:
	case <-time.After(openTestTimeout):
		t.Fatal("ExecuteContext did not return after cancel")
	}
	_ = r.pw.Close()
	<-r.drained
	return err
}

func openTestBrowserClient(t *testing.T, authURL string) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Get(authURL)
	if err != nil {
		t.Fatalf("token exchange error: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("token exchange status = %d, want 302", resp.StatusCode)
	}
	return client
}

func openTestBase(authURL string) string {
	base, _, _ := strings.Cut(authURL, "?")
	return base
}

func openTestGet(t *testing.T, client *http.Client, rawURL string) (int, string) {
	t.Helper()
	resp, err := client.Get(rawURL)
	if err != nil {
		t.Fatalf("GET %s error: %v", rawURL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

func assertOpenTestFileOK(t *testing.T, body string, revision int64) {
	t.Helper()
	var file struct {
		Status   string `json:"status"`
		Revision int64  `json:"revision"`
	}
	if err := json.Unmarshal([]byte(body), &file); err != nil {
		t.Fatalf("GET /api/file body %q: %v", body, err)
	}
	if file.Status != "ok" || file.Revision != revision {
		t.Errorf("GET /api/file = %+v, want ok revision %d", file, revision)
	}
}

func openTestOpenEvents(t *testing.T, client *http.Client, base string) <-chan string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET /api/events error: %v", err)
	}
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
		_ = resp.Body.Close()
		t.Fatalf("GET /api/events status = %d, Content-Type = %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	lines := make(chan string, 64)
	go func() {
		defer close(lines)
		defer func() { _ = resp.Body.Close() }()
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			select {
			case lines <- scanner.Text():
			case <-ctx.Done():
				return
			}
		}
	}()
	return lines
}

func openTestWaitLine(t *testing.T, lines <-chan string, match func(string) bool) string {
	t.Helper()
	timeout := time.After(openTestTimeout)
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatal("event stream closed before expected line")
			}
			if match(line) {
				return line
			}
		case <-timeout:
			t.Fatal("timed out waiting for SSE line")
		}
	}
}

func openTestWaitClosed(t *testing.T, lines <-chan string) {
	t.Helper()
	timeout := time.After(openTestTimeout)
	for {
		select {
		case _, ok := <-lines:
			if !ok {
				return
			}
		case <-timeout:
			t.Fatal("SSE stream still open after shutdown")
		}
	}
}

func TestOpenRejectsWrongArgCount(t *testing.T) {
	for _, args := range [][]string{{"open"}, {"open", "a.excalidraw", "b.excalidraw"}} {
		root := newRootCmd(BuildInfo{}, openTestDeps(&fakeBrowser{}))
		root.SetOut(io.Discard)
		root.SetErr(io.Discard)
		root.SetArgs(args)
		err := root.ExecuteContext(context.Background())
		if err == nil || !strings.Contains(err.Error(), "accepts 1 arg") {
			t.Errorf("open with args %v: error = %v, want arg count error", args, err)
		}
	}
}

func TestOpenRejectsInvalidPortBeforeCreatingFile(t *testing.T) {
	for _, portFlag := range []string{"--port=-1", "--port=65536"} {
		path := openTestMissingScenePath(t)
		fb := &fakeBrowser{}
		root := newRootCmd(BuildInfo{}, openTestDeps(fb))
		root.SetOut(io.Discard)
		root.SetErr(io.Discard)
		root.SetArgs([]string{"open", path, portFlag, "--no-open"})
		err := root.ExecuteContext(context.Background())
		if err == nil || !strings.Contains(err.Error(), "port") {
			t.Errorf("open %s: error = %v, want port error", portFlag, err)
		}
		assertNotCreated(t, path)
	}
}

func TestOpenRejectsInvalidLogLevelBeforeCreatingFile(t *testing.T) {
	t.Setenv(LogLevelEnv, "verbose")
	path := openTestMissingScenePath(t)
	root := newRootCmd(BuildInfo{}, openTestDeps(&fakeBrowser{}))
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetArgs([]string{"open", path, "--no-open"})
	err := root.ExecuteContext(context.Background())
	if err == nil || !strings.Contains(err.Error(), "log level") {
		t.Errorf("open with invalid %s: error = %v, want log level error", LogLevelEnv, err)
	}
	assertNotCreated(t, path)
}

func TestOpenRejectsInvalidTestSaveDebounceBeforeCreatingFile(t *testing.T) {
	t.Setenv(TestSaveDebounceEnv, "abc")
	path := openTestMissingScenePath(t)
	root := newRootCmd(BuildInfo{}, openTestDeps(&fakeBrowser{}))
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetArgs([]string{"open", path, "--no-open"})
	err := root.ExecuteContext(context.Background())
	if err == nil || !strings.Contains(err.Error(), TestSaveDebounceEnv) {
		t.Errorf("open with invalid %s: error = %v, want %s error", TestSaveDebounceEnv, err, TestSaveDebounceEnv)
	}
	assertNotCreated(t, path)
}

func TestOpenPropagatesTestSaveDebounceEnvToAPI(t *testing.T) {
	t.Setenv(TestSaveDebounceEnv, "3000")
	fb := &fakeBrowser{}
	run := startOpenRun(t, newRootCmd(BuildInfo{}, openTestDeps(fb)), "open", openTestScenePath(t), "--no-open")
	authURL := run.authURL(t)
	base := openTestBase(authURL)
	client := openTestBrowserClient(t, authURL)

	status, body := openTestGet(t, client, base+"api/file")
	if status != http.StatusOK {
		t.Fatalf("GET /api/file status = %d, want 200", status)
	}
	var file struct {
		TestDebounceMs *int64 `json:"testDebounceMs"`
	}
	if err := json.Unmarshal([]byte(body), &file); err != nil {
		t.Fatalf("GET /api/file body %q: %v", body, err)
	}
	if file.TestDebounceMs == nil || *file.TestDebounceMs != 3000 {
		t.Errorf("testDebounceMs = %v, want 3000", file.TestDebounceMs)
	}
	if err := run.stop(t); err != nil {
		t.Fatalf("ExecuteContext() error = %v, want nil", err)
	}
}

func TestOpenDevFlagIsHiddenFromHelp(t *testing.T) {
	root := newRootCmd(BuildInfo{}, openTestDeps(&fakeBrowser{}))
	devFlag := findOpenCmd(t, root).Flags().Lookup("dev")
	if devFlag == nil || !devFlag.Hidden {
		t.Error("--dev flag must exist and be hidden")
	}

	var help bytes.Buffer
	root.SetOut(&help)
	root.SetErr(&help)
	root.SetArgs([]string{"open", "--help"})
	if err := root.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("open --help error: %v", err)
	}
	if !strings.Contains(help.String(), "--no-open") {
		t.Errorf("open --help missing --no-open: %q", help.String())
	}
	if strings.Contains(help.String(), "--dev") {
		t.Errorf("open --help shows hidden --dev: %q", help.String())
	}
}

func TestOpenMissingParentDirFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "scene.excalidraw")
	fb := &fakeBrowser{}
	root := newRootCmd(BuildInfo{}, openTestDeps(fb))
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetArgs([]string{"open", path, "--no-open"})
	err := root.ExecuteContext(context.Background())
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("open with missing parent: error = %v, want not-exist error", err)
	}
	if len(fb.openedURLs()) != 0 {
		t.Errorf("browser opened on startup failure: %v", fb.openedURLs())
	}
}

func TestOpenMissingIndexHTMLWrapsErrMissingAssets(t *testing.T) {
	fb := &fakeBrowser{}
	deps := openDeps{
		openBrowser:     fb.open,
		serverOpts:      []server.Option{server.WithStaticFS(fstest.MapFS{})},
		shutdownTimeout: openTestTimeout,
	}
	root := newRootCmd(BuildInfo{}, deps)
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetArgs([]string{"open", openTestScenePath(t), "--no-open"})
	err := root.ExecuteContext(context.Background())
	if !errors.Is(err, server.ErrMissingAssets) {
		t.Fatalf("open error = %v, want ErrMissingAssets", err)
	}
	if !strings.Contains(err.Error(), "just build") || !strings.Contains(err.Error(), "--dev") {
		t.Errorf("open error = %q, want hint to run just build or pass --dev", err)
	}
	if len(fb.openedURLs()) != 0 {
		t.Errorf("browser opened on startup failure: %v", fb.openedURLs())
	}
}

func TestOpenPreCancelledContextReturnsNilWithoutSideEffects(t *testing.T) {
	path := openTestMissingScenePath(t)
	fb := &fakeBrowser{}
	root := newRootCmd(BuildInfo{}, openTestDeps(fb))
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{"open", path})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := root.ExecuteContext(ctx); err != nil {
		t.Fatalf("open with cancelled ctx error = %v, want nil", err)
	}
	assertNotCreated(t, path)
	if stdout.Len() != 0 || stderr.Len() != 0 {
		t.Errorf("stdout = %q, stderr = %q, want both empty", stdout.String(), stderr.String())
	}
	if len(fb.openedURLs()) != 0 {
		t.Errorf("browser opened with cancelled ctx: %v", fb.openedURLs())
	}
}

func TestOpenServesLoopbackAndStopsCleanly(t *testing.T) {
	path := openTestScenePath(t)
	fb := &fakeBrowser{}
	run := startOpenRun(t, newRootCmd(BuildInfo{Version: "test"}, openTestDeps(fb)), "open", path)
	authURL := run.authURL(t)
	base := openTestBase(authURL)
	client := openTestBrowserClient(t, authURL)

	if status, body := openTestGet(t, client, base); status != http.StatusOK || !strings.Contains(body, "excaly") {
		t.Errorf("GET / = %d %q, want 200 with index", status, body)
	}
	status, body := openTestGet(t, client, base+"api/file")
	if status != http.StatusOK {
		t.Fatalf("GET /api/file status = %d, want 200", status)
	}
	assertOpenTestFileOK(t, body, 1)

	events := openTestOpenEvents(t, client, base)
	openTestWaitLine(t, events, func(l string) bool { return l == ": connected" })
	replaceOpenTestScene(t, path, openTestEditedScene)
	openTestWaitLine(t, events, func(l string) bool { return l == "event: scene" })
	data := openTestWaitLine(t, events, func(l string) bool { return strings.HasPrefix(l, "data: ") })
	if !strings.Contains(data, `"id":"edited"`) {
		t.Errorf("scene event data = %q, want edited element", data)
	}

	if err := run.stop(t); err != nil {
		t.Fatalf("ExecuteContext() error = %v, want nil", err)
	}
	if got := run.stdout.String(); got != authURL+"\n" {
		t.Errorf("stdout = %q, want single AuthURL line", got)
	}
	if got := run.stderr.String(); got != "" {
		t.Errorf("stderr = %q, want empty", got)
	}
	if urls := fb.openedURLs(); !slices.Equal(urls, []string{authURL}) {
		t.Errorf("browser opened %v, want [%s]", urls, authURL)
	}
	openTestWaitClosed(t, events)
}

func TestOpenShutdownNotBlockedByUnusedConnection(t *testing.T) {
	run := startOpenRun(t, newRootCmd(BuildInfo{}, openTestDeps(&fakeBrowser{})), "open", openTestScenePath(t), "--no-open")
	authURL := run.authURL(t)
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatalf("net.Dial() error: %v", err)
	}
	defer func() { _ = conn.Close() }()
	// Accept is asynchronous; settle so the server has the connection in StateNew.
	time.Sleep(100 * time.Millisecond)

	start := time.Now()
	if err := run.stop(t); err != nil {
		t.Fatalf("ExecuteContext() error = %v, want nil", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("stop took %s with one unused connection, want under 2s", elapsed)
	}
}

func TestOpenNoOpenSkipsBrowser(t *testing.T) {
	fb := &fakeBrowser{}
	run := startOpenRun(t, newRootCmd(BuildInfo{}, openTestDeps(fb)), "open", openTestScenePath(t), "--no-open")
	run.authURL(t)
	if err := run.stop(t); err != nil {
		t.Fatalf("ExecuteContext() error = %v, want nil", err)
	}
	if urls := fb.openedURLs(); len(urls) != 0 {
		t.Errorf("browser opened with --no-open: %v", urls)
	}
}

func TestOpenBrowserFailureWarnsAndKeepsServing(t *testing.T) {
	fb := &fakeBrowser{err: errors.New("no browser available")}
	run := startOpenRun(t, newRootCmd(BuildInfo{}, openTestDeps(fb)), "open", openTestScenePath(t))
	authURL := run.authURL(t)
	client := openTestBrowserClient(t, authURL)
	if status, body := openTestGet(t, client, openTestBase(authURL)+"api/file"); status != http.StatusOK {
		t.Fatalf("GET /api/file status = %d, body %q; want 200 after browser failure", status, body)
	}
	if err := run.stop(t); err != nil {
		t.Fatalf("ExecuteContext() error = %v, want nil", err)
	}
	if out := run.stderr.String(); !strings.Contains(out, "level=WARN") || !strings.Contains(out, "no browser available") {
		t.Errorf("stderr = %q, want WARN with browser error", out)
	}
	if urls := fb.openedURLs(); !slices.Equal(urls, []string{authURL}) {
		t.Errorf("browser opened %v, want [%s]", urls, authURL)
	}
}

func TestOpenDevServesAPIOnlyWithoutBuiltAssets(t *testing.T) {
	run := startOpenRun(t, NewRootCmd(BuildInfo{Version: "test"}), "open", openTestScenePath(t), "--dev", "--no-open")
	authURL := run.authURL(t)
	base := openTestBase(authURL)
	client := openTestBrowserClient(t, authURL)

	status, body := openTestGet(t, client, base+"api/file")
	if status != http.StatusOK {
		t.Fatalf("GET /api/file status = %d, want 200", status)
	}
	assertOpenTestFileOK(t, body, 1)
	if status, _ := openTestGet(t, client, base); status != http.StatusServiceUnavailable {
		t.Errorf("GET / status = %d, want 503 in API-only mode", status)
	}
	if err := run.stop(t); err != nil {
		t.Fatalf("ExecuteContext() error = %v, want nil", err)
	}
}
