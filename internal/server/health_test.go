package server_test

import (
	"io"
	"net/http"
	"testing"

	"github.com/dbrmbota/excaly/internal/server"
)

type healthBody struct {
	Status   string `json:"status"`
	FilePath string `json:"filePath"`
	Revision int64  `json:"revision"`
	Tabs     int    `json:"tabs"`
}

func bearerRequest(srv *server.Server, method, path string, body io.Reader) *http.Request {
	req := request(srv, method, path, body)
	req.Header.Set("Authorization", "Bearer "+srv.Token())
	return req
}

func TestHealthReturnsPayload(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))

	rec := serve(srv, bearerRequest(srv, http.MethodGet, "/api/health", nil))
	assertStatus(t, rec, http.StatusOK)
	assertJSONHeaders(t, rec)
	var body healthBody
	decodeBody(t, rec, &body)
	if body.Status != "ok" || body.FilePath != file.TargetPath() || body.Revision != 1 || body.Tabs != 0 {
		t.Errorf("health = %+v, want ok %q rev 1 tabs 0", body, file.TargetPath())
	}

	saveDirect(t, file, 1, validContent, false)
	rec = serve(srv, bearerRequest(srv, http.MethodGet, "/api/health", nil))
	assertStatus(t, rec, http.StatusOK)
	decodeBody(t, rec, &body)
	if body.Revision != 2 {
		t.Errorf("health after save revision = %d, want 2", body.Revision)
	}
}

func TestHealthRequiresBearerAndIgnoresCookie(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))

	cases := []struct {
		name string
		req  func() *http.Request
	}{
		{"no auth", func() *http.Request { return request(srv, http.MethodGet, "/api/health", nil) }},
		{"cookie only", func() *http.Request { return authorizedRequest(srv, http.MethodGet, "/api/health", nil) }},
		{"wrong bearer", func() *http.Request {
			req := request(srv, http.MethodGet, "/api/health", nil)
			req.Header.Set("Authorization", "Bearer wrong")
			return req
		}},
		{"wrong scheme", func() *http.Request {
			req := request(srv, http.MethodGet, "/api/health", nil)
			req.Header.Set("Authorization", "Token "+srv.Token())
			return req
		}},
		{"duplicate authorization", func() *http.Request {
			req := request(srv, http.MethodGet, "/api/health", nil)
			req.Header["Authorization"] = []string{"Bearer " + srv.Token(), "Bearer " + srv.Token()}
			return req
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := serve(srv, tc.req())
			assertStatus(t, rec, http.StatusUnauthorized)
			assertErrorBody(t, rec, "unauthorized")
		})
	}

	// Bearer alone does not authenticate browser routes.
	assertStatus(t, serve(srv, bearerRequest(srv, http.MethodGet, "/api/file", nil)), http.StatusUnauthorized)
}

func TestControlNotFoundAndMethodNotAllowed(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))

	cases := []struct {
		method string
		path   string
		want   int
		msg    string
	}{
		{http.MethodPost, "/api/health", http.StatusMethodNotAllowed, "method not allowed"},
		{http.MethodGet, "/api/control/shutdown", http.StatusMethodNotAllowed, "method not allowed"},
		{http.MethodGet, "/api/control", http.StatusNotFound, "not found"},
		{http.MethodGet, "/api/control/", http.StatusNotFound, "not found"},
		{http.MethodPost, "/api/control/unknown", http.StatusNotFound, "not found"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			rec := serve(srv, bearerRequest(srv, tc.method, tc.path, nil))
			assertStatus(t, rec, tc.want)
			assertJSONHeaders(t, rec)
			assertErrorBody(t, rec, tc.msg)
		})
	}

	// Paths below /api/health are not control paths: they stay on the browser mux.
	assertStatus(t, serve(srv, bearerRequest(srv, http.MethodGet, "/api/health/extra", nil)), http.StatusUnauthorized)
	assertStatus(t, serve(srv, authorizedRequest(srv, http.MethodGet, "/api/health/extra", nil)), http.StatusNotFound)
}
