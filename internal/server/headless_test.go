package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/dbrmbota/excaly/internal/render"
	"github.com/dbrmbota/excaly/web"
)

const headlessTestTimeout = 5 * time.Second

func testHeadlessAssets() fstest.MapFS {
	return fstest.MapFS{
		"render.html":                        {Data: []byte("<!doctype html><html><body>render</body></html>")},
		"index.html":                         {Data: []byte("<!doctype html><html><body>editor</body></html>")},
		"assets/render.js":                   {Data: []byte("console.log('render');")},
		"bundle/excalidraw/Excalifont.woff2": {Data: []byte("woff2-bytes")},
	}
}

func testHeadlessPayload(format render.Format) render.Payload {
	return render.Payload{
		Scene: json.RawMessage(`{"type":"excalidraw","version":2,"elements":[{"id":"r1"}]}`),
		Options: render.Options{
			Format:     format,
			Scale:      2,
			Background: render.BackgroundScene,
		},
	}
}

func listenTestHeadless(t *testing.T, ctx context.Context, payload render.Payload, assets fs.FS) *HeadlessServer {
	t.Helper()
	srv, err := ListenHeadless(ctx, payload, assets)
	if err != nil {
		t.Fatalf("ListenHeadless() error = %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return srv
}

func newBootstrappedClient(t *testing.T, srv *HeadlessServer) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Timeout: headlessTestTimeout}
	resp, err := client.Get(srv.AuthURL())
	if err != nil {
		t.Fatalf("GET AuthURL: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bootstrap status = %d, want 200", resp.StatusCode)
	}
	return client
}

func postHeadlessResult(t *testing.T, client *http.Client, srv *HeadlessServer, contentType string, headers map[string]string, body io.Reader) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, "http://"+srv.addr+"/api/render/headless/result", body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", "http://"+srv.addr)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST result: %v", err)
	}
	return resp
}

func TestListenHeadlessAssetsAndPayloadValidation(t *testing.T) {
	payload := testHeadlessPayload(render.FormatPNG)

	if _, err := ListenHeadless(t.Context(), payload, fstest.MapFS{"index.html": {Data: []byte("editor")}}); !errors.Is(err, ErrMissingRenderAssets) {
		t.Errorf("missing render.html error = %v, want ErrMissingRenderAssets", err)
	}

	if _, err := ListenHeadless(t.Context(), payload, fstest.MapFS{"render.html/file": {Data: []byte("dir")}}); !errors.Is(err, ErrMissingRenderAssets) {
		t.Errorf("dir render.html error = %v, want ErrMissingRenderAssets", err)
	}

	badFormat := payload
	badFormat.Options.Format = "webp"
	if _, err := ListenHeadless(t.Context(), badFormat, testHeadlessAssets()); err == nil {
		t.Error("unsupported format succeeded")
	}

	badScene := payload
	badScene.Scene = nil
	if _, err := ListenHeadless(t.Context(), badScene, testHeadlessAssets()); err == nil {
		t.Error("nil scene succeeded")
	}

	big := payload
	big.Scene = json.RawMessage(`{"elements":[],"pad":"` + strings.Repeat("a", int(maxRenderBytes)) + `"}`)
	if _, err := ListenHeadless(t.Context(), big, testHeadlessAssets()); err == nil {
		t.Error("oversize payload succeeded")
	}

	_, distErr := fs.Stat(web.FS, "dist/render.html")
	srv, err := ListenHeadless(t.Context(), payload, nil)
	if distErr == nil {
		if err != nil {
			t.Fatalf("ListenHeadless(nil assets) with built dist/render.html: %v", err)
		}
		_ = srv.Close()
	} else if !errors.Is(err, ErrMissingRenderAssets) {
		t.Errorf("ListenHeadless(nil assets) without built assets = %v, want ErrMissingRenderAssets", err)
	}
}

