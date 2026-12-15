package server_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dbrmbota/excaly/internal/review"
	"github.com/dbrmbota/excaly/internal/server"
)

func notesPostRequest(srv *server.Server, body string) *http.Request {
	req := authorizedRequest(srv, http.MethodPost, "/api/notes", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://"+srv.Addr())
	return req
}

func notesDeleteRequest(srv *server.Server, id string) *http.Request {
	req := authorizedRequest(srv, http.MethodDelete, "/api/notes/"+id, nil)
	req.Header.Set("Origin", "http://"+srv.Addr())
	return req
}

func TestNotesRouteMatrixLimitsAndIsolation(t *testing.T) {
	t.Setenv("EXCALY_CACHE_DIR", filepath.Join(t.TempDir(), "cache"))
	file := openFile(t, validScene)
	initialDiagram, err := os.ReadFile(file.TargetPath())
	if err != nil {
		t.Fatal(err)
	}
	store, err := review.NewStore(file.TargetPath(), "")
	if err != nil {
		t.Fatal(err)
	}
	svc := review.NewService(store)
	srv := listen(t, file, newBroker(file), server.WithReviewService(svc))

	assertStatus(t, serve(srv, request(srv, http.MethodGet, "/api/notes", nil)), http.StatusUnauthorized)
	unauthPost := request(srv, http.MethodPost, "/api/notes", strings.NewReader(`{"elementIds":["a"],"body":"hi"}`))
	unauthPost.Header.Set("Origin", "http://"+srv.Addr())
	assertStatus(t, serve(srv, unauthPost), http.StatusUnauthorized)
	assertStatus(t, serve(srv, authorizedRequest(srv, http.MethodPost, "/api/notes", strings.NewReader(`{"elementIds":["a"],"body":"hi"}`))), http.StatusForbidden)
	assertStatus(t, serve(srv, authorizedRequest(srv, http.MethodDelete, "/api/notes/abc", nil)), http.StatusForbidden)

	badHost := authorizedRequest(srv, http.MethodGet, "/api/notes", nil)
	badHost.Host = "evil.example:80"
	assertStatus(t, serve(srv, badHost), http.StatusForbidden)

	for _, tc := range []struct {
		method string
		path   string
		want   int
	}{
		{http.MethodPut, "/api/notes", http.StatusMethodNotAllowed},
		{http.MethodDelete, "/api/notes", http.StatusMethodNotAllowed},
		{http.MethodPatch, "/api/notes", http.StatusMethodNotAllowed},
		{http.MethodGet, "/api/notes/id1", http.StatusMethodNotAllowed},
		{http.MethodPost, "/api/notes/id1", http.StatusMethodNotAllowed},
		{http.MethodPut, "/api/notes/id1", http.StatusMethodNotAllowed},
		{http.MethodDelete, "/api/notes/", http.StatusNotFound},
		{http.MethodGet, "/api/notes/id1/extra", http.StatusNotFound},
	} {
		req := authorizedRequest(srv, tc.method, tc.path, nil)
		req.Header.Set("Origin", "http://"+srv.Addr())
		rec := serve(srv, req)
		assertStatus(t, rec, tc.want)
		assertJSONHeaders(t, rec)
	}

	getRec := serve(srv, authorizedRequest(srv, http.MethodGet, "/api/notes", nil))
	assertStatus(t, getRec, http.StatusOK)
	assertJSONHeaders(t, getRec)
	assertJSONEqual(t, getRec.Body.Bytes(), []byte(`{"notes":[]}`))

	headRec := serve(srv, authorizedRequest(srv, http.MethodHead, "/api/notes", nil))
	assertStatus(t, headRec, http.StatusOK)
	if headRec.Body.Len() != 0 {
		t.Errorf("HEAD /api/notes body = %q, want empty", headRec.Body.String())
	}

	plainReq := notesPostRequest(srv, `{"elementIds":["a"],"body":"hi"}`)
	plainReq.Header.Set("Content-Type", "text/plain")
	assertStatus(t, serve(srv, plainReq), http.StatusUnsupportedMediaType)

	tooLarge := `{"elementIds":["a"],"body":"` + strings.Repeat("x", 64<<10) + `"}`
	assertStatus(t, serve(srv, notesPostRequest(srv, tooLarge)), http.StatusRequestEntityTooLarge)

	for _, bad := range []string{
		"{",
		"[]",
		`"str"`,
		"null",
		`{"elementIds":["a"],"body":"ok"}{}`,
		`{"elementIds":[],"body":"ok"}`,
		`{"elementIds":[" "],"body":"ok"}`,
		`{"elementIds":["a"],"body":"   "}`,
	} {
		rec := serve(srv, notesPostRequest(srv, bad))
		assertStatus(t, rec, http.StatusBadRequest)
		assertJSONHeaders(t, rec)
	}

	postReq := notesPostRequest(srv, `{"elementIds":["el-1","el-1","el-2"],"body":"  check spacing  "}`)
	postReq.Header.Set("Content-Type", "application/json; charset=utf-8")
	postRec := serve(srv, postReq)
	assertStatus(t, postRec, http.StatusCreated)
	assertJSONHeaders(t, postRec)
	var created review.Note
	decodeBody(t, postRec, &created)
	if created.ID == "" || created.Body != "  check spacing  " || !reflect.DeepEqual(created.ElementIDs, []string{"el-1", "el-2"}) {
		t.Fatalf("created note = %+v", created)
	}

	getRec2 := serve(srv, authorizedRequest(srv, http.MethodGet, "/api/notes", nil))
	assertStatus(t, getRec2, http.StatusOK)
	var list struct {
		Notes []review.Note `json:"notes"`
	}
	decodeBody(t, getRec2, &list)
	if len(list.Notes) != 1 || list.Notes[0].ID != created.ID {
		t.Fatalf("GET /api/notes = %+v", list)
	}

	assertStatus(t, serve(srv, notesDeleteRequest(srv, "unknown-id")), http.StatusNotFound)
	delRec := serve(srv, notesDeleteRequest(srv, created.ID))
	assertStatus(t, delRec, http.StatusNoContent)
	if got := delRec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("DELETE Cache-Control = %q, want no-store", got)
	}

	if err := os.WriteFile(store.Path(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, rec := range []*http.Request{
		authorizedRequest(srv, http.MethodGet, "/api/notes", nil),
		notesPostRequest(srv, `{"elementIds":["a"],"body":"ok"}`),
		notesDeleteRequest(srv, "any"),
	} {
		r := serve(srv, rec)
		assertStatus(t, r, http.StatusServiceUnavailable)
		assertErrorBody(t, r, "notes unavailable")
		if strings.Contains(r.Body.String(), store.Path()) {
			t.Errorf("browser error leaked local path: %s", r.Body.String())
		}
	}
	assertStatus(t, serve(srv, authorizedRequest(srv, http.MethodGet, "/api/file", nil)), http.StatusOK)

	if err := os.Remove(store.Path()); err != nil {
		t.Fatal(err)
	}
	svc.Close()
	assertStatus(t, serve(srv, authorizedRequest(srv, http.MethodGet, "/api/notes", nil)), http.StatusServiceUnavailable)

	afterDiagram, err := os.ReadFile(file.TargetPath())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(afterDiagram, initialDiagram) || file.Snapshot().Revision != 1 {
		t.Errorf("diagram mutated or revision changed (%d)", file.Snapshot().Revision)
	}
}

func readNotesSSE(t *testing.T, r *bufio.Reader) (notes []review.Note, errMsg string) {
	t.Helper()
	frame := readSSEFrame(t, r)
	name, data := parseSSEFrame(frame)
	if name != "notes" {
		t.Fatalf("SSE event = %q, want notes; frame: %q", name, frame)
	}
	var payload struct {
		Notes []review.Note `json:"notes"`
		Error string        `json:"error"`
	}
	if err := json.Unmarshal([]byte(data), &payload); err != nil {
		t.Fatalf("decode notes SSE %q: %v", data, err)
	}
	return payload.Notes, payload.Error
}

func TestNotesSSERealWatcherSnapshotsRecoveryReconnectAndTabs(t *testing.T) {
	t.Setenv("EXCALY_CACHE_DIR", filepath.Join(t.TempDir(), "cache"))
	file := openFile(t, validScene)
	store, err := review.NewStore(file.TargetPath(), "")
	if err != nil {
		t.Fatal(err)
	}
	svc := review.NewService(store)
	srv := listen(t, file, newBroker(file), server.WithReviewService(svc))
	startServing(srv)
	client := browserClient(t, srv)

	if info, err := os.Stat(filepath.Dir(store.Path())); err != nil || !info.IsDir() {
		t.Fatalf("managed notes dir missing before stream: %v, %v", info, err)
	}

	ctxA, cancelA := context.WithCancel(t.Context())
	defer cancelA()
	respA := openEventStream(t, ctxA, srv, client.Jar)
	readerA := bufio.NewReader(respA.Body)
	if frame := readSSEFrame(t, readerA); frame != ": connected\n" {
		t.Fatalf("first frame = %q, want connected", frame)
	}
	initNotes, initErr := readNotesSSE(t, readerA)
	if initErr != "" || initNotes == nil || len(initNotes) != 0 {
		t.Fatalf("initial notes = %+v, err=%q; want empty non-nil", initNotes, initErr)
	}

	postReq, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL()+"api/notes", strings.NewReader(`{"elementIds":["a"],"body":"first"}`))
	if err != nil {
		t.Fatal(err)
	}
	postReq.Header.Set("Content-Type", "application/json")
	postReq.Header.Set("Origin", "http://"+srv.Addr())
	postRec, err := client.Do(postReq)
	if err != nil {
		t.Fatal(err)
	}
	var created review.Note
	if err := json.NewDecoder(postRec.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	_ = postRec.Body.Close()

	notesA, errA := readNotesSSE(t, readerA)
	if errA != "" || len(notesA) != 1 || notesA[0].ID != created.ID {
		t.Fatalf("Tab A after POST = %+v, %q; want [%s]", notesA, errA, created.ID)
	}

	respB := openEventStream(t, t.Context(), srv, client.Jar)
	readerB := bufio.NewReader(respB.Body)
	readSSEFrame(t, readerB)
	notesB, errB := readNotesSSE(t, readerB)
	if errB != "" || len(notesB) != 1 || notesB[0].ID != created.ID {
		t.Fatalf("Tab B initial = %+v, %q; want [%s]", notesB, errB, created.ID)
	}

	delReq, err := http.NewRequestWithContext(t.Context(), http.MethodDelete, srv.URL()+"api/notes/"+created.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	delReq.Header.Set("Origin", "http://"+srv.Addr())
	delResp, err := client.Do(delReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = delResp.Body.Close()
	if delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE status = %d, want 204", delResp.StatusCode)
	}

	notesA, errA = readNotesSSE(t, readerA)
	notesB, errB = readNotesSSE(t, readerB)
	if errA != "" || len(notesA) != 0 || errB != "" || len(notesB) != 0 {
		t.Fatalf("after DELETE A=%+v(%q) B=%+v(%q), want empty", notesA, errA, notesB, errB)
	}

	cancelA()
	if err := os.WriteFile(store.Path(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	corruptNotes, corruptErr := readNotesSSE(t, readerB)
	if corruptErr != "notes unavailable" || corruptNotes != nil {
		t.Fatalf("corrupt SSE = notes:%+v err:%q, want nil / notes unavailable", corruptNotes, corruptErr)
	}

	saveReq, err := http.NewRequestWithContext(t.Context(), http.MethodPut, srv.URL()+"api/file", strings.NewReader(savePayload(1, validContent, false)))
	if err != nil {
		t.Fatal(err)
	}
	saveReq.Header.Set("Content-Type", "application/json")
	saveReq.Header.Set("Origin", "http://"+srv.Addr())
	saveResp, err := client.Do(saveReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = saveResp.Body.Close()
	if saveResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/file while notes broken = %d, want 200", saveResp.StatusCode)
	}
	if name, _ := parseSSEFrame(readSSEFrame(t, readerB)); name != "scene" {
		t.Fatalf("expected scene event during broken notes, got %q", name)
	}

	if err := os.Remove(store.Path()); err != nil {
		t.Fatal(err)
	}
	recNotes, recErr := readNotesSSE(t, readerB)
	if recErr != "" || recNotes == nil || len(recNotes) != 0 {
		t.Fatalf("recovered SSE = %+v, %q; want empty", recNotes, recErr)
	}

	respC := openEventStream(t, t.Context(), srv, client.Jar)
	readerC := bufio.NewReader(respC.Body)
	readSSEFrame(t, readerC)
	notesC, errC := readNotesSSE(t, readerC)
	if errC != "" || notesC == nil || len(notesC) != 0 {
		t.Fatalf("Tab C reconnect = %+v, %q; want empty", notesC, errC)
	}
	assertNoSSEFrame(t, readerB, 150*time.Millisecond)
}
