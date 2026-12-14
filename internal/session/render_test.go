package session_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dbrmbota/excaly/internal/render"
	"github.com/dbrmbota/excaly/internal/session"
)

const sceneWithIndices = `{"type":"excalidraw","elements":[{"id":"a","index":"a0","custom":{"keep":1}}],"files":{}}`

func testPayload(format render.Format) render.Payload {
	return render.Payload{
		Scene: json.RawMessage(sceneWithIndices),
		Options: render.Options{
			Format:     format,
			ElementIDs: []string{"a", "b"},
			Scale:      2,
			Background: render.BackgroundTransparent,
		},
	}
}

func deadlineCtx(t *testing.T, d time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), d)
	t.Cleanup(cancel)
	return ctx
}

type capturedRender struct {
	mu          sync.Mutex
	hits        int
	auth        string
	origin      []string
	cookie      string
	contentType string
	contentLen  int64
	body        []byte
}

func (c *capturedRender) record(r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hits++
	c.auth = r.Header.Get("Authorization")
	c.origin = append([]string(nil), r.Header.Values("Origin")...)
	c.cookie = r.Header.Get("Cookie")
	c.contentType = r.Header.Get("Content-Type")
	c.contentLen = r.ContentLength
	c.body = body
}

func (c *capturedRender) hitCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hits
}

func imageHandler(capture *capturedRender, contentType, width, height string, data []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		capture.record(r)
		w.Header().Set("Content-Type", contentType)
		if width != "" {
			w.Header().Set("X-Excaly-Width", width)
		}
		if height != "" {
			w.Header().Set("X-Excaly-Height", height)
		}
		_, _ = w.Write(data)
	}
}

func failureHandler(capture *capturedRender, status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		capture.record(r)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func renderStub(t *testing.T, handler http.HandlerFunc) (*stubControl, session.Descriptor) {
	t.Helper()
	_, canonical := canonicalScene(t)
	stub, addr := newStubControl(t, canonical)
	stub.setRenderHandler(handler)
	return stub, makeDesc(canonical, addr, stub.token)
}

func TestClientRenderSendsBearerJSONWithRemainingBudget(t *testing.T) {
	capture := &capturedRender{}
	_, desc := renderStub(t, imageHandler(capture, "image/png", "800", "600", []byte("png")))

	if _, err := session.NewClient().Render(deadlineCtx(t, 30*time.Second), desc, testPayload(render.FormatPNG)); err != nil {
		t.Fatalf("Render: %v", err)
	}
	capture.mu.Lock()
	defer capture.mu.Unlock()
	if capture.auth != "Bearer "+desc.Token || len(capture.origin) != 0 || capture.cookie != "" {
		t.Errorf("auth=%q origin=%v cookie=%q", capture.auth, capture.origin, capture.cookie)
	}
	if capture.contentType != "application/json" {
		t.Errorf("Content-Type = %q", capture.contentType)
	}
	if capture.contentLen != int64(len(capture.body)) {
		t.Errorf("Content-Length = %d, body %d bytes", capture.contentLen, len(capture.body))
	}
	var sent struct {
		Scene     json.RawMessage `json:"scene"`
		Options   render.Options  `json:"options"`
		TimeoutMs int64           `json:"timeoutMs"`
	}
	if err := json.Unmarshal(capture.body, &sent); err != nil {
		t.Fatalf("body %q: %v", capture.body, err)
	}
	if string(sent.Scene) != sceneWithIndices {
		t.Errorf("scene = %s, want preserved bytes", sent.Scene)
	}
	want := testPayload(render.FormatPNG).Options
	if sent.Options.Format != want.Format || sent.Options.Scale != want.Scale || sent.Options.Background != want.Background ||
		strings.Join(sent.Options.ElementIDs, ",") != "a,b" {
		t.Errorf("options = %+v, want %+v", sent.Options, want)
	}
	if sent.TimeoutMs < 29000 || sent.TimeoutMs > 30000 {
		t.Errorf("timeoutMs = %d, want the remaining budget just under 30000", sent.TimeoutMs)
	}
}

func TestClientRenderReturnsImageAndNumericMetadata(t *testing.T) {
	cases := []struct {
		name        string
		format      render.Format
		contentType string
		width       string
		height      string
		wantW       float64
		wantH       float64
	}{
		{"png", render.FormatPNG, "image/png", "800", "600", 800, 600},
		{"svg fractions", render.FormatSVG, "image/svg+xml; charset=utf-8", "123.5", "67.25", 123.5, 67.25},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, desc := renderStub(t, imageHandler(&capturedRender{}, tc.contentType, tc.width, tc.height, []byte("bytes")))
			img, err := session.NewClient().Render(deadlineCtx(t, 5*time.Second), desc, testPayload(tc.format))
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			if string(img.Bytes) != "bytes" || img.Format != tc.format || img.Width != tc.wantW || img.Height != tc.wantH {
				t.Errorf("image = %+v", img)
			}
		})
	}
}