func TestHeadlessConcurrentTokenRedemption(t *testing.T) {
	srv := listenTestHeadless(t, t.Context(), testHeadlessPayload(render.FormatPNG), testHeadlessAssets())
	if srv.launchSecret == srv.cookieSecret {
		t.Fatal("launch and cookie secrets must be independent")
	}

	noRedirect := &http.Client{
		Timeout: headlessTestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	// Invalid attempts must return 401 without consuming the valid launch token.
	for _, tc := range []struct {
		method string
		url    string
		origin string
	}{
		{http.MethodGet, "http://" + srv.addr + "/?token=wrong", ""},
		{http.MethodGet, srv.AuthURL() + "&token=wrong", ""},
		{http.MethodGet, "http://" + srv.addr + "/?token=wrong&token=" + srv.launchSecret, ""},
		{http.MethodHead, srv.AuthURL(), ""},
		{http.MethodPost, srv.AuthURL(), "http://" + srv.addr},
	} {
		req, err := http.NewRequestWithContext(context.Background(), tc.method, tc.url, nil)
		if err != nil {
			t.Fatal(err)
		}
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		resp, err := noRedirect.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", tc.method, tc.url, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s status = %d, want 401", tc.method, tc.url, resp.StatusCode)
		}
		if len(resp.Cookies()) != 0 {
			t.Errorf("%s %s minted cookie", tc.method, tc.url)
		}
	}

	// Launch secret cannot be used as a session cookie.
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+srv.addr+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: srv.launchSecret}) //nolint:gosec // G124: test request cookie
	resp, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("launch secret as cookie status = %d, want 401", resp.StatusCode)
	}

	const racers = 16
	start := make(chan struct{})
	var winners atomic.Int32
	var losers atomic.Int32
	var wg sync.WaitGroup
	for range racers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			resp, err := noRedirect.Get(srv.AuthURL())
			if err != nil {
				t.Errorf("concurrent GET AuthURL: %v", err)
				return
			}
			defer func() { _ = resp.Body.Close() }()
			switch resp.StatusCode {
			case http.StatusFound:
				winners.Add(1)
				if loc := resp.Header.Get("Location"); loc != "/" {
					t.Errorf("Location = %q, want /", loc)
				}
				if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
					t.Errorf("Cache-Control = %q, want no-store", cc)
				}
				cookies := resp.Cookies()
				if len(cookies) != 1 || cookies[0].Name != SessionCookieName || cookies[0].Value != srv.cookieSecret ||
					cookies[0].Path != "/" || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
					t.Errorf("unexpected cookie: %+v", cookies)
				}
			case http.StatusUnauthorized:
				losers.Add(1)
				if len(resp.Cookies()) != 0 {
					t.Errorf("loser minted cookie: %+v", resp.Cookies())
				}
			default:
				t.Errorf("unexpected status = %d", resp.StatusCode)
			}
		}()
	}
	close(start)
	wg.Wait()

	if winners.Load() != 1 || losers.Load() != racers-1 {
		t.Fatalf("winners=%d losers=%d, want 1 and %d", winners.Load(), losers.Load(), racers-1)
	}

	// Replay after redemption fails with 401 even with cookie.
	replay, err := noRedirect.Get(srv.AuthURL())
	if err != nil {
		t.Fatal(err)
	}
	_ = replay.Body.Close()
	if replay.StatusCode != http.StatusUnauthorized {
		t.Errorf("replay status = %d, want 401", replay.StatusCode)
	}
}

