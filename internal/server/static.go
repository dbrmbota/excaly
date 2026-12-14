package server

import (
	"io"
	"io/fs"
	"net/http"
	"strings"
)

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" || name == "index.html" {
		index, err := fs.ReadFile(s.cfg.staticFS, "index.html")
		if err != nil {
			http.Error(w, "frontend assets unavailable", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
		return
	}
	info, err := fs.Stat(s.cfg.staticFS, name)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	http.FileServerFS(s.cfg.staticFS).ServeHTTP(w, r)
}

func (s *Server) handleAPIOnly(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = io.WriteString(w, "frontend assets disabled (API-only mode)\n")
}
