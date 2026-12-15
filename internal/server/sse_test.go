package server_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dbrmbota/excaly/internal/server"
)

func TestEventsFlushesConnectedFrameImmediately(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	startServing(srv)
	client := browserClient(t, srv)

	resp := openEventStream(t, t.Context(), srv, client.Jar)
	if got := resp.Header.Get("Content-Type"); !strings.HasPrefix(got, "text/event-stream") {
		t.Errorf("Content-Type = %q, want text/event-stream", got)
	}
	reader := bufio.NewReader(resp.Body)
	if frame := readSSEFrame(t, reader); frame != ": connected\n" {
		t.Errorf("first frame = %q, want connected comment", frame)
	}
	assertInitialNotesSSE(t, reader)
}

func TestHeadEventsReturnsHeadersWithoutBlocking(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	req := authorizedRequest(srv, http.MethodHead, "/api/events", nil)
	rec := withinTimeout(t, func() *httptest.ResponseRecorder { return serve(srv, req) })
	assertStatus(t, rec, http.StatusOK)
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/event-stream") {
		t.Errorf("Content-Type = %q, want text/event-stream", got)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("HEAD body = %q, want empty", rec.Body.String())
	}
}

func TestEventsSendsCompactedSceneEvent(t *testing.T) {
	file := openFile(t, validScene)
	broker := newBroker(file)
	srv := listen(t, file, broker)
	startServing(srv)
	client := browserClient(t, srv)
	resp := openEventStream(t, t.Context(), srv, client.Jar)
	reader := bufio.NewReader(resp.Body)
	readSSEFrame(t, reader)
	assertInitialNotesSSE(t, reader)

	saveDirect(t, file, 1, "{\n  \"type\": \"excalidraw\",\n  \"version\": 2,\n  \"elements\": [{\"id\": \"a\"}]\n}", false)
	broker.Publish(file.Snapshot())

	frame := readSSEFrame(t, reader)
	name, data := parseSSEFrame(frame)
	if name != "scene" {
		t.Fatalf("event = %q, want scene; frame %q", name, frame)
	}
	if strings.Count(frame, "data: ") != 1 {
		t.Errorf("data is not a single line: %q", frame)
	}
	var body fileBody
	if err := json.Unmarshal([]byte(data), &body); err != nil {
		t.Fatalf("data is not JSON: %v", err)
	}
	if body.Status != "ok" || body.Revision != 2 {
		t.Errorf("body = %+v, want ok revision 2", body)
	}
	assertJSONEqual(t, body.Content, []byte(validContent))
}

func TestEventsSendsInvalidEvent(t *testing.T) {
	file := openFile(t, validScene)
	broker := newBroker(file)
	srv := listen(t, file, broker)
	startServing(srv)
	client := browserClient(t, srv)
	resp := openEventStream(t, t.Context(), srv, client.Jar)
	reader := bufio.NewReader(resp.Body)
	readSSEFrame(t, reader)
	assertInitialNotesSSE(t, reader)

	if err := os.WriteFile(file.TargetPath(), []byte(invalidScene), 0o600); err != nil {
		t.Fatal(err)
	}
	state, changed := file.ReloadFromDisk()
	if !changed {
		t.Fatal("ReloadFromDisk() reported no change")
	}
	broker.Publish(state)

	name, data := parseSSEFrame(readSSEFrame(t, reader))
	if name != "invalid" {
		t.Fatalf("event = %q, want invalid", name)
	}
	var body fileBody
	if err := json.Unmarshal([]byte(data), &body); err != nil {
		t.Fatalf("data is not JSON: %v", err)
	}
	if body.Status != "invalid" || body.Revision != 2 || body.Error == "" || len(body.Content) != 0 {
		t.Errorf("body = %+v, want invalid revision 2 with error", body)
	}
}

func TestEventsSendsKeepaliveComments(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file), server.WithKeepaliveInterval(20*time.Millisecond))
	startServing(srv)
	client := browserClient(t, srv)
	resp := openEventStream(t, t.Context(), srv, client.Jar)
	reader := bufio.NewReader(resp.Body)
	readSSEFrame(t, reader)
	assertInitialNotesSSE(t, reader)

	if frame := readSSEFrame(t, reader); frame != ": keepalive\n" {
		t.Errorf("frame = %q, want keepalive comment", frame)
	}
}

