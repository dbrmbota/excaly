package server_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/dbrmbota/excaly/internal/server"
)

const renderScene = `{"type":"excalidraw","elements":[{"id":"a","type":"rectangle","index":"a0","custom":1}],"appState":{},"files":{}}`

func renderBody(format string, timeoutMs int) string {
	return fmt.Sprintf(`{"scene":%s,"options":{"format":%q,"scale":1,"background":"scene"},"timeoutMs":%d}`, renderScene, format, timeoutMs)
}

type reply struct {
	status int
	header http.Header
	body   []byte
}

func (r reply) jsonField(t *testing.T, name string) string {
	t.Helper()
	var fields map[string]any
	if err := json.Unmarshal(r.body, &fields); err != nil {
		t.Fatalf("body %q is not JSON: %v", r.body, err)
	}
	value, _ := fields[name].(string)
	return value
}

func do(t *testing.T, client *http.Client, req *http.Request) reply {
	t.Helper()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", req.Method, req.URL.Path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s response: %v", req.URL.Path, err)
	}
	return reply{status: resp.StatusCode, header: resp.Header, body: body}
}

type pendingRender struct {
	done chan reply
}

func startRender(t *testing.T, ctx context.Context, srv *server.Server, body string) *pendingRender {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL()+"api/control/render", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+srv.Token())
	req.Header.Set("Content-Type", "application/json")
	p := &pendingRender{done: make(chan reply, 1)}
	go func() {
		resp, err := (&http.Client{Timeout: clientTimeout}).Do(req)
		if err != nil {
			p.done <- reply{status: -1, body: []byte(err.Error())}
			return
		}
		defer func() { _ = resp.Body.Close() }()
		data, _ := io.ReadAll(resp.Body)
		p.done <- reply{status: resp.StatusCode, header: resp.Header, body: data}
	}()
	return p
}

func (p *pendingRender) wait(t *testing.T) reply {
	t.Helper()
	select {
	case r := <-p.done:
		return r
	case <-time.After(clientTimeout):
		t.Fatal("render request did not complete")
		return reply{}
	}
}

func renderOnce(t *testing.T, srv *server.Server, body string) reply {
	t.Helper()
	return startRender(t, t.Context(), srv, body).wait(t)
}

type renderTab struct {
	srv    *server.Server
	client *http.Client
	reader *bufio.Reader
	cancel context.CancelFunc
}

func connectTab(t *testing.T, srv *server.Server, client *http.Client) *renderTab {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	resp := openEventStream(t, ctx, srv, client.Jar)
	reader := bufio.NewReader(resp.Body)
	readSSEFrame(t, reader)
	assertInitialNotesSSE(t, reader)
	return &renderTab{srv: srv, client: client, reader: reader, cancel: cancel}
}

func (tab *renderTab) nextRequestID(t *testing.T) string {
	t.Helper()
	frame := readSSEFrame(t, tab.reader)
	name, data := parseSSEFrame(frame)
	if name != "render" {
		t.Fatalf("frame = %q, want render event", frame)
	}
	var body map[string]string
	if err := json.Unmarshal([]byte(data), &body); err != nil || len(body) != 1 || body["requestId"] == "" {
		t.Fatalf("render data = %q (%v)", data, err)
	}
	return body["requestId"]
}

func (tab *renderTab) input(t *testing.T, id string) reply {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, tab.srv.URL()+"api/render/"+id+"/input", nil)
	if err != nil {
		t.Fatal(err)
	}
	return do(t, tab.client, req)
}

func (tab *renderTab) post(t *testing.T, id, contentType string, headers map[string]string, body io.Reader) reply {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, tab.srv.URL()+"api/render/"+id+"/result", body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", "http://"+tab.srv.Addr())
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return do(t, tab.client, req)
}

func (tab *renderTab) postImage(t *testing.T, id, contentType, width, height string, data []byte) reply {
	t.Helper()
	return tab.post(t, id, contentType, map[string]string{"X-Excaly-Width": width, "X-Excaly-Height": height}, bytes.NewReader(data))
}

func (tab *renderTab) postError(t *testing.T, id, body string) reply {
	t.Helper()
	return tab.post(t, id, "application/json", nil, strings.NewReader(body))
}

