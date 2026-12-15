// Package server exposes one sync.File over a loopback-only HTTP and SSE API.
package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/dbrmbota/excaly/internal/review"
	"github.com/dbrmbota/excaly/internal/selection"
	filesync "github.com/dbrmbota/excaly/internal/sync"
	"github.com/dbrmbota/excaly/web"
)

const (
	DefaultMaxBodyBytes      int64 = 64 << 20 // 64 MiB
	DefaultKeepaliveInterval       = 25 * time.Second
	DefaultReadHeaderTimeout       = 10 * time.Second
	DefaultIdleTimeout             = 2 * time.Minute
	SessionCookieName              = "excaly_session"
)

var ErrMissingAssets = errors.New("frontend assets not built: index.html missing")

type config struct {
	port              int
	staticFS          fs.FS
	apiOnly           bool
	logger            *slog.Logger
	keepaliveInterval time.Duration
	maxBodyBytes      int64
	testSaveDebounce  time.Duration
	review            *review.Service
}

type Option func(*config)

// WithPort uses 0 for an ephemeral port; Listen rejects values outside 0..65535.
func WithPort(port int) Option {
	return func(cfg *config) {
		cfg.port = port
	}
}

// WithStaticFS expects index.html at the root; nil selects the embedded web/dist.
func WithStaticFS(fsys fs.FS) Option {
	return func(cfg *config) {
		cfg.staticFS = fsys
	}
}

// WithAPIOnly makes non-API routes return 503 and skips the index.html check.
func WithAPIOnly() Option {
	return func(cfg *config) {
		cfg.apiOnly = true
	}
}

// WithLogger maps nil to a discard logger.
func WithLogger(logger *slog.Logger) Option {
	return func(cfg *config) {
		if logger == nil {
			logger = slog.New(slog.DiscardHandler)
		}
		cfg.logger = logger
	}
}

// WithKeepaliveInterval ignores d <= 0.
func WithKeepaliveInterval(d time.Duration) Option {
	return func(cfg *config) {
		if d > 0 {
			cfg.keepaliveInterval = d
		}
	}
}

// WithMaxBodyBytes ignores n <= 0.
func WithMaxBodyBytes(n int64) Option {
	return func(cfg *config) {
		if n > 0 {
			cfg.maxBodyBytes = n
		}
	}
}

// WithTestSaveDebounce ignores d <= 0.
func WithTestSaveDebounce(d time.Duration) Option {
	return func(cfg *config) {
		if d > 0 {
			cfg.testSaveDebounce = d
		}
	}
}

func WithReviewService(svc *review.Service) Option {
	return func(cfg *config) {
		cfg.review = svc
	}
}

func defaultConfig() config {
	return config{
		logger:            slog.New(slog.DiscardHandler),
		keepaliveInterval: DefaultKeepaliveInterval,
		maxBodyBytes:      DefaultMaxBodyBytes,
	}
}

type Server struct {
	file              *filesync.File
	broker            *filesync.Broker
	cfg               config
	token             string
	addr              string
	listener          net.Listener
	httpServer        *http.Server
	handler           http.Handler
	sseDone           chan struct{}
	stopSSEOnce       sync.Once
	closeListenerOnce sync.Once
	closeListenerErr  error
	connMu            sync.Mutex
	newConns          map[net.Conn]struct{}
	shuttingDown      bool
	render            *renderCoordinator
	selection         *selection.Store
	review            *review.Service
	notesWatcher      *filesync.Watcher
	shutdownReq       chan struct{}
	shutdownOnce      sync.Once
}