func TestEventsFanOutToClientsAndCancelIndependently(t *testing.T) {
	file := openFile(t, validScene)
	broker := newBroker(file)
	srv := listen(t, file, broker)
	startServing(srv)
	client := browserClient(t, srv)

	ctxA, cancelA := context.WithCancel(t.Context())
	defer cancelA()
	respA := openEventStream(t, ctxA, srv, client.Jar)
	readerA := bufio.NewReader(respA.Body)
	readSSEFrame(t, readerA)
	assertInitialNotesSSE(t, readerA)
	respB := openEventStream(t, t.Context(), srv, client.Jar)
	readerB := bufio.NewReader(respB.Body)
	readSSEFrame(t, readerB)
	assertInitialNotesSSE(t, readerB)

	saveDirect(t, file, 1, validContent, false)
	broker.Publish(file.Snapshot())
	for name, reader := range map[string]*bufio.Reader{"A": readerA, "B": readerB} {
		if event, _ := parseSSEFrame(readSSEFrame(t, reader)); event != "scene" {
			t.Errorf("client %s event = %q, want scene", name, event)
		}
	}

	cancelA()
	saveDirect(t, file, 2, validScene, false)
	broker.Publish(file.Snapshot())
	if event, _ := parseSSEFrame(readSSEFrame(t, readerB)); event != "scene" {
		t.Errorf("client B event = %q after A cancelled, want scene", event)
	}
}

func TestShutdownClosesOpenStreamsAndServeReturnsNil(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	serveErr := startServing(srv)
	client := browserClient(t, srv)
	resp := openEventStream(t, t.Context(), srv, client.Jar)
	reader := bufio.NewReader(resp.Body)
	readSSEFrame(t, reader)
	assertInitialNotesSSE(t, reader)

	ctx, cancel := context.WithTimeout(t.Context(), sseTimeout)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown() error: %v", err)
	}
	if err := withinTimeout(t, func() error { _, err := io.Copy(io.Discard, resp.Body); return err }); err != nil {
		t.Errorf("open stream did not end cleanly: %v", err)
	}
	if err := withinTimeout(t, func() error { return <-serveErr }); err != nil {
		t.Errorf("Serve() = %v, want nil after Shutdown", err)
	}
}

func waitForTabs(t *testing.T, srv *server.Server, want int) {
	t.Helper()
	deadline := time.Now().Add(sseTimeout)
	for time.Now().Before(deadline) {
		if srv.Tabs() == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("Tabs() = %d, want %d", srv.Tabs(), want)
}

func TestTabsTracksLiveSSEConnectionsExcludingHEAD(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	startServing(srv)
	client := browserClient(t, srv)
	waitForTabs(t, srv, 0)

	// HEAD /api/events returns headers without registering a tab.
	req := authorizedRequest(srv, http.MethodHead, "/api/events", nil)
	assertStatus(t, serve(srv, req), http.StatusOK)
	waitForTabs(t, srv, 0)

	ctxA, cancelA := context.WithCancel(t.Context())
	defer cancelA()
	respA := openEventStream(t, ctxA, srv, client.Jar)
	readerA := bufio.NewReader(respA.Body)
	readSSEFrame(t, readerA)
	assertInitialNotesSSE(t, readerA)
	waitForTabs(t, srv, 1)

	// Health reports the live tab count.
	rec := serve(srv, bearerRequest(srv, http.MethodGet, "/api/health", nil))
	assertStatus(t, rec, http.StatusOK)
	var body healthBody
	decodeBody(t, rec, &body)
	if body.Tabs != 1 {
		t.Errorf("health tabs = %d, want 1", body.Tabs)
	}

	ctxB, cancelB := context.WithCancel(t.Context())
	defer cancelB()
	respB := openEventStream(t, ctxB, srv, client.Jar)
	readerB := bufio.NewReader(respB.Body)
	readSSEFrame(t, readerB)
	assertInitialNotesSSE(t, readerB)
	waitForTabs(t, srv, 2)

	cancelA()
	waitForTabs(t, srv, 1)
	cancelB()
	waitForTabs(t, srv, 0)
}
