package session_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dbrmbota/excaly/internal/paths"
	"github.com/dbrmbota/excaly/internal/session"
)

type stubControl struct {
	srv               *httptest.Server
	closeOnce         sync.Once
	mu                sync.Mutex
	canonical         string
	token             string
	revision          int64
	tabs              int
	healthFilePath    string
	shutdownCode      int
	selectionCode     int
	selectionRaw      string
	selectionState    session.Selection
	malformed         bool
	redirect          bool
	delay             time.Duration
	healthHits        int
	shutdownHits      int
	redirectHits      int
	lastAuth          string
	lastOrigin        []string
	lastCookie        string
	notesFile         string
	notesConfigErr    int
	renderHandler     http.HandlerFunc
	waitReviewHandler http.HandlerFunc
}

func newStubControl(t *testing.T, canonical string) (*stubControl, string) {
	t.Helper()
	stub := &stubControl{canonical: canonical, token: "test-token-123", revision: 7, healthFilePath: canonical}
	stub.srv = httptest.NewServer(http.HandlerFunc(stub.serveHTTP))
	t.Cleanup(stub.srvClose)
	return stub, strings.TrimPrefix(stub.srv.URL, "http://")
}

func (s *stubControl) srvClose() {
	s.closeOnce.Do(func() { s.srv.Close() })
}

