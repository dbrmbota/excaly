package server

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dbrmbota/excaly/internal/render"
	"github.com/dbrmbota/excaly/web"
)

var (
	ErrMissingRenderAssets = errors.New("frontend assets not built: render.html missing")
	errHeadlessClosed      = errors.New("headless server closed")
)

type HeadlessServer struct {
	ctx           context.Context
	stopAfter     func() bool
	addr          string
	launchSecret  string
	cookieSecret  string
	payload       []byte
	format        render.Format
	contentType   string
	assets        fs.FS
	deadline      time.Time
	maxImageBytes int64

	listener   net.Listener
	httpServer *http.Server

	tokenRedeemed atomic.Bool

	mu        sync.Mutex
	receiving bool
	terminal  bool
	image     render.Image
	err       error
	done      chan struct{}

	serveDone         chan struct{}
	closeOnce         sync.Once
	closeErr          error
	closeListenerOnce sync.Once
	closeListenerErr  error
}

// ListenHeadless validates assets and payload before binding 127.0.0.1:0 and starts serving.
func ListenHeadless(ctx context.Context, payload render.Payload, assets fs.FS) (*HeadlessServer, error) {
	if ctx == nil {
		return nil, errors.New("server: nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	format := payload.Options.Format
	contentType, ok := renderContentType(string(format))
	if !ok {
		return nil, fmt.Errorf("server: unsupported render format %q", format)
	}
	if assets == nil {
		dist, err := fs.Sub(web.FS, "dist")
		if err != nil {
			return nil, err
		}
		assets = dist
	}
	if err := validateStaticEntry(assets, "render.html", ErrMissingRenderAssets); err != nil {
		return nil, err
	}

	trimmedScene := bytes.TrimSpace(payload.Scene)
	if len(trimmedScene) == 0 || trimmedScene[0] != '{' {
		return nil, errors.New("server: scene must be a JSON object")
	}
	encoded, err := json.Marshal(render.Payload{
		Scene:   payload.Scene,
		Options: payload.Options,
	})
	if err != nil {
		return nil, fmt.Errorf("server: encode render payload: %w", err)
	}
	if int64(len(encoded)) > maxRenderBytes {
		return nil, fmt.Errorf("server: render payload exceeds %d bytes", maxRenderBytes)
	}

	launchSecret, err := generateSecret()
	if err != nil {
		return nil, err
	}
	cookieSecret, err := generateSecret()
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	return serveHeadlessListener(ctx, ln, encoded, format, contentType, assets, launchSecret, cookieSecret), nil
}

func serveHeadlessListener(
	ctx context.Context,
	ln net.Listener,
	payload []byte,
	format render.Format,
	contentType string,
	assets fs.FS,
	launchSecret string,
	cookieSecret string,
) *HeadlessServer {
	addr := ln.Addr().String()
	deadline, _ := ctx.Deadline()
	s := &HeadlessServer{
		ctx:           ctx,
		addr:          addr,
		launchSecret:  launchSecret,
		cookieSecret:  cookieSecret,
		payload:       payload,
		format:        format,
		contentType:   contentType,
		assets:        assets,
		deadline:      deadline,
		maxImageBytes: maxRenderBytes,
		listener:      ln,
		done:          make(chan struct{}),
		serveDone:     make(chan struct{}),
	}
	s.stopAfter = context.AfterFunc(ctx, func() {
		s.finish(render.Image{}, context.Cause(ctx))
	})
	s.httpServer = &http.Server{
		Handler:           hostCheck(addr)(originCheck("http://" + addr)(s.authMiddleware(s.routes()))),
		ReadHeaderTimeout: DefaultReadHeaderTimeout,
		IdleTimeout:       DefaultIdleTimeout,
		ErrorLog:          slog.NewLogLogger(slog.DiscardHandler, slog.LevelWarn),
	}
	go func() {
		defer close(s.serveDone)
		err := s.httpServer.Serve(ln)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.finish(render.Image{}, fmt.Errorf("headless server failed: %w", err))
		}
	}()
	return s
}

func (s *HeadlessServer) AuthURL() string {
	return "http://" + s.addr + "/?token=" + s.launchSecret
}

func (s *HeadlessServer) Wait() (render.Image, error) {
	<-s.done
	s.mu.Lock()
	img, err := s.image, s.err
	s.mu.Unlock()
	return img, err
}

func (s *HeadlessServer) Close() error {
	s.closeOnce.Do(func() {
		if s.stopAfter != nil {
			s.stopAfter()
		}
		s.finish(render.Image{}, errHeadlessClosed)
		err := s.httpServer.Close()
		if errors.Is(err, net.ErrClosed) {
			err = nil
		}
		if closeErr := s.closeListener(); err == nil {
			err = closeErr
		}
		<-s.serveDone
		s.closeErr = err
	})
	return s.closeErr
}

func (s *HeadlessServer) closeListener() error {
	s.closeListenerOnce.Do(func() {
		if err := s.listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			s.closeListenerErr = err
		}
	})
	return s.closeListenerErr
}