func TestClientRenderRejectsBadSuccessResponses(t *testing.T) {
	cases := map[string]http.HandlerFunc{
		"wrong content type":  imageHandler(&capturedRender{}, "text/plain", "1", "1", []byte("x")),
		"svg for png request": imageHandler(&capturedRender{}, "image/svg+xml", "1", "1", []byte("<svg/>")),
		"json content type":   imageHandler(&capturedRender{}, "application/json", "1", "1", []byte("{}")),
		"empty body":          imageHandler(&capturedRender{}, "image/png", "1", "1", nil),
		"missing width":       imageHandler(&capturedRender{}, "image/png", "", "1", []byte("x")),
		"missing height":      imageHandler(&capturedRender{}, "image/png", "1", "", []byte("x")),
		"non numeric width":   imageHandler(&capturedRender{}, "image/png", "wide", "1", []byte("x")),
		"zero height":         imageHandler(&capturedRender{}, "image/png", "1", "0", []byte("x")),
		"truncated body": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Content-Length", "100")
			w.Header().Set("X-Excaly-Width", "1")
			w.Header().Set("X-Excaly-Height", "1")
			_, _ = w.Write([]byte("short"))
		},
	}
	for name, handler := range cases {
		t.Run(name, func(t *testing.T) {
			_, desc := renderStub(t, handler)
			if _, err := session.NewClient().Render(deadlineCtx(t, 5*time.Second), desc, testPayload(render.FormatPNG)); err == nil {
				t.Fatal("Render succeeded")
			} else if errors.Is(err, render.ErrNoTab) {
				t.Fatalf("error = %v, must not read as no-tab", err)
			}
		})
	}
}