func renderServer(t *testing.T, opts ...server.Option) (*server.Server, *http.Client) {
	t.Helper()
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file), opts...)
	startServing(srv)
	return srv, browserClient(t, srv)
}

func requireStatus(t *testing.T, got reply, want int) {
	t.Helper()
	if got.status != want {
		t.Fatalf("status = %d, want %d; body %q", got.status, want, got.body)
	}
}

func requireRenderFailure(t *testing.T, got reply, status int, code string) {
	t.Helper()
	requireStatus(t, got, status)
	if c := got.jsonField(t, "code"); c != code {
		t.Fatalf("code = %q, want %q; body %q", c, code, got.body)
	}
	if got.jsonField(t, "error") == "" {
		t.Fatalf("missing error message: %q", got.body)
	}
}

func TestRenderPNGRoundTrip(t *testing.T) {
	srv, client := renderServer(t)
	tab := connectTab(t, srv, client)
	pending := startRender(t, t.Context(), srv, renderBody("png", 5000))
	id := tab.nextRequestID(t)

	input := tab.input(t, id)
	requireStatus(t, input, http.StatusOK)
	if got := input.header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("input Cache-Control = %q", got)
	}
	if got := input.header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("input nosniff = %q", got)
	}
	want := `{"scene":` + renderScene + `,"options":{"format":"png","scale":1,"background":"scene"}}`
	assertJSONEqual(t, input.body, []byte(want))

	png := []byte("\x89PNG-bytes")
	requireStatus(t, tab.postImage(t, id, "image/png", "800", "600", png), http.StatusNoContent)

	got := pending.wait(t)
	requireStatus(t, got, http.StatusOK)
	if !bytes.Equal(got.body, png) {
		t.Errorf("body = %q, want %q", got.body, png)
	}
	for name, want := range map[string]string{
		"Content-Type":           "image/png",
		"X-Excaly-Width":         "800",
		"X-Excaly-Height":        "600",
		"Cache-Control":          "no-store",
		"X-Content-Type-Options": "nosniff",
	} {
		if v := got.header.Get(name); v != want {
			t.Errorf("%s = %q, want %q", name, v, want)
		}
	}
}

func TestRenderSVGPassesFractionalDimensionsThrough(t *testing.T) {
	srv, client := renderServer(t)
	tab := connectTab(t, srv, client)
	pending := startRender(t, t.Context(), srv, renderBody("svg", 5000))
	id := tab.nextRequestID(t)

	requireStatus(t, tab.postImage(t, id, "image/svg+xml", "123.5", "67.25", []byte("<svg/>")), http.StatusNoContent)
	got := pending.wait(t)
	requireStatus(t, got, http.StatusOK)
	if got.header.Get("Content-Type") != "image/svg+xml" || got.header.Get("X-Excaly-Width") != "123.5" || got.header.Get("X-Excaly-Height") != "67.25" {
		t.Errorf("headers = %v", got.header)
	}
}

func TestRenderWithoutTabIsNoTab(t *testing.T) {
	srv, _ := renderServer(t)
	requireRenderFailure(t, renderOnce(t, srv, renderBody("png", 5000)), http.StatusConflict, "no_tab")
}

func TestRenderTabReportedFailureIsExportFailed(t *testing.T) {
	srv, client := renderServer(t)
	tab := connectTab(t, srv, client)
	pending := startRender(t, t.Context(), srv, renderBody("png", 5000))
	id := tab.nextRequestID(t)

	requireStatus(t, tab.postError(t, id, `{"error":"frame not found"}`), http.StatusNoContent)
	got := pending.wait(t)
	requireRenderFailure(t, got, http.StatusUnprocessableEntity, "export_failed")
	if msg := got.jsonField(t, "error"); msg != "frame not found" {
		t.Errorf("error = %q", msg)
	}
}

