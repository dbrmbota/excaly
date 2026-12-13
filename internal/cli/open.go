package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/spf13/cobra"

	"github.com/dbrmbota/excaly/internal/browser"
	"github.com/dbrmbota/excaly/internal/server"
	filesync "github.com/dbrmbota/excaly/internal/sync"
)

const defaultShutdownTimeout = 5 * time.Second

type openDeps struct {
	openBrowser     func(rawURL string, logger *slog.Logger) error
	serverOpts      []server.Option
	shutdownTimeout time.Duration
}

type openOptions struct {
	port   int
	noOpen bool
	dev    bool
}

func defaultOpenDeps() openDeps {
	return openDeps{openBrowser: browser.Open, shutdownTimeout: defaultShutdownTimeout}
}

func newOpenCmd(deps openDeps) *cobra.Command {
	var opts openOptions
	c := &cobra.Command{
		Use:   "open <file>",
		Short: "Open an .excalidraw file in your browser with live two-way sync",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			return runOpen(c, deps, opts, args[0])
		},
	}
	c.Flags().IntVar(&opts.port, "port", 0, "loopback port to bind (0 picks a free port)")
	c.Flags().BoolVar(&opts.noOpen, "no-open", false, "print the URL without opening the browser")
	c.Flags().BoolVar(&opts.dev, "dev", false, "serve the API only; the frontend runs under Vite")
	_ = c.Flags().MarkHidden("dev")
	return c
}

func runOpen(cmd *cobra.Command, deps openDeps, opts openOptions, filePath string) error {
	ctx := cmd.Context()
	if ctx.Err() != nil {
		return nil
	}
	if opts.port < 0 || opts.port > 65535 {
		return fmt.Errorf("invalid --port %d: want 0..65535", opts.port)
	}
	logger, err := NewLoggerFromEnv(cmd.ErrOrStderr())
	if err != nil {
		return err
	}
	testDebounce, err := testSaveDebounceFromEnv()
	if err != nil {
		return err
	}

	file, err := filesync.Open(filePath)
	if err != nil {
		return err
	}
	broker := filesync.NewBroker(file.Snapshot().Revision)

	serverOpts := append(slices.Clone(deps.serverOpts), server.WithPort(opts.port), server.WithLogger(logger))
	if testDebounce > 0 {
		serverOpts = append(serverOpts, server.WithTestSaveDebounce(testDebounce))
	}
	if opts.dev {
		serverOpts = append(serverOpts, server.WithAPIOnly())
	}
	srv, err := server.Listen(file, broker, serverOpts...)
	if errors.Is(err, server.ErrMissingAssets) {
		return fmt.Errorf("%w (run 'just build' or pass --dev for Vite HMR)", err)
	}
	if err != nil {
		return err
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve() }()
	watcher := filesync.StartWatcher(context.Background(), file, broker.Publish, filesync.WithLogger(logger))
	defer watcher.Close()

	shutdown := func() error {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), deps.shutdownTimeout)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			logger.Warn("graceful shutdown incomplete; closing connections", "error", err)
			_ = srv.Close()
		}
		return <-serveErr
	}

	if _, err := fmt.Fprintln(cmd.OutOrStdout(), srv.AuthURL()); err != nil {
		_ = srv.Close()
		return errors.Join(err, <-serveErr)
	}
	if !opts.noOpen {
		if err := deps.openBrowser(srv.AuthURL(), logger); err != nil {
			logger.Warn("could not open browser; open the URL on stdout manually", "error", err)
		}
	}

	select {
	case <-ctx.Done():
		return shutdown()
	case err := <-serveErr:
		_ = srv.Close()
		return err
	}
}
