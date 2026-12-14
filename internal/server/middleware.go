package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"path"
	"strings"
)

func generateSecret() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func hostCheck(host string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != host {
				writeError(w, http.StatusForbidden, "forbidden host")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func isControlPath(rawPath string) bool {
	cleaned := path.Clean(rawPath)
	return cleaned == "/api/health" || cleaned == "/api/control" || strings.HasPrefix(cleaned, "/api/control/")
}

func rejectAnyOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.Header.Values("Origin")) > 0 {
			writeError(w, http.StatusForbidden, "forbidden origin")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func bearerAuth(token string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			values := r.Header.Values("Authorization")
			if len(values) != 1 || !strings.HasPrefix(values[0], "Bearer ") {
				writeError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			presented := strings.TrimPrefix(values[0], "Bearer ")
			if subtle.ConstantTimeCompare([]byte(presented), []byte(token)) != 1 {
				writeError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func originCheck(origin string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			values := r.Header.Values("Origin")
			safe := r.Method == http.MethodGet || r.Method == http.MethodHead
			if len(values) == 0 && safe {
				next.ServeHTTP(w, r)
				return
			}
			if len(values) != 1 || values[0] != origin {
				writeError(w, http.StatusForbidden, "forbidden origin")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func setSessionCookie(w http.ResponseWriter, value string) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: loopback is plain HTTP; Secure would stop the browser storing the cookie
		Name:     SessionCookieName,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
}

func validSessionCookie(r *http.Request, expected string) bool {
	cookie, err := r.Cookie(SessionCookieName)
	return err == nil && subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(expected)) == 1
}

func authGate(token string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/" {
				if tokens, ok := r.URL.Query()["token"]; ok {
					if len(tokens) == 1 && subtle.ConstantTimeCompare([]byte(tokens[0]), []byte(token)) == 1 {
						setSessionCookie(w, token)
						w.Header().Set("Cache-Control", "no-store")
						http.Redirect(w, r, "/", http.StatusFound)
						return
					}
					writeError(w, http.StatusUnauthorized, "unauthorized")
					return
				}
			}
			if !validSessionCookie(r, token) {
				writeError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