func TestHeadlessAuthAndRouteIsolation(t *testing.T) {
	srv := listenTestHeadless(t, t.Context(), testHeadlessPayload(render.FormatPNG), testHeadlessAssets())
	plain := &http.Client{Timeout: headlessTestTimeout}

	// Unauthenticated requests fail.
	for _, p := range []string{"/", "/assets/render.js", "/bundle/excalidraw/Excalifont.woff2", "/api/render/headless/input"} {
		resp, err := plain.Get("http://" + srv.addr + p)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("unauth GET %s = %d, want 401", p, resp.StatusCode)
		}
	}

	client := newBootstrappedClient(t, srv)

	// Wrong host rejected.
	hostReq, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+srv.addr+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	hostReq.Host = "evil.example:80"
	hostResp, err := client.Do(hostReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = hostResp.Body.Close()
	if hostResp.StatusCode != http.StatusForbidden {
		t.Errorf("wrong host status = %d, want 403", hostResp.StatusCode)
	}

	// Mismatched Origin on GET/HEAD rejected; missing/mismatched Origin on POST rejected.
	for _, tc := range []struct {
		method string
		path   string
		origin string
	}{
		{http.MethodGet, "/api/render/headless/input", "http://evil.example"},
		{http.MethodHead, "/assets/render.js", "null"},
		{http.MethodPost, "/api/render/headless/result", ""},
		{http.MethodPost, "/api/render/headless/result", "http://evil.example"},
	} {
		req, err := http.NewRequestWithContext(context.Background(), tc.method, "http://"+srv.addr+tc.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s %s (Origin=%q) = %d, want 403", tc.method, tc.path, tc.origin, resp.StatusCode)
		}
	}

	// Allowed GET/HEAD routes.
	for _, tc := range []struct {
		method string
		path   string
		part   string
	}{
		{http.MethodGet, "/", "render"},
		{http.MethodHead, "/", ""},
		{http.MethodGet, "/assets/render.js", "console.log"},
		{http.MethodHead, "/assets/render.js", ""},
		{http.MethodGet, "/bundle/excalidraw/Excalifont.woff2", "woff2-bytes"},
		{http.MethodHead, "/bundle/excalidraw/Excalifont.woff2", ""},
	} {
		req, err := http.NewRequestWithContext(context.Background(), tc.method, "http://"+srv.addr+tc.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s %s = %d, want 200", tc.method, tc.path, resp.StatusCode)
		}
		if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s %s missing nosniff", tc.method, tc.path)
		}
		if tc.part != "" && !strings.Contains(string(body), tc.part) {
			t.Errorf("%s %s body = %q, want %q", tc.method, tc.path, body, tc.part)
		}
	}

	// Excluded routes return 404.
	for _, p := range []string{
		"/index.html",
		"/render.html",
		"/assets/",
		"/assets/missing.js",
		"/bundle/excalidraw/",
		"/api/file",
		"/api/events",
		"/api/selection",
		"/api/health",
		"/api/control/render",
		"/api/control/shutdown",
		"/api/render/other/input",
		"/api/render/headless",
	} {
		resp, err := client.Get("http://" + srv.addr + p)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", p, resp.StatusCode)
		}
	}

	// Wrong methods on allowed routes return 405 after auth.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/"},
		{http.MethodPost, "/assets/render.js"},
		{http.MethodPost, "/bundle/excalidraw/Excalifont.woff2"},
		{http.MethodPost, "/api/render/headless/input"},
		{http.MethodGet, "/api/render/headless/result"},
		{http.MethodPut, "/api/render/headless/result"},
	} {
		req, err := http.NewRequestWithContext(context.Background(), tc.method, "http://"+srv.addr+tc.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", "http://"+srv.addr)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("%s %s = %d, want 405", tc.method, tc.path, resp.StatusCode)
		}
	}
}

