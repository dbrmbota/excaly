package review

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofrs/flock"

	"github.com/dbrmbota/excaly/internal/atomicfile"
	"github.com/dbrmbota/excaly/internal/paths"
)

const (
	defaultLockTimeout = 10 * time.Second
	lockRetryDelay     = 10 * time.Millisecond
	notesDirMode       = 0o700
	notesFileMode      = 0o600
	noteIDByteLen      = 16
)

type Store struct {
	diagramPath string
	path        string
	lockPath    string
	managed     bool
	lockTimeout time.Duration
}

// NewStore resolves diagramPath and pins an absolute sidecar path; empty override
// selects <paths.CacheRoot()>/notes/<sha256>.json.
func NewStore(diagramPath, override string) (*Store, error) {
	canonical, err := paths.Resolve(diagramPath)
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(canonical); err == nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("review: diagram %s is not a regular file", canonical)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	var notesPath string
	managed := override == ""
	if managed {
		root, err := paths.CacheRoot()
		if err != nil {
			return nil, err
		}
		rawPath := filepath.Join(root, "notes", paths.Hash(canonical)+".json")
		notesPath, err = resolveManagedNotesPath(rawPath)
		if err != nil {
			return nil, err
		}
	} else {
		notesPath, err = resolveOverrideNotesPath(override)
		if err != nil {
			return nil, err
		}
	}

	lockPath := notesPath + ".lock"
	if err := checkStorePaths(canonical, notesPath, lockPath); err != nil {
		return nil, err
	}

	return &Store{
		diagramPath: canonical,
		path:        notesPath,
		lockPath:    lockPath,
		managed:     managed,
		lockTimeout: defaultLockTimeout,
	}, nil
}

func (s *Store) Path() string {
	return s.path
}

func (s *Store) DiagramPath() string {
	return s.diagramPath
}

// EnsureDir prepares only the managed cache directory; user-supplied override
// parents are never created or chmodded.
func (s *Store) EnsureDir() error {
	if !s.managed {
		return checkExistingDir(filepath.Dir(s.path))
	}
	return ensureManagedDir(filepath.Dir(s.path))
}