func TestRenderOverlapIsBusyAndExpiredRequestRotatesToOtherTab(t *testing.T) {
	srv, client := renderServer(t)
	tabA := connectTab(t, srv, client)
	tabB := connectTab(t, srv, client)

	r1 := startRender(t, t.Context(), srv, renderBody("png", 300))
	idA := tabA.nextRequestID(t)
	requireRenderFailure(t, renderOnce(t, srv, renderBody("png", 5000)), http.StatusConflict, "busy")
	requireRenderFailure(t, r1.wait(t), http.StatusGatewayTimeout, "timeout")

	r3 := startRender(t, t.Context(), srv, renderBody("png", 5000))
	idB := tabB.nextRequestID(t)
	if idB == idA {
		t.Fatal("R3 reused R1's request ID")
	}

	requireStatus(t, tabA.postImage(t, idA, "image/png", "1", "1", []byte("late")), http.StatusGone)
	requireStatus(t, tabA.input(t, idA), http.StatusGone)
	requireStatus(t, tabB.input(t, idB), http.StatusOK)

	requireStatus(t, tabB.postImage(t, idB, "image/png", "2", "3", []byte("fresh")), http.StatusNoContent)
	got := r3.wait(t)
	requireStatus(t, got, http.StatusOK)
	if string(got.body) != "fresh" {
		t.Errorf("R3 body = %q", got.body)
	}
}

func TestRenderResultAcceptedOnce(t *testing.T) {
	srv, client := renderServer(t)
	tab := connectTab(t, srv, client)
	pending := startRender(t, t.Context(), srv, renderBody("png", 5000))
	id := tab.nextRequestID(t)

	requireStatus(t, tab.postImage(t, id, "image/png", "1", "1", []byte("one")), http.StatusNoContent)
	requireStatus(t, tab.postImage(t, id, "image/png", "1", "1", []byte("two")), http.StatusGone)
	requireStatus(t, tab.postError(t, id, `{"error":"x"}`), http.StatusGone)
	requireStatus(t, tab.input(t, id), http.StatusGone)
	if got := pending.wait(t); string(got.body) != "one" {
		t.Errorf("body = %q, want first result", got.body)
	}
}

func TestRenderUnknownRequestIsGone(t *testing.T) {
	srv, client := renderServer(t)
	tab := connectTab(t, srv, client)
	requireStatus(t, tab.input(t, "nope"), http.StatusGone)
	requireStatus(t, tab.postImage(t, "nope", "image/png", "1", "1", []byte("x")), http.StatusGone)
}

func TestRenderMalformedResultsFailWaiterAsInvalidResult(t *testing.T) {
	png, svg := "image/png", "image/svg+xml"
	dims := func(w, h string) map[string]string {
		return map[string]string{"X-Excaly-Width": w, "X-Excaly-Height": h}
	}
	cases := []struct {
		name        string
		contentType string
		headers     map[string]string
		body        string
		wantStatus  int
	}{
		{"wrong content type", "text/plain", dims("1", "1"), "x", http.StatusUnsupportedMediaType},
		{"missing content type", "", dims("1", "1"), "x", http.StatusUnsupportedMediaType},
		{"svg for png job", svg, dims("1", "1"), "<svg/>", http.StatusUnsupportedMediaType},
		{"missing width", png, map[string]string{"X-Excaly-Height": "1"}, "x", http.StatusBadRequest},
		{"non numeric width", png, dims("abc", "1"), "x", http.StatusBadRequest},
		{"zero height", png, dims("1", "0"), "x", http.StatusBadRequest},
		{"negative width", png, dims("-1", "1"), "x", http.StatusBadRequest},
		{"nan width", png, dims("NaN", "1"), "x", http.StatusBadRequest},
		{"infinite height", png, dims("1", "Inf"), "x", http.StatusBadRequest},
		{"empty image", png, dims("1", "1"), "", http.StatusBadRequest},
		{"malformed error json", "application/json", nil, "{", http.StatusBadRequest},
		{"empty error message", "application/json", nil, `{"error":"  "}`, http.StatusBadRequest},
		{"error trailing data", "application/json", nil, `{"error":"x"} {}`, http.StatusBadRequest},
		{"oversize error", "application/json", nil, `{"error":"` + strings.Repeat("x", 5000) + `"}`, http.StatusRequestEntityTooLarge},
	}
	srv, client := renderServer(t)
	tab := connectTab(t, srv, client)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pending := startRender(t, t.Context(), srv, renderBody("png", 5000))
			id := tab.nextRequestID(t)
			got := tab.post(t, id, tc.contentType, tc.headers, strings.NewReader(tc.body))
			requireStatus(t, got, tc.wantStatus)
			requireRenderFailure(t, pending.wait(t), http.StatusBadGateway, "invalid_result")
			requireStatus(t, tab.input(t, id), http.StatusGone)
		})
	}
}

