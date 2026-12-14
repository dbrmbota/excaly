package server_test

import (
	"encoding/base64"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/dbrmbota/excaly/internal/server"
)

func TestHostCheckRejectsNonLoopbackHosts(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	port := portOf(t, srv)
	cases := []struct {
		name string
		host string
	}{
		{"localhost", "localhost:" + port},
		{"ipv6 loopback", "[::1]:" + port},
		{"missing port", "127.0.0.1"},
		{"wrong port", "127.0.0.1:1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := authorizedRequest(srv, http.MethodGet, "/api/file", nil)
			req.Host = tc.host
			assertStatus(t, serve(srv, req), http.StatusForbidden)

			bootstrap := request(srv, http.MethodGet, "/?token="+srv.Token(), nil)
			bootstrap.Host = tc.host
			rec := serve(srv, bootstrap)
			assertStatus(t, rec, http.StatusForbidden)
			if sessionCookie(rec) != nil {
				t.Error("rejected host still minted a session cookie")
			}
		})
	}
}

func TestOriginCheckMatrix(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	good := "http://" + srv.Addr()
	origins := []struct {
		name   string
		values []string
	}{
		{"absent", nil},
		{"match", []string{good}},
		{"mismatch", []string{"http://evil.example"}},
		{"null", []string{"null"}},
		{"empty", []string{""}},
		{"duplicate", []string{good, good}},
	}
	methods := []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodPost}
	for _, method := range methods {
		for _, origin := range origins {
			t.Run(method+" "+origin.name, func(t *testing.T) {
				var body io.Reader
				if method == http.MethodPut || method == http.MethodPost {
					body = strings.NewReader(savePayload(1, validContent, false))
				}
				req := authorizedRequest(srv, method, "/api/file", body)
				if origin.values != nil {
					req.Header["Origin"] = origin.values
				}
				rec := serve(srv, req)

				safe := method == http.MethodGet || method == http.MethodHead
				wantForbidden := origin.name != "match" && (!safe || origin.name != "absent")
				if wantForbidden && rec.Code != http.StatusForbidden {
					t.Errorf("status = %d, want 403", rec.Code)
				}
				if !wantForbidden && rec.Code == http.StatusForbidden {
					t.Errorf("status = 403, want allowed")
				}
			})
		}
	}
}

