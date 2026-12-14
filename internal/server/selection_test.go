package server_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/dbrmbota/excaly/internal/selection"
	"github.com/dbrmbota/excaly/internal/server"
)

func selectionRequest(srv *server.Server, body string) *http.Request {
	req := authorizedRequest(srv, http.MethodPost, "/api/selection", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://"+srv.Addr())
	return req
}

func TestGetSelectionDefaultEmpty(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))

	rec := serve(srv, bearerRequest(srv, http.MethodGet, "/api/control/selection", nil))
	assertStatus(t, rec, http.StatusOK)
	assertJSONHeaders(t, rec)
	assertJSONEqual(t, rec.Body.Bytes(), []byte(`{"selectedElementIds":[],"viewport":null}`))
}

func TestSelectionPostGetRoundTrip(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))

	// Populated viewport, unsorted + duplicate IDs, -0 coordinate.
	rec := serve(srv, selectionRequest(srv, `{
		"selectedElementIds": ["node-b", "node-a", "node-b"],
		"viewport": {"x": -0, "y": -40, "width": 1200, "height": 800, "zoom": 1.25}
	}`))
	assertStatus(t, rec, http.StatusNoContent)
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("204 body = %q, want empty", rec.Body.String())
	}

	getRec := serve(srv, bearerRequest(srv, http.MethodGet, "/api/control/selection", nil))
	assertStatus(t, getRec, http.StatusOK)
	assertJSONHeaders(t, getRec)
	var got selection.State
	decodeBody(t, getRec, &got)
	want := selection.State{
		SelectedElementIDs: []string{"node-a", "node-b"},
		Viewport:           &selection.Viewport{X: 0, Y: -40, Width: 1200, Height: 800, Zoom: 1.25},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if math.Signbit(got.Viewport.X) {
		t.Errorf("viewport.x preserved negative zero")
	}

	// Last-writer-wins overwrite with empty selection and omitted viewport.
	rec = serve(srv, selectionRequest(srv, `{"selectedElementIds":[]}`))
	assertStatus(t, rec, http.StatusNoContent)

	getRec = serve(srv, bearerRequest(srv, http.MethodGet, "/api/control/selection", nil))
	assertStatus(t, getRec, http.StatusOK)
	assertJSONEqual(t, getRec.Body.Bytes(), []byte(`{"selectedElementIds":[],"viewport":null}`))
}

func TestSelectionPostAcceptsJSONCharset(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	req := selectionRequest(srv, `{"selectedElementIds":["a"],"viewport":{"x":0,"y":0,"width":0,"height":0,"zoom":1}}`)
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	assertStatus(t, serve(srv, req), http.StatusNoContent)
}

func TestSelectionPostValidation(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))

	t.Run("415 unsupported media type", func(t *testing.T) {
		for _, ct := range []string{"", "text/plain", "multipart/form-data"} {
			req := selectionRequest(srv, `{"selectedElementIds":[]}`)
			if ct == "" {
				req.Header.Del("Content-Type")
			} else {
				req.Header.Set("Content-Type", ct)
			}
			rec := serve(srv, req)
			assertStatus(t, rec, http.StatusUnsupportedMediaType)
			assertErrorBody(t, rec, "content type must be application/json")
		}
	})

	t.Run("413 body over 64 KiB", func(t *testing.T) {
		oversized := `{"selectedElementIds":["` + strings.Repeat("a", 65<<10) + `"]}`
		rec := serve(srv, selectionRequest(srv, oversized))
		assertStatus(t, rec, http.StatusRequestEntityTooLarge)
		assertErrorBody(t, rec, "request body too large")
	})

	t.Run("413 oversized trailing whitespace", func(t *testing.T) {
		oversized := `{"selectedElementIds":[]}` + strings.Repeat(" ", 65<<10)
		rec := serve(srv, selectionRequest(srv, oversized))
		assertStatus(t, rec, http.StatusRequestEntityTooLarge)
		assertErrorBody(t, rec, "request body too large")
	})

	tooMany := `{"selectedElementIds":[` + strings.Repeat(`"a",`, 10_000) + `"a"]}`

	badCases := []struct {
		name string
		body string
	}{
		{"empty body", ""},
		{"truncated JSON", `{"selectedElementIds":[`},
		{"trailing JSON", `{"selectedElementIds":[]}{}`},
		{"null body", "null"},
		{"array body", "[]"},
		{"missing selectedElementIds", `{"viewport":{"x":0,"y":0,"width":10,"height":10,"zoom":1}}`},
		{"null selectedElementIds", `{"selectedElementIds":null}`},
		{"non-string element id", `{"selectedElementIds":[123]}`},
		{"empty string element id", `{"selectedElementIds":["ok",""]}`},
		{"over 10000 ids", tooMany},
		{"viewport negative width", `{"selectedElementIds":[],"viewport":{"x":0,"y":0,"width":-1,"height":10,"zoom":1}}`},
		{"viewport negative height", `{"selectedElementIds":[],"viewport":{"x":0,"y":0,"width":10,"height":-1,"zoom":1}}`},
		{"viewport zero zoom", `{"selectedElementIds":[],"viewport":{"x":0,"y":0,"width":10,"height":10,"zoom":0}}`},
		{"viewport negative zoom", `{"selectedElementIds":[],"viewport":{"x":0,"y":0,"width":10,"height":10,"zoom":-0.5}}`},
		{"viewport missing zoom", `{"selectedElementIds":[],"viewport":{"x":0,"y":0,"width":10,"height":10}}`},
		{"viewport overflow float", `{"selectedElementIds":[],"viewport":{"x":1e500,"y":0,"width":10,"height":10,"zoom":1}}`},
	}
	for _, tc := range badCases {
		t.Run("400 "+tc.name, func(t *testing.T) {
			rec := serve(srv, selectionRequest(srv, tc.body))
			assertStatus(t, rec, http.StatusBadRequest)
			var body errorBody
			decodeBody(t, rec, &body)
			if body.Error == "" {
				t.Error("expected non-empty error message")
			}
		})
	}
}