func TestClientRenderClassifiesFailures(t *testing.T) {
	const (
		noTab = iota
		renderErr
		other
	)
	cases := []struct {
		name   string
		status int
		body   string
		want   int
		code   string
	}{
		{"no tab", 409, `{"code":"no_tab","error":"no open browser tab"}`, noTab, ""},
		{"busy", 409, `{"code":"busy","error":"x"}`, renderErr, "busy"},
		{"export failed", 422, `{"code":"export_failed","error":"frame missing"}`, renderErr, "export_failed"},
		{"tab disconnected", 502, `{"code":"tab_disconnected","error":"x"}`, renderErr, "tab_disconnected"},
		{"invalid result", 502, `{"code":"invalid_result","error":"x"}`, renderErr, "invalid_result"},
		{"timeout", 504, `{"code":"timeout","error":"x"}`, renderErr, "timeout"},
		{"shutting down", 503, `{"code":"shutting_down","error":"x"}`, renderErr, "shutting_down"},
		{"409 without code", 409, `{"error":"conflict"}`, other, ""},
		{"409 not json", 409, `conflict`, other, ""},
		{"409 unknown code", 409, `{"code":"other","error":"x"}`, other, ""},
		{"no_tab code on 500", 500, `{"code":"no_tab","error":"x"}`, other, ""},
		{"no_tab code on 404", 404, `{"code":"no_tab","error":"x"}`, other, ""},
		{"busy code on 422", 422, `{"code":"busy","error":"x"}`, other, ""},
		{"export_failed on 409", 409, `{"code":"export_failed","error":"x"}`, other, ""},
		{"400", 400, `{"error":"bad"}`, other, ""},
		{"401", 401, `{"error":"unauthorized"}`, other, ""},
		{"404 old server", 404, `{"error":"not found"}`, other, ""},
		{"405", 405, `{"error":"method not allowed"}`, other, ""},
		{"413", 413, `{"error":"request body too large"}`, other, ""},
		{"415", 415, `{"error":"content type"}`, other, ""},
		{"500", 500, `{"error":"boom"}`, other, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, desc := renderStub(t, failureHandler(&capturedRender{}, tc.status, tc.body))
			_, err := session.NewClient().Render(deadlineCtx(t, 5*time.Second), desc, testPayload(render.FormatPNG))
			if err == nil {
				t.Fatal("Render succeeded")
			}
			var renderFailure *session.RenderError
			isRenderErr := errors.As(err, &renderFailure)
			switch tc.want {
			case noTab:
				if !errors.Is(err, render.ErrNoTab) || isRenderErr {
					t.Fatalf("error = %v, want ErrNoTab", err)
				}
			case renderErr:
				if errors.Is(err, render.ErrNoTab) || !isRenderErr || renderFailure.Code != tc.code {
					t.Fatalf("error = %v, want RenderError %q", err, tc.code)
				}
			default:
				if errors.Is(err, render.ErrNoTab) || isRenderErr {
					t.Fatalf("error = %v, must be neither no-tab nor a render error", err)
				}
			}
		})
	}
}

func TestClientRenderDoesNotFollowRedirects(t *testing.T) {
	stub, desc := renderStub(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/api/health2", http.StatusTemporaryRedirect)
	})
	_, err := session.NewClient().Render(deadlineCtx(t, 5*time.Second), desc, testPayload(render.FormatPNG))
	if err == nil || errors.Is(err, render.ErrNoTab) {
		t.Fatalf("error = %v, want non-no-tab failure", err)
	}
	if _, _, redirectHits, _, _, _ := stub.snapshot(); redirectHits != 0 {
		t.Errorf("redirect followed: %d hits", redirectHits)
	}
}

func TestClientRenderIgnoresProbeTimeoutButHonorsDeadline(t *testing.T) {
	slow := func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
		imageHandler(&capturedRender{}, "image/png", "1", "1", []byte("x"))(w, r)
	}
	stub, desc := renderStub(t, slow)
	client := session.NewClientWithTimeout(20 * time.Millisecond)

	if _, err := client.Render(deadlineCtx(t, 5*time.Second), desc, testPayload(render.FormatPNG)); err != nil {
		t.Fatalf("Render with 20ms probe timeout: %v", err)
	}
	stub.mu.Lock()
	stub.delay = 100 * time.Millisecond
	stub.mu.Unlock()
	if _, err := client.Health(t.Context(), desc); err == nil {
		t.Fatal("Health ignored its probe timeout")
	}
	stub.mu.Lock()
	stub.delay = 0
	stub.mu.Unlock()

	_, err := session.NewClient().Render(deadlineCtx(t, 40*time.Millisecond), desc, testPayload(render.FormatPNG))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want deadline exceeded", err)
	}
}

func TestClientRenderNeedsMillisecondAndDeadlineBeforeTransfer(t *testing.T) {
	capture := &capturedRender{}
	_, desc := renderStub(t, imageHandler(capture, "image/png", "1", "1", []byte("x")))
	client := session.NewClient()

	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Microsecond)
	defer cancel()
	if _, err := client.Render(ctx, desc, testPayload(render.FormatPNG)); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("sub-millisecond budget error = %v, want deadline exceeded", err)
	}
	if _, err := client.Render(t.Context(), desc, testPayload(render.FormatPNG)); err == nil {
		t.Error("Render without a deadline succeeded")
	}
	if capture.hitCount() != 0 {
		t.Errorf("server hit %d times, want 0", capture.hitCount())
	}
}