func TestTokenBootstrapRedirectsAndSetsSessionCookie(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	rec := serve(srv, request(srv, http.MethodGet, "/?token="+srv.Token(), nil))
	assertStatus(t, rec, http.StatusFound)
	if loc := rec.Header().Get("Location"); loc != "/" {
		t.Errorf("Location = %q, want /", loc)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	cookie := sessionCookie(rec)
	if cookie == nil {
		t.Fatal("no session cookie set")
	}
	if cookie.Value != srv.Token() {
		t.Errorf("cookie value does not match token")
	}
	if cookie.Path != "/" {
		t.Errorf("cookie Path = %q, want /", cookie.Path)
	}
	if !cookie.HttpOnly {
		t.Error("cookie is not HttpOnly")
	}
	if cookie.SameSite != http.SameSiteStrictMode {
		t.Errorf("cookie SameSite = %v, want Strict", cookie.SameSite)
	}
}

func TestTokenBootstrapIgnoresOtherQueryParams(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	rec := serve(srv, request(srv, http.MethodGet, "/?a=1&token="+srv.Token(), nil))
	assertStatus(t, rec, http.StatusFound)
	if sessionCookie(rec) == nil {
		t.Error("no session cookie set")
	}
}

func TestTokenBootstrapRejectsWrongToken(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	assertStatus(t, serve(srv, request(srv, http.MethodGet, "/?token=wrong", nil)), http.StatusUnauthorized)
	rec := serve(srv, authorizedRequest(srv, http.MethodGet, "/?token=wrong", nil))
	assertStatus(t, rec, http.StatusUnauthorized)
	if sessionCookie(rec) != nil {
		t.Error("wrong token minted a session cookie")
	}
}

func TestTokenBootstrapRejectsDuplicateTokenValues(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	tok := srv.Token()
	for _, path := range []string{"/?token=wrong&token=" + tok, "/?token=" + tok + "&token=wrong"} {
		rec := serve(srv, authorizedRequest(srv, http.MethodGet, path, nil))
		assertStatus(t, rec, http.StatusUnauthorized)
		if sessionCookie(rec) != nil {
			t.Errorf("%s minted a session cookie", path)
		}
	}
}

func TestNonGETTokenNeverMintsCookie(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	methods := []string{http.MethodHead, http.MethodPost, http.MethodPut}
	for _, method := range methods {
		t.Run(method, func(t *testing.T) {
			req := request(srv, method, "/?token="+srv.Token(), nil)
			req.Header.Set("Origin", "http://"+srv.Addr())
			rec := serve(srv, req)
			assertStatus(t, rec, http.StatusUnauthorized)
			if sessionCookie(rec) != nil {
				t.Errorf("%s with token minted a session cookie", method)
			}
		})
	}
}

func TestCookieRequiredAfterBootstrap(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	paths := []string{"/", "/assets/app.js", "/api/file", "/api/events"}
	for _, path := range paths {
		t.Run("no cookie "+path, func(t *testing.T) {
			assertStatus(t, serve(srv, request(srv, http.MethodGet, path, nil)), http.StatusUnauthorized)
		})
		t.Run("wrong cookie "+path, func(t *testing.T) {
			req := request(srv, http.MethodGet, path, nil)
			req.AddCookie(&http.Cookie{Name: server.SessionCookieName, Value: "wrong"}) //nolint:gosec // G124: request-side cookie
			assertStatus(t, serve(srv, req), http.StatusUnauthorized)
		})
	}
	for _, path := range []string{"/", "/assets/app.js", "/api/file"} {
		t.Run("valid cookie "+path, func(t *testing.T) {
			assertStatus(t, serve(srv, authorizedRequest(srv, http.MethodGet, path, nil)), http.StatusOK)
		})
	}
}

func TestTokenIsUniquePerRunWith256BitsOfEntropy(t *testing.T) {
	file := openFile(t, validScene)
	broker := newBroker(file)
	first := listen(t, file, broker)
	second := listen(t, file, broker)
	if first.Token() == second.Token() {
		t.Error("two runs produced the same token")
	}
	for _, srv := range []*server.Server{first, second} {
		raw, err := base64.RawURLEncoding.DecodeString(srv.Token())
		if err != nil {
			t.Fatalf("token is not unpadded base64url: %v", err)
		}
		if len(raw) != 32 {
			t.Errorf("decoded token = %d bytes, want 32", len(raw))
		}
	}
}

func TestControlRejectsAnyOrigin(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))
	good := "http://" + srv.Addr()
	origins := []struct {
		name   string
		values []string
	}{
		{"matching", []string{good}},
		{"mismatching", []string{"http://evil.example"}},
		{"empty", []string{""}},
		{"duplicate", []string{good, good}},
	}
	for _, tc := range origins {
		for _, path := range []string{"/api/health", "/api/control/shutdown"} {
			method := http.MethodGet
			if path == "/api/control/shutdown" {
				method = http.MethodPost
			}
			t.Run(method+" "+path+" "+tc.name, func(t *testing.T) {
				req := bearerRequest(srv, method, path, nil)
				req.Header["Origin"] = tc.values
				rec := serve(srv, req)
				assertStatus(t, rec, http.StatusForbidden)
				assertErrorBody(t, rec, "forbidden origin")
			})
		}
	}
	assertNotShutdownRequested(t, srv)

	// Host check runs before the control plane.
	req := bearerRequest(srv, http.MethodGet, "/api/health", nil)
	req.Host = "evil.example:1"
	assertStatus(t, serve(srv, req), http.StatusForbidden)
}

func TestControlPathCleaningDispatchesToControlMux(t *testing.T) {
	file := openFile(t, validScene)
	srv := listen(t, file, newBroker(file))

	// Cookie-only requests to dirty control paths get 401 from bearerAuth; on
	// the browser mux a valid cookie would instead reach the mux redirect (307).
	for _, path := range []string{"//api/health", "/api//health", "/api/../api/health", "/api/control/../health", "/api/control//shutdown"} {
		t.Run("cookie-only "+path, func(t *testing.T) {
			method := http.MethodGet
			assertStatus(t, serve(srv, authorizedRequest(srv, method, path, nil)), http.StatusUnauthorized)
		})
		t.Run("bearer "+path, func(t *testing.T) {
			rec := serve(srv, bearerRequest(srv, http.MethodGet, path, nil))
			if rec.Code != http.StatusTemporaryRedirect {
				t.Errorf("status = %d, want 307 mux redirect to cleaned path; body: %s", rec.Code, rec.Body.String())
			}
		})
	}

	// A path that cleans out of control space stays on the browser mux.
	rec := serve(srv, authorizedRequest(srv, http.MethodGet, "/api/health/../file", nil))
	assertStatus(t, rec, http.StatusTemporaryRedirect)
	if loc := rec.Header().Get("Location"); loc != "/api/file" {
		t.Errorf("redirect Location = %q, want /api/file", loc)
	}
	assertStatus(t, serve(srv, bearerRequest(srv, http.MethodGet, "/api/health/../file", nil)), http.StatusUnauthorized)
}