func TestRenderOversizeImageFailsWaiter(t *testing.T) {
	srv, client := renderServer(t, server.WithMaxBodyBytes(256))
	tab := connectTab(t, srv, client)
	body := `{"scene":{"elements":[]},"options":{"format":"png","scale":1,"background":"scene"},"timeoutMs":5000}`
	pending := startRender(t, t.Context(), srv, body)
	id := tab.nextRequestID(t)

	requireStatus(t, tab.postImage(t, id, "image/png", "1", "1", bytes.Repeat([]byte("x"), 300)), http.StatusRequestEntityTooLarge)
	requireRenderFailure(t, pending.wait(t), http.StatusBadGateway, "invalid_result")
}

func TestRenderOversizeEnvelopeIs413(t *testing.T) {
	srv, client := renderServer(t, server.WithMaxBodyBytes(256))
	tab := connectTab(t, srv, client)
	body := `{"scene":{"elements":[],"pad":"` + strings.Repeat("x", 400) + `"},` +
		`"options":{"format":"png","scale":1,"background":"scene"},"timeoutMs":5000}`
	got := renderOnce(t, srv, body)
	requireStatus(t, got, http.StatusRequestEntityTooLarge)
	if got.jsonField(t, "code") != "" {
		t.Errorf("413 must not carry a render code: %q", got.body)
	}
	assertNoSSEFrame(t, tab.reader, 100*time.Millisecond)
}

func TestRenderRejectsInvalidRequestsWithoutDispatch(t *testing.T) {
	scene := `{"elements":[]}`
	opts := `{"format":"png","scale":1,"background":"scene"}`
	withOpts := func(o string) string {
		return `{"scene":` + scene + `,"options":` + o + `,"timeoutMs":5000}`
	}
	bodies := map[string]string{
		"not json":               "nope",
		"trailing value":         renderBody("png", 5000) + " {}",
		"missing timeout":        `{"scene":` + scene + `,"options":` + opts + `}`,
		"timeout zero":           renderBody("png", 0),
		"timeout too large":      renderBody("png", 300001),
		"timeout fractional":     strings.Replace(renderBody("png", 1), `"timeoutMs":1`, `"timeoutMs":1.5`, 1),
		"timeout string":         strings.Replace(renderBody("png", 1), `"timeoutMs":1`, `"timeoutMs":"1"`, 1),
		"scene array":            `{"scene":[],"options":` + opts + `,"timeoutMs":5000}`,
		"scene string":           `{"scene":"{}","options":` + opts + `,"timeoutMs":5000}`,
		"scene missing":          `{"options":` + opts + `,"timeoutMs":5000}`,
		"scene without elements": `{"scene":{},"options":` + opts + `,"timeoutMs":5000}`,
		"bad format":             withOpts(`{"format":"jpg","scale":1,"background":"scene"}`),
		"scale zero":             withOpts(`{"format":"png","scale":0,"background":"scene"}`),
		"scale negative":         withOpts(`{"format":"png","scale":-2,"background":"scene"}`),
		"scale missing":          withOpts(`{"format":"png","background":"scene"}`),
		"bad background":         withOpts(`{"format":"png","scale":1,"background":"dark"}`),
		"blank frame":            withOpts(`{"format":"png","scale":1,"background":"scene","frame":" "}`),
		"frame and elements":     withOpts(`{"format":"png","scale":1,"background":"scene","frame":"f","elementIds":["a"]}`),
		"empty element id":       withOpts(`{"format":"png","scale":1,"background":"scene","elementIds":["a",""]}`),
	}
	srv, client := renderServer(t)
	tab := connectTab(t, srv, client)
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			got := renderOnce(t, srv, body)
			requireStatus(t, got, http.StatusBadRequest)
			if got.jsonField(t, "code") != "" || got.jsonField(t, "error") == "" {
				t.Errorf("body = %q, want plain error", got.body)
			}
		})
	}

	pending := startRender(t, t.Context(), srv, renderBody("png", 5000))
	id := tab.nextRequestID(t)
	requireStatus(t, tab.postImage(t, id, "image/png", "1", "1", []byte("ok")), http.StatusNoContent)
	requireStatus(t, pending.wait(t), http.StatusOK)
}

