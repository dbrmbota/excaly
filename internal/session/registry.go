package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/gofrs/flock"

	"github.com/dbrmbota/excaly/internal/paths"
)

const (
	defaultLockTimeout = 10 * time.Second
	lockRetryDelay     = 10 * time.Millisecond
	waitPollInterval   = 25 * time.Millisecond
	sessionsDirMode    = 0o700
	descriptorMode     = 0o600
)

// Registry serialises session descriptor access through per-file flock locks.
type Registry struct {
	sessionsDir string
	client      *Client
	lockTimeout time.Duration
}

// DefaultSessionsDir returns <EXCALY_CACHE_DIR>/sessions when EXCALY_CACHE_DIR
// is set, else <os.UserCacheDir()>/excaly/sessions.
func DefaultSessionsDir() (string, error) {
	if dir := os.Getenv("EXCALY_CACHE_DIR"); dir != "" {
		return filepath.Join(dir, "sessions"), nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, "excaly", "sessions"), nil
}

func NewRegistry() (*Registry, error) {
	return NewRegistryWithClient(NewClient())
}

func NewRegistryWithClient(client *Client) (*Registry, error) {
	dir, err := DefaultSessionsDir()
	if err != nil {
		return nil, err
	}
	if client == nil {
		client = NewClient()
	}
	return &Registry{sessionsDir: dir, client: client, lockTimeout: defaultLockTimeout}, nil
}

func (r *Registry) SessionsDir() string {
	return r.sessionsDir
}

// DescriptorPath returns the descriptor path for an already-canonical file path.
func (r *Registry) DescriptorPath(canonicalPath string) string {
	return filepath.Join(r.sessionsDir, paths.Hash(canonicalPath)+".json")
}

func (r *Registry) Acquire(ctx context.Context, filePath string, start StartFunc) (AcquireResult, error) {
	if start == nil {
		return AcquireResult{}, errors.New("session: start function is nil")
	}
	canonical, err := paths.Resolve(filePath)
	if err != nil {
		return AcquireResult{}, err
	}
	if err := r.ensureSessionsDir(); err != nil {
		return AcquireResult{}, err
	}
	descPath := r.DescriptorPath(canonical)
	if err := ensureDescriptorFile(descPath); err != nil {
		return AcquireResult{}, err
	}
	lock, err := r.lock(ctx, descPath, true)
	if err != nil {
		return AcquireResult{}, err
	}
	defer func() { _ = lock.Close() }()
	if err := tightenFile(descPath); err != nil {
		return AcquireResult{}, err
	}
	if existing, readErr := readDescriptorFile(descPath, canonical); readErr == nil {
		if health, probeErr := r.client.Health(ctx, existing); probeErr == nil && health.Status == "ok" && health.FilePath == canonical {
			return AcquireResult{
				Reused:     true,
				Descriptor: existing,
				Health:     health,
				Release:    r.releaser(descPath, existing.Token),
			}, nil
		}
	}
	desc, err := start(canonical)
	if err != nil {
		return AcquireResult{}, err
	}
	if err := desc.Validate(canonical); err != nil {
		return AcquireResult{}, err
	}
	if err := writeDescriptorFile(descPath, desc); err != nil {
		return AcquireResult{}, err
	}
	return AcquireResult{
		Reused:     false,
		Descriptor: desc,
		Release:    r.releaser(descPath, desc.Token),
	}, nil
}

func (r *Registry) Lookup(ctx context.Context, filePath string) (Descriptor, Health, error) {
	canonical, err := paths.Resolve(filePath)
	if err != nil {
		return Descriptor{}, Health{}, err
	}
	if err := r.checkSessionsDirForRead(); err != nil {
		return Descriptor{}, Health{}, err
	}
	descPath := r.DescriptorPath(canonical)
	if err := checkDescriptorForRead(descPath); err != nil {
		return Descriptor{}, Health{}, err
	}
	lock, err := r.lock(ctx, descPath, false)
	if err != nil {
		return Descriptor{}, Health{}, err
	}
	desc, readErr := readDescriptorFile(descPath, canonical)
	_ = lock.Close()
	if readErr != nil {
		return Descriptor{}, Health{}, readErr
	}
	health, probeErr := r.client.Health(ctx, desc)
	if probeErr != nil {
		return Descriptor{}, Health{}, fmt.Errorf("%w: health probe: %v", ErrStale, probeErr)
	}
	if health.Status != "ok" || health.FilePath != canonical {
		return Descriptor{}, Health{}, fmt.Errorf("%w: health %+v for %q", ErrStale, health, canonical)
	}
	return desc, health, nil
}

// ReadDescriptor reads the descriptor for an already-canonical file path.
func (r *Registry) ReadDescriptor(ctx context.Context, canonicalPath string) (Descriptor, error) {
	if err := r.checkSessionsDirForRead(); err != nil {
		return Descriptor{}, err
	}
	descPath := r.DescriptorPath(canonicalPath)
	if err := checkDescriptorForRead(descPath); err != nil {
		return Descriptor{}, err
	}
	lock, err := r.lock(ctx, descPath, false)
	if err != nil {
		return Descriptor{}, err
	}
	desc, readErr := readDescriptorFile(descPath, canonicalPath)
	_ = lock.Close()
	return desc, readErr
}

