package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

const defaultProbeTimeout = time.Second

// Client is a strongly typed Bearer client for the loopback control plane.
// It never sends Origin or cookies and never follows redirects.
type Client struct {
	httpClient   *http.Client
	renderClient *http.Client
}

func NewClient() *Client {
	return NewClientWithTimeout(defaultProbeTimeout)
}

func NewClientWithTimeout(timeout time.Duration) *Client {
	transport := &http.Transport{
		Proxy:             nil,
		DisableKeepAlives: true,
	}
	noRedirect := func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{
		httpClient:   &http.Client{Transport: transport, Timeout: timeout, CheckRedirect: noRedirect},
		renderClient: &http.Client{Transport: transport, CheckRedirect: noRedirect},
	}
}

func (c *Client) Health(ctx context.Context, desc Descriptor) (Health, error) {
	resp, err := c.do(ctx, desc, http.MethodGet, "/api/health")
	if err != nil {
		return Health{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return Health{}, fmt.Errorf("session: health status %d", resp.StatusCode)
	}
	var health Health
	if err := json.NewDecoder(resp.Body).Decode(&health); err != nil {
		return Health{}, fmt.Errorf("session: decode health: %w", err)
	}
	return health, nil
}

func (c *Client) Selection(ctx context.Context, desc Descriptor) (Selection, error) {
	resp, err := c.do(ctx, desc, http.MethodGet, "/api/control/selection")
	if err != nil {
		return Selection{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return Selection{}, fmt.Errorf("session: selection status %d", resp.StatusCode)
	}
	var sel Selection
	if err := json.NewDecoder(resp.Body).Decode(&sel); err != nil {
		return Selection{}, fmt.Errorf("session: decode selection: %w", err)
	}
	if sel.SelectedElementIDs == nil {
		sel.SelectedElementIDs = []string{}
	}
	return sel, nil
}

func (c *Client) NotesConfig(ctx context.Context, desc Descriptor) (NotesConfig, error) {
	resp, err := c.do(ctx, desc, http.MethodGet, "/api/control/notes/config")
	if err != nil {
		return NotesConfig{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return NotesConfig{}, fmt.Errorf("session: notes config status %d", resp.StatusCode)
	}
	var cfg NotesConfig
	if err := json.NewDecoder(resp.Body).Decode(&cfg); err != nil {
		return NotesConfig{}, fmt.Errorf("session: decode notes config: %w", err)
	}
	if cfg.NotesFile == "" {
		return NotesConfig{}, errors.New("session: notes config notesFile is empty")
	}
	return cfg, nil
}

func (c *Client) Shutdown(ctx context.Context, desc Descriptor) error {
	resp, err := c.do(ctx, desc, http.MethodPost, "/api/control/shutdown")
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusAccepted {
		return fmt.Errorf("session: shutdown status %d", resp.StatusCode)
	}
	return nil
}

func (c *Client) do(ctx context.Context, desc Descriptor, method, path string) (*http.Response, error) {
	if err := desc.Validate(desc.FilePath); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+desc.Addr+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+desc.Token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	return resp, nil
}
