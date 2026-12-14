// Package sync is the single concurrency-safe source of truth for one opened
// .excalidraw file, shared by the watcher, HTTP server, and CLI.
package sync

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	stdsync "sync"

	"github.com/dbrmbota/excaly/internal/atomicfile"
	"github.com/dbrmbota/excaly/internal/paths"
)

type Status string

const (
	StatusOK      Status = "ok"
	StatusInvalid Status = "invalid"
)

// State is an immutable snapshot; Content and LastValid are defensive copies.
type State struct {
	Status    Status
	Revision  int64
	Content   json.RawMessage // non-nil when Status == StatusOK; nil when StatusInvalid
	Error     string          // non-empty when Status == StatusInvalid; "" when StatusOK
	LastValid json.RawMessage // most recent valid scene (nil if opened invalid and never valid)
}

var (
	ErrInvalidContent = errors.New("invalid scene JSON")
	ErrConflict       = errors.New("revision conflict")
)

// ConflictError wraps ErrConflict and carries the lock-consistent latest State
// for HTTP 409 responses (inspect via errors.As or errors.Is(..., ErrConflict)).
type ConflictError struct {
	State State
}

func (e *ConflictError) Error() string {
	return ErrConflict.Error()
}

func (e *ConflictError) Unwrap() error {
	return ErrConflict
}

type File struct {
	mu          stdsync.RWMutex
	targetPath  string
	dir         string
	baseName    string
	mode        os.FileMode
	status      Status
	rev         int64
	content     json.RawMessage
	lastValid   json.RawMessage
	reason      string
	diskHash    [sha256.Size]byte
	hasDiskHash bool
	lastReadErr string
}

func Open(path string) (*File, error) {
	target, err := paths.Resolve(path)
	if err != nil {
		return nil, err
	}
	f := &File{
		targetPath: target,
		dir:        filepath.Dir(target),
		baseName:   filepath.Base(target),
		mode:       defaultSceneMode,
		rev:        1,
	}

	info, err := os.Stat(target)
	if errors.Is(err, os.ErrNotExist) {
		data, err := defaultSceneJSON()
		if err != nil {
			return nil, err
		}
		if err := atomicfile.Write(context.Background(), target, data, defaultSceneMode); err != nil {
			return nil, err
		}
		f.status = StatusOK
		f.content = cloneBytes(data)
		f.lastValid = cloneBytes(data)
		f.diskHash = sha256.Sum256(data)
		f.hasDiskHash = true
		return f, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", target)
	}

	f.mode = info.Mode().Perm()
	raw, err := os.ReadFile(target) //nolint:gosec // G304: target is resolved once by paths.Resolve
	if err != nil {
		return nil, err
	}
	f.diskHash = sha256.Sum256(raw)
	f.hasDiskHash = true
	if err := validateJSONObject(raw); err != nil {
		f.status = StatusInvalid
		f.reason = err.Error()
		return f, nil
	}
	f.status = StatusOK
	f.content = cloneBytes(raw)
	f.lastValid = cloneBytes(raw)
	return f, nil
}

func (f *File) Snapshot() State {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.snapshotLocked()
}

func (f *File) Save(baseRevision int64, content json.RawMessage, force bool) (int64, error) {
	if err := validateJSONObject(content); err != nil {
		return 0, fmt.Errorf("%w: %w", ErrInvalidContent, err)
	}
	formatted, err := formatJSON(content)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", ErrInvalidContent, err)
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.reconcileDiskLocked()

	allowed := (f.status == StatusOK && !force && baseRevision == f.rev) ||
		(f.status == StatusInvalid && force && baseRevision == f.rev)
	if !allowed {
		return 0, &ConflictError{State: f.snapshotLocked()}
	}

	if err := atomicfile.Write(context.Background(), f.targetPath, formatted, f.mode); err != nil {
		return 0, err
	}

	f.rev++
	f.status = StatusOK
	f.content = cloneBytes(formatted)
	f.lastValid = cloneBytes(formatted)
	f.reason = ""
	f.diskHash = sha256.Sum256(formatted)
	f.hasDiskHash = true
	f.lastReadErr = ""
	return f.rev, nil
}

func (f *File) ReloadFromDisk() (State, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	changed := f.reconcileDiskLocked()
	return f.snapshotLocked(), changed
}

func (f *File) TargetPath() string {
	return f.targetPath
}

func (f *File) Dir() string {
	return f.dir
}

func (f *File) BaseName() string {
	return f.baseName
}

func (f *File) Mode() os.FileMode {
	return f.mode
}

func IsTempFile(name string) bool {
	return strings.HasPrefix(filepath.Base(name), atomicfile.TempFilePrefix)
}

func (f *File) snapshotLocked() State {
	state := State{
		Status:    f.status,
		Revision:  f.rev,
		LastValid: cloneBytes(f.lastValid),
		Error:     f.reason,
	}
	if f.status == StatusOK {
		state.Content = cloneBytes(f.content)
	}
	return state
}

func (f *File) reconcileDiskLocked() bool {
	raw, err := os.ReadFile(f.targetPath)
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err != nil {
		readErr := err.Error()
		if f.lastReadErr == readErr {
			return false
		}
		f.rev++
		f.status = StatusInvalid
		f.content = nil
		f.reason = readErr
		f.lastReadErr = readErr
		f.hasDiskHash = false
		return true
	}

	hash := sha256.Sum256(raw)
	if f.hasDiskHash && hash == f.diskHash {
		return false
	}
	f.diskHash = hash
	f.hasDiskHash = true
	f.lastReadErr = ""
	f.rev++
	if err := validateJSONObject(raw); err != nil {
		f.status = StatusInvalid
		f.content = nil
		f.reason = err.Error()
		return true
	}
	f.status = StatusOK
	f.content = cloneBytes(raw)
	f.lastValid = cloneBytes(raw)
	f.reason = ""
	return true
}