func (r *Registry) ClearStale(ctx context.Context, filePath string) error {
	canonical, err := paths.Resolve(filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := r.checkSessionsDirForRead(); err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	}
	descPath := r.DescriptorPath(canonical)
	if err := checkDescriptorForRead(descPath); err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	}
	if err := tightenDir(r.sessionsDir); err != nil {
		return err
	}
	lock, err := r.lock(ctx, descPath, true)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	if err := tightenFile(descPath); err != nil {
		return err
	}
	existing, readErr := readDescriptorFile(descPath, canonical)
	if readErr != nil {
		if errors.Is(readErr, ErrNotFound) {
			return nil
		}
		return truncateDescriptorFile(descPath)
	}
	health, probeErr := r.client.Health(ctx, existing)
	if probeErr == nil && health.Status == "ok" && health.FilePath == canonical {
		return nil
	}
	return truncateDescriptorFile(descPath)
}

func (r *Registry) WaitForExit(ctx context.Context, canonicalPath string, desc Descriptor) error {
	ticker := time.NewTicker(waitPollInterval)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := r.client.Health(ctx, desc); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			current, readErr := r.ReadDescriptor(ctx, canonicalPath)
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			if readErr != nil || current.Token != desc.Token {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (r *Registry) releaser(descPath, token string) func() error {
	var once sync.Once
	var err error
	return func() error {
		once.Do(func() { err = r.release(descPath, token) })
		return err
	}
}

func (r *Registry) release(descPath, token string) error {
	ctx, cancel := context.WithTimeout(context.Background(), r.lockTimeout)
	defer cancel()
	if _, err := os.Lstat(descPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	lock, err := r.lock(ctx, descPath, true)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	if err := tightenFile(descPath); err != nil {
		return err
	}
	data, err := readDescriptorBytes(descPath)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		return nil
	}
	var existing Descriptor
	if err := json.Unmarshal(data, &existing); err != nil || existing.Token != token {
		return nil
	}
	return truncateDescriptorFile(descPath)
}

func (r *Registry) lock(ctx context.Context, path string, exclusive bool) (*flock.Flock, error) {
	lockCtx, cancel := context.WithTimeout(ctx, r.lockTimeout)
	defer cancel()
	f := flock.New(path)
	var locked bool
	var err error
	if exclusive {
		locked, err = f.TryLockContext(lockCtx, lockRetryDelay)
	} else {
		locked, err = f.TryRLockContext(lockCtx, lockRetryDelay)
	}
	if err != nil {
		return nil, err
	}
	if !locked {
		return nil, fmt.Errorf("session: timed out acquiring lock for %s: %w", path, context.DeadlineExceeded)
	}
	return f, nil
}

func (r *Registry) ensureSessionsDir() error {
	info, err := os.Lstat(r.sessionsDir)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("session: sessions dir %s is not a directory", r.sessionsDir)
		}
		return tightenDir(r.sessionsDir)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(r.sessionsDir, sessionsDirMode); err != nil {
		return err
	}
	return tightenDir(r.sessionsDir)
}

func (r *Registry) checkSessionsDirForRead() error {
	info, err := os.Lstat(r.sessionsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: sessions dir", ErrNotFound)
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("%w: sessions dir is not a directory", ErrStale)
	}
	return nil
}

func tightenDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("session: %s is not a directory", dir)
	}
	if info.Mode().Perm() != sessionsDirMode {
		return os.Chmod(dir, sessionsDirMode) //nolint:gosec // G302: sessions dir is owner-only by design
	}
	return nil
}

func tightenFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("session: descriptor %s is not a regular file", path)
	}
	if info.Mode().Perm() != descriptorMode {
		return os.Chmod(path, descriptorMode)
	}
	return nil
}

func ensureDescriptorFile(path string) error {
	for range 2 {
		info, err := os.Lstat(path)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
				return fmt.Errorf("session: descriptor %s is not a regular file", path)
			}
			return tightenFile(path)
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, descriptorMode) //nolint:gosec // G304: path is SHA-256-derived under the sessions dir
		if err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		return tightenFile(path)
	}
	return tightenFile(path)
}

func checkDescriptorForRead(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: descriptor", ErrNotFound)
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("%w: descriptor is not a regular file", ErrStale)
	}
	return nil
}

func readDescriptorFile(path, canonicalPath string) (Descriptor, error) {
	data, err := readDescriptorBytes(path)
	if err != nil {
		return Descriptor{}, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return Descriptor{}, fmt.Errorf("%w: empty descriptor", ErrNotFound)
	}
	var desc Descriptor
	if err := json.Unmarshal(data, &desc); err != nil {
		return Descriptor{}, fmt.Errorf("%w: %v", ErrStale, err)
	}
	if err := desc.Validate(canonicalPath); err != nil {
		return Descriptor{}, fmt.Errorf("%w: %v", ErrStale, err)
	}
	return desc, nil
}

func readDescriptorBytes(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: descriptor", ErrNotFound)
		}
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: descriptor is not a regular file", ErrStale)
	}
	data, err := os.ReadFile(path) //nolint:gosec // G304: path is SHA-256-derived under the sessions dir
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: descriptor", ErrNotFound)
		}
		return nil, err
	}
	return data, nil
}

func writeDescriptorFile(path string, desc Descriptor) error {
	if err := tightenFile(path); err != nil {
		return err
	}
	data, err := json.Marshal(desc)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	f, err := os.OpenFile(path, os.O_RDWR, descriptorMode) //nolint:gosec // G304: path is SHA-256-derived under the sessions dir
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := f.Truncate(0); err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Sync()
}

func truncateDescriptorFile(path string) error {
	if err := tightenFile(path); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_RDWR, descriptorMode) //nolint:gosec // G304: path is SHA-256-derived under the sessions dir
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := f.Truncate(0); err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return f.Sync()
}
