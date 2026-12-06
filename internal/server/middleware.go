package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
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

func authGate(token string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/" {
				if tokens, ok := r.URL.Query()["token"]; ok {
					if len(tokens) == 1 && subtle.ConstantTimeCompare([]byte(tokens[0]), []byte(token)) == 1 {
						http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: loopback is plain HTTP; Secure would stop the browser storing the cookie
							Name:     SessionCookieName,
							Value:    token,
							Path:     "/",
							HttpOnly: true,
							SameSite: http.SameSiteStrictMode,
						})
						w.Header().Set("Cache-Control", "no-store")
						http.Redirect(w, r, "/", http.StatusFound)
						return
					}
					writeError(w, http.StatusUnauthorized, "unauthorized")
					return
				}
			}
			cookie, err := r.Cookie(SessionCookieName)
			if err != nil || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(token)) != 1 {
				writeError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
