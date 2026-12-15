package server_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/dbrmbota/excaly/internal/review"
	"github.com/dbrmbota/excaly/internal/server"
	filesync "github.com/dbrmbota/excaly/internal/sync"
)

const (
	validScene    = `{"type":"excalidraw","version":2,"elements":[]}`
	validContent  = `{"type":"excalidraw","version":2,"elements":[{"id":"a"}]}`
	invalidScene  = `{"type":"excalidraw"`
	sseTimeout    = 2 * time.Second
	clientTimeout = 5 * time.Second
)

type fileBody struct {
	Status         string          `json:"status"`
	Revision       int64           `json:"revision"`
	Content        json.RawMessage `json:"content"`
	Error          string          `json:"error"`
	TestDebounceMs *int64          `json:"testDebounceMs"`
}

type errorBody struct {
	Error string `json:"error"`
}

type frameResult struct {
	frame string
	err   error
}

func openSceneFile(t *testing.T, dir, content string) *filesync.File {
	t.Helper()
	path := filepath.Join(dir, "scene.excalidraw")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := filesync.Open(path)
	if err != nil {
		t.Fatalf("filesync.Open() error: %v", err)
	}
	return file
}

func openFile(t *testing.T, content string) *filesync.File {
	t.Helper()
	return openSceneFile(t, t.TempDir(), content)
}

func newBroker(file *filesync.File) *filesync.Broker {
	return filesync.NewBroker(file.Snapshot().Revision)
}

func saveDirect(t *testing.T, file *filesync.File, baseRevision int64, content string, force bool) int64 {
	t.Helper()
	rev, err := file.Save(baseRevision, json.RawMessage(content), force)
	if err != nil {
		t.Fatalf("file.Save() error: %v", err)
	}
	return rev
}

func defaultStaticFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":    {Data: []byte("<!doctype html><title>excaly</title>")},
		"assets/app.js": {Data: []byte("console.log('excaly')")},
	}
}

func listen(t *testing.T, file *filesync.File, broker *filesync.Broker, opts ...server.Option) *server.Server {
	t.Helper()
	store, err := review.NewStore(file.TargetPath(), filepath.Join(t.TempDir(), "notes.json"))
	if err != nil {
		t.Fatalf("review.NewStore() error: %v", err)
	}
	defaultSvc := review.NewService(store)
	t.Cleanup(defaultSvc.Close)
	opts = append([]server.Option{
		server.WithStaticFS(defaultStaticFS()),
		server.WithReviewService(defaultSvc),
	}, opts...)
	srv, err := server.Listen(file, broker, opts...)
	if err != nil {
		t.Fatalf("server.Listen() error: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return srv
}

func assertInitialNotesSSE(t *testing.T, r *bufio.Reader) {
	t.Helper()
	frame := readSSEFrame(t, r)
	name, data := parseSSEFrame(frame)
	if name != "notes" {
		t.Fatalf("initial SSE frame after connected = %q, want notes event", frame)
	}
	var body struct {
		Notes []review.Note `json:"notes"`
	}
	if err := json.Unmarshal([]byte(data), &body); err != nil {
		t.Fatalf("initial notes data %q: %v", data, err)
	}
	if body.Notes == nil {
		t.Fatalf("initial notes array is nil in %q", data)
	}
}

func portOf(t *testing.T, srv *server.Server) string {
	t.Helper()
	_, port, err := net.SplitHostPort(srv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	return port
}

func request(srv *server.Server, method, path string, body io.Reader) *http.Request {
	return httptest.NewRequest(method, "http://"+srv.Addr()+path, body)
}

func authorizedRequest(srv *server.Server, method, path string, body io.Reader) *http.Request {
	req := request(srv, method, path, body)
	req.AddCookie(&http.Cookie{Name: server.SessionCookieName, Value: srv.Token()}) //nolint:gosec // G124: request-side cookie
	return req
}

func saveRequest(srv *server.Server, body string) *http.Request {
	req := authorizedRequest(srv, http.MethodPut, "/api/file", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://"+srv.Addr())
	return req
}

func savePayload(baseRevision int64, content string, force bool) string {
	return fmt.Sprintf(`{"baseRevision":%d,"content":%s,"force":%t}`, baseRevision, content, force)
}

func serve(srv *server.Server, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

func withinTimeout[T any](t *testing.T, fn func() T) T {
	t.Helper()
	done := make(chan T, 1)
	go func() { done <- fn() }()
	select {
	case v := <-done:
		return v
	case <-time.After(sseTimeout):
		t.Fatalf("timed out after %s", sseTimeout)
		var zero T
		return zero
	}
}

func assertStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, want, rec.Body.String())
	}
}

func assertJSONHeaders(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q", got)
	}
}

func assertErrorBody(t *testing.T, rec *httptest.ResponseRecorder, want string) {
	t.Helper()
	var body errorBody
	decodeBody(t, rec, &body)
	if body.Error != want {
		t.Errorf("error = %q, want %q", body.Error, want)
	}
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
}

func assertJSONEqual(t *testing.T, got, want []byte) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("got is not JSON: %v: %s", err, got)
	}
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatalf("want is not JSON: %v: %s", err, want)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("JSON mismatch\n got: %s\nwant: %s", got, want)
	}
}

func sessionCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == server.SessionCookieName {
			return c
		}
	}
	return nil
}

func browserClient(t *testing.T, srv *server.Server) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Timeout: clientTimeout}
	resp, err := client.Get(srv.AuthURL())
	if err != nil {
		t.Fatalf("bootstrap GET error: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bootstrap final status = %d, want 200", resp.StatusCode)
	}
	return client
}

func startServing(srv *server.Server) <-chan error {
	errs := make(chan error, 1)
	go func() { errs <- srv.Serve() }()
	return errs
}

func openEventStream(t *testing.T, ctx context.Context, srv *server.Server, jar http.CookieJar) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL()+"api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := (&http.Client{Jar: jar}).Do(req)
	if err != nil {
		t.Fatalf("GET /api/events error: %v", err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/events status = %d, want 200", resp.StatusCode)
	}
	return resp
}

func readFrame(r *bufio.Reader) frameResult {
	var b strings.Builder
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return frameResult{b.String(), err}
		}
		if line == "\n" {
			return frameResult{b.String(), nil}
		}
		b.WriteString(line)
	}
}

func readSSEFrame(t *testing.T, r *bufio.Reader) string {
	t.Helper()
	res := withinTimeout(t, func() frameResult { return readFrame(r) })
	if res.err != nil {
		t.Fatalf("read SSE frame: %v", res.err)
	}
	return res.frame
}

func assertNoSSEFrame(t *testing.T, r *bufio.Reader, wait time.Duration) {
	t.Helper()
	done := make(chan frameResult, 1)
	go func() { done <- readFrame(r) }()
	select {
	case res := <-done:
		t.Fatalf("unexpected SSE frame %q (err %v)", res.frame, res.err)
	case <-time.After(wait):
	}
}

func parseSSEFrame(frame string) (name, data string) {
	for _, line := range strings.Split(strings.TrimSuffix(frame, "\n"), "\n") {
		switch {
		case strings.HasPrefix(line, "event: "):
			name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			data = strings.TrimPrefix(line, "data: ")
		}
	}
	return name, data
}
