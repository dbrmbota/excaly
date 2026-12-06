package server_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/dbrmbota/excaly/internal/server"
	filesync "github.com/dbrmbota/excaly/internal/sync"
)

func replaceFile(t *testing.T, path, content string) {
	t.Helper()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

func TestListenRejectsNilDependencies(t *testing.T) {
	file := openFile(t, validScene)
	broker := newBroker(file)
	if _, err := server.Listen(nil, broker); err == nil {
		t.Error("Listen(nil, broker) returned nil error")
	}
	if _, err := server.Listen(file, nil); err == nil {
		t.Error("Listen(file, nil) returned nil error")
	}
}

func TestListenRejectsPortOutOfRange(t *testing.T) {
	file := openFile(t, validScene)
	broker := newBroker(file)
	for _, port := range []int{-1, 65536} {
		_, err := server.Listen(file, broker, server.WithPort(port), server.WithStaticFS(defaultStaticFS()))
		if err == nil {
			t.Errorf("Listen with port %d returned nil error", port)
		}
	}
}

func TestListenRejectsMissingOrDirectoryIndexHTML(t *testing.T) {
	file := openFile(t, validScene)
	broker := newBroker(file)
	cases := []struct {
		name string
		fsys fstest.MapFS
	}{
		{"missing", fstest.MapFS{"assets/app.js": {Data: []byte("x")}}},
		{"directory", fstest.MapFS{"index.html/app.js": {Data: []byte("x")}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := server.Listen(file, broker, server.WithStaticFS(tc.fsys))
			if !errors.Is(err, server.ErrMissingAssets) {
				t.Errorf("Listen() error = %v, want ErrMissingAssets", err)
			}
		})
	}
}

func TestListenAPIOnlySkipsIndexCheck(t *testing.T) {
	file := openFile(t, validScene)
	srv, err := server.Listen(file, newBroker(file), server.WithAPIOnly(), server.WithStaticFS(fstest.MapFS{}))
	if err != nil {
		t.Fatalf("Listen() error: %v", err)
	}
	_ = srv.Close()
}

func TestListenBindsLoopbackOnly(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	host, port, err := net.SplitHostPort(srv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	if host != "127.0.0.1" {
		t.Errorf("host = %q, want 127.0.0.1", host)
	}
	if port == "0" || port == "" {
		t.Errorf("port = %q, want a bound ephemeral port", port)
	}
	if got, want := srv.URL(), "http://"+srv.Addr()+"/"; got != want {
		t.Errorf("URL() = %q, want %q", got, want)
	}
	if got, want := srv.AuthURL(), "http://"+srv.Addr()+"/?token="+srv.Token(); got != want {
		t.Errorf("AuthURL() = %q, want %q", got, want)
	}
}

func TestCloseAndShutdownAreIdempotentWithoutServe(t *testing.T) {
	file := openFile(t, validScene)
	srv, err := server.Listen(file, newBroker(file), server.WithStaticFS(defaultStaticFS()))
	if err != nil {
		t.Fatalf("Listen() error: %v", err)
	}
	addr := srv.Addr()
	if err := srv.Close(); err != nil {
		t.Errorf("first Close() = %v", err)
	}
	if err := srv.Close(); err != nil {
		t.Errorf("second Close() = %v", err)
	}
	if err := srv.Shutdown(t.Context()); err != nil {
		t.Errorf("Shutdown() after Close = %v", err)
	}
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err == nil {
		_ = conn.Close()
		t.Error("listener still accepting connections after Close")
	}
}

func TestBrowserFlowAuthenticatesAndSaves(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	startServing(srv)
	client := browserClient(t, srv)

	page, err := client.Get(srv.URL())
	if err != nil {
		t.Fatalf("GET / error: %v", err)
	}
	_ = page.Body.Close()
	if page.StatusCode != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", page.StatusCode)
	}

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, srv.URL()+"api/file",
		strings.NewReader(savePayload(1, validContent, false)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://"+srv.Addr())
	saved, err := client.Do(req)
	if err != nil {
		t.Fatalf("PUT /api/file error: %v", err)
	}
	_ = saved.Body.Close()
	if saved.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/file status = %d, want 200", saved.StatusCode)
	}

	get, err := client.Get(srv.URL() + "api/file")
	if err != nil {
		t.Fatalf("GET /api/file error: %v", err)
	}
	defer func() { _ = get.Body.Close() }()
	if get.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/file status = %d, want 200", get.StatusCode)
	}
}