func (s *stubControl) serveHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.lastAuth = r.Header.Get("Authorization")
	s.lastOrigin = append([]string(nil), r.Header.Values("Origin")...)
	s.lastCookie = r.Header.Get("Cookie")
	delay := s.delay
	s.mu.Unlock()
	if delay > 0 {
		time.Sleep(delay)
	}
	switch r.URL.Path {
	case "/api/health":
		s.mu.Lock()
		s.healthHits++
		noFollow := s.redirect
		malformed := s.malformed
		revision, tabs, filePath := s.revision, s.tabs, s.healthFilePath
		token := s.token
		s.mu.Unlock()
		if noFollow {
			http.Redirect(w, r, "/api/health2", http.StatusTemporaryRedirect)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+token {
			writeStubJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		if malformed {
			_, _ = fmt.Fprint(w, "{")
			return
		}
		writeStubJSON(w, http.StatusOK, session.Health{Status: "ok", FilePath: filePath, Revision: revision, Tabs: tabs})
	case "/api/health2":
		s.mu.Lock()
		s.redirectHits++
		s.mu.Unlock()
		writeStubJSON(w, http.StatusOK, session.Health{Status: "ok", FilePath: s.canonical, Revision: 1})
	case "/api/control/selection":
		s.mu.Lock()
		noFollow := s.redirect
		malformed := s.malformed
		code := s.selectionCode
		raw := s.selectionRaw
		sel := s.selectionState
		token := s.token
		s.mu.Unlock()
		if noFollow {
			http.Redirect(w, r, "/api/health2", http.StatusTemporaryRedirect)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+token {
			writeStubJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		if malformed {
			_, _ = fmt.Fprint(w, "{")
			return
		}
		if code != 0 && code != http.StatusOK {
			writeStubJSON(w, code, map[string]string{"error": "selection error"})
			return
		}
		if raw != "" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, raw)
			return
		}
		writeStubJSON(w, http.StatusOK, sel)
	case "/api/control/shutdown":
		s.mu.Lock()
		s.shutdownHits++
		code := s.shutdownCode
		if code == 0 {
			code = http.StatusAccepted
		}
		token := s.token
		s.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+token {
			writeStubJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		writeStubJSON(w, code, map[string]string{"status": "shutting_down"})
	case "/api/control/notes/config":
		s.mu.Lock()
		noFollow := s.redirect
		malformed := s.malformed
		code := s.notesConfigErr
		notesFile := s.notesFile
		token := s.token
		s.mu.Unlock()
		if noFollow {
			http.Redirect(w, r, "/api/health2", http.StatusTemporaryRedirect)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+token {
			writeStubJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		if malformed {
			_, _ = fmt.Fprint(w, "{")
			return
		}
		if code != 0 && code != http.StatusOK {
			writeStubJSON(w, code, map[string]string{"error": "notes config error"})
			return
		}
		writeStubJSON(w, http.StatusOK, session.NotesConfig{NotesFile: notesFile})
	case "/api/control/review/wait":
		s.mu.Lock()
		waitHandler := s.waitReviewHandler
		s.mu.Unlock()
		if waitHandler == nil {
			writeStubJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
			return
		}
		waitHandler(w, r)
	case "/api/control/render":
		s.mu.Lock()
		handler := s.renderHandler
		s.mu.Unlock()
		if handler == nil {
			writeStubJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
			return
		}
		handler(w, r)
	default:
		writeStubJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	}
}

func (s *stubControl) setRenderHandler(handler http.HandlerFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.renderHandler = handler
}

func (s *stubControl) setWaitReviewHandler(handler http.HandlerFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.waitReviewHandler = handler
}

func writeStubJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

func (s *stubControl) snapshot() (healthHits, shutdownHits, redirectHits int, auth string, origin []string, cookie string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.healthHits, s.shutdownHits, s.redirectHits, s.lastAuth, append([]string(nil), s.lastOrigin...), s.lastCookie
}

func (s *stubControl) setTabs(tabs int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tabs = tabs
}

func (s *stubControl) setHealthFilePath(path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.healthFilePath = path
}

func makeDesc(canonical, addr, token string) session.Descriptor {
	return session.Descriptor{
		Version:   1,
		PID:       os.Getpid(),
		FilePath:  canonical,
		Addr:      addr,
		URL:       "http://" + addr + "/",
		Token:     token,
		StartedAt: time.Now().UTC(),
	}
}

// canonicalScene creates a real temp scene file and returns its canonical path.
func canonicalScene(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	scene := filepath.Join(dir, "scene.excalidraw")
	if err := os.WriteFile(scene, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	canonical, err := paths.Resolve(scene)
	if err != nil {
		t.Fatalf("paths.Resolve(): %v", err)
	}
	return dir, canonical
}

func TestClientHealthSuccess(t *testing.T) {
	_, canonical := canonicalScene(t)
	stub, addr := newStubControl(t, canonical)
	stub.setTabs(3)
	desc := makeDesc(canonical, addr, stub.token)

	health, err := session.NewClient().Health(t.Context(), desc)
	if err != nil {
		t.Fatalf("Health(): %v", err)
	}
	if health.Status != "ok" || health.FilePath != canonical || health.Revision != 7 || health.Tabs != 3 {
		t.Errorf("Health() = %+v, want ok %q rev 7 tabs 3", health, canonical)
	}
	_, _, _, auth, origin, cookie := stub.snapshot()
	if auth != "Bearer "+stub.token {
		t.Errorf("Authorization = %q, want Bearer token", auth)
	}
	if len(origin) != 0 {
		t.Errorf("Origin sent = %v, want none", origin)
	}
	if cookie != "" {
		t.Errorf("Cookie sent = %q, want none", cookie)
	}
}

func TestClientHealthErrors(t *testing.T) {
	_, canonical := canonicalScene(t)
	stub, addr := newStubControl(t, canonical)
	client := session.NewClient()

	if _, err := client.Health(t.Context(), makeDesc(canonical, addr, "wrong")); err == nil {
		t.Error("Health(wrong token) error = nil, want error")
	}

	stub.mu.Lock()
	stub.malformed = true
	stub.mu.Unlock()
	if _, err := client.Health(t.Context(), makeDesc(canonical, addr, stub.token)); err == nil {
		t.Error("Health(malformed) error = nil, want error")
	}
	stub.mu.Lock()
	stub.malformed = false
	stub.redirect = true
	stub.mu.Unlock()
	if _, err := client.Health(t.Context(), makeDesc(canonical, addr, stub.token)); err == nil {
		t.Error("Health(redirect) error = nil, want error")
	}
	if _, _, redirectHits, _, _, _ := stub.snapshot(); redirectHits != 0 {
		t.Errorf("redirect followed %d times, want 0", redirectHits)
	}
}

func TestClientShutdownExpects202(t *testing.T) {
	_, canonical := canonicalScene(t)
	stub, addr := newStubControl(t, canonical)
	client := session.NewClient()
	desc := makeDesc(canonical, addr, stub.token)

	if err := client.Shutdown(t.Context(), desc); err != nil {
		t.Fatalf("Shutdown(202): %v", err)
	}
	stub.mu.Lock()
	stub.shutdownCode = http.StatusOK
	stub.mu.Unlock()
	if err := client.Shutdown(t.Context(), desc); err == nil {
		t.Error("Shutdown(200) error = nil, want error")
	}
	if err := client.Shutdown(t.Context(), makeDesc(canonical, addr, "wrong")); err == nil {
		t.Error("Shutdown(wrong token) error = nil, want error")
	}
}

func TestClientRejectsNonLoopbackAndBadDescriptors(t *testing.T) {
	_, canonical := canonicalScene(t)
	_, addr := newStubControl(t, canonical)
	client := session.NewClient()
	good := makeDesc(canonical, addr, "tok")

	mutations := map[string]func(*session.Descriptor){
		"localhost addr":    func(d *session.Descriptor) { d.Addr = "localhost:1234"; d.URL = "http://localhost:1234/" },
		"remote addr":       func(d *session.Descriptor) { d.Addr = "example.com:1234"; d.URL = "http://example.com:1234/" },
		"empty token":       func(d *session.Descriptor) { d.Token = "" },
		"version 2":         func(d *session.Descriptor) { d.Version = 2 },
		"url with token":    func(d *session.Descriptor) { d.URL = d.AuthURL() },
		"addr without port": func(d *session.Descriptor) { d.Addr = "127.0.0.1"; d.URL = "http://127.0.0.1/" },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			desc := good
			mutate(&desc)
			if _, err := client.Health(t.Context(), desc); err == nil {
				t.Error("Health() error = nil, want error")
			}
		})
	}
	if _, err := client.Health(t.Context(), makeDesc(canonical, addr, "")); err == nil {
		t.Error("Health(empty token desc) error = nil, want error")
	}
}

func TestClientIgnoresProxyEnv(t *testing.T) {
	proxyHits := 0
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		proxyHits++
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(proxy.Close)
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("http_proxy", proxy.URL)

	_, canonical := canonicalScene(t)
	stub, addr := newStubControl(t, canonical)
	if _, err := session.NewClient().Health(t.Context(), makeDesc(canonical, addr, stub.token)); err != nil {
		t.Fatalf("Health() with HTTP_PROXY set: %v", err)
	}
	if proxyHits != 0 {
		t.Errorf("proxy hit %d times, want 0", proxyHits)
	}
}

func TestClientTimeout(t *testing.T) {
	_, canonical := canonicalScene(t)
	stub, addr := newStubControl(t, canonical)
	stub.mu.Lock()
	stub.delay = 200 * time.Millisecond
	stub.mu.Unlock()
	client := session.NewClientWithTimeout(20 * time.Millisecond)
	if _, err := client.Health(t.Context(), makeDesc(canonical, addr, stub.token)); err == nil {
		t.Error("Health(slow stub, 20ms timeout) error = nil, want error")
	}
}

func TestDescriptorValidatePortAuthURL(t *testing.T) {
	_, canonical := canonicalScene(t)
	desc := makeDesc(canonical, "127.0.0.1:54321", "tok")
	if err := desc.Validate(canonical); err != nil {
		t.Fatalf("Validate(good): %v", err)
	}
	port, err := desc.Port()
	if err != nil || port != 54321 {
		t.Errorf("Port() = %d, %v; want 54321", port, err)
	}
	if got, want := desc.AuthURL(), "http://127.0.0.1:54321/?token=tok"; got != want {
		t.Errorf("AuthURL() = %q, want %q", got, want)
	}
	if err := desc.Validate("/other/file.excalidraw"); err == nil {
		t.Error("Validate(wrong expected path) error = nil, want error")
	}
	bad := desc
	bad.Addr = "127.0.0.1:99999"
	bad.URL = "http://127.0.0.1:99999/"
	if _, err := bad.Port(); err == nil {
		t.Error("Port() with port 99999 error = nil, want error")
	}
}

func TestClientSelectionPopulatedAndNullViewport(t *testing.T) {
	_, canonical := canonicalScene(t)
	stub, addr := newStubControl(t, canonical)
	want := session.Selection{
		SelectedElementIDs: []string{"el-1", "el-2"},
		Viewport:           &session.Viewport{X: 10, Y: -20, Width: 1000, Height: 700, Zoom: 1.5},
	}
	stub.mu.Lock()
	stub.selectionState = want
	stub.mu.Unlock()

	got, err := session.NewClient().Selection(t.Context(), makeDesc(canonical, addr, stub.token))
	if err != nil {
		t.Fatalf("Selection() populated error: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Selection() = %+v, want %+v", got, want)
	}
	_, _, _, auth, origin, cookie := stub.snapshot()
	if auth != "Bearer "+stub.token {
		t.Errorf("Authorization = %q, want Bearer token", auth)
	}
	if len(origin) != 0 {
		t.Errorf("Origin sent = %v, want none", origin)
	}
	if cookie != "" {
		t.Errorf("Cookie sent = %q, want none", cookie)
	}

	// Null viewport with empty slice.
	stub.mu.Lock()
	stub.selectionState = session.Selection{SelectedElementIDs: []string{}, Viewport: nil}
	stub.mu.Unlock()
	got, err = session.NewClient().Selection(t.Context(), makeDesc(canonical, addr, stub.token))
	if err != nil {
		t.Fatalf("Selection() null viewport error: %v", err)
	}
	if got.SelectedElementIDs == nil || len(got.SelectedElementIDs) != 0 || got.Viewport != nil {
		t.Fatalf("Selection() = %+v, want non-nil empty slice and nil viewport", got)
	}
}

func TestClientSelectionNormalizesNilSlice(t *testing.T) {
	_, canonical := canonicalScene(t)
	stub, addr := newStubControl(t, canonical)
	stub.mu.Lock()
	stub.selectionRaw = `{"selectedElementIds":null,"viewport":null}`
	stub.mu.Unlock()

	got, err := session.NewClient().Selection(t.Context(), makeDesc(canonical, addr, stub.token))
	if err != nil {
		t.Fatalf("Selection() error: %v", err)
	}
	if got.SelectedElementIDs == nil || len(got.SelectedElementIDs) != 0 || got.Viewport != nil {
		t.Fatalf("Selection() = %+v, want non-nil empty slice and nil viewport", got)
	}
}

func TestClientSelectionErrorsAndNoRedirect(t *testing.T) {
	_, canonical := canonicalScene(t)
	stub, addr := newStubControl(t, canonical)
	client := session.NewClient()

	if _, err := client.Selection(t.Context(), makeDesc(canonical, addr, "wrong")); err == nil {
		t.Error("Selection(wrong token) error = nil, want error")
	}

	bad := makeDesc(canonical, addr, stub.token)
	bad.Addr = "localhost:1234"
	bad.URL = "http://localhost:1234/"
	if _, err := client.Selection(t.Context(), bad); err == nil {
		t.Error("Selection(localhost addr) error = nil, want error")
	}

	stub.mu.Lock()
	stub.selectionCode = http.StatusInternalServerError
	stub.mu.Unlock()
	if _, err := client.Selection(t.Context(), makeDesc(canonical, addr, stub.token)); err == nil {
		t.Error("Selection(500) error = nil, want error")
	}

	stub.mu.Lock()
	stub.selectionCode = 0
	stub.malformed = true
	stub.mu.Unlock()
	if _, err := client.Selection(t.Context(), makeDesc(canonical, addr, stub.token)); err == nil {
		t.Error("Selection(malformed) error = nil, want error")
	}

	stub.mu.Lock()
	stub.malformed = false
	stub.redirect = true
	stub.mu.Unlock()
	if _, err := client.Selection(t.Context(), makeDesc(canonical, addr, stub.token)); err == nil {
		t.Error("Selection(redirect) error = nil, want error")
	}
	if _, _, redirectHits, _, _, _ := stub.snapshot(); redirectHits != 0 {
		t.Errorf("redirect followed %d times, want 0", redirectHits)
	}
}

func TestDefaultSessionsDir(t *testing.T) {
	t.Setenv("EXCALY_CACHE_DIR", "/tmp/excaly-test-cache")
	root, err := paths.CacheRoot()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := session.DefaultSessionsDir()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "sessions"); dir != want {
		t.Errorf("DefaultSessionsDir() = %q, want %q", dir, want)
	}

	t.Setenv("EXCALY_CACHE_DIR", "")
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Skipf("UserCacheDir unavailable: %v", err)
	}
	root, err = paths.CacheRoot()
	if err != nil {
		t.Fatal(err)
	}
	dir, err = session.DefaultSessionsDir()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(cache, "excaly", "sessions"); dir != want || dir != filepath.Join(root, "sessions") {
		t.Errorf("DefaultSessionsDir() = %q, want %q (root %q)", dir, want, root)
	}
}

func TestClientNotesConfig(t *testing.T) {
	canonical := "/tmp/scene.excalidraw"
	stub, addr := newStubControl(t, canonical)
	stub.notesFile = "/tmp/cache/notes/abc.json"
	client := session.NewClient()
	desc := makeDesc(canonical, addr, stub.token)

	cfg, err := client.NotesConfig(t.Context(), desc)
	if err != nil {
		t.Fatalf("NotesConfig() error: %v", err)
	}
	if cfg.NotesFile != stub.notesFile {
		t.Errorf("NotesFile = %q, want %q", cfg.NotesFile, stub.notesFile)
	}
	if stub.lastAuth != "Bearer "+stub.token || len(stub.lastOrigin) != 0 || stub.lastCookie != "" {
		t.Errorf("control headers auth=%q origin=%v cookie=%q", stub.lastAuth, stub.lastOrigin, stub.lastCookie)
	}

	stub.mu.Lock()
	stub.notesFile = ""
	stub.mu.Unlock()
	if _, err := client.NotesConfig(t.Context(), desc); err == nil {
		t.Error("NotesConfig(empty notesFile) = nil, want error")
	}

	stub.mu.Lock()
	stub.notesFile = "/tmp/cache/notes/abc.json"
	stub.notesConfigErr = http.StatusServiceUnavailable
	stub.mu.Unlock()
	if _, err := client.NotesConfig(t.Context(), desc); err == nil {
		t.Error("NotesConfig(503) = nil, want error")
	}

	stub.mu.Lock()
	stub.notesConfigErr = 0
	stub.malformed = true
	stub.mu.Unlock()
	if _, err := client.NotesConfig(t.Context(), desc); err == nil {
		t.Error("NotesConfig(malformed) = nil, want error")
	}

	stub.mu.Lock()
	stub.malformed = false
	stub.redirect = true
	stub.mu.Unlock()
	if _, err := client.NotesConfig(t.Context(), desc); err == nil {
		t.Error("NotesConfig(redirect) = nil, want error")
	}
	if _, _, redirectHits, _, _, _ := stub.snapshot(); redirectHits != 0 {
		t.Errorf("redirectHits = %d, want 0", redirectHits)
	}
}