func TestSelectionSecurityMatrix(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	goodOrigin := "http://" + srv.Addr()
	port := portOf(t, srv)

	// Host checks on both endpoints.
	for _, host := range []string{"localhost:" + port, "[::1]:" + port, "127.0.0.1:1"} {
		postReq := selectionRequest(srv, `{"selectedElementIds":[]}`)
		postReq.Host = host
		assertStatus(t, serve(srv, postReq), http.StatusForbidden)

		getReq := bearerRequest(srv, http.MethodGet, "/api/control/selection", nil)
		getReq.Host = host
		assertStatus(t, serve(srv, getReq), http.StatusForbidden)
	}

	// Origin checks on POST /api/selection.
	badOrigins := [][]string{
		nil,
		{"http://evil.example"},
		{"null"},
		{""},
		{goodOrigin, goodOrigin},
	}
	for _, origins := range badOrigins {
		req := authorizedRequest(srv, http.MethodPost, "/api/selection", strings.NewReader(`{"selectedElementIds":[]}`))
		req.Header.Set("Content-Type", "application/json")
		if origins != nil {
			req.Header["Origin"] = origins
		}
		assertStatus(t, serve(srv, req), http.StatusForbidden)
	}

	// Origin checks on GET /api/control/selection (reject any Origin, even matching).
	for _, origins := range [][]string{{goodOrigin}, {"http://evil.example"}, {""}, {goodOrigin, goodOrigin}} {
		req := bearerRequest(srv, http.MethodGet, "/api/control/selection", nil)
		req.Header["Origin"] = origins
		rec := serve(srv, req)
		assertStatus(t, rec, http.StatusForbidden)
		assertErrorBody(t, rec, "forbidden origin")
	}

	// Cookie auth on POST /api/selection (Bearer-only or missing/wrong cookie rejected).
	noCookie := request(srv, http.MethodPost, "/api/selection", strings.NewReader(`{"selectedElementIds":[]}`))
	noCookie.Header.Set("Content-Type", "application/json")
	noCookie.Header.Set("Origin", goodOrigin)
	assertStatus(t, serve(srv, noCookie), http.StatusUnauthorized)

	bearerOnly := bearerRequest(srv, http.MethodPost, "/api/selection", strings.NewReader(`{"selectedElementIds":[]}`))
	bearerOnly.Header.Set("Content-Type", "application/json")
	bearerOnly.Header.Set("Origin", goodOrigin)
	assertStatus(t, serve(srv, bearerOnly), http.StatusUnauthorized)

	// Bearer auth on GET /api/control/selection (no auth, cookie-only, wrong token, wrong scheme).
	assertStatus(t, serve(srv, request(srv, http.MethodGet, "/api/control/selection", nil)), http.StatusUnauthorized)
	assertStatus(t, serve(srv, authorizedRequest(srv, http.MethodGet, "/api/control/selection", nil)), http.StatusUnauthorized)
	wrongBearer := request(srv, http.MethodGet, "/api/control/selection", nil)
	wrongBearer.Header.Set("Authorization", "Bearer wrong")
	assertStatus(t, serve(srv, wrongBearer), http.StatusUnauthorized)
	wrongScheme := request(srv, http.MethodGet, "/api/control/selection", nil)
	wrongScheme.Header.Set("Authorization", "Token "+srv.Token())
	assertStatus(t, serve(srv, wrongScheme), http.StatusUnauthorized)

	// 405 Method Not Allowed on both routes.
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		req := authorizedRequest(srv, method, "/api/selection", nil)
		req.Header.Set("Origin", goodOrigin)
		rec := serve(srv, req)
		assertStatus(t, rec, http.StatusMethodNotAllowed)
		assertJSONHeaders(t, rec)
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		rec := serve(srv, bearerRequest(srv, method, "/api/control/selection", nil))
		assertStatus(t, rec, http.StatusMethodNotAllowed)
		assertJSONHeaders(t, rec)
	}
}

