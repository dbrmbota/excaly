package server_test

import (
	"bytes"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/dbrmbota/excaly/internal/server"
	filesync "github.com/dbrmbota/excaly/internal/sync"
)

func TestGetFileReturnsOKState(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	rec := serve(srv, authorizedRequest(srv, http.MethodGet, "/api/file", nil))
	assertStatus(t, rec, http.StatusOK)
	assertJSONHeaders(t, rec)
	var body fileBody
	decodeBody(t, rec, &body)
	if body.Status != "ok" || body.Revision != 1 || body.Error != "" || body.TestDebounceMs != nil {
		t.Fatalf("body = %+v", body)
	}
	assertJSONEqual(t, body.Content, []byte(validScene))
}

func TestGetFileReturnsInvalidState(t *testing.T) {
	file := openFile(t, invalidScene)
	srv := listen(t, file, newBroker(file))
	rec := serve(srv, authorizedRequest(srv, http.MethodGet, "/api/file", nil))
	assertStatus(t, rec, http.StatusOK)
	var body fileBody
	decodeBody(t, rec, &body)
	if body.Status != "invalid" || body.Revision != 1 || body.Error == "" || len(body.Content) != 0 {
		t.Fatalf("body = %+v", body)
	}
}

func TestGetFileIncludesTestDebounceMs(t *testing.T) {
	cases := []struct {
		name     string
		debounce time.Duration
		want     int64
	}{
		{"milliseconds", 250 * time.Millisecond, 250},
		{"sub-millisecond clamps to one", 500 * time.Microsecond, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file := openFile(t, validScene)
			srv := listen(t, file, newBroker(file), server.WithTestSaveDebounce(tc.debounce))
			rec := serve(srv, authorizedRequest(srv, http.MethodGet, "/api/file", nil))
			assertStatus(t, rec, http.StatusOK)
			var body fileBody
			decodeBody(t, rec, &body)
			if body.TestDebounceMs == nil || *body.TestDebounceMs != tc.want {
				t.Errorf("testDebounceMs = %v, want %d", body.TestDebounceMs, tc.want)
			}
		})
	}
}

func TestPutFileSavesAndPublishesState(t *testing.T) {
	file := openFile(t, validScene)
	broker := newBroker(file)
	updates, unsubscribe := broker.Subscribe()
	defer unsubscribe()
	srv := listen(t, file, broker)

	rec := serve(srv, saveRequest(srv, savePayload(1, validContent, false)))
	assertStatus(t, rec, http.StatusOK)
	assertJSONHeaders(t, rec)
	var body fileBody
	decodeBody(t, rec, &body)
	if body.Status != "ok" || body.Revision != 2 {
		t.Fatalf("body = %+v", body)
	}
	disk, err := os.ReadFile(file.TargetPath())
	if err != nil {
		t.Fatal(err)
	}
	assertJSONEqual(t, disk, []byte(validContent))

	state := withinTimeout(t, func() filesync.State { return <-updates })
	if state.Status != filesync.StatusOK || state.Revision != 2 {
		t.Errorf("published state = %+v, want ok revision 2", state)
	}
}

func TestPutFileRejectsNonJSONContentType(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	req := saveRequest(srv, savePayload(1, validContent, false))
	req.Header.Set("Content-Type", "text/plain")
	rec := serve(srv, req)
	assertStatus(t, rec, http.StatusUnsupportedMediaType)
	assertErrorBody(t, rec, "content type must be application/json")
}

func TestPutFileAcceptsJSONContentTypeWithCharset(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	req := saveRequest(srv, savePayload(1, validContent, false))
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	assertStatus(t, serve(srv, req), http.StatusOK)
}

func TestPutFileRejectsOversizedBody(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file), server.WithMaxBodyBytes(64))
	rec := serve(srv, saveRequest(srv, savePayload(1, validContent, false)))
	assertStatus(t, rec, http.StatusRequestEntityTooLarge)
	assertErrorBody(t, rec, "request body too large")
}

func TestPutFileRejectsOversizedTrailingData(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file), server.WithMaxBodyBytes(128))
	body := savePayload(1, validContent, false) + "\n" + strings.Repeat(" ", 256)
	rec := serve(srv, saveRequest(srv, body))
	assertStatus(t, rec, http.StatusRequestEntityTooLarge)
	assertErrorBody(t, rec, "request body too large")
}