func TestHeadlessPinnedInputAndFormats(t *testing.T) {
	for _, tc := range []struct {
		name        string
		format      render.Format
		contentType string
		width       string
		height      string
		wantW       float64
		wantH       float64
		body        []byte
	}{
		{"png", render.FormatPNG, "image/png", "800", "600", 800, 600, []byte("png-data")},
		{"svg fractional", render.FormatSVG, "image/svg+xml", "123.5", "67.25", 123.5, 67.25, []byte("<svg/>")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := listenTestHeadless(t, t.Context(), testHeadlessPayload(tc.format), testHeadlessAssets())
			client := newBootstrappedClient(t, srv)

			inResp, err := client.Get("http://" + srv.addr + "/api/render/headless/input")
			if err != nil {
				t.Fatal(err)
			}
			inBody, _ := io.ReadAll(inResp.Body)
			_ = inResp.Body.Close()
			if inResp.StatusCode != http.StatusOK || inResp.Header.Get("Cache-Control") != "no-store" || inResp.Header.Get("X-Content-Type-Options") != "nosniff" {
				t.Fatalf("input response status=%d headers=%v", inResp.StatusCode, inResp.Header)
			}
			var gotInput map[string]json.RawMessage
			if err := json.Unmarshal(inBody, &gotInput); err != nil {
				t.Fatal(err)
			}
			if len(gotInput) != 2 || gotInput["scene"] == nil || gotInput["options"] == nil {
				t.Errorf("input keys = %v, want only scene and options", gotInput)
			}

			postResp := postHeadlessResult(t, client, srv, tc.contentType, map[string]string{
				headerRenderWidth:  tc.width,
				headerRenderHeight: tc.height,
			}, bytes.NewReader(tc.body))
			_ = postResp.Body.Close()
			if postResp.StatusCode != http.StatusNoContent || postResp.Header.Get("Cache-Control") != "no-store" || postResp.Header.Get("X-Content-Type-Options") != "nosniff" {
				t.Fatalf("result status=%d headers=%v", postResp.StatusCode, postResp.Header)
			}

			img, err := srv.Wait()
			if err != nil {
				t.Fatalf("Wait() error = %v", err)
			}
			if img.Format != tc.format || img.Width != tc.wantW || img.Height != tc.wantH || !bytes.Equal(img.Bytes, tc.body) {
				t.Errorf("Wait() = %+v", img)
			}

			// Duplicate POST and late GET input return 410 while reachable.
			dup := postHeadlessResult(t, client, srv, tc.contentType, map[string]string{
				headerRenderWidth:  tc.width,
				headerRenderHeight: tc.height,
			}, bytes.NewReader([]byte("second")))
			_ = dup.Body.Close()
			if dup.StatusCode != http.StatusGone {
				t.Errorf("duplicate POST status = %d, want 410", dup.StatusCode)
			}

			lateIn, err := client.Get("http://" + srv.addr + "/api/render/headless/input")
			if err != nil {
				t.Fatal(err)
			}
			_ = lateIn.Body.Close()
			if lateIn.StatusCode != http.StatusGone {
				t.Errorf("late GET input status = %d, want 410", lateIn.StatusCode)
			}
		})
	}
}

func TestHeadlessMalformedOversizeAndSDKErrors(t *testing.T) {
	dims := func(w, h string) map[string]string {
		return map[string]string{headerRenderWidth: w, headerRenderHeight: h}
	}
	cases := []struct {
		name        string
		contentType string
		headers     map[string]string
		body        string
		wantStatus  int
	}{
		{"wrong mime", "text/plain", dims("1", "1"), "x", http.StatusUnsupportedMediaType},
		{"svg for png", "image/svg+xml", dims("1", "1"), "<svg/>", http.StatusUnsupportedMediaType},
		{"missing width", "image/png", map[string]string{headerRenderHeight: "1"}, "x", http.StatusBadRequest},
		{"nan width", "image/png", dims("NaN", "1"), "x", http.StatusBadRequest},
		{"zero height", "image/png", dims("1", "0"), "x", http.StatusBadRequest},
		{"empty image", "image/png", dims("1", "1"), "", http.StatusBadRequest},
		{"oversize image", "image/png", dims("1", "1"), strings.Repeat("x", 300), http.StatusRequestEntityTooLarge},
		{"malformed error json", "application/json", nil, "{", http.StatusBadRequest},
		{"empty error json", "application/json", nil, `{"error":" "}`, http.StatusBadRequest},
		{"oversize error json", "application/json", nil, `{"error":"` + strings.Repeat("x", 5000) + `"}`, http.StatusRequestEntityTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := listenTestHeadless(t, t.Context(), testHeadlessPayload(render.FormatPNG), testHeadlessAssets())
			srv.maxImageBytes = 256
			client := newBootstrappedClient(t, srv)

			resp := postHeadlessResult(t, client, srv, tc.contentType, tc.headers, strings.NewReader(tc.body))
			_ = resp.Body.Close()
			if resp.StatusCode != tc.wantStatus {
				t.Errorf("status = %d, want %d", resp.StatusCode, tc.wantStatus)
			}
			_, err := srv.Wait()
			if err == nil || !strings.Contains(err.Error(), "invalid render result") {
				t.Errorf("Wait() err = %v, want invalid render result", err)
			}
		})
	}

	t.Run("sdk export error", func(t *testing.T) {
		srv := listenTestHeadless(t, t.Context(), testHeadlessPayload(render.FormatPNG), testHeadlessAssets())
		client := newBootstrappedClient(t, srv)
		errBody, err := json.Marshal(map[string]string{"error": `frame "Auth" not found`})
		if err != nil {
			t.Fatal(err)
		}
		resp := postHeadlessResult(t, client, srv, "application/json", nil, bytes.NewReader(errBody))
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Errorf("status = %d, want 204", resp.StatusCode)
		}
		_, err = srv.Wait()
		if err == nil || err.Error() != `browser export failed: frame "Auth" not found` {
			t.Errorf("Wait() err = %v", err)
		}
	})
}

