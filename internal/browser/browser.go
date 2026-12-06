// Package browser opens a URL in the user's browser without waiting for it to exit.
package browser

import (
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// Command runs directly as an executable, never through a shell.
type Command struct {
	Name string
	Args []string
}

func Open(rawURL string, logger *slog.Logger) error {
	cmd, err := resolve(rawURL, runtime.GOOS, os.Getenv("BROWSER"), exec.LookPath)
	if err != nil {
		return err
	}
	_, err = start(cmd, logger)
	return err
}

func resolve(rawURL, goos, browserEnv string, lookPath func(string) (string, error)) (Command, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Command{}, fmt.Errorf("invalid URL %q: want absolute http or https URL", rawURL)
	}

	if env := strings.TrimSpace(browserEnv); env != "" {
		for _, entry := range strings.Split(env, ":") {
			if strings.TrimSpace(entry) == "" {
				continue
			}
			if !strings.Contains(entry, "%s") {
				if resolved, err := lookPath(entry); err == nil {
					return Command{Name: resolved, Args: []string{rawURL}}, nil
				}
			}
			fields := strings.Fields(entry)
			resolved, err := lookPath(fields[0])
			if err != nil {
				continue
			}
			args := make([]string, 0, len(fields))
			substituted := false
			for _, arg := range fields[1:] {
				if strings.Contains(arg, "%s") {
					arg = strings.ReplaceAll(arg, "%s", rawURL)
					substituted = true
				}
				args = append(args, arg)
			}
			if !substituted {
				args = append(args, rawURL)
			}
			return Command{Name: resolved, Args: args}, nil
		}
		return Command{}, fmt.Errorf("no executable in BROWSER=%q", browserEnv)
	}

	var name string
	switch goos {
	case "darwin":
		name = "open"
	case "linux":
		name = "xdg-open"
	default:
		return Command{}, fmt.Errorf("unsupported OS %q: set BROWSER", goos)
	}
	resolved, err := lookPath(name)
	if err != nil {
		return Command{}, fmt.Errorf("%s not found: %w", name, err)
	}
	return Command{Name: resolved, Args: []string{rawURL}}, nil
}

func start(cmd Command, logger *slog.Logger) (<-chan struct{}, error) {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	c := exec.Command(cmd.Name, cmd.Args...) //nolint:gosec // G204: no shell; Name comes from BROWSER or the OS default
	detachProcess(c)
	if err := c.Start(); err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := c.Wait(); err != nil {
			logger.Warn("browser exited with error", "command", cmd.Name, "error", err)
		}
	}()
	return done, nil
}