func TestRenderRequiresJSONContentType(t *testing.T) {
	srv, _ := renderServer(t)
	for _, ct := range []string{"", "text/plain", "application/x-www-form-urlencoded"} {
		req := bearerRequest(srv, http.MethodPost, "/api/control/render", strings.NewReader(renderBody("png", 5000)))
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		assertStatus(t, serve(srv, req), http.StatusUnsupportedMediaType)
	}
}

func TestRenderAuthBoundaries(t *testing.T) {
	srv, client := renderServer(t)
	tab := connectTab(t, srv, client)
	good := "http://" + srv.Addr()

	control := func(mutate func(*http.Request)) int {
		req := request(srv, http.MethodPost, "/api/control/render", strings.NewReader(renderBody("png", 5000)))
		req.Header.Set("Content-Type", "application/json")
		mutate(req)
		return serve(srv, req).Code
	}
	cases := map[string]struct {
		mutate func(*http.Request)
		want   int
	}{
		"no credentials": {func(*http.Request) {}, http.StatusUnauthorized},
		"cookie only": {func(r *http.Request) {
			r.AddCookie(&http.Cookie{Name: server.SessionCookieName, Value: srv.Token()}) //nolint:gosec // G124: request-side cookie
		}, http.StatusUnauthorized},
		"wrong bearer": {func(r *http.Request) { r.Header.Set("Authorization", "Bearer nope") }, http.StatusUnauthorized},
		"bearer with origin": {func(r *http.Request) {
			r.Header.Set("Authorization", "Bearer "+srv.Token())
			r.Header.Set("Origin", good)
		}, http.StatusForbidden},
	}
	for name, tc := range cases {
		if got := control(tc.mutate); got != tc.want {
			t.Errorf("control %s: status %d, want %d", name, got, tc.want)
		}
	}

	pending := startRender(t, t.Context(), srv, renderBody("png", 5000))
	id := tab.nextRequestID(t)
	browser := func(method, path, origin string, cookie bool) int {
		req := request(srv, method, path, strings.NewReader("x"))
		req.Header.Set("Content-Type", "image/png")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if cookie {
			req.AddCookie(&http.Cookie{Name: server.SessionCookieName, Value: srv.Token()}) //nolint:gosec // G124: request-side cookie
		}
		return serve(srv, req).Code
	}
	resultPath := "/api/render/" + id + "/result"
	if got := browser(http.MethodGet, "/api/render/"+id+"/input", "", false); got != http.StatusUnauthorized {
		t.Errorf("input without cookie: %d", got)
	}
	if got := browser(http.MethodPost, resultPath, good, false); got != http.StatusUnauthorized {
		t.Errorf("result without cookie: %d", got)
	}
	if got := browser(http.MethodPost, resultPath, "", true); got != http.StatusForbidden {
		t.Errorf("result without origin: %d", got)
	}
	if got := browser(http.MethodPost, resultPath, "http://evil.example", true); got != http.StatusForbidden {
		t.Errorf("result with foreign origin: %d", got)
	}

	requireStatus(t, tab.postImage(t, id, "image/png", "1", "1", []byte("ok")), http.StatusNoContent)
	requireStatus(t, pending.wait(t), http.StatusOK)
}

func TestRenderMethodAndRouteGuards(t *testing.T) {
	srv, _ := renderServer(t)
	good := "http://" + srv.Addr()
	control := bearerRequest(srv, http.MethodGet, "/api/control/render", nil)
	assertStatus(t, serve(srv, control), http.StatusMethodNotAllowed)

	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{http.MethodPost, "/api/render/x/input", http.StatusMethodNotAllowed},
		{http.MethodPut, "/api/render/x/input", http.StatusMethodNotAllowed},
		{http.MethodGet, "/api/render/x/result", http.StatusMethodNotAllowed},
		{http.MethodDelete, "/api/render/x/result", http.StatusMethodNotAllowed},
		{http.MethodGet, "/api/render/x/other", http.StatusNotFound},
		{http.MethodGet, "/api/render/x", http.StatusNotFound},
	} {
		req := authorizedRequest(srv, tc.method, tc.path, nil)
		req.Header.Set("Origin", good)
		assertStatus(t, serve(srv, req), tc.want)
	}
}

