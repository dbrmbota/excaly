package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dbrmbota/excaly/internal/paths"
	"github.com/dbrmbota/excaly/internal/session"
)

func isolateCacheDir(t *testing.T) {
	t.Helper()
	t.Setenv("EXCALY_CACHE_DIR", t.TempDir())
}

func cliRegistry(t *testing.T) *session.Registry {
	t.Helper()
	reg, err := session.NewRegistry()
	if err != nil {
		t.Fatalf("session.NewRegistry(): %v", err)
	}
	return reg
}

func canonicalForPath(t *testing.T, path string) string {
	t.Helper()
	canonical, err := paths.Resolve(path)
	if err != nil {
		t.Fatalf("paths.Resolve(%q): %v", path, err)
	}
	return canonical
}

func descriptorPathForScene(t *testing.T, scene string) (*session.Registry, string, string) {
	t.Helper()
	reg := cliRegistry(t)
	canonical := canonicalForPath(t, scene)
	return reg, canonical, reg.DescriptorPath(canonical)
}

func writeDescriptorCLI(t *testing.T, reg *session.Registry, canonical string, desc session.Descriptor) string {
	t.Helper()
	if err := os.MkdirAll(reg.SessionsDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	path := reg.DescriptorPath(canonical)
	data, err := json.Marshal(desc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func deadAddrCLI(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

func waitOpenRunDone(t *testing.T, run *openRun) error {
	t.Helper()
	select {
	case err := <-run.done:
		_ = run.pw.Close()
		<-run.drained
		return err
	case <-time.After(openTestTimeout):
		t.Fatal("open run did not finish")
		return nil
	}
}

func executeCLISync(t *testing.T, deps openDeps, args ...string) (string, string, error) {
	t.Helper()
	root := newRootCmd(BuildInfo{}, deps)
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs(args)
	err := root.ExecuteContext(context.Background())
	return stdout.String(), stderr.String(), err
}

func TestCloseStopsHealthyServerSilently(t *testing.T) {
	isolateCacheDir(t)
	path := openTestScenePath(t)
	_, _, descPath := descriptorPathForScene(t, path)

	run := startOpenRun(t, newRootCmd(BuildInfo{}, openTestDeps(&fakeBrowser{})), "open", path, "--no-open")
	run.authURL(t)
	if info, err := os.Stat(descPath); err != nil || info.Size() == 0 {
		t.Fatalf("descriptor after open size/err = %v/%v, want non-empty", info, err)
	}

	stdout, stderr, err := executeCLISync(t, openTestDeps(&fakeBrowser{}), "close", path)
	if err != nil {
		t.Fatalf("close error = %v, want nil", err)
	}
	if stdout != "" || stderr != "" {
		t.Errorf("close stdout=%q stderr=%q, want both silent", stdout, stderr)
	}
	if err := waitOpenRunDone(t, run); err != nil {
		t.Fatalf("open run after close = %v, want nil", err)
	}
	if info, err := os.Stat(descPath); err != nil || info.Size() != 0 {
		t.Errorf("descriptor after close size/err = %v/%v, want 0/nil", info, err)
	}

	stdout, stderr, err = executeCLISync(t, openTestDeps(&fakeBrowser{}), "close", path)
	if err != nil || stdout != "" || stderr != "" {
		t.Errorf("second close = %q/%q/%v, want silent nil", stdout, stderr, err)
	}
}

func TestCloseMissingSessionAndMissingParentAreSilentSuccess(t *testing.T) {
	isolateCacheDir(t)
	path := openTestScenePath(t)
	reg := cliRegistry(t)

	stdout, stderr, err := executeCLISync(t, openTestDeps(&fakeBrowser{}), "close", path)
	if err != nil || stdout != "" || stderr != "" {
		t.Errorf("close(missing session) = %q/%q/%v, want silent nil", stdout, stderr, err)
	}
	if _, err := os.Lstat(reg.SessionsDir()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("sessions dir after close(missing) = %v, want not created", err)
	}

	missingParent := filepath.Join(t.TempDir(), "nope", "scene.excalidraw")
	stdout, stderr, err = executeCLISync(t, openTestDeps(&fakeBrowser{}), "close", missingParent)
	if err != nil || stdout != "" || stderr != "" {
		t.Errorf("close(missing parent) = %q/%q/%v, want silent nil", stdout, stderr, err)
	}
}

func TestCloseStaleDescriptorIsCleared(t *testing.T) {
	isolateCacheDir(t)
	path := openTestScenePath(t)
	reg, canonical, descPath := descriptorPathForScene(t, path)

	dead := deadAddrCLI(t)
	writeDescriptorCLI(t, reg, canonical, session.Descriptor{
		Version: 1, PID: os.Getpid(), FilePath: canonical,
		Addr: dead, URL: "http://" + dead + "/", Token: "dead-token", StartedAt: time.Now().UTC(),
	})

	stdout, stderr, err := executeCLISync(t, openTestDeps(&fakeBrowser{}), "close", path)
	if err != nil || stdout != "" || stderr != "" {
		t.Errorf("close(stale) = %q/%q/%v, want silent nil", stdout, stderr, err)
	}
	if info, err := os.Stat(descPath); err != nil || info.Size() != 0 {
		t.Errorf("descriptor after close(stale) size/err = %v/%v, want 0/nil", info, err)
	}
}

func TestCloseRejectsWrongArgCount(t *testing.T) {
	isolateCacheDir(t)
	for _, args := range [][]string{{"close"}, {"close", "a.excalidraw", "b.excalidraw"}} {
		_, _, err := executeCLISync(t, openTestDeps(&fakeBrowser{}), args...)
		if err == nil || !strings.Contains(err.Error(), "accepts 1 arg") {
			t.Errorf("close %v error = %v, want arg count error", args, err)
		}
	}
}

// stubCloseServer serves health ok for canonical; modeDrop hijack-closes the
// shutdown connection and closes the server; modeStay answers 202 and stays up.
type stubCloseServer struct {
	srv       *httptest.Server
	canonical string
	token     string
	modeDrop  bool
}

func newStubCloseServer(t *testing.T, canonical string, modeDrop bool) (*stubCloseServer, session.Descriptor) {
	t.Helper()
	stub := &stubCloseServer{canonical: canonical, token: "stub-token", modeDrop: modeDrop}
	stub.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+stub.token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/health":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, "{\"status\":\"ok\",\"filePath\":%q,\"revision\":1,\"tabs\":0}", stub.canonical)
		case "/api/control/shutdown":
			if stub.modeDrop {
				hj, ok := w.(http.Hijacker)
				if !ok {
					t.Error("hijack unsupported")
					return
				}
				conn, _, err := hj.Hijack()
				if err != nil {
					return
				}
				go stub.srv.Close()
				time.Sleep(100 * time.Millisecond)
				_ = conn.Close()
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_, _ = fmt.Fprint(w, "{\"status\":\"shutting_down\"}")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(stub.srv.Close)
	addr := strings.TrimPrefix(stub.srv.URL, "http://")
	desc := session.Descriptor{
		Version: 1, PID: os.Getpid(), FilePath: canonical,
		Addr: addr, URL: stub.srv.URL + "/", Token: stub.token, StartedAt: time.Now().UTC(),
	}
	return stub, desc
}

func TestCloseFallsBackToClearStaleWhenShutdownDrops(t *testing.T) {
	isolateCacheDir(t)
	path := openTestScenePath(t)
	reg, canonical, descPath := descriptorPathForScene(t, path)
	_, desc := newStubCloseServer(t, canonical, true)
	writeDescriptorCLI(t, reg, canonical, desc)

	if _, _, err := executeCLISync(t, openTestDeps(&fakeBrowser{}), "close", path); err != nil {
		t.Fatalf("close(drop) = %v, want nil via ClearStale fallback", err)
	}
	if info, err := os.Stat(descPath); err != nil || info.Size() != 0 {
		t.Errorf("descriptor after close(drop) size/err = %v/%v, want 0/nil", info, err)
	}
}

func TestCloseTimesOutWhenServerIgnoresShutdown(t *testing.T) {
	isolateCacheDir(t)
	path := openTestScenePath(t)
	reg, canonical, descPath := descriptorPathForScene(t, path)
	_, desc := newStubCloseServer(t, canonical, false)
	writeDescriptorCLI(t, reg, canonical, desc)

	deps := openTestDeps(&fakeBrowser{})
	deps.closeTimeout = 200 * time.Millisecond
	_, _, err := executeCLISync(t, deps, "close", path)
	if err == nil || !strings.Contains(err.Error(), "context deadline exceeded") {
		t.Fatalf("close(stubborn) error = %v, want deadline exceeded", err)
	}
	if info, err := os.Stat(descPath); err != nil || info.Size() == 0 {
		t.Errorf("descriptor after timed-out close size/err = %v/%v, want still present", info, err)
	}
}

func TestCloseCommandRegistered(t *testing.T) {
	root := NewRootCmd(BuildInfo{})
	found := false
	for _, sub := range root.Commands() {
		if sub.Name() == "close" {
			found = true
		}
	}
	if !found {
		t.Error("root has no close subcommand")
	}
}