// Listen binds 127.0.0.1 eagerly so Addr, Host, and Origin are fixed at construction.
func Listen(file *filesync.File, broker *filesync.Broker, opts ...Option) (*Server, error) {
	cfg := defaultConfig()
	for _, opt := range opts {
		opt(&cfg)
	}
	if file == nil {
		return nil, errors.New("server: file is nil")
	}
	if broker == nil {
		return nil, errors.New("server: broker is nil")
	}
	if cfg.port < 0 || cfg.port > 65535 {
		return nil, fmt.Errorf("server: port %d out of range", cfg.port)
	}
	if !cfg.apiOnly {
		if cfg.staticFS == nil {
			dist, err := fs.Sub(web.FS, "dist")
			if err != nil {
				return nil, err
			}
			cfg.staticFS = dist
		}
		if err := validateStaticFS(cfg.staticFS); err != nil {
			return nil, err
		}
	}
	token, err := generateSecret()
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.port)))
	if err != nil {
		return nil, err
	}

	addr := ln.Addr().String()
	var notesWatcher *filesync.Watcher
	if cfg.review != nil {
		if err := cfg.review.Store().EnsureDir(); err != nil {
			cfg.logger.Warn("prepare notes directory", "error", err)
		}
		notesWatcher = filesync.StartPathWatcher(
			context.Background(),
			cfg.review.Store().Path(),
			cfg.review.Notify,
			filesync.WithLogger(cfg.logger),
		)
	}

	s := &Server{
		file:         file,
		broker:       broker,
		cfg:          cfg,
		token:        token,
		addr:         addr,
		listener:     ln,
		sseDone:      make(chan struct{}),
		newConns:     make(map[net.Conn]struct{}),
		selection:    selection.NewStore(),
		review:       cfg.review,
		notesWatcher: notesWatcher,
		render:       newRenderCoordinator(),
		shutdownReq:  make(chan struct{}),
	}
	s.handler = hostCheck(addr)(s.routes())
	s.httpServer = &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: DefaultReadHeaderTimeout,
		IdleTimeout:       DefaultIdleTimeout,
		ErrorLog:          slog.NewLogLogger(cfg.logger.Handler(), slog.LevelWarn),
		ConnState:         s.trackConn,
	}
	return s, nil
}

func (s *Server) Addr() string {
	return s.addr
}

func (s *Server) URL() string {
	return "http://" + s.addr + "/"
}

func (s *Server) AuthURL() string {
	return s.URL() + "?token=" + s.token
}

func (s *Server) Token() string {
	return s.token
}

func (s *Server) Tabs() int {
	return s.render.tabCount()
}

func (s *Server) ShutdownRequested() <-chan struct{} {
	return s.shutdownReq
}

func (s *Server) Handler() http.Handler {
	return s.handler
}

func (s *Server) Serve() error {
	err := s.httpServer.Serve(s.listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Shutdown stops SSE and review before draining so render tabs report shutting_down rather than disconnect.
func (s *Server) Shutdown(ctx context.Context) error {
	s.stopSSE()
	s.closeReview()
	s.closeUnusedConns()
	err := s.httpServer.Shutdown(ctx)
	if closeErr := s.closeListener(); err == nil {
		err = closeErr
	}
	return err
}

func (s *Server) Close() error {
	s.stopSSE()
	s.closeReview()
	err := s.httpServer.Close()
	if closeErr := s.closeListener(); err == nil {
		err = closeErr
	}
	return err
}

func (s *Server) routes() http.Handler {
	browser := originCheck("http://" + s.addr)(authGate(s.token)(s.browserRoutes()))
	control := rejectAnyOrigin(bearerAuth(s.token)(s.controlRoutes()))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isControlPath(r.URL.Path) {
			control.ServeHTTP(w, r)
			return
		}
		browser.ServeHTTP(w, r)
	})
}

type notesConfigResponse struct {
	NotesFile string `json:"notesFile"`
}

func (s *Server) handleGetNotesConfig(w http.ResponseWriter, _ *http.Request) {
	if s.review == nil {
		writeError(w, http.StatusServiceUnavailable, "notes unavailable")
		return
	}
	writeJSON(w, http.StatusOK, notesConfigResponse{
		NotesFile: s.review.Store().Path(),
	})
}