func TestSelectionResetsWhenAllSSETabsDisconnect(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	startServing(srv)
	client := browserClient(t, srv)

	// Single tab connects, posts selection, disconnects -> selection resets.
	ctx1, cancel1 := context.WithCancel(t.Context())
	resp1 := openEventStream(t, ctx1, srv, client.Jar)
	readSSEFrame(t, bufio.NewReader(resp1.Body))
	waitForTabs(t, srv, 1)

	assertStatus(t, serve(srv, selectionRequest(srv, `{
		"selectedElementIds": ["shape-1"],
		"viewport": {"x": 10, "y": 20, "width": 800, "height": 600, "zoom": 1}
	}`)), http.StatusNoContent)

	cancel1()
	waitForTabs(t, srv, 0)

	rec := serve(srv, bearerRequest(srv, http.MethodGet, "/api/control/selection", nil))
	assertStatus(t, rec, http.StatusOK)
	assertJSONEqual(t, rec.Body.Bytes(), []byte(`{"selectedElementIds":[],"viewport":null}`))

	// Two tabs connect: first disconnect keeps selection; second disconnect resets it.
	ctxA, cancelA := context.WithCancel(t.Context())
	respA := openEventStream(t, ctxA, srv, client.Jar)
	readSSEFrame(t, bufio.NewReader(respA.Body))
	ctxB, cancelB := context.WithCancel(t.Context())
	respB := openEventStream(t, ctxB, srv, client.Jar)
	readSSEFrame(t, bufio.NewReader(respB.Body))
	waitForTabs(t, srv, 2)

	assertStatus(t, serve(srv, selectionRequest(srv, `{
		"selectedElementIds": ["shape-2"],
		"viewport": {"x": 5, "y": 15, "width": 500, "height": 400, "zoom": 2}
	}`)), http.StatusNoContent)

	cancelA()
	waitForTabs(t, srv, 1)

	rec = serve(srv, bearerRequest(srv, http.MethodGet, "/api/control/selection", nil))
	assertStatus(t, rec, http.StatusOK)
	var state selection.State
	decodeBody(t, rec, &state)
	if !reflect.DeepEqual(state.SelectedElementIDs, []string{"shape-2"}) || state.Viewport == nil {
		t.Fatalf("after 1 of 2 tabs disconnected, selection = %+v, want shape-2 preserved", state)
	}

	cancelB()
	waitForTabs(t, srv, 0)

	rec = serve(srv, bearerRequest(srv, http.MethodGet, "/api/control/selection", nil))
	assertStatus(t, rec, http.StatusOK)
	assertJSONEqual(t, rec.Body.Bytes(), []byte(`{"selectedElementIds":[],"viewport":null}`))
}

func TestSelectionHTTPConcurrency(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := range 25 {
				payload, _ := json.Marshal(selection.State{
					SelectedElementIDs: []string{fmt.Sprintf("el-%d-%d", worker, i)},
					Viewport:           &selection.Viewport{X: float64(i), Y: 0, Width: 100, Height: 100, Zoom: 1},
				})
				postRec := serve(srv, selectionRequest(srv, string(payload)))
				if postRec.Code != http.StatusNoContent {
					t.Errorf("POST status = %d", postRec.Code)
				}
				getRec := serve(srv, bearerRequest(srv, http.MethodGet, "/api/control/selection", nil))
				if getRec.Code != http.StatusOK {
					t.Errorf("GET status = %d", getRec.Code)
				}
			}
		}(g)
	}
	wg.Wait()
}