func TestRenderCallerCancellationFreesSlot(t *testing.T) {
	srv, client := renderServer(t)
	tab := connectTab(t, srv, client)
	ctx, cancel := context.WithCancel(t.Context())
	pending := startRender(t, ctx, srv, renderBody("png", 60000))
	id := tab.nextRequestID(t)

	cancel()
	pending.wait(t)
	deadline := time.Now().Add(clientTimeout)
	for tab.input(t, id).status != http.StatusGone {
		if time.Now().After(deadline) {
			t.Fatal("canceled request stayed active")
		}
		time.Sleep(5 * time.Millisecond)
	}
	requireStatus(t, tab.postImage(t, id, "image/png", "1", "1", []byte("late")), http.StatusGone)

	next := startRender(t, t.Context(), srv, renderBody("png", 5000))
	nextID := tab.nextRequestID(t)
	requireStatus(t, tab.postImage(t, nextID, "image/png", "1", "1", []byte("ok")), http.StatusNoContent)
	requireStatus(t, next.wait(t), http.StatusOK)
}

func TestRenderTabDisconnectIsTabDisconnected(t *testing.T) {
	srv, client := renderServer(t)
	tab := connectTab(t, srv, client)
	pending := startRender(t, t.Context(), srv, renderBody("png", 60000))
	tab.nextRequestID(t)

	tab.cancel()
	requireRenderFailure(t, pending.wait(t), http.StatusBadGateway, "tab_disconnected")
}

func TestRenderShutdownIsShuttingDown(t *testing.T) {
	srv, client := renderServer(t)
	tab := connectTab(t, srv, client)
	pending := startRender(t, t.Context(), srv, renderBody("png", 60000))
	tab.nextRequestID(t)

	ctx, cancel := context.WithTimeout(t.Context(), sseTimeout)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	requireRenderFailure(t, pending.wait(t), http.StatusServiceUnavailable, "shutting_down")
}

func TestRenderStalledUploadEndsAtDeadline(t *testing.T) {
	srv, client := renderServer(t)
	tab := connectTab(t, srv, client)
	pending := startRender(t, t.Context(), srv, renderBody("png", 300))
	id := tab.nextRequestID(t)

	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pw.Close() })
	go func() { _, _ = pw.Write([]byte("partial")) }()
	upload := make(chan reply, 1)
	go func() {
		upload <- tab.post(t, id, "image/png", map[string]string{"X-Excaly-Width": "1", "X-Excaly-Height": "1"}, pr)
	}()

	requireRenderFailure(t, pending.wait(t), http.StatusGatewayTimeout, "timeout")
	select {
	case got := <-upload:
		requireStatus(t, got, http.StatusGone)
	case <-time.After(clientTimeout):
		t.Fatal("stalled upload was not aborted")
	}
}

func TestRenderRetiredRequestDuringUploadCannotReplaceSuccessor(t *testing.T) {
	srv, client := renderServer(t)
	tab := connectTab(t, srv, client)
	r1 := startRender(t, t.Context(), srv, renderBody("png", 200))
	id1 := tab.nextRequestID(t)
	requireRenderFailure(t, r1.wait(t), http.StatusGatewayTimeout, "timeout")

	r2 := startRender(t, t.Context(), srv, renderBody("png", 5000))
	id2 := tab.nextRequestID(t)
	requireStatus(t, tab.postImage(t, id1, "image/png", "1", "1", []byte("stale")), http.StatusGone)
	requireStatus(t, tab.postImage(t, id2, "image/png", "1", "1", []byte("current")), http.StatusNoContent)
	if got := r2.wait(t); string(got.body) != "current" {
		t.Errorf("R2 body = %q", got.body)
	}
}