func (s *Server) controlRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/control/selection", s.handleGetSelection)
	mux.HandleFunc("GET /api/control/notes/config", s.handleGetNotesConfig)
	mux.HandleFunc("POST /api/control/shutdown", s.handleShutdown)
	mux.HandleFunc("POST /api/control/render", s.handleControlRender)
	mux.HandleFunc("POST /api/control/review/wait", s.handleControlReviewWait)
	mux.HandleFunc("/", s.handleControlNotFound)
	return mux
}

func (s *Server) handleControlNotFound(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/health", "/api/control/shutdown", "/api/control/selection", "/api/control/notes/config", "/api/control/render", "/api/control/review/wait":
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	default:
		writeError(w, http.StatusNotFound, "not found")
	}
}

func (s *Server) browserRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/file", s.handleGetFile)
	mux.HandleFunc("PUT /api/file", s.handlePutFile)
	mux.HandleFunc("GET /api/notes", s.handleGetNotes)
	mux.HandleFunc("POST /api/notes", s.handlePostNotes)
	mux.HandleFunc("DELETE /api/notes/{id}", s.handleDeleteNote)
	mux.HandleFunc("/api/notes/{id}", s.handleMethodNotAllowed)
	mux.HandleFunc("POST /api/review/submit", s.handlePostReviewSubmit)
	mux.HandleFunc("POST /api/selection", s.handlePostSelection)
	mux.HandleFunc("GET /api/events", s.handleEvents)
	mux.HandleFunc("GET /api/render/{id}/input", s.handleRenderInput)
	mux.HandleFunc("POST /api/render/{id}/result", s.handleRenderResult)
	mux.HandleFunc("/api/render/{id}/input", s.handleMethodNotAllowed)
	mux.HandleFunc("/api/render/{id}/result", s.handleMethodNotAllowed)
	mux.HandleFunc("/api/", s.handleAPINotFound)
	page := s.handleStatic
	if s.cfg.apiOnly {
		page = s.handleAPIOnly
	}
	// Method-less "/" avoids a mux conflict with "/api/"; the method check moves here.
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		page(w, r)
	})
	return mux
}

func (s *Server) handleMethodNotAllowed(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusMethodNotAllowed, "method not allowed")
}

func (s *Server) handleAPINotFound(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/file", "/api/events", "/api/selection", "/api/notes", "/api/review/submit":
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	default:
		writeError(w, http.StatusNotFound, "not found")
	}
}

func (s *Server) closeReview() {
	if s.notesWatcher != nil {
		s.notesWatcher.Close()
	}
	if s.review != nil {
		s.review.Close()
	}
}

func (s *Server) stopSSE() {
	s.stopSSEOnce.Do(func() {
		s.render.close()
		close(s.sseDone)
	})
}

// closeListener treats an already-closed listener as success, since Serve or Shutdown may have closed it.
func (s *Server) closeListener() error {
	s.closeListenerOnce.Do(func() {
		if err := s.listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			s.closeListenerErr = err
		}
	})
	return s.closeListenerErr
}

// trackConn closes a StateNew conn that arrives after shutdown started. net/http counts
// StateNew conns as busy for 5s, so Shutdown would otherwise stall on them.
func (s *Server) trackConn(conn net.Conn, state http.ConnState) {
	s.connMu.Lock()
	defer s.connMu.Unlock()
	if state != http.StateNew {
		delete(s.newConns, conn)
		return
	}
	if s.shuttingDown {
		_ = conn.Close()
		return
	}
	s.newConns[conn] = struct{}{}
}

// closeUnusedConns closes StateNew conns, which have not sent a request yet.
func (s *Server) closeUnusedConns() {
	s.connMu.Lock()
	defer s.connMu.Unlock()
	s.shuttingDown = true
	for conn := range s.newConns {
		_ = conn.Close()
		delete(s.newConns, conn)
	}
}

func validateStaticEntry(fsys fs.FS, entry string, missingErr error) error {
	info, err := fs.Stat(fsys, entry)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && info.IsDir()) {
		return missingErr
	}
	return err
}

func validateStaticFS(fsys fs.FS) error {
	return validateStaticEntry(fsys, "index.html", ErrMissingAssets)
}
