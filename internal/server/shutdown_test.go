package server_test

import (
	"net/http"
	"testing"

	"github.com/dbrmbota/excaly/internal/server"
)

func assertNotShutdownRequested(t *testing.T, srv *server.Server) {
	t.Helper()
	select {
	case <-srv.ShutdownRequested():
		t.Fatal("ShutdownRequested() closed, want open")
	default:
	}
}

func TestShutdownReturns202AndClosesChannel(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	assertNotShutdownRequested(t, srv)

	rec := serve(srv, bearerRequest(srv, http.MethodPost, "/api/control/shutdown", nil))
	assertStatus(t, rec, http.StatusAccepted)
	assertJSONHeaders(t, rec)
	var body struct {
		Status string `json:"status"`
	}
	decodeBody(t, rec, &body)
	if body.Status != "shutting_down" {
		t.Errorf("status = %q, want shutting_down", body.Status)
	}
	select {
	case <-srv.ShutdownRequested():
	default:
		t.Fatal("ShutdownRequested() not closed after POST /api/control/shutdown")
	}

	// Idempotent: a second request still returns 202 and does not panic.
	rec = serve(srv, bearerRequest(srv, http.MethodPost, "/api/control/shutdown", nil))
	assertStatus(t, rec, http.StatusAccepted)
}

func TestShutdownRequiresBearerAndRejectsOrigin(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))

	cases := []struct {
		name string
		req  func() *http.Request
		want int
	}{
		{"no auth", func() *http.Request { return request(srv, http.MethodPost, "/api/control/shutdown", nil) }, http.StatusUnauthorized},
		{"cookie only", func() *http.Request { return authorizedRequest(srv, http.MethodPost, "/api/control/shutdown", nil) }, http.StatusUnauthorized},
		{"wrong bearer", func() *http.Request {
			req := request(srv, http.MethodPost, "/api/control/shutdown", nil)
			req.Header.Set("Authorization", "Bearer wrong")
			return req
		}, http.StatusUnauthorized},
		{"matching origin", func() *http.Request {
			req := bearerRequest(srv, http.MethodPost, "/api/control/shutdown", nil)
			req.Header.Set("Origin", "http://"+srv.Addr())
			return req
		}, http.StatusForbidden},
		{"empty origin", func() *http.Request {
			req := bearerRequest(srv, http.MethodPost, "/api/control/shutdown", nil)
			req.Header["Origin"] = []string{""}
			return req
		}, http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertStatus(t, serve(srv, tc.req()), tc.want)
			assertNotShutdownRequested(t, srv)
		})
	}
}