func (s *Store) Read() (Document, error) {
	if s.managed {
		if err := checkManagedDirForRead(filepath.Dir(s.path)); err != nil {
			return Document{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
	}
	if err := checkStorePaths(s.diagramPath, s.path, s.lockPath); err != nil {
		return Document{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	doc, exists, err := s.readExisting()
	if err != nil {
		return Document{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if !exists {
		return emptyDocument(s.diagramPath), nil
	}
	return doc, nil
}

func (s *Store) Add(ctx context.Context, input AddInput) (Note, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	elementIDs, err := normalizeAddInput(input)
	if err != nil {
		return Note{}, err
	}
	if err := ctx.Err(); err != nil {
		return Note{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}

	var created Note
	err = s.withLock(ctx, func() error {
		doc, exists, err := s.readExisting()
		if err != nil {
			return fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		if !exists {
			doc = emptyDocument(s.diagramPath)
		}
		id, err := generateUniqueNoteID(doc.Notes)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		created = Note{
			ID:         id,
			ElementIDs: elementIDs,
			Body:       input.Body,
			CreatedAt:  time.Now().UTC().Format(time.RFC3339),
		}
		doc.Notes = append(doc.Notes, created)
		return s.writeDoc(ctx, doc)
	})
	if err != nil {
		return Note{}, err
	}
	return created, nil
}

func (s *Store) Delete(ctx context.Context, id string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return s.withLock(ctx, func() error {
		doc, exists, err := s.readExisting()
		if err != nil {
			return fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		if !exists || strings.TrimSpace(id) == "" {
			return ErrNoteNotFound
		}
		idx := -1
		for i, n := range doc.Notes {
			if n.ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			return ErrNoteNotFound
		}
		updated := make([]Note, 0, len(doc.Notes)-1)
		updated = append(updated, doc.Notes[:idx]...)
		updated = append(updated, doc.Notes[idx+1:]...)
		doc.Notes = updated
		return s.writeDoc(ctx, doc)
	})
}

func (s *Store) Clear(ctx context.Context) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return 0, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	var cleared int
	err := s.withLock(ctx, func() error {
		doc, exists, err := s.readExisting()
		if err != nil {
			return fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		if !exists || len(doc.Notes) == 0 {
			return nil
		}
		cleared = len(doc.Notes)
		doc.Notes = []Note{}
		return s.writeDoc(ctx, doc)
	})
	if err != nil {
		return 0, err
	}
	return cleared, nil
}

func (s *Store) withLock(ctx context.Context, fn func() error) error {
	if err := s.EnsureDir(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if err := checkStorePaths(s.diagramPath, s.path, s.lockPath); err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if err := ensureLockFile(s.lockPath); err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if err := checkStorePaths(s.diagramPath, s.path, s.lockPath); err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	lock, err := acquireLock(ctx, s.lockPath, s.lockTimeout)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer func() { _ = lock.Close() }()
	// Re-check after locking so a concurrent symlink/hardlink swap cannot redirect atomic writes.
	if err := checkStorePaths(s.diagramPath, s.path, s.lockPath); err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return fn()
}

func (s *Store) readExisting() (Document, bool, error) {
	info, err := os.Lstat(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return Document{}, false, nil
	}
	if err != nil {
		return Document{}, false, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return Document{}, false, fmt.Errorf("sidecar %s is not a regular file", s.path)
	}
	data, err := os.ReadFile(s.path) //nolint:gosec // G304: path is pinned and leaf-verified
	if err != nil {
		return Document{}, false, err
	}
	doc, err := parseAndValidateDocument(data, s.diagramPath)
	if err != nil {
		return Document{}, false, err
	}
	return doc, true, nil
}

func (s *Store) writeDoc(ctx context.Context, doc Document) error {
	if doc.Notes == nil {
		doc.Notes = []Note{}
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	data = append(data, '\n')
	if err := atomicfile.Write(ctx, s.path, data, notesFileMode); err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return nil
}

func emptyDocument(canonicalDiagram string) Document {
	return Document{
		Version:  DocumentVersion,
		FilePath: canonicalDiagram,
		Notes:    []Note{},
	}
}

func normalizeAddInput(input AddInput) ([]string, error) {
	if strings.TrimSpace(input.Body) == "" {
		return nil, fmt.Errorf("%w: body must not be blank", ErrInvalidNote)
	}
	if len(input.ElementIDs) == 0 {
		return nil, fmt.Errorf("%w: at least one elementId is required", ErrInvalidNote)
	}
	seen := make(map[string]struct{}, len(input.ElementIDs))
	deduped := make([]string, 0, len(input.ElementIDs))
	for _, id := range input.ElementIDs {
		if strings.TrimSpace(id) == "" {
			return nil, fmt.Errorf("%w: elementId must not be blank", ErrInvalidNote)
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		deduped = append(deduped, id)
	}
	return deduped, nil
}

func parseAndValidateDocument(data []byte, canonicalDiagram string) (Document, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return Document{}, errors.New("empty notes document")
	}
	var doc Document
	if err := json.Unmarshal(data, &doc); err != nil {
		return Document{}, err
	}
	if doc.Version != DocumentVersion {
		return Document{}, fmt.Errorf("unsupported notes version %d", doc.Version)
	}
	if doc.FilePath != canonicalDiagram {
		return Document{}, fmt.Errorf("notes filePath %q does not match %q", doc.FilePath, canonicalDiagram)
	}
	if doc.Notes == nil {
		return Document{}, errors.New("notes field must be an array")
	}
	seenIDs := make(map[string]struct{}, len(doc.Notes))
	for i, n := range doc.Notes {
		if err := validateNote(n); err != nil {
			return Document{}, fmt.Errorf("note[%d]: %w", i, err)
		}
		if _, dup := seenIDs[n.ID]; dup {
			return Document{}, fmt.Errorf("duplicate note id %q", n.ID)
		}
		seenIDs[n.ID] = struct{}{}
	}
	return doc, nil
}

func validateNote(n Note) error {
	if n.ID == "" || strings.TrimSpace(n.ID) != n.ID || strings.ContainsAny(n.ID, "/\\ \t\r\n") {
		return errors.New("invalid note id")
	}
	if len(n.ElementIDs) == 0 {
		return errors.New("note elementIds must be non-empty")
	}
	for _, elID := range n.ElementIDs {
		if strings.TrimSpace(elID) == "" {
			return errors.New("note elementIds must not contain blank values")
		}
	}
	if strings.TrimSpace(n.Body) == "" {
		return errors.New("note body must not be blank")
	}
	if n.CreatedAt == "" {
		return errors.New("note createdAt is empty")
	}
	parsed, err := time.Parse(time.RFC3339, n.CreatedAt)
	if err != nil || parsed.IsZero() {
		return errors.New("note createdAt must be valid RFC3339")
	}
	return nil
}

func generateUniqueNoteID(existing []Note) (string, error) {
	used := make(map[string]struct{}, len(existing))
	for _, n := range existing {
		used[n.ID] = struct{}{}
	}
	raw := make([]byte, noteIDByteLen)
	for range 8 {
		if _, err := rand.Read(raw); err != nil {
			return "", err
		}
		id := base64.RawURLEncoding.EncodeToString(raw)
		if _, exists := used[id]; !exists {
			return id, nil
		}
	}
	return "", errors.New("failed to generate unique note id")
}

func resolveManagedNotesPath(rawPath string) (string, error) {
	abs, err := filepath.Abs(rawPath)
	if err != nil {
		return "", err
	}
	notesDir := filepath.Dir(abs)
	if info, err := os.Lstat(notesDir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return "", fmt.Errorf("review: notes dir %s is not a directory", notesDir)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	resolvedDir, err := resolveDirWithMissingAncestors(notesDir)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolvedDir, filepath.Base(abs)), nil
}

func resolveOverrideNotesPath(override string) (string, error) {
	if strings.TrimSpace(override) == "" {
		return "", errors.New("review: notes file path must not be blank")
	}
	if os.IsPathSeparator(override[len(override)-1]) {
		return "", fmt.Errorf("review: notes file %q must not be a directory", override)
	}
	abs, err := filepath.Abs(override)
	if err != nil {
		return "", err
	}
	parentDir := filepath.Dir(abs)
	realParent, err := filepath.EvalSymlinks(parentDir)
	if err != nil {
		return "", err
	}
	if err := checkExistingDir(realParent); err != nil {
		return "", err
	}
	return filepath.Join(realParent, filepath.Base(abs)), nil
}

func resolveDirWithMissingAncestors(dir string) (string, error) {
	cur := dir
	var tail []string
	for {
		_, err := os.Lstat(cur)
		if err == nil {
			realBase, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return "", err
			}
			if err := checkExistingDir(realBase); err != nil {
				return "", err
			}
			for i := len(tail) - 1; i >= 0; i-- {
				realBase = filepath.Join(realBase, tail[i])
			}
			return realBase, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", err
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

func checkExistingDir(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("review: %s is not a directory", dir)
	}
	return nil
}

func checkManagedDirForRead(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("notes dir %s is not a directory", dir)
	}
	return nil
}

func ensureManagedDir(dir string) error {
	info, err := os.Lstat(dir)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("notes dir %s is not a directory", dir)
		}
		return tightenDir(dir)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(dir, notesDirMode); err != nil {
		return err
	}
	return tightenDir(dir)
}

func tightenDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("notes dir %s is not a directory", dir)
	}
	if info.Mode().Perm() != notesDirMode {
		return os.Chmod(dir, notesDirMode) //nolint:gosec // G302: managed notes dir is owner-only by design
	}
	return nil
}

func checkStorePaths(canonicalDiagram, notesPath, lockPath string) error {
	if notesPath == canonicalDiagram || lockPath == canonicalDiagram {
		return fmt.Errorf("review: notes path %s aliases diagram %s", notesPath, canonicalDiagram)
	}
	diagramInfo, diagramErr := os.Stat(canonicalDiagram)
	if diagramErr != nil && !errors.Is(diagramErr, os.ErrNotExist) {
		return diagramErr
	}
	for _, p := range []string{notesPath, lockPath} {
		info, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("review: %s is not a regular file", p)
		}
		if diagramErr == nil && os.SameFile(diagramInfo, info) {
			return fmt.Errorf("review: %s aliases diagram %s", p, canonicalDiagram)
		}
	}
	return nil
}

func ensureLockFile(path string) error {
	for range 2 {
		info, err := os.Lstat(path)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
				return fmt.Errorf("lock file %s is not a regular file", path)
			}
			if info.Mode().Perm() != notesFileMode {
				return os.Chmod(path, notesFileMode)
			}
			return nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, notesFileMode) //nolint:gosec // G304: lock path is pinned in NewStore
		if err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		info, err = os.Lstat(path)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("lock file %s is not a regular file", path)
		}
		if info.Mode().Perm() != notesFileMode {
			return os.Chmod(path, notesFileMode)
		}
		return nil
	}
	return fmt.Errorf("failed to initialize lock file %s", path)
}

func acquireLock(ctx context.Context, path string, timeout time.Duration) (*flock.Flock, error) {
	lockCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	f := flock.New(path)
	locked, err := f.TryLockContext(lockCtx, lockRetryDelay)
	if err != nil {
		return nil, err
	}
	if !locked {
		return nil, fmt.Errorf("timed out acquiring lock for %s: %w", path, context.DeadlineExceeded)
	}
	return f, nil
}
