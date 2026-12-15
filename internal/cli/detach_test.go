package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/dbrmbota/excaly/internal/server"
)

type fakeDetachProcess struct {
	mu       sync.Mutex
	released bool
	killed   bool
	waited   bool
}

func (p *fakeDetachProcess) Release() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.released = true
	return nil
}

func (p *fakeDetachProcess) Kill() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.killed = true
	return nil
}

func (p *fakeDetachProcess) Wait() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.waited = true
	return nil
}

func (p *fakeDetachProcess) snapshot() (released, killed, waited bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.released, p.killed, p.waited
}

type nopCloser struct{}

func (nopCloser) Close() error { return nil }

func fakeLauncherFromContent(content string, proc *fakeDetachProcess, captured *openOptions, calls *int) launchDetachedFunc {
	return func(_ context.Context, _ string, opts openOptions) (detachLaunch, error) {
		*calls++
		if captured != nil {
			*captured = opts
		}
		return detachLaunch{stdout: strings.NewReader(content), closer: nopCloser{}, process: proc}, nil
	}
}

func handshakeContent(t *testing.T, hs detachHandshake) string {
	t.Helper()
	var buf bytes.Buffer
	if err := writeDetachHandshake(&buf, hs); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestDetachChildArgsForwarding(t *testing.T) {
	cases := []struct {
		name string
		opts openOptions
		want []string
	}{
		{"default", openOptions{}, []string{"open", "a.excalidraw", "--no-open"}},
		{"port", openOptions{port: 3001}, []string{"open", "a.excalidraw", "--no-open", "--port=3001"}},
		{"dev", openOptions{dev: true}, []string{"open", "a.excalidraw", "--no-open", "--dev"}},
		{"port and dev", openOptions{port: 3001, dev: true}, []string{"open", "a.excalidraw", "--no-open", "--port=3001", "--dev"}},
		{"notes-file", openOptions{hasNotesFile: true, notesFile: "/tmp/n.json"}, []string{"open", "a.excalidraw", "--no-open", "--notes-file=/tmp/n.json"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := detachChildArgs("a.excalidraw", tc.opts); !slices.Equal(got, tc.want) {
				t.Errorf("detachChildArgs() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDetachFlagRegistered(t *testing.T) {
	root := newRootCmd(BuildInfo{}, openTestDeps(&fakeBrowser{}))
	flag := findOpenCmd(t, root).Flags().Lookup("detach")
	if flag == nil {
		t.Fatal("open has no --detach flag")
	}
	if flag.Hidden {
		t.Error("--detach must be visible, not hidden")
	}
}

func TestDetachParentSuccessReleasesAndOpensBrowserByTabs(t *testing.T) {
	cases := []struct {
		name       string
		handshake  detachHandshake
		wantBrowse bool
	}{
		{"fresh tabs 0", detachHandshake{URL: "http://127.0.0.1:54321/?token=tok", Tabs: 0}, true},
		{"race reused tabs 0", detachHandshake{URL: "http://127.0.0.1:54321/?token=tok", Reused: true, Tabs: 0}, true},
		{"tabs 2 no browser", detachHandshake{URL: "http://127.0.0.1:54321/?token=tok", Reused: true, Tabs: 2}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			isolateCacheDir(t)
			path := openTestScenePath(t)
			fb := &fakeBrowser{}
			proc := &fakeDetachProcess{}
			calls := 0
			var captured openOptions
			deps := openTestDeps(fb)
			deps.launchDetached = fakeLauncherFromContent(handshakeContent(t, tc.handshake), proc, &captured, &calls)

			out, _, err := executeCLISync(t, deps, "open", path, "--detach")
			if err != nil {
				t.Fatalf("open --detach = %v, want nil", err)
			}
			if strings.TrimSpace(out) != tc.handshake.URL {
				t.Errorf("stdout = %q, want %q", strings.TrimSpace(out), tc.handshake.URL)
			}
			if calls != 1 {
				t.Errorf("launcher calls = %d, want 1", calls)
			}
			if !captured.detach {
				t.Errorf("launcher opts.detach = false, want true (parent opts forwarded)")
			}
			released, killed, waited := proc.snapshot()
			if !released || killed || waited {
				t.Errorf("process released=%v killed=%v waited=%v, want true/false/false", released, killed, waited)
			}
			if tc.wantBrowse {
				if urls := fb.openedURLs(); !slices.Equal(urls, []string{tc.handshake.URL}) {
					t.Errorf("browser urls = %v, want [%s]", urls, tc.handshake.URL)
				}
			} else if len(fb.openedURLs()) != 0 {
				t.Errorf("browser urls = %v, want none with tabs>0", fb.openedURLs())
			}
		})
	}
}

func TestDetachParentErrorHandshakeWaits(t *testing.T) {
	isolateCacheDir(t)
	path := openTestScenePath(t)
	fb := &fakeBrowser{}
	proc := &fakeDetachProcess{}
	calls := 0
	deps := openTestDeps(fb)
	deps.launchDetached = fakeLauncherFromContent(handshakeContent(t, detachHandshake{Error: "boom"}), proc, nil, &calls)

	out, _, err := executeCLISync(t, deps, "open", path, "--detach")
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("open --detach error = %v, want boom", err)
	}
	if strings.TrimSpace(out) != "" {
		t.Errorf("stdout = %q, want empty", out)
	}
	released, killed, waited := proc.snapshot()
	if released || killed || !waited {
		t.Errorf("process released=%v killed=%v waited=%v, want false/false/true", released, killed, waited)
	}
	if len(fb.openedURLs()) != 0 {
		t.Errorf("browser opened on child error: %v", fb.openedURLs())
	}
}

func TestDetachParentEOFAndMalformedWait(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    string
	}{
		{"eof", "", "EOF"},
		{"malformed", "not json", "invalid detach handshake"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			isolateCacheDir(t)
			path := openTestScenePath(t)
			proc := &fakeDetachProcess{}
			calls := 0
			deps := openTestDeps(&fakeBrowser{})
			deps.launchDetached = fakeLauncherFromContent(tc.content, proc, nil, &calls)

			_, _, err := executeCLISync(t, deps, "open", path, "--detach")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("open --detach error = %v, want containing %q", err, tc.want)
			}
			released, killed, waited := proc.snapshot()
			if released || killed || !waited {
				t.Errorf("process released=%v killed=%v waited=%v, want false/false/true", released, killed, waited)
			}
		})
	}
}

func TestDetachParentTimeoutKillsChild(t *testing.T) {
	isolateCacheDir(t)
	path := openTestScenePath(t)
	proc := &fakeDetachProcess{}
	pr, _ := io.Pipe()
	deps := openTestDeps(&fakeBrowser{})
	deps.detachTimeout = 100 * time.Millisecond
	deps.launchDetached = func(_ context.Context, _ string, _ openOptions) (detachLaunch, error) {
		return detachLaunch{stdout: pr, closer: pr, process: proc}, nil
	}

	start := time.Now()
	_, _, err := executeCLISync(t, deps, "open", path, "--detach")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("open --detach timeout error = %v, want DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("timeout handling took %s, want under 2s", elapsed)
	}
	released, killed, waited := proc.snapshot()
	if released || !killed || !waited {
		t.Errorf("process released=%v killed=%v waited=%v, want false/true/true", released, killed, waited)
	}
}

func TestDetachParentLaunchError(t *testing.T) {
	isolateCacheDir(t)
	path := openTestScenePath(t)
	deps := openTestDeps(&fakeBrowser{})
	deps.launchDetached = func(_ context.Context, _ string, _ openOptions) (detachLaunch, error) {
		return detachLaunch{}, errors.New("spawn failed")
	}
	_, _, err := executeCLISync(t, deps, "open", path, "--detach")
	if err == nil || !strings.Contains(err.Error(), "spawn failed") {
		t.Fatalf("open --detach error = %v, want spawn failed", err)
	}
}

func TestDetachFastPathReusesWithoutSpawning(t *testing.T) {
	isolateCacheDir(t)
	path := openTestScenePath(t)
	run := startOpenRun(t, newRootCmd(BuildInfo{}, openTestDeps(&fakeBrowser{})), "open", path, "--no-open")
	authURL := run.authURL(t)
	defer func() { _ = run.stop(t) }()

	fb := &fakeBrowser{}
	calls := 0
	deps := openTestDeps(fb)
	deps.launchDetached = func(_ context.Context, _ string, _ openOptions) (detachLaunch, error) {
		calls++
		return detachLaunch{}, errors.New("must not spawn on fast path")
	}
	out, _, err := executeCLISync(t, deps, "open", path, "--detach")
	if err != nil {
		t.Fatalf("open --detach fast path = %v, want nil", err)
	}
	if strings.TrimSpace(out) != authURL {
		t.Errorf("stdout = %q, want %q", strings.TrimSpace(out), authURL)
	}
	if calls != 0 {
		t.Errorf("launcher calls = %d, want 0 on fast-path reuse", calls)
	}
	if urls := fb.openedURLs(); !slices.Equal(urls, []string{authURL}) {
		t.Errorf("browser urls = %v, want [%s] (tabs=0)", urls, authURL)
	}

	// Port mismatch on fast path fails without spawning.
	_, host := parseAuthURLParts(t, authURL)
	_, portStr, splitErr := net.SplitHostPort(host)
	if splitErr != nil {
		t.Fatal(splitErr)
	}
	port, convErr := strconv.Atoi(portStr)
	if convErr != nil {
		t.Fatal(convErr)
	}
	other := port + 1
	if other > 65535 {
		other = port - 1
	}
	fb2 := &fakeBrowser{}
	deps2 := openTestDeps(fb2)
	deps2.launchDetached = deps.launchDetached
	out, _, err = executeCLISync(t, deps2, "open", path, "--detach", "--port="+strconv.Itoa(other))
	if err == nil || !strings.Contains(err.Error(), "port") {
		t.Fatalf("detach fast-path port mismatch error = %v, want port error", err)
	}
	if strings.TrimSpace(out) != "" || len(fb2.openedURLs()) != 0 {
		t.Errorf("port mismatch stdout/browser = %q/%v, want empty/none", out, fb2.openedURLs())
	}
	if calls != 0 {
		t.Errorf("launcher calls = %d, want 0 on port mismatch", calls)
	}
}

type fakeChildOut struct {
	mu    sync.Mutex
	calls int
	err   error
}

func (f *fakeChildOut) close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.err
}