func TestHeadlessConcurrentResultReservation(t *testing.T) {
	srv := listenTestHeadless(t, t.Context(), testHeadlessPayload(render.FormatPNG), testHeadlessAssets())
	client := newBootstrappedClient(t, srv)

	const callers = 8
	start := make(chan struct{})
	var accepted, gone atomic.Int32
	var wg sync.WaitGroup
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			resp := postHeadlessResult(t, client, srv, "image/png", map[string]string{
				headerRenderWidth:  "10",
				headerRenderHeight: "10",
			}, strings.NewReader("ok"))
			_ = resp.Body.Close()
			switch resp.StatusCode {
			case http.StatusNoContent:
				accepted.Add(1)
			case http.StatusGone:
				gone.Add(1)
			default:
				t.Errorf("unexpected status %d", resp.StatusCode)
			}
		}()
	}
	close(start)
	wg.Wait()

	if accepted.Load() != 1 || gone.Load() != callers-1 {
		t.Fatalf("accepted=%d gone=%d, want 1 and %d", accepted.Load(), gone.Load(), callers-1)
	}
	img, err := srv.Wait()
	if err != nil || string(img.Bytes) != "ok" {
		t.Fatalf("Wait() = (%+v, %v)", img, err)
	}
}

func TestHeadlessCancellationCloseAndServeFailure(t *testing.T) {
	t.Run("context cancel cause", func(t *testing.T) {
		cause := errors.New("browser exited early")
		ctx, cancel := context.WithCancelCause(t.Context())
		srv := listenTestHeadless(t, ctx, testHeadlessPayload(render.FormatPNG), testHeadlessAssets())
		client := newBootstrappedClient(t, srv)

		cancel(cause)
		_, err := srv.Wait()
		if !errors.Is(err, cause) {
			t.Errorf("Wait() err = %v, want %v", err, cause)
		}

		resp := postHeadlessResult(t, client, srv, "image/png", map[string]string{
			headerRenderWidth:  "1",
			headerRenderHeight: "1",
		}, strings.NewReader("late"))
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusGone {
			t.Errorf("late POST after cancel = %d, want 410", resp.StatusCode)
		}
	})

	t.Run("close before wait", func(t *testing.T) {
		srv := listenTestHeadless(t, t.Context(), testHeadlessPayload(render.FormatPNG), testHeadlessAssets())
		addr := srv.addr
		if err := srv.Close(); err != nil {
			t.Fatalf("Close() error = %v", err)
		}
		if err := srv.Close(); err != nil {
			t.Fatalf("second Close() error = %v", err)
		}
		_, err := srv.Wait()
		if !errors.Is(err, errHeadlessClosed) {
			t.Errorf("Wait() err = %v, want errHeadlessClosed", err)
		}
		conn, dialErr := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			t.Error("listener still accepting connections after Close")
		}
	})

	t.Run("serve failure fails waiter", func(t *testing.T) {
		ln := failingListener{err: errors.New("accept boom")}
		srv := serveHeadlessListener(t.Context(), ln, []byte("{}"), render.FormatPNG, contentTypePNG, testHeadlessAssets(), "launch", "cookie")
		t.Cleanup(func() { _ = srv.Close() })

		_, err := srv.Wait()
		if err == nil || !strings.Contains(err.Error(), "accept boom") {
			t.Errorf("Wait() err = %v, want accept boom", err)
		}
	})
}

