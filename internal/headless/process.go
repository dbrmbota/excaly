package headless

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"
)

const defaultStopGrace = 250 * time.Millisecond

type commandFactory func(name string, args ...string) *exec.Cmd

func defaultCommandFactory(name string, args ...string) *exec.Cmd {
	return exec.Command(name, args...) //nolint:gosec // G204: direct executable launch without shell
}

type browserProcess struct {
	pid        int
	profileDir string
	done       chan struct{}

	mu      sync.Mutex
	waitErr error
}

func browserArgs(profileDir, authURL string) []string {
	return []string{
		"--headless",
		"--user-data-dir=" + profileDir,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-background-networking",
		authURL,
	}
}

func startBrowserProcess(
	ctx context.Context,
	browserPath string,
	authURL string,
	factory commandFactory,
	onExit func(error),
) (*browserProcess, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if factory == nil {
		factory = defaultCommandFactory
	}

	profileDir, err := os.MkdirTemp("", "excaly-headless-*")
	if err != nil {
		return nil, fmt.Errorf("create headless browser profile: %w", err)
	}

	if err := ctx.Err(); err != nil {
		if rmErr := os.RemoveAll(profileDir); rmErr != nil {
			return nil, errors.Join(err, fmt.Errorf("remove headless browser profile: %w", rmErr))
		}
		return nil, err
	}

	cmd := factory(browserPath, browserArgs(profileDir, authURL)...)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	setProcessGroup(cmd)

	if err := cmd.Start(); err != nil {
		startErr := fmt.Errorf("start headless browser: %w", err)
		if rmErr := os.RemoveAll(profileDir); rmErr != nil {
			return nil, errors.Join(startErr, fmt.Errorf("remove headless browser profile: %w", rmErr))
		}
		return nil, startErr
	}

	p := &browserProcess{
		pid:        cmd.Process.Pid,
		profileDir: profileDir,
		done:       make(chan struct{}),
	}

	go func() {
		waitErr := cmd.Wait()
		p.mu.Lock()
		p.waitErr = waitErr
		p.mu.Unlock()
		if onExit != nil {
			onExit(waitErr)
		}
		close(p.done)
	}()

	return p, nil
}

func (p *browserProcess) Done() <-chan struct{} {
	return p.done
}

func (p *browserProcess) WaitErr() error {
	<-p.done
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.waitErr
}

func (p *browserProcess) stop(ctx context.Context) error {
	if p == nil {
		return nil
	}
	var errs []error
	termErr := p.terminateGroup(ctx)
	<-p.done
	if termErr != nil {
		if isPermErr(termErr) {
			if err := p.recheckPermAfterExit(termErr); err != nil {
				errs = append(errs, err)
			}
		} else {
			errs = append(errs, termErr)
		}
	}
	if p.profileDir != "" {
		if err := os.RemoveAll(p.profileDir); err != nil {
			errs = append(errs, fmt.Errorf("remove headless browser profile: %w", err))
		}
	}
	return errors.Join(errs...)
}

// On macOS, signaling or probing a process group while members are mid-exit (P_WEXIT)
// can briefly return EPERM before transitioning to ESRCH.
func (p *browserProcess) recheckPermAfterExit(initialErr error) error {
	deadline := time.Now().Add(100 * time.Millisecond)
	lastErr := initialErr
	for {
		alive, err := processGroupAlive(p.pid)
		switch {
		case err == nil && !alive:
			return nil
		case err == nil && alive:
			gone, killErr := signalProcessGroupKILL(p.pid)
			if gone {
				return nil
			}
			if killErr != nil {
				if !isPermErr(killErr) {
					return killErr
				}
				lastErr = killErr
			}
		case !isPermErr(err):
			return err
		default:
			lastErr = err
		}
		if time.Now().After(deadline) {
			return lastErr
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (p *browserProcess) terminateGroup(ctx context.Context) error {
	if p.pid <= 0 {
		return nil
	}

	alive, err := processGroupAlive(p.pid)
	if err != nil {
		return err
	}
	if !alive {
		return nil
	}

	grace := stopGraceBudget(ctx)
	if grace > 0 {
		gone, err := signalProcessGroupTERM(p.pid)
		if err != nil {
			return err
		}
		if gone {
			return nil
		}
		stillAlive, err := p.waitGroupExit(ctx, grace)
		if err != nil {
			return err
		}
		if !stillAlive {
			return nil
		}
	}

	_, err = signalProcessGroupKILL(p.pid)
	return err
}

func (p *browserProcess) waitGroupExit(ctx context.Context, grace time.Duration) (bool, error) {
	deadline := time.NewTimer(grace)
	defer deadline.Stop()

	// Wait for the leader first so normal exits avoid extra polling.
	select {
	case <-p.done:
		alive, err := processGroupAlive(p.pid)
		if err != nil || !alive {
			return false, err
		}
	case <-ctx.Done():
		return processGroupAlive(p.pid)
	case <-deadline.C:
		return processGroupAlive(p.pid)
	}

	// Leader exited, but a child in the group may still be handling SIGTERM.
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return processGroupAlive(p.pid)
		case <-deadline.C:
			return processGroupAlive(p.pid)
		case <-ticker.C:
			alive, err := processGroupAlive(p.pid)
			if err != nil || !alive {
				return false, err
			}
		}
	}
}

func stopGraceBudget(ctx context.Context) time.Duration {
	if ctx == nil || ctx.Err() != nil {
		return 0
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return defaultStopGrace
	}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return 0
	}
	if remaining < defaultStopGrace {
		return remaining
	}
	return defaultStopGrace
}
