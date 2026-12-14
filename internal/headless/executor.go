package headless

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/dbrmbota/excaly/internal/render"
	"github.com/dbrmbota/excaly/internal/server"
)

// Executor runs a one-shot headless Chromium render for a single snapshot.
type Executor struct {
	Warn   func(error)
	Assets fs.FS

	discover func(string) (string, error)
	command  commandFactory
}

func (e Executor) Execute(ctx context.Context, in render.Input) (render.Image, error) {
	if ctx == nil {
		return render.Image{}, errors.New("headless: nil context")
	}
	if err := ctx.Err(); err != nil {
		return render.Image{}, err
	}

	discover := e.discover
	if discover == nil {
		discover = func(file string) (string, error) {
			return discoverBrowser(file, defaultDiscoveryDeps())
		}
	}
	browserPath, err := discover(in.File)
	if err != nil {
		return render.Image{}, err
	}
	if err := ctx.Err(); err != nil {
		return render.Image{}, err
	}

	childCtx, cancelChild := context.WithCancelCause(ctx)
	defer cancelChild(nil)

	srv, err := server.ListenHeadless(childCtx, in.Payload, e.Assets)
	if err != nil {
		return render.Image{}, err
	}

	if err := ctx.Err(); err != nil {
		e.emitWarning(srv.Close())
		return render.Image{}, err
	}

	proc, err := startBrowserProcess(ctx, browserPath, srv.AuthURL(), e.command, func(waitErr error) {
		if waitErr == nil {
			cancelChild(errors.New("headless browser exited before completing the render (exit status 0)"))
			return
		}
		cancelChild(fmt.Errorf("headless browser exited before completing the render: %w", waitErr))
	})
	if err != nil {
		e.emitWarning(srv.Close())
		return render.Image{}, err
	}

	img, waitErr := srv.Wait()

	var cleanupErrs []error
	if closeErr := srv.Close(); closeErr != nil {
		cleanupErrs = append(cleanupErrs, closeErr)
	}
	if stopErr := proc.stop(ctx); stopErr != nil {
		cleanupErrs = append(cleanupErrs, stopErr)
	}
	cancelChild(nil)
	e.emitWarning(errors.Join(cleanupErrs...))

	if ctxErr := ctx.Err(); ctxErr != nil {
		return render.Image{}, ctxErr
	}
	if waitErr != nil {
		return render.Image{}, waitErr
	}
	return img, nil
}

func (e Executor) emitWarning(err error) {
	if err != nil && e.Warn != nil {
		e.Warn(err)
	}
}
