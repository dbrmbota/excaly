package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dbrmbota/excaly/internal/browser"
	"github.com/dbrmbota/excaly/internal/render"
	"github.com/dbrmbota/excaly/internal/review"
	"github.com/dbrmbota/excaly/internal/server"
	"github.com/dbrmbota/excaly/internal/session"
	filesync "github.com/dbrmbota/excaly/internal/sync"
)

const defaultShutdownTimeout = 5 * time.Second

const defaultCloseTimeout = 5 * time.Second

type openDeps struct {
	openBrowser     func(rawURL string, logger *slog.Logger) error
	serverOpts      []server.Option
	shutdownTimeout time.Duration
	newRegistry     func() (*session.Registry, error)
	client          *session.Client
	closeTimeout    time.Duration
	launchDetached  launchDetachedFunc
	closeChildOut   func() error
	detachTimeout   time.Duration
	renderFallback  render.Executor
}

func (d openDeps) registry() (*session.Registry, error) {
	if d.newRegistry != nil {
		return d.newRegistry()
	}
	return session.NewRegistry()
}

func (d openDeps) sessionClient() *session.Client {
	if d.client != nil {
		return d.client
	}
	return session.NewClient()
}

func (d openDeps) closeWaitTimeout() time.Duration {
	if d.closeTimeout > 0 {
		return d.closeTimeout
	}
	return defaultCloseTimeout
}

func (d openDeps) launcher() launchDetachedFunc {
	if d.launchDetached != nil {
		return d.launchDetached
	}
	return launchDetachedProcess
}

func (d openDeps) childOutCloser() func() error {
	if d.closeChildOut != nil {
		return d.closeChildOut
	}
	return func() error { return os.Stdout.Close() }
}

func (d openDeps) detachHandshakeTimeout() time.Duration {
	if d.detachTimeout > 0 {
		return d.detachTimeout
	}
	return defaultDetachHandshakeTimeout
}

type openOptions struct {
	port         int
	noOpen       bool
	dev          bool
	detach       bool
	notesFile    string
	hasNotesFile bool
}

func defaultOpenDeps() openDeps {
	return openDeps{
		openBrowser:     browser.Open,
		shutdownTimeout: defaultShutdownTimeout,
		newRegistry:     session.NewRegistry,
		client:          session.NewClient(),
		closeTimeout:    defaultCloseTimeout,
	}
}

func newOpenCmd(deps openDeps) *cobra.Command {
	var opts openOptions
	c := &cobra.Command{
		Use:   "open <file>",
		Short: "Open an .excalidraw file in your browser with live two-way sync",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			opts.hasNotesFile = c.Flags().Changed("notes-file")
			return runOpen(c, deps, opts, args[0])
		},
	}
	c.Flags().IntVar(&opts.port, "port", 0, "loopback port to bind (0 picks a free port)")
	c.Flags().BoolVar(&opts.noOpen, "no-open", false, "print the URL without opening the browser")
	c.Flags().BoolVar(&opts.dev, "dev", false, "serve the API only; the frontend runs under Vite")
	c.Flags().BoolVar(&opts.detach, "detach", false, "start the server in the background and return immediately")
	c.Flags().StringVar(&opts.notesFile, "notes-file", "", "override the notes sidecar JSON path")
	_ = c.Flags().MarkHidden("dev")
	return c
}

func checkRequestedNotesFile(ctx context.Context, client *session.Client, desc session.Descriptor, opts openOptions, expectedNotesPath, filePath string) error {
	if !opts.hasNotesFile {
		return nil
	}
	cfg, err := client.NotesConfig(ctx, desc)
	if err != nil {
		return fmt.Errorf("could not verify notes configuration for %q: %w", filePath, err)
	}
	if cfg.NotesFile != expectedNotesPath {
		return fmt.Errorf("excaly already running for %q with notes file %q, requested --notes-file %q", filePath, cfg.NotesFile, expectedNotesPath)
	}
	return nil
}

func checkRequestedPort(desc session.Descriptor, opts openOptions, filePath string) error {
	if opts.port == 0 {
		return nil
	}
	runningPort, err := desc.Port()
	if err != nil {
		return err
	}
	if runningPort != opts.port {
		return fmt.Errorf("excaly already running for %q on port %d, requested --port %d", filePath, runningPort, opts.port)
	}
	return nil
}

func maybeOpenBrowser(deps openDeps, logger *slog.Logger, rawURL string, noOpen bool, tabs int) {
	if noOpen || tabs != 0 {
		return
	}
	if err := deps.openBrowser(rawURL, logger); err != nil {
		logger.Warn("could not open browser; open the URL on stdout manually", "error", err)
	}
}