func (f *fakeChildOut) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func waitForChildOut(t *testing.T, fake *fakeChildOut) {
	t.Helper()
	deadline := time.Now().Add(openTestTimeout)
	for fake.count() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("closeChildOut was not called")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func childHandshakeLine(t *testing.T, run *openRun) detachHandshake {
	t.Helper()
	deadline := time.Now().Add(openTestTimeout)
	for {
		text := run.stdout.String()
		if idx := strings.IndexByte(text, 10); idx >= 0 {
			var hs detachHandshake
			if err := json.Unmarshal([]byte(text[:idx]), &hs); err != nil {
				t.Fatalf("handshake line %q: %v; stderr: %s", text[:idx], err, run.stderr.String())
			}
			return hs
		}
		if time.Now().After(deadline) {
			t.Fatalf("no handshake line; stdout=%q stderr=%s", text, run.stderr.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestDetachChildServesAfterHandshakeAndReleasesOnStop(t *testing.T) {
	isolateCacheDir(t)
	path := openTestScenePath(t)
	_, _, descPath := descriptorPathForScene(t, path)
	fb := &fakeBrowser{}
	childOut := &fakeChildOut{}
	deps := openTestDeps(fb)
	deps.closeChildOut = childOut.close

	t.Setenv(detachChildEnv, "1")
	run := startOpenRun(t, newRootCmd(BuildInfo{}, deps), "open", path, "--no-open")
	hs := childHandshakeLine(t, run)
	if hs.Reused || hs.Error != "" || hs.URL == "" || hs.Tabs != 0 {
		t.Fatalf("handshake = %+v, want fresh url tabs 0 no error", hs)
	}
	waitForChildOut(t, childOut)
	if got := os.Getenv(detachChildEnv); got != "" {
		t.Errorf("EXCALY_DETACH_CHILD in child = %q, want unset on entry", got)
	}
	if len(fb.openedURLs()) != 0 {
		t.Errorf("child opened browser: %v, want none (parent opens)", fb.openedURLs())
	}

	client := openTestBrowserClient(t, hs.URL)
	if status, body := openTestGet(t, client, openTestBase(hs.URL)+"api/file"); status != http.StatusOK {
		t.Fatalf("child GET /api/file = %d %q, want 200 (child keeps serving)", status, body)
	}
	desc := readDescriptorCLI(t, descPath)
	if desc.Token == "" {
		t.Error("descriptor token empty while child serving")
	}

	if err := run.stop(t); err != nil {
		t.Fatalf("child stop = %v, want nil", err)
	}
	if info, err := os.Stat(descPath); err != nil || info.Size() != 0 {
		t.Errorf("descriptor after child stop size/err = %v/%v, want 0/nil", info, err)
	}
}

func TestDetachChildRaceReuseExitsWithoutReleasing(t *testing.T) {
	isolateCacheDir(t)
	path := openTestScenePath(t)
	_, _, descPath := descriptorPathForScene(t, path)

	run1 := startOpenRun(t, newRootCmd(BuildInfo{}, openTestDeps(&fakeBrowser{})), "open", path, "--no-open")
	authURL := run1.authURL(t)
	defer func() { _ = run1.stop(t) }()

	childOut := &fakeChildOut{}
	deps := openTestDeps(&fakeBrowser{})
	deps.closeChildOut = childOut.close
	t.Setenv(detachChildEnv, "1")
	child := startOpenRun(t, newRootCmd(BuildInfo{}, deps), "open", path, "--no-open")
	hs := childHandshakeLine(t, child)
	if !hs.Reused || hs.Error != "" || hs.URL != authURL {
		t.Fatalf("handshake = %+v, want reused %q", hs, authURL)
	}
	waitForChildOut(t, childOut)
	if err := waitOpenRunDone(t, child); err != nil {
		t.Fatalf("race-reused child exit = %v, want nil immediate", err)
	}

	// Original server untouched and still serving; descriptor intact.
	client := openTestBrowserClient(t, authURL)
	if status, _ := openTestGet(t, client, openTestBase(authURL)+"api/file"); status != http.StatusOK {
		t.Fatalf("original server GET /api/file = %d after child reuse exit, want 200", status)
	}
	if info, err := os.Stat(descPath); err != nil || info.Size() == 0 {
		t.Errorf("descriptor after child reuse exit size/err = %v/%v, want intact", info, err)
	}
}

func TestDetachChildErrorHandshake(t *testing.T) {
	isolateCacheDir(t)
	path := openTestScenePath(t)
	childOut := &fakeChildOut{}
	deps := openDeps{
		openBrowser:     (&fakeBrowser{}).open,
		serverOpts:      []server.Option{server.WithStaticFS(fstest.MapFS{})},
		shutdownTimeout: openTestTimeout,
		closeChildOut:   childOut.close,
	}
	t.Setenv(detachChildEnv, "1")
	out, _, err := executeCLISync(t, deps, "open", path, "--no-open")
	if err == nil {
		t.Fatal("child with missing assets error = nil, want error")
	}
	line := strings.TrimSpace(out)
	var hs detachHandshake
	if jsonErr := json.Unmarshal([]byte(line), &hs); jsonErr != nil {
		t.Fatalf("child stdout %q is not handshake JSON: %v", out, jsonErr)
	}
	if hs.Error == "" || !strings.Contains(hs.Error, "frontend assets") {
		t.Errorf("handshake Error = %q, want missing-assets error", hs.Error)
	}
	if childOut.count() == 0 {
		t.Error("closeChildOut not called on child error")
	}
}

func TestDetachChildRejectsDetachFlag(t *testing.T) {
	isolateCacheDir(t)
	path := openTestMissingScenePath(t)
	childOut := &fakeChildOut{}
	deps := openTestDeps(&fakeBrowser{})
	deps.closeChildOut = childOut.close
	t.Setenv(detachChildEnv, "1")

	out, _, err := executeCLISync(t, deps, "open", path, "--detach")
	if err == nil || !strings.Contains(err.Error(), "--detach") {
		t.Fatalf("child --detach error = %v, want recursion guard error", err)
	}
	if strings.TrimSpace(out) != "" {
		t.Errorf("stdout = %q, want empty (no handshake on guard)", out)
	}
	if childOut.count() != 0 {
		t.Errorf("closeChildOut calls = %d, want 0 on guard", childOut.count())
	}
	if got := os.Getenv(detachChildEnv); got != "" {
		t.Errorf("EXCALY_DETACH_CHILD after guard = %q, want unset", got)
	}
	assertNotCreated(t, path)
}

func TestReadDetachHandshakeDirect(t *testing.T) {
	if _, err := readDetachHandshake(context.Background(), strings.NewReader(""), time.Second); !errors.Is(err, io.EOF) {
		t.Errorf("empty reader error = %v, want EOF", err)
	}
	if _, err := readDetachHandshake(context.Background(), strings.NewReader("nope"), time.Second); err == nil || !strings.Contains(err.Error(), "invalid detach handshake") {
		t.Errorf("malformed error = %v, want invalid handshake", err)
	}
	pr, _ := io.Pipe()
	_, err := readDetachHandshake(context.Background(), pr, 50*time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("blocked pipe error = %v, want DeadlineExceeded", err)
	}
}

func TestDetachFastPathAndChildReuseNotesConfig(t *testing.T) {
	isolateCacheDir(t)
	scene := openTestScenePath(t)
	notesDir := t.TempDir()
	notesA := filepath.Join(notesDir, "a.json")
	notesB := filepath.Join(notesDir, "b.json")

	run := startOpenRun(t, newRootCmd(BuildInfo{}, openTestDeps(&fakeBrowser{})), "open", scene, "--notes-file", notesA, "--no-open")
	authURL := run.authURL(t)
	defer func() { _ = run.stop(t) }()

	calls := 0
	fbFastBad := &fakeBrowser{}
	depsFastBad := openTestDeps(fbFastBad)
	depsFastBad.launchDetached = func(_ context.Context, _ string, _ openOptions) (detachLaunch, error) {
		calls++
		return detachLaunch{}, errors.New("must not spawn")
	}
	out, _, err := executeCLISync(t, depsFastBad, "open", scene, "--detach", "--notes-file", notesB)
	if err == nil || !strings.Contains(err.Error(), "--notes-file") {
		t.Fatalf("fast-path notes mismatch error = %v, want --notes-file error", err)
	}
	if calls != 0 || strings.TrimSpace(out) != "" || len(fbFastBad.openedURLs()) != 0 {
		t.Errorf("fast-path mismatch calls=%d out=%q urls=%v", calls, out, fbFastBad.openedURLs())
	}

	fbFastGood := &fakeBrowser{}
	depsFastGood := openTestDeps(fbFastGood)
	depsFastGood.launchDetached = depsFastBad.launchDetached
	out, _, err = executeCLISync(t, depsFastGood, "open", scene, "--detach", "--notes-file", notesA)
	if err != nil || strings.TrimSpace(out) != authURL {
		t.Fatalf("fast-path match = %q, %v; want %q, nil", out, err, authURL)
	}
	if calls != 0 {
		t.Errorf("fast-path match spawned child %d times", calls)
	}

	childOutBad := &fakeChildOut{}
	depsChildBad := openTestDeps(&fakeBrowser{})
	depsChildBad.closeChildOut = childOutBad.close
	t.Setenv(detachChildEnv, "1")
	outBad, _, errBad := executeCLISync(t, depsChildBad, "open", scene, "--no-open", "--notes-file", notesB)
	if errBad == nil || !strings.Contains(errBad.Error(), "--notes-file") {
		t.Fatalf("child reuse mismatch error = %v, want --notes-file error", errBad)
	}
	var hsBad detachHandshake
	if jsonErr := json.Unmarshal([]byte(strings.TrimSpace(outBad)), &hsBad); jsonErr != nil {
		t.Fatalf("child mismatch stdout %q: %v", outBad, jsonErr)
	}
	if hsBad.Error == "" || hsBad.URL != "" {
		t.Errorf("child mismatch handshake = %+v, want error without url", hsBad)
	}
	if childOutBad.count() == 0 {
		t.Error("closeChildOut not called on child mismatch")
	}

	childOutGood := &fakeChildOut{}
	depsChildGood := openTestDeps(&fakeBrowser{})
	depsChildGood.closeChildOut = childOutGood.close
	t.Setenv(detachChildEnv, "1")
	childGood := startOpenRun(t, newRootCmd(BuildInfo{}, depsChildGood), "open", scene, "--no-open", "--notes-file", notesA)
	hsGood := childHandshakeLine(t, childGood)
	if !hsGood.Reused || hsGood.Error != "" || hsGood.URL != authURL {
		t.Fatalf("child match handshake = %+v, want reused %q", hsGood, authURL)
	}
	waitForChildOut(t, childOutGood)
	if err := waitOpenRunDone(t, childGood); err != nil {
		t.Fatalf("child match exit = %v, want nil", err)
	}
}