func TestHeadlessStalledUploadInterruptedByDeadlineAndClose(t *testing.T) {
	t.Run("deadline interrupts stalled upload", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
		defer cancel()
		srv := listenTestHeadless(t, ctx, testHeadlessPayload(render.FormatPNG), testHeadlessAssets())
		client := newBootstrappedClient(t, srv)

		pr, pw := io.Pipe()
		t.Cleanup(func() { _ = pw.Close() })
		go func() { _, _ = pw.Write([]byte("partial")) }()

		uploadStatus := make(chan int, 1)
		uploadErr := make(chan error, 1)
		go func() {
			req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, "http://"+srv.addr+"/api/render/headless/result", pr)
			if err != nil {
				uploadErr <- err
				return
			}
			req.Header.Set("Origin", "http://"+srv.addr)
			req.Header.Set("Content-Type", "image/png")
			req.Header.Set(headerRenderWidth, "10")
			req.Header.Set(headerRenderHeight, "10")
			resp, err := client.Do(req)
			if err != nil {
				uploadErr <- err
				return
			}
			_ = resp.Body.Close()
			uploadStatus <- resp.StatusCode
		}()

		_, err := srv.Wait()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Wait() err = %v, want DeadlineExceeded", err)
		}

		select {
		case code := <-uploadStatus:
			if code != http.StatusGone {
				t.Errorf("stalled upload status = %d, want 410", code)
			}
		case err := <-uploadErr:
			t.Fatalf("stalled upload error: %v", err)
		case <-time.After(headlessTestTimeout):
			t.Fatal("stalled upload was not interrupted")
		}
	})

	t.Run("close interrupts stalled upload without draining", func(t *testing.T) {
		srv := listenTestHeadless(t, t.Context(), testHeadlessPayload(render.FormatPNG), testHeadlessAssets())
		client := newBootstrappedClient(t, srv)

		pr, pw := io.Pipe()
		t.Cleanup(func() { _ = pw.Close() })
		firstChunkSent := make(chan struct{})
		go func() {
			_, _ = pw.Write([]byte("partial"))
			close(firstChunkSent)
		}()

		uploadDone := make(chan struct{})
		go func() {
			defer close(uploadDone)
			req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, "http://"+srv.addr+"/api/render/headless/result", pr)
			if err != nil {
				return
			}
			req.Header.Set("Origin", "http://"+srv.addr)
			req.Header.Set("Content-Type", "image/png")
			req.Header.Set(headerRenderWidth, "10")
			req.Header.Set(headerRenderHeight, "10")
			resp, err := client.Do(req)
			if err == nil {
				_ = resp.Body.Close()
			}
		}()

		<-firstChunkSent
		deadline := time.Now().Add(headlessTestTimeout)
		for {
			srv.mu.Lock()
			rec := srv.receiving
			srv.mu.Unlock()
			if rec {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("upload never entered receiving state")
			}
			time.Sleep(5 * time.Millisecond)
		}

		closeDone := make(chan error, 1)
		go func() { closeDone <- srv.Close() }()
		select {
		case err := <-closeDone:
			if err != nil {
				t.Fatalf("Close() error = %v", err)
			}
		case <-time.After(headlessTestTimeout):
			t.Fatal("Close() blocked on stalled upload")
		}
		_, waitErr := srv.Wait()
		if !errors.Is(waitErr, errHeadlessClosed) {
			t.Errorf("Wait() err = %v, want errHeadlessClosed", waitErr)
		}
		_ = pw.Close()
		select {
		case <-uploadDone:
		case <-time.After(headlessTestTimeout):
			t.Fatal("upload goroutine did not exit after Close()")
		}
	})
}

type failingListener struct {
	err error
}

func (f failingListener) Accept() (net.Conn, error) { return nil, f.err }
func (f failingListener) Close() error              { return nil }
func (f failingListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 12345}
}

func TestHeadlessExcludesNotesConfigRoute(t *testing.T) {
	srv := listenTestHeadless(t, t.Context(), testHeadlessPayload(render.FormatPNG), testHeadlessAssets())
	client := newBootstrappedClient(t, srv)
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/control/notes/config"},
		{http.MethodPost, "/api/control/review/wait"},
		{http.MethodGet, "/api/notes"},
		{http.MethodPost, "/api/review/submit"},
	} {
		req, err := http.NewRequestWithContext(t.Context(), tc.method, "http://"+srv.addr+tc.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", "http://"+srv.addr)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s on headless: %v", tc.method, tc.path, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("headless %s %s status = %d, want 404", tc.method, tc.path, resp.StatusCode)
		}
	}
}