func runOpen(cmd *cobra.Command, deps openDeps, opts openOptions, filePath string) error {
	ctx := cmd.Context()
	if ctx.Err() != nil {
		return nil
	}
	if opts.port < 0 || opts.port > 65535 {
		return fmt.Errorf("invalid --port %d: want 0..65535", opts.port)
	}
	logger, err := NewLoggerFromEnv(cmd.ErrOrStderr(), filePath)
	if err != nil {
		return err
	}
	testDebounce, err := testSaveDebounceFromEnv()
	if err != nil {
		return err
	}

	var expectedNotesPath string
	if opts.hasNotesFile {
		if strings.TrimSpace(opts.notesFile) == "" {
			return errors.New("open: --notes-file must not be blank")
		}
		pinnedStore, storeErr := review.NewStore(filePath, opts.notesFile)
		if storeErr != nil {
			return storeErr
		}
		expectedNotesPath = pinnedStore.Path()
	}

	detachChild := os.Getenv(detachChildEnv) == "1"
	if detachChild {
		_ = os.Unsetenv(detachChildEnv)
		if opts.detach {
			return errors.New("open: --detach is not allowed in a detached child process")
		}
	} else if opts.detach {
		return runOpenDetached(cmd, deps, opts, filePath, expectedNotesPath, logger)
	}

	reg, err := deps.registry()
	if err != nil {
		return err
	}

	var srv *server.Server
	var serveErr chan error
	var watcher *filesync.Watcher
	var reviewSvc *review.Service
	startFn := func(canonical string) (session.Descriptor, error) {
		override := ""
		if opts.hasNotesFile {
			override = opts.notesFile
		}
		store, err := review.NewStore(canonical, override)
		if err != nil {
			return session.Descriptor{}, err
		}
		file, err := filesync.Open(canonical)
		if err != nil {
			return session.Descriptor{}, err
		}
		reviewSvc = review.NewService(store)
		broker := filesync.NewBroker(file.Snapshot().Revision)
		serverOpts := append(slices.Clone(deps.serverOpts),
			server.WithPort(opts.port),
			server.WithLogger(logger),
			server.WithReviewService(reviewSvc),
		)
		if testDebounce > 0 {
			serverOpts = append(serverOpts, server.WithTestSaveDebounce(testDebounce))
		}
		if opts.dev {
			serverOpts = append(serverOpts, server.WithAPIOnly())
		}
		bound, err := server.Listen(file, broker, serverOpts...)
		if errors.Is(err, server.ErrMissingAssets) {
			return session.Descriptor{}, fmt.Errorf("%w (run 'just build' or pass --dev for Vite HMR)", err)
		}
		if err != nil {
			return session.Descriptor{}, err
		}
		srv = bound
		serveErr = make(chan error, 1)
		go func() { serveErr <- srv.Serve() }()
		watcher = filesync.StartWatcher(context.Background(), file, broker.Publish, filesync.WithLogger(logger))
		return session.Descriptor{
			Version:   1,
			PID:       os.Getpid(),
			FilePath:  canonical,
			Addr:      srv.Addr(),
			URL:       srv.URL(),
			Token:     srv.Token(),
			StartedAt: time.Now().UTC(),
		}, nil
	}

	result, err := reg.Acquire(ctx, filePath, startFn)
	if err != nil {
		if detachChild {
			_ = writeDetachHandshake(cmd.OutOrStdout(), detachHandshake{Error: err.Error()})
			if closeErr := deps.childOutCloser()(); closeErr != nil {
				logger.Warn("could not close child stdout", "error", closeErr)
			}
		}
		if reviewSvc != nil {
			reviewSvc.Close()
		}
		if srv != nil {
			if watcher != nil {
				watcher.Close()
			}
			_ = srv.Close()
			return errors.Join(err, <-serveErr)
		}
		return err
	}

	if result.Reused {
		reuseErr := checkRequestedPort(result.Descriptor, opts, filePath)
		if reuseErr == nil {
			reuseErr = checkRequestedNotesFile(ctx, deps.sessionClient(), result.Descriptor, opts, expectedNotesPath, filePath)
		}
		if reuseErr != nil {
			if detachChild {
				_ = writeDetachHandshake(cmd.OutOrStdout(), detachHandshake{Error: reuseErr.Error()})
				if closeErr := deps.childOutCloser()(); closeErr != nil {
					logger.Warn("could not close child stdout", "error", closeErr)
				}
			}
			return reuseErr
		}
	}

	shutdown := func() error {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), deps.shutdownTimeout)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			logger.Warn("graceful shutdown incomplete; closing connections", "error", err)
			_ = srv.Close()
		}
		serveResult := <-serveErr
		watcher.Close()
		if err := result.Release(); err != nil {
			logger.Warn("could not clear session descriptor", "error", err)
			if serveResult == nil {
				serveResult = err
			}
		}
		return serveResult
	}

	if detachChild {
		handshake := detachHandshake{URL: result.Descriptor.AuthURL(), Reused: result.Reused}
		if result.Reused {
			handshake.Tabs = result.Health.Tabs
		}
		if err := writeDetachHandshake(cmd.OutOrStdout(), handshake); err != nil {
			if closeErr := deps.childOutCloser()(); closeErr != nil {
				logger.Warn("could not close child stdout", "error", closeErr)
			}
			if result.Reused {
				return err
			}
			return errors.Join(err, shutdown())
		}
		if closeErr := deps.childOutCloser()(); closeErr != nil {
			logger.Warn("could not close child stdout", "error", closeErr)
		}
		if result.Reused {
			return nil
		}
	} else if result.Reused {
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), result.Descriptor.AuthURL()); err != nil {
			return err
		}
		maybeOpenBrowser(deps, logger, result.Descriptor.AuthURL(), opts.noOpen, result.Health.Tabs)
		return nil
	}

	if !detachChild {
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), srv.AuthURL()); err != nil {
			return errors.Join(err, shutdown())
		}
		maybeOpenBrowser(deps, logger, srv.AuthURL(), opts.noOpen, 0)
	}

	select {
	case <-ctx.Done():
		return shutdown()
	case <-srv.ShutdownRequested():
		return shutdown()
	case err := <-serveErr:
		watcher.Close()
		_ = srv.Close()
		if releaseErr := result.Release(); releaseErr != nil {
			logger.Warn("could not clear session descriptor", "error", releaseErr)
		}
		return err
	}
}
