package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dbrmbota/excaly/internal/session"
)

const detachChildEnv = "EXCALY_DETACH_CHILD"

const defaultDetachHandshakeTimeout = 5 * time.Second

type detachHandshake struct {
	URL    string `json:"url,omitempty"`
	Reused bool   `json:"reused"`
	Tabs   int    `json:"tabs"`
	Error  string `json:"error,omitempty"`
}

type detachProcess interface {
	Release() error
	Kill() error
	Wait() error
}

type osProcessAdapter struct {
	process *os.Process
}

func (a osProcessAdapter) Release() error { return a.process.Release() }
func (a osProcessAdapter) Kill() error    { return a.process.Kill() }
func (a osProcessAdapter) Wait() error {
	_, err := a.process.Wait()
	return err
}

type detachLaunch struct {
	stdout  io.Reader
	closer  io.Closer
	process detachProcess
}

type launchDetachedFunc func(ctx context.Context, filePath string, opts openOptions) (detachLaunch, error)

func runOpenDetached(cmd *cobra.Command, deps openDeps, opts openOptions, filePath, expectedNotesPath string, logger *slog.Logger) error {
	ctx := cmd.Context()
	reg, err := deps.registry()
	if err != nil {
		return err
	}
	desc, health, lookupErr := reg.Lookup(ctx, filePath)
	if lookupErr == nil {
		if err := checkRequestedPort(desc, opts, filePath); err != nil {
			return err
		}
		if err := checkRequestedNotesFile(ctx, deps.sessionClient(), desc, opts, expectedNotesPath, filePath); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), desc.AuthURL()); err != nil {
			return err
		}
		maybeOpenBrowser(deps, logger, desc.AuthURL(), opts.noOpen, health.Tabs)
		return nil
	}
	if !errors.Is(lookupErr, session.ErrNotFound) && !errors.Is(lookupErr, session.ErrStale) {
		return lookupErr
	}

	launched, err := deps.launcher()(ctx, filePath, opts)
	if err != nil {
		return err
	}
	handshake, err := readDetachHandshake(ctx, launched.stdout, deps.detachHandshakeTimeout())
	if err != nil {
		_ = launched.closer.Close()
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			_ = launched.process.Kill()
			_ = launched.process.Wait()
			return err
		}
		_ = launched.process.Wait()
		return fmt.Errorf("detach handshake: %w", err)
	}
	_ = launched.closer.Close()
	if handshake.Error != "" {
		_ = launched.process.Wait()
		return fmt.Errorf("detach child: %s", handshake.Error)
	}
	if err := launched.process.Release(); err != nil {
		logger.Warn("could not detach child process", "error", err)
	}
	if _, err := fmt.Fprintln(cmd.OutOrStdout(), handshake.URL); err != nil {
		return err
	}
	maybeOpenBrowser(deps, logger, handshake.URL, opts.noOpen, handshake.Tabs)
	return nil
}

// launchDetachedProcess spawns a detached child running foreground open with
// stdout wired to a pipe for the single-line handshake.
func launchDetachedProcess(_ context.Context, filePath string, opts openOptions) (detachLaunch, error) {
	exe, err := os.Executable()
	if err != nil {
		return detachLaunch{}, err
	}
	args := detachChildArgs(filePath, opts)
	pr, pw, err := os.Pipe()
	if err != nil {
		return detachLaunch{}, err
	}
	stdin, err := os.OpenFile(os.DevNull, os.O_RDONLY, 0)
	if err != nil {
		_ = pr.Close()
		_ = pw.Close()
		return detachLaunch{}, err
	}
	stderr, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		_ = pr.Close()
		_ = pw.Close()
		_ = stdin.Close()
		return detachLaunch{}, err
	}
	child := exec.Command(exe, args...) //nolint:gosec // G204: executable from os.Executable with fixed args
	child.Env = append(os.Environ(), detachChildEnv+"=1")
	child.Stdin = stdin
	child.Stderr = stderr
	child.Stdout = pw
	configureDetach(child)
	if err := child.Start(); err != nil {
		_ = pr.Close()
		_ = pw.Close()
		_ = stdin.Close()
		_ = stderr.Close()
		return detachLaunch{}, err
	}
	_ = pw.Close()
	_ = stdin.Close()
	_ = stderr.Close()
	return detachLaunch{stdout: pr, closer: pr, process: osProcessAdapter{process: child.Process}}, nil
}

func readDetachHandshake(ctx context.Context, reader io.Reader, timeout time.Duration) (detachHandshake, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	type result struct {
		line string
		err  error
	}
	results := make(chan result, 1)
	go func() {
		line, err := bufio.NewReader(reader).ReadString('\n')
		results <- result{line: line, err: err}
	}()
	select {
	case <-ctx.Done():
		if closer, ok := reader.(io.Closer); ok {
			_ = closer.Close()
		}
		return detachHandshake{}, ctx.Err()
	case res := <-results:
		line := strings.TrimSpace(res.line)
		if line == "" {
			if res.err != nil {
				return detachHandshake{}, res.err
			}
			return detachHandshake{}, errors.New("empty detach handshake")
		}
		var handshake detachHandshake
		if err := json.Unmarshal([]byte(line), &handshake); err != nil {
			return detachHandshake{}, fmt.Errorf("invalid detach handshake: %w", err)
		}
		if handshake.URL == "" && handshake.Error == "" {
			return detachHandshake{}, errors.New("invalid detach handshake: missing url and error")
		}
		return handshake, nil
	}
}

func detachChildArgs(filePath string, opts openOptions) []string {
	args := []string{"open", filePath, "--no-open"}
	if opts.port != 0 {
		args = append(args, fmt.Sprintf("--port=%d", opts.port))
	}
	if opts.dev {
		args = append(args, "--dev")
	}
	if opts.hasNotesFile {
		args = append(args, "--notes-file="+opts.notesFile)
	}
	return args
}

func writeDetachHandshake(writer io.Writer, handshake detachHandshake) error {
	return json.NewEncoder(writer).Encode(handshake)
}
