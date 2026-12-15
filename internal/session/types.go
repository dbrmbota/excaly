// Package session is the per-file session registry and loopback Bearer control client.
package session

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"
)

var (
	ErrNotFound = errors.New("session not found")
	ErrStale    = errors.New("stale session")
)

const descriptorVersion = 1

type Descriptor struct {
	Version   int       `json:"version"`
	PID       int       `json:"pid"`
	FilePath  string    `json:"filePath"`
	Addr      string    `json:"addr"`
	URL       string    `json:"url"`
	Token     string    `json:"token"`
	StartedAt time.Time `json:"startedAt"`
}

func (d Descriptor) AuthURL() string {
	return d.URL + "?token=" + d.Token
}

func (d Descriptor) Port() (int, error) {
	host, portStr, err := net.SplitHostPort(d.Addr)
	if err != nil {
		return 0, fmt.Errorf("session: invalid addr %q: %w", d.Addr, err)
	}
	if host != "127.0.0.1" {
		return 0, fmt.Errorf("session: addr %q is not loopback", d.Addr)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("session: invalid port in addr %q", d.Addr)
	}
	return port, nil
}

func (d Descriptor) Validate(expectedPath string) error {
	if d.Version != descriptorVersion {
		return fmt.Errorf("session: unsupported descriptor version %d", d.Version)
	}
	if d.PID <= 0 {
		return errors.New("session: descriptor pid is not positive")
	}
	if d.FilePath == "" {
		return errors.New("session: descriptor filePath is empty")
	}
	if expectedPath != "" && d.FilePath != expectedPath {
		return fmt.Errorf("session: descriptor filePath %q != %q", d.FilePath, expectedPath)
	}
	if _, err := d.Port(); err != nil {
		return err
	}
	if d.URL != "http://"+d.Addr+"/" {
		return fmt.Errorf("session: descriptor url %q does not match addr %q", d.URL, d.Addr)
	}
	if d.Token == "" {
		return errors.New("session: descriptor token is empty")
	}
	if d.StartedAt.IsZero() {
		return errors.New("session: descriptor startedAt is zero")
	}
	return nil
}

type Health struct {
	Status   string `json:"status"`
	FilePath string `json:"filePath"`
	Revision int64  `json:"revision"`
	Tabs     int    `json:"tabs"`
}

type Viewport struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
	Zoom   float64 `json:"zoom"`
}

type Selection struct {
	SelectedElementIDs []string  `json:"selectedElementIds"`
	Viewport           *Viewport `json:"viewport"`
}

type NotesConfig struct {
	NotesFile string `json:"notesFile"`
}

type StartFunc func(canonicalPath string) (Descriptor, error)

type AcquireResult struct {
	Reused     bool
	Descriptor Descriptor
	Health     Health
	Release    func() error
}