func TestClientRenderRejectsInvalidDescriptorAndOversizeInput(t *testing.T) {
	capture := &capturedRender{}
	_, desc := renderStub(t, imageHandler(capture, "image/png", "1", "1", []byte("x")))
	client := session.NewClient()

	bad := desc
	bad.Token = ""
	if _, err := client.Render(deadlineCtx(t, 5*time.Second), bad, testPayload(render.FormatPNG)); err == nil {
		t.Error("Render with invalid descriptor succeeded")
	}

	huge := testPayload(render.FormatPNG)
	huge.Scene = json.RawMessage(`{"elements":[],"pad":"` + strings.Repeat("x", render.MaxSceneBytes) + `"}`)
	if _, err := client.Render(deadlineCtx(t, 5*time.Second), desc, huge); err == nil {
		t.Error("Render with oversize input succeeded")
	}
	if capture.hitCount() != 0 {
		t.Errorf("server hit %d times, want 0", capture.hitCount())
	}
}

type liveFixture struct {
	stub     *stubControl
	capture  *capturedRender
	descPath string
	exec     session.LiveExecutor
	input    render.Input
}

func newLiveFixture(t *testing.T, handler func(*capturedRender) http.HandlerFunc) *liveFixture {
	t.Helper()
	reg, scene, canonical := setupRegistry(t)
	stub, addr := newStubControl(t, canonical)
	capture := &capturedRender{}
	stub.setRenderHandler(handler(capture))
	stub.setTabs(1)
	result, err := reg.Acquire(t.Context(), scene, startStub(stub, addr))
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	t.Cleanup(func() { _ = result.Release() })
	return &liveFixture{
		stub:     stub,
		capture:  capture,
		descPath: reg.DescriptorPath(canonical),
		exec:     session.LiveExecutor{Registry: reg, Client: session.NewClient()},
		input:    render.Input{File: canonical, Payload: testPayload(render.FormatPNG)},
	}
}

func okHandler(capture *capturedRender) http.HandlerFunc {
	return imageHandler(capture, "image/png", "10", "20", []byte("png"))
}

func TestLiveExecutorRendersThroughExistingTab(t *testing.T) {
	fx := newLiveFixture(t, okHandler)
	img, err := fx.exec.Execute(deadlineCtx(t, 5*time.Second), fx.input)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if string(img.Bytes) != "png" || img.Width != 10 || img.Height != 20 {
		t.Errorf("image = %+v", img)
	}
	if fx.capture.hitCount() != 1 {
		t.Errorf("render hits = %d", fx.capture.hitCount())
	}
}

func TestLiveExecutorNoTabClassification(t *testing.T) {
	t.Run("missing session", func(t *testing.T) {
		reg, _, canonical := setupRegistry(t)
		exec := session.LiveExecutor{Registry: reg, Client: session.NewClient()}
		_, err := exec.Execute(deadlineCtx(t, 5*time.Second), render.Input{File: canonical, Payload: testPayload(render.FormatPNG)})
		if !errors.Is(err, render.ErrNoTab) {
			t.Fatalf("error = %v, want ErrNoTab", err)
		}
	})
	t.Run("stale session keeps descriptor", func(t *testing.T) {
		reg, _, canonical := setupRegistry(t)
		path := writeDescManual(t, reg, canonical, makeDesc(canonical, deadAddr(t), "tok"))
		before, err := os.ReadFile(path) //nolint:gosec // G304: test-owned descriptor
		if err != nil {
			t.Fatal(err)
		}
		exec := session.LiveExecutor{Registry: reg, Client: session.NewClient()}
		_, err = exec.Execute(deadlineCtx(t, 5*time.Second), render.Input{File: canonical, Payload: testPayload(render.FormatPNG)})
		if !errors.Is(err, render.ErrNoTab) {
			t.Fatalf("error = %v, want ErrNoTab", err)
		}
		after, err := os.ReadFile(path) //nolint:gosec // G304: test-owned descriptor
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("descriptor changed: %q -> %q (%v)", before, after, err)
		}
	})
	t.Run("healthy zero tabs", func(t *testing.T) {
		fx := newLiveFixture(t, okHandler)
		fx.stub.setTabs(0)
		_, err := fx.exec.Execute(deadlineCtx(t, 5*time.Second), fx.input)
		if !errors.Is(err, render.ErrNoTab) {
			t.Fatalf("error = %v, want ErrNoTab", err)
		}
		if fx.capture.hitCount() != 0 {
			t.Error("render endpoint hit without a tab")
		}
	})
	t.Run("explicit pre-dispatch no_tab", func(t *testing.T) {
		fx := newLiveFixture(t, func(c *capturedRender) http.HandlerFunc {
			return failureHandler(c, 409, `{"code":"no_tab","error":"no open browser tab"}`)
		})
		_, err := fx.exec.Execute(deadlineCtx(t, 5*time.Second), fx.input)
		if !errors.Is(err, render.ErrNoTab) {
			t.Fatalf("error = %v, want ErrNoTab", err)
		}
	})
}

