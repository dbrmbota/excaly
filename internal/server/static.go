package server

import (
	"io"
	"io/fs"
	"net/http"
	"strings"
)

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" || name == "index.html" {
		serveHTMLPage(w, s.cfg.staticFS, "index.html")
		return
	}
	serveStaticAsset(w, r, s.cfg.staticFS, name)
}

func serveHTMLPage(w http.ResponseWriter, fsys fs.FS, name string) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	page, err := fs.ReadFile(fsys, name)
	if err != nil {
		http.Error(w, "frontend assets unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(page)
}

func serveStaticAsset(w http.ResponseWriter, r *http.Request, fsys fs.FS, name string) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	info, err := fs.Stat(fsys, name)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	http.FileServerFS(fsys).ServeHTTP(w, r)
}

func (s *Server) handleAPIOnly(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = io.WriteString(w, "frontend assets disabled (API-only mode)\n")
}