func assertSceneData(t *testing.T, data string, revision int64, content string) {
	t.Helper()
	var body fileBody
	decodeJSONString(t, data, &body)
	if body.Status != "ok" || body.Revision != revision {
		t.Fatalf("scene body = %+v, want ok revision %d", body, revision)
	}
	assertJSONEqual(t, body.Content, []byte(content))
}

func decodeJSONString(t *testing.T, data string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(data), v); err != nil {
		t.Fatalf("data %q is not JSON: %v", data, err)
	}
}

func TestEndToEndWatcherBrokerSSE(t *testing.T) {
	file := openFile(t, validScene)
	broker := newBroker(file)
	watcher := filesync.StartWatcher(t.Context(), file, broker.Publish,
		filesync.WithCoalesceDelay(10*time.Millisecond),
		filesync.WithPollInterval(20*time.Millisecond))
	t.Cleanup(watcher.Close)
	srv := listen(t, file, broker)
	startServing(srv)
	client := browserClient(t, srv)
	resp := openEventStream(t, t.Context(), srv, client.Jar)
	reader := bufio.NewReader(resp.Body)
	readSSEFrame(t, reader)

	replaceFile(t, file.TargetPath(), validContent)
	name, data := parseSSEFrame(readSSEFrame(t, reader))
	if name != "scene" {
		t.Fatalf("external valid write event = %q, want scene", name)
	}
	assertSceneData(t, data, 2, validContent)

	replaceFile(t, file.TargetPath(), invalidScene)
	name, data = parseSSEFrame(readSSEFrame(t, reader))
	if name != "invalid" {
		t.Fatalf("external invalid write event = %q, want invalid", name)
	}
	var invalid fileBody
	decodeJSONString(t, data, &invalid)
	if invalid.Revision != 3 || invalid.Error == "" {
		t.Fatalf("invalid event body = %+v, want revision 3 with error", invalid)
	}

	saveReq, err := http.NewRequestWithContext(t.Context(), http.MethodPut, srv.URL()+"api/file",
		strings.NewReader(savePayload(invalid.Revision, validContent, true)))
	if err != nil {
		t.Fatal(err)
	}
	saveReq.Header.Set("Content-Type", "application/json")
	saveReq.Header.Set("Origin", "http://"+srv.Addr())
	saved, err := client.Do(saveReq)
	if err != nil {
		t.Fatalf("PUT /api/file error: %v", err)
	}
	_ = saved.Body.Close()
	if saved.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/file status = %d, want 200", saved.StatusCode)
	}
	name, data = parseSSEFrame(readSSEFrame(t, reader))
	if name != "scene" {
		t.Fatalf("browser force save event = %q, want scene", name)
	}
	assertSceneData(t, data, 4, validContent)
	assertNoSSEFrame(t, reader, 300*time.Millisecond)
}

func TestShutdownDoesNotWaitForUnusedConnection(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	startServing(srv)

	conn, err := net.Dial("tcp", srv.Addr())
	if err != nil {
		t.Fatalf("net.Dial() error: %v", err)
	}
	defer func() { _ = conn.Close() }()
	// Accept is asynchronous; settle so the server has the connection in StateNew.
	time.Sleep(100 * time.Millisecond)

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	start := time.Now()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown() error = %v, want nil", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("Shutdown() took %s with one unused connection, want under 1s", elapsed)
	}

	if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	_, err = conn.Read(make([]byte, 1))
	var netErr net.Error
	if err == nil || (errors.As(err, &netErr) && netErr.Timeout()) {
		t.Errorf("unused connection still open after Shutdown: %v", err)
	}
}