func TestLiveExecutorOtherFailuresAreNotNoTab(t *testing.T) {
	cases := map[string]struct {
		status int
		body   string
	}{
		"busy":          {409, `{"code":"busy","error":"x"}`},
		"export failed": {422, `{"code":"export_failed","error":"x"}`},
		"timeout":       {504, `{"code":"timeout","error":"x"}`},
		"unauthorized":  {401, `{"error":"unauthorized"}`},
		"server error":  {500, `{"error":"boom"}`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fx := newLiveFixture(t, func(c *capturedRender) http.HandlerFunc { return failureHandler(c, tc.status, tc.body) })
			_, err := fx.exec.Execute(deadlineCtx(t, 5*time.Second), fx.input)
			if err == nil || errors.Is(err, render.ErrNoTab) {
				t.Fatalf("error = %v, want non-no-tab failure", err)
			}
			if got := readDescriptor(t, fx.descPath); got == "" {
				t.Error("descriptor was cleared")
			}
		})
	}
}

func readDescriptor(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path) //nolint:gosec // G304: test-owned descriptor
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestLiveExecutorCancelledProbeIsNotStale(t *testing.T) {
	fx := newLiveFixture(t, okHandler)
	fx.stub.mu.Lock()
	fx.stub.delay = 500 * time.Millisecond
	fx.stub.mu.Unlock()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	time.AfterFunc(50*time.Millisecond, cancel)

	_, err := fx.exec.Execute(ctx, fx.input)
	if !errors.Is(err, context.Canceled) || errors.Is(err, render.ErrNoTab) {
		t.Fatalf("error = %v, want context.Canceled and not no-tab", err)
	}
	if fx.capture.hitCount() != 0 {
		t.Error("render endpoint hit after cancellation")
	}
}

func TestLiveExecutorDeadlineDuringRenderIsDeadline(t *testing.T) {
	fx := newLiveFixture(t, func(c *capturedRender) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(300 * time.Millisecond)
			okHandler(c)(w, r)
		}
	})
	_, err := fx.exec.Execute(deadlineCtx(t, 100*time.Millisecond), fx.input)
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, render.ErrNoTab) {
		t.Fatalf("error = %v, want deadline exceeded", err)
	}
}

func TestLiveExecutorRenderOutlivesProbeTimeout(t *testing.T) {
	reg, scene, canonical := setupRegistryWithClient(t, session.NewClientWithTimeout(50*time.Millisecond))
	stub, addr := newStubControl(t, canonical)
	capture := &capturedRender{}
	stub.setTabs(1)
	stub.setRenderHandler(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		okHandler(capture)(w, r)
	})
	result, err := reg.Acquire(t.Context(), scene, startStub(stub, addr))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = result.Release() }()

	exec := session.LiveExecutor{Registry: reg, Client: session.NewClient()}
	input := render.Input{File: canonical, Payload: testPayload(render.FormatPNG)}
	if _, err := exec.Execute(deadlineCtx(t, 5*time.Second), input); err != nil {
		t.Fatalf("Execute: %v", err)
	}
}