func (s *HeadlessServer) finish(img render.Image, err error) bool {
	if err == nil {
		if cerr := context.Cause(s.ctx); cerr != nil {
			s.finish(render.Image{}, cerr)
			return false
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.terminal {
		return false
	}
	s.terminal = true
	s.image = img
	s.err = err
	close(s.done)
	return true
}

func (s *HeadlessServer) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/" {
			if tokens, ok := r.URL.Query()["token"]; ok {
				if len(tokens) == 1 && subtle.ConstantTimeCompare([]byte(tokens[0]), []byte(s.launchSecret)) == 1 {
					if s.tokenRedeemed.CompareAndSwap(false, true) {
						setSessionCookie(w, s.cookieSecret)
						w.Header().Set("Cache-Control", "no-store")
						http.Redirect(w, r, "/", http.StatusFound)
						return
					}
				}
				writeError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
		}
		if !validSessionCookie(r, s.cookieSecret) {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *HeadlessServer) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.handleRoot)
	mux.HandleFunc("/{$}", s.handleMethodNotAllowed)
	mux.HandleFunc("/assets/", s.handleAsset)
	mux.HandleFunc("/bundle/excalidraw/", s.handleAsset)
	mux.HandleFunc("GET /api/render/headless/input", s.handleInput)
	mux.HandleFunc("/api/render/headless/input", s.handleMethodNotAllowed)
	mux.HandleFunc("POST /api/render/headless/result", s.handleResult)
	mux.HandleFunc("/api/render/headless/result", s.handleMethodNotAllowed)
	mux.HandleFunc("/", s.handleNotFound)
	return mux
}

func (s *HeadlessServer) handleRoot(w http.ResponseWriter, _ *http.Request) {
	serveHTMLPage(w, s.assets, "render.html")
}

func (s *HeadlessServer) handleAsset(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	name := strings.TrimPrefix(r.URL.Path, "/")
	info, err := fs.Stat(s.assets, name)
	if err != nil || info.IsDir() {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	serveStaticAsset(w, r, s.assets, name)
}

func (s *HeadlessServer) handleInput(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	retired := s.terminal
	s.mu.Unlock()
	if retired {
		writeError(w, http.StatusGone, renderGoneMessage)
		return
	}
	writeRenderInput(w, s.payload)
}

func (s *HeadlessServer) handleResult(w http.ResponseWriter, r *http.Request) {
	if cerr := context.Cause(s.ctx); cerr != nil {
		s.finish(render.Image{}, cerr)
		writeError(w, http.StatusGone, renderGoneMessage)
		return
	}

	s.mu.Lock()
	if s.terminal || s.receiving {
		s.mu.Unlock()
		writeError(w, http.StatusGone, renderGoneMessage)
		return
	}
	s.receiving = true
	s.mu.Unlock()

	stop := bindReadDeadline(w, s.deadline, s.done)
	status, res, msg := decodeRenderResult(w, r, s.contentType, s.maxImageBytes, func() {
		if cerr := context.Cause(s.ctx); cerr != nil {
			s.finish(render.Image{}, cerr)
			return
		}
		if !s.deadline.IsZero() && !time.Now().Before(s.deadline) {
			s.finish(render.Image{}, context.DeadlineExceeded)
			return
		}
		s.finish(render.Image{}, errHeadlessClosed)
	})
	stop()

	if msg != "" {
		invalidErr := fmt.Errorf("the browser returned an invalid render result: %s", msg)
		if s.finish(render.Image{}, invalidErr) {
			writeError(w, status, msg)
		} else {
			writeError(w, http.StatusGone, renderGoneMessage)
		}
		return
	}

	if res.err != nil {
		exportErr := fmt.Errorf("browser export failed: %s", res.err.Message)
		if s.finish(render.Image{}, exportErr) {
			writeRenderNoContent(w)
		} else {
			writeError(w, http.StatusGone, renderGoneMessage)
		}
		return
	}

	width, _ := strconv.ParseFloat(res.image.Width, 64)
	height, _ := strconv.ParseFloat(res.image.Height, 64)
	img := render.Image{
		Bytes:  res.image.Data,
		Format: s.format,
		Width:  width,
		Height: height,
	}
	if s.finish(img, nil) {
		writeRenderNoContent(w)
	} else {
		writeError(w, http.StatusGone, renderGoneMessage)
	}
}

func (s *HeadlessServer) handleMethodNotAllowed(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusMethodNotAllowed, "method not allowed")
}

func (s *HeadlessServer) handleNotFound(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusNotFound, "not found")
}
