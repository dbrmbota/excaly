package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	filesync "github.com/dbrmbota/excaly/internal/sync"
)

type renderEventClient struct {
	cancel context.CancelFunc
	reader *bufio.Reader
	body   *http.Response
}

func newRenderTestServer(t *testing.T) *Server {
	t.Helper()
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	if err := os.WriteFile(path, []byte(`{"type":"excalidraw","version":2,"elements":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := filesync.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := Listen(file, filesync.NewBroker(file.Snapshot().Revision), WithAPIOnly())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	go func() { _ = srv.Serve() }()
	return srv
}

func connectRenderClient(t *testing.T, srv *Server) *renderEventClient {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL()+"api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: srv.Token()}) //nolint:gosec // G124: request-side cookie
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); _ = resp.Body.Close() })
	client := &renderEventClient{cancel: cancel, reader: bufio.NewReader(resp.Body), body: resp}
	if frame := client.readFrame(t); frame != ": connected" {
		t.Fatalf("first frame = %q", frame)
	}
	return client
}

func (c *renderEventClient) readFrame(t *testing.T) string {
	t.Helper()
	type result struct {
		frame string
		err   error
	}
	done := make(chan result, 1)
	go func() {
		var b strings.Builder
		for {
			line, err := c.reader.ReadString('\n')
			if err != nil {
				done <- result{b.String(), err}
				return
			}
			if line == "\n" {
				done <- result{strings.TrimSuffix(b.String(), "\n"), nil}
				return
			}
			b.WriteString(line)
		}
	}()
	select {
	case res := <-done:
		if res.err != nil {
			t.Fatalf("read frame: %v", res.err)
		}
		return res.frame
	case <-time.After(coordinatorWait):
		t.Fatal("timed out reading SSE frame")
		return ""
	}
}

func renderRequestID(t *testing.T, frame string) string {
	t.Helper()
	event, data, _ := strings.Cut(frame, "\n")
	if event != "event: render" || !strings.HasPrefix(data, "data: ") {
		t.Fatalf("frame = %q, want render event", frame)
	}
	var body map[string]string
	if err := json.Unmarshal([]byte(strings.TrimPrefix(data, "data: ")), &body); err != nil {
		t.Fatalf("bad render data %q: %v", data, err)
	}
	if len(body) != 1 {
		t.Fatalf("render data = %v, want only requestId", body)
	}
	return body["requestId"]
}

func TestRenderEventGoesOnlyToTargetStream(t *testing.T) {
	srv := newRenderTestServer(t)
	a, b := connectRenderClient(t, srv), connectRenderClient(t, srv)
	if srv.Tabs() != 2 {
		t.Fatalf("Tabs() = %d, want 2", srv.Tabs())
	}

	first, err := srv.render.enqueue([]byte(`{}`), "image/png", farDeadline())
	if err != nil {
		t.Fatal(err)
	}
	if got := renderRequestID(t, a.readFrame(t)); got != first.id {
		t.Fatalf("A received %q, want %q", got, first.id)
	}
	srv.render.finish(first, renderResult{})

	second, err := srv.render.enqueue([]byte(`{}`), "image/png", farDeadline())
	if err != nil {
		t.Fatal(err)
	}
	if got := renderRequestID(t, b.readFrame(t)); got != second.id {
		t.Fatalf("B received %q, want %q (A must not see it)", got, second.id)
	}
}

func TestRenderEventDoesNotDisturbSceneDelivery(t *testing.T) {
	srv := newRenderTestServer(t)
	client := connectRenderClient(t, srv)

	job, err := srv.render.enqueue([]byte(`{}`), "image/png", farDeadline())
	if err != nil {
		t.Fatal(err)
	}
	renderRequestID(t, client.readFrame(t))
	srv.render.finish(job, renderResult{})

	state := srv.file.Snapshot()
	if _, err := srv.file.Save(state.Revision, json.RawMessage(`{"elements":[{"id":"a"}]}`), false); err != nil {
		t.Fatal(err)
	}
	srv.broker.Publish(srv.file.Snapshot())
	if frame := client.readFrame(t); !strings.HasPrefix(frame, "event: scene\n") {
		t.Fatalf("frame = %q, want scene event", frame)
	}
}

func TestClientDisconnectFailsPendingRenderAndFreesTab(t *testing.T) {
	srv := newRenderTestServer(t)
	client := connectRenderClient(t, srv)
	job, err := srv.render.enqueue([]byte(`{}`), "image/png", farDeadline())
	if err != nil {
		t.Fatal(err)
	}
	renderRequestID(t, client.readFrame(t))

	client.cancel()
	requireRenderError(t, requireDone(t, job).err, errRenderTabDisconnected)
	deadline := time.Now().Add(coordinatorWait)
	for srv.Tabs() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("Tabs() = %d, want 0", srv.Tabs())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestShutdownFailsPendingRender(t *testing.T) {
	srv := newRenderTestServer(t)
	client := connectRenderClient(t, srv)
	job, err := srv.render.enqueue([]byte(`{}`), "image/png", farDeadline())
	if err != nil {
		t.Fatal(err)
	}
	renderRequestID(t, client.readFrame(t))

	ctx, cancel := context.WithTimeout(t.Context(), coordinatorWait)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	requireRenderError(t, requireDone(t, job).err, errRenderShuttingDown)
	_, err = srv.render.enqueue(nil, "image/png", farDeadline())
	requireRenderError(t, err, errRenderShuttingDown)
}

func TestReconnectedStreamDoesNotReplayRenderEvent(t *testing.T) {
	srv := newRenderTestServer(t)
	first := connectRenderClient(t, srv)
	job, err := srv.render.enqueue([]byte(`{}`), "image/png", farDeadline())
	if err != nil {
		t.Fatal(err)
	}
	renderRequestID(t, first.readFrame(t))
	first.cancel()
	requireDone(t, job)

	second := connectRenderClient(t, srv)
	next, err := srv.render.enqueue([]byte(`{}`), "image/png", farDeadline())
	if err != nil {
		t.Fatal(err)
	}
	if got := renderRequestID(t, second.readFrame(t)); got != next.id || got == job.id {
		t.Fatalf("reconnected stream received %q, want only new %q", got, next.id)
	}
}