func TestPutFileRejectsMalformedBodies(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"truncated JSON", `{"baseRevision":1,`},
		{"trailing data", savePayload(1, validContent, false) + `{}`},
		{"zero baseRevision", savePayload(0, validContent, false)},
		{"negative baseRevision", savePayload(-1, validContent, false)},
		{"missing baseRevision", `{"content":{"elements":[]}}`},
		{"missing content", `{"baseRevision":1}`},
		{"array content", `{"baseRevision":1,"content":[1]}`},
		{"string content", `{"baseRevision":1,"content":"scene"}`},
		{"null content", `{"baseRevision":1,"content":null}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file := openFile(t, validScene)
			srv := listen(t, file, newBroker(file))
			rec := serve(srv, saveRequest(srv, tc.body))
			assertStatus(t, rec, http.StatusBadRequest)
			var body errorBody
			decodeBody(t, rec, &body)
			if body.Error == "" {
				t.Error("error message is empty")
			}
		})
	}
}

func TestPutFileReturnsConflictForStaleRevision(t *testing.T) {
	file := openFile(t, validScene)
	broker := newBroker(file)
	saveDirect(t, file, 1, validContent, false)
	updates, unsubscribe := broker.Subscribe()
	defer unsubscribe()
	srv := listen(t, file, broker, server.WithTestSaveDebounce(250*time.Millisecond))

	rec := serve(srv, saveRequest(srv, savePayload(1, validScene, false)))
	assertStatus(t, rec, http.StatusConflict)
	var body fileBody
	decodeBody(t, rec, &body)
	if body.Status != "ok" || body.Revision != 2 || len(body.Content) == 0 || body.TestDebounceMs != nil {
		t.Fatalf("body = %+v", body)
	}
	state := withinTimeout(t, func() filesync.State { return <-updates })
	if state.Revision != 2 {
		t.Errorf("published revision = %d, want 2", state.Revision)
	}
}

func TestPutFileReturnsConflictForPreSaveDiskChange(t *testing.T) {
	file := openFile(t, validScene)
	broker := newBroker(file)
	updates, unsubscribe := broker.Subscribe()
	defer unsubscribe()
	if err := os.WriteFile(file.TargetPath(), []byte(validContent), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := listen(t, file, broker)

	rec := serve(srv, saveRequest(srv, savePayload(1, validScene, false)))
	assertStatus(t, rec, http.StatusConflict)
	var body fileBody
	decodeBody(t, rec, &body)
	if body.Status != "ok" || body.Revision != 2 {
		t.Fatalf("body = %+v", body)
	}
	assertJSONEqual(t, body.Content, []byte(validContent))
	state := withinTimeout(t, func() filesync.State { return <-updates })
	if state.Revision != 2 {
		t.Errorf("published revision = %d, want 2", state.Revision)
	}
}

func TestPutFileReturnsConflictForInvalidWithoutForce(t *testing.T) {
	file := openFile(t, invalidScene)
	srv := listen(t, file, newBroker(file))
	rec := serve(srv, saveRequest(srv, savePayload(1, validContent, false)))
	assertStatus(t, rec, http.StatusConflict)
	var body fileBody
	decodeBody(t, rec, &body)
	if body.Status != "invalid" || body.Revision != 1 || body.Error == "" || len(body.Content) != 0 {
		t.Fatalf("body = %+v", body)
	}
}

func TestPutFileReturnsConflictForForceOnValidFile(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	rec := serve(srv, saveRequest(srv, savePayload(1, validContent, true)))
	assertStatus(t, rec, http.StatusConflict)
	var body fileBody
	decodeBody(t, rec, &body)
	if body.Status != "ok" || body.Revision != 1 {
		t.Fatalf("body = %+v", body)
	}
}

func TestPutFileReturnsConflictForStaleForce(t *testing.T) {
	file := openFile(t, invalidScene)
	srv := listen(t, file, newBroker(file))
	rec := serve(srv, saveRequest(srv, savePayload(2, validContent, true)))
	assertStatus(t, rec, http.StatusConflict)
	var body fileBody
	decodeBody(t, rec, &body)
	if body.Status != "invalid" || body.Revision != 1 {
		t.Fatalf("body = %+v", body)
	}
}

func TestPutFileRecoversInvalidFileWithForce(t *testing.T) {
	file := openFile(t, invalidScene)
	broker := newBroker(file)
	updates, unsubscribe := broker.Subscribe()
	defer unsubscribe()
	srv := listen(t, file, broker)

	rec := serve(srv, saveRequest(srv, savePayload(1, validContent, true)))
	assertStatus(t, rec, http.StatusOK)
	var body fileBody
	decodeBody(t, rec, &body)
	if body.Status != "ok" || body.Revision != 2 {
		t.Fatalf("body = %+v", body)
	}
	disk, err := os.ReadFile(file.TargetPath())
	if err != nil {
		t.Fatal(err)
	}
	assertJSONEqual(t, disk, []byte(validContent))
	state := withinTimeout(t, func() filesync.State { return <-updates })
	if state.Status != filesync.StatusOK || state.Revision != 2 {
		t.Errorf("published state = %+v, want ok revision 2", state)
	}
}

func TestPutFileReturnsInternalErrorForReadOnlyDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permissions")
	}
	dir := t.TempDir()
	file := openSceneFile(t, dir, validScene)
	//nolint:gosec // G302: a read-only directory is the fixture under test
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	//nolint:gosec // G302: restore write access so t.TempDir cleanup can remove the directory
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelError}))
	srv := listen(t, file, newBroker(file), server.WithLogger(logger))
	rec := serve(srv, saveRequest(srv, savePayload(1, validContent, false)))
	assertStatus(t, rec, http.StatusInternalServerError)
	assertErrorBody(t, rec, "failed to save file")
	if !strings.Contains(logs.String(), "level=ERROR") {
		t.Errorf("no ERROR log record; logs: %q", logs.String())
	}
}

func TestAPIRoutesReturnMethodNotAllowed(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	cases := []struct {
		method string
		path   string
	}{
		{http.MethodPut, "/api/events"},
		{http.MethodPost, "/api/file"},
		{http.MethodDelete, "/api/file"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			req := authorizedRequest(srv, tc.method, tc.path, nil)
			req.Header.Set("Origin", "http://"+srv.Addr())
			rec := serve(srv, req)
			assertStatus(t, rec, http.StatusMethodNotAllowed)
			if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
				t.Errorf("Content-Type = %q", got)
			}
		})
	}
}

func TestUnknownAPIPathReturnsJSONNotFound(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	rec := serve(srv, authorizedRequest(srv, http.MethodGet, "/api/nope", nil))
	assertStatus(t, rec, http.StatusNotFound)
	assertJSONHeaders(t, rec)
	assertErrorBody(t, rec, "not found")
}

func TestStaticAssetsServeWithNosniff(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	rec := serve(srv, authorizedRequest(srv, http.MethodGet, "/assets/app.js", nil))
	assertStatus(t, rec, http.StatusOK)
	if got := rec.Body.String(); got != "console.log('excaly')" {
		t.Errorf("body = %q", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q", got)
	}
}

func TestStaticIndexIsServedWithoutRedirectAndNoCache(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	for _, path := range []string{"/", "/index.html"} {
		t.Run(path, func(t *testing.T) {
			rec := serve(srv, authorizedRequest(srv, http.MethodGet, path, nil))
			assertStatus(t, rec, http.StatusOK)
			if !strings.Contains(rec.Body.String(), "excaly") {
				t.Errorf("body does not contain index.html: %q", rec.Body.String())
			}
			if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
				t.Errorf("Cache-Control = %q, want no-cache", got)
			}
			if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
				t.Errorf("X-Content-Type-Options = %q", got)
			}
		})
	}
}

func TestStaticUnknownPathsAreNotFoundWithoutSPAFallback(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	for _, path := range []string{"/missing.html", "/assets/", "/assets/missing.js"} {
		t.Run(path, func(t *testing.T) {
			rec := serve(srv, authorizedRequest(srv, http.MethodGet, path, nil))
			assertStatus(t, rec, http.StatusNotFound)
			if strings.Contains(rec.Body.String(), "<title>excaly</title>") {
				t.Error("SPA fallback served index.html")
			}
		})
	}
}

func TestAPIOnlyModeReturns503ForStaticAndServesAPI(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file), server.WithAPIOnly(), server.WithStaticFS(fstest.MapFS{}))

	rec := serve(srv, authorizedRequest(srv, http.MethodGet, "/", nil))
	assertStatus(t, rec, http.StatusServiceUnavailable)
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
		t.Errorf("Content-Type = %q, want text/plain", got)
	}
	if got := rec.Body.String(); got != "frontend assets disabled (API-only mode)\n" {
		t.Errorf("body = %q", got)
	}

	assertStatus(t, serve(srv, authorizedRequest(srv, http.MethodGet, "/api/file", nil)), http.StatusOK)
	assertStatus(t, serve(srv, request(srv, http.MethodGet, "/?token="+srv.Token(), nil)), http.StatusFound)
}
