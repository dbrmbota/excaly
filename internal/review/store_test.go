package review_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gofrs/flock"

	"github.com/dbrmbota/excaly/internal/paths"
	"github.com/dbrmbota/excaly/internal/review"
)

func setupDiagram(t *testing.T) (cacheDir, diagram, canonical string) {
	t.Helper()
	root := t.TempDir()
	cacheDir = filepath.Join(root, "cache")
	t.Setenv("EXCALY_CACHE_DIR", cacheDir)
	diagram = filepath.Join(root, "scene.excalidraw")
	if err := os.WriteFile(diagram, []byte("{}"), 0o644); err != nil { //nolint:gosec // G306: test fixture
		t.Fatal(err)
	}
	var err error
	canonical, err = paths.Resolve(diagram)
	if err != nil {
		t.Fatal(err)
	}
	return cacheDir, diagram, canonical
}

func modeOf(t *testing.T, p string) os.FileMode {
	t.Helper()
	info, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func inodeOf(t *testing.T, p string) uint64 {
	t.Helper()
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("stat Sys = %T, want *syscall.Stat_t", info.Sys())
	}
	return st.Ino
}

func TestNewStoreDefaultPathParityBeforeAndAfterCreationAndNoWritesOnRead(t *testing.T) {
	root := t.TempDir()
	realCache := filepath.Join(root, "real-cache")
	if err := os.Mkdir(realCache, 0o700); err != nil {
		t.Fatal(err)
	}
	linkCache := filepath.Join(root, "link-cache")
	if err := os.Symlink(realCache, linkCache); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EXCALY_CACHE_DIR", filepath.Join(linkCache, "sub"))

	diagram := filepath.Join(root, "scene.excalidraw")
	if err := os.WriteFile(diagram, []byte("{}"), 0o644); err != nil { //nolint:gosec // G306: test fixture
		t.Fatal(err)
	}
	canonical, err := paths.Resolve(diagram)
	if err != nil {
		t.Fatal(err)
	}

	before, err := review.NewStore(diagram, "")
	if err != nil {
		t.Fatalf("NewStore(before): %v", err)
	}
	realSub, err := filepath.EvalSymlinks(realCache)
	if err != nil {
		t.Fatal(err)
	}
	wantPath := filepath.Join(realSub, "sub", "notes", paths.Hash(canonical)+".json")
	if before.Path() != wantPath {
		t.Fatalf("Path() before = %q, want %q", before.Path(), wantPath)
	}
	if !filepath.IsAbs(before.Path()) {
		t.Fatalf("Path() = %q is not absolute", before.Path())
	}

	doc, err := before.Read()
	if err != nil {
		t.Fatalf("Read(missing): %v", err)
	}
	if doc.Version != review.DocumentVersion || doc.FilePath != canonical || doc.Notes == nil || len(doc.Notes) != 0 {
		t.Fatalf("Read(missing) = %+v", doc)
	}
	if _, err := os.Lstat(filepath.Dir(before.Path())); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("notes dir created on Read: %v", err)
	}
	if _, err := os.Lstat(before.Path() + ".lock"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("lock created on Read: %v", err)
	}

	if _, err := before.Add(t.Context(), review.AddInput{ElementIDs: []string{"el-1"}, Body: "note"}); err != nil {
		t.Fatalf("Add(): %v", err)
	}
	after, err := review.NewStore(diagram, "")
	if err != nil {
		t.Fatalf("NewStore(after): %v", err)
	}
	if after.Path() != before.Path() {
		t.Fatalf("Path() after = %q, want %q", after.Path(), before.Path())
	}
	if got := modeOf(t, filepath.Dir(after.Path())); got != 0o700 {
		t.Errorf("notes dir mode = %o, want 700", got)
	}
	if got := modeOf(t, after.Path()); got != 0o600 {
		t.Errorf("notes json mode = %o, want 600", got)
	}
	if got := modeOf(t, after.Path()+".lock"); got != 0o600 {
		t.Errorf("lock mode = %o, want 600", got)
	}
}

func TestOverridePathModesAndRejections(t *testing.T) {
	_, diagram, canonical := setupDiagram(t)
	dir := filepath.Dir(diagram)

	if _, err := review.NewStore(diagram, filepath.Join(dir, "missing", "notes.json")); err == nil {
		t.Fatal("NewStore(missing parent) = nil, want error")
	}
	if _, err := review.NewStore(diagram, "   "); err == nil {
		t.Fatal("NewStore(blank override) = nil, want error")
	}
	if _, err := review.NewStore(diagram, dir+string(filepath.Separator)); err == nil {
		t.Fatal("NewStore(dir override) = nil, want error")
	}
	if _, err := review.NewStore(diagram, diagram); err == nil {
		t.Fatal("NewStore(diagram path) = nil, want error")
	}
	linkDir := filepath.Join(t.TempDir(), "dirlink")
	if err := os.Symlink(dir, linkDir); err != nil {
		t.Fatal(err)
	}
	if _, err := review.NewStore(diagram, filepath.Join(linkDir, filepath.Base(diagram))); err == nil {
		t.Fatal("NewStore(parent symlink alias) = nil, want error")
	}
	hardLink := filepath.Join(dir, "hardlink.json")
	if err := os.Link(canonical, hardLink); err != nil {
		t.Fatal(err)
	}
	if _, err := review.NewStore(diagram, hardLink); err == nil {
		t.Fatal("NewStore(hardlink alias) = nil, want error")
	}
	symSidecar := filepath.Join(dir, "sym.json")
	if err := os.Symlink(filepath.Join(dir, "real-target.json"), symSidecar); err != nil {
		t.Fatal(err)
	}
	if _, err := review.NewStore(diagram, symSidecar); err == nil {
		t.Fatal("NewStore(dangling symlink sidecar) = nil, want error")
	}
	symLock := filepath.Join(dir, "custom.json.lock")
	if err := os.Symlink(filepath.Join(dir, "other.lock"), symLock); err != nil {
		t.Fatal(err)
	}
	if _, err := review.NewStore(diagram, filepath.Join(dir, "custom.json")); err == nil {
		t.Fatal("NewStore(symlink lock) = nil, want error")
	}

	userDir := filepath.Join(t.TempDir(), "user-notes")
	if err := os.Mkdir(userDir, 0o755); err != nil { //nolint:gosec // G301: test verifies mode stays unchanged
		t.Fatal(err)
	}
	if err := os.Chmod(userDir, 0o755); err != nil { //nolint:gosec // G302: test verifies mode stays unchanged
		t.Fatal(err)
	}
	override := filepath.Join(userDir, "review.json")
	store, err := review.NewStore(diagram, override)
	if err != nil {
		t.Fatalf("NewStore(valid override): %v", err)
	}
	if _, err := store.Add(t.Context(), review.AddInput{ElementIDs: []string{"a"}, Body: "ok"}); err != nil {
		t.Fatalf("Add(override): %v", err)
	}
	if got := modeOf(t, userDir); got != 0o755 {
		t.Errorf("user-supplied parent mode = %o, want 755 (unchanged)", got)
	}
	if got := modeOf(t, store.Path()); got != 0o600 {
		t.Errorf("override json mode = %o, want 600", got)
	}
	if got := modeOf(t, store.Path()+".lock"); got != 0o600 {
		t.Errorf("override lock mode = %o, want 600", got)
	}
}

func TestAddDeleteClearLifecycleAndValidation(t *testing.T) {
	_, diagram, canonical := setupDiagram(t)
	store, err := review.NewStore(diagram, "")
	if err != nil {
		t.Fatal(err)
	}

	cleared, err := store.Clear(t.Context())
	if err != nil || cleared != 0 {
		t.Fatalf("Clear(absent) = %d, %v; want 0, nil", cleared, err)
	}
	if _, err := os.Lstat(store.Path()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Clear(absent) created json: %v", err)
	}
	if err := store.Delete(t.Context(), "missing"); !errors.Is(err, review.ErrNoteNotFound) {
		t.Fatalf("Delete(absent) = %v, want ErrNoteNotFound", err)
	}
	if _, err := os.Lstat(store.Path()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Delete(absent) created json: %v", err)
	}

	for _, bad := range []review.AddInput{
		{ElementIDs: []string{"a"}, Body: "   \n\t"},
		{ElementIDs: nil, Body: "text"},
		{ElementIDs: []string{}, Body: "text"},
		{ElementIDs: []string{"a", "  "}, Body: "text"},
	} {
		if _, err := store.Add(t.Context(), bad); !errors.Is(err, review.ErrInvalidNote) {
			t.Errorf("Add(%+v) = %v, want ErrInvalidNote", bad, err)
		}
	}

	n1, err := store.Add(t.Context(), review.AddInput{
		ElementIDs: []string{"el-2", "missing-el", "el-2", "el-1"},
		Body:       "  first\nline  ",
	})
	if err != nil {
		t.Fatalf("Add(n1): %v", err)
	}
	if n1.ID == "" || strings.ContainsAny(n1.ID, "/+= \t\r\n") {
		t.Errorf("n1.ID = %q, want opaque URL-safe ID", n1.ID)
	}
	if !reflect.DeepEqual(n1.ElementIDs, []string{"el-2", "missing-el", "el-1"}) {
		t.Errorf("n1.ElementIDs = %v", n1.ElementIDs)
	}
	if n1.Body != "  first\nline  " {
		t.Errorf("n1.Body = %q, want verbatim", n1.Body)
	}
	if !strings.HasSuffix(n1.CreatedAt, "Z") {
		t.Errorf("n1.CreatedAt = %q, want UTC Z", n1.CreatedAt)
	}
	if parsed, err := time.Parse(time.RFC3339, n1.CreatedAt); err != nil || parsed.IsZero() {
		t.Errorf("time.Parse(RFC3339, %q) = %v, %v", n1.CreatedAt, parsed, err)
	}

	lockInode := inodeOf(t, store.Path()+".lock")

	n2, err := store.Add(t.Context(), review.AddInput{
		ElementIDs: []string{"el-3"},
		Body:       "second",
	})
	if err != nil {
		t.Fatalf("Add(n2): %v", err)
	}
	if n2.ID == n1.ID {
		t.Fatalf("duplicate note ID generated: %q", n2.ID)
	}
	if got := inodeOf(t, store.Path()+".lock"); got != lockInode {
		t.Errorf("lock inode changed %d -> %d, want stable", lockInode, got)
	}

	doc, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	if doc.FilePath != canonical || len(doc.Notes) != 2 || doc.Notes[0].ID != n1.ID || doc.Notes[1].ID != n2.ID {
		t.Fatalf("doc after adds = %+v", doc)
	}

	if err := store.Delete(t.Context(), "does-not-exist"); !errors.Is(err, review.ErrNoteNotFound) {
		t.Fatalf("Delete(unknown) = %v, want ErrNoteNotFound", err)
	}
	if err := store.Delete(t.Context(), n1.ID); err != nil {
		t.Fatalf("Delete(n1): %v", err)
	}
	doc, err = store.Read()
	if err != nil || len(doc.Notes) != 1 || doc.Notes[0].ID != n2.ID {
		t.Fatalf("doc after delete = %+v, %v", doc, err)
	}

	cleared, err = store.Clear(t.Context())
	if err != nil || cleared != 1 {
		t.Fatalf("Clear() = %d, %v; want 1, nil", cleared, err)
	}
	raw, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "\"notes\": []") {
		t.Errorf("cleared json = %s, want empty array", raw)
	}
	cleared, err = store.Clear(t.Context())
	if err != nil || cleared != 0 {
		t.Fatalf("second Clear() = %d, %v; want 0, nil", cleared, err)
	}
	if got := inodeOf(t, store.Path()+".lock"); got != lockInode {
		t.Errorf("lock inode changed %d -> %d after delete/clear", lockInode, got)
	}
}

func TestBrokenDataAndMovedDiagramNeverOverwritten(t *testing.T) {
	_, diagram, canonical := setupDiagram(t)
	store, err := review.NewStore(diagram, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureDir(); err != nil {
		t.Fatal(err)
	}

	otherDiagram := filepath.Join(filepath.Dir(diagram), "moved.excalidraw")
	if err := os.WriteFile(otherDiagram, []byte("{}"), 0o644); err != nil { //nolint:gosec // G306: test fixture
		t.Fatal(err)
	}

	validNote := "{\"id\":\"n1\",\"elementIds\":[\"a\"],\"body\":\"hi\",\"createdAt\":\"2026-04-17T12:00:00Z\"}"
	canonJSON := mustJSON(t, canonical)
	brokenCases := []struct {
		name string
		body string
	}{
		{"malformed json", "{"},
		{"empty file", ""},
		{"wrong version", "{\"version\":2,\"filePath\":" + canonJSON + ",\"notes\":[]}"},
		{"mismatched filePath", "{\"version\":1,\"filePath\":\"/other/scene.excalidraw\",\"notes\":[]}"},
		{"null notes", "{\"version\":1,\"filePath\":" + canonJSON + ",\"notes\":null}"},
		{"duplicate note ids", "{\"version\":1,\"filePath\":" + canonJSON + ",\"notes\":[" + validNote + "," + validNote + "]}"},
		{"blank note body", "{\"version\":1,\"filePath\":" + canonJSON + ",\"notes\":[{\"id\":\"n1\",\"elementIds\":[\"a\"],\"body\":\" \",\"createdAt\":\"2026-04-17T12:00:00Z\"}]}"},
		{"empty elementIds", "{\"version\":1,\"filePath\":" + canonJSON + ",\"notes\":[{\"id\":\"n1\",\"elementIds\":[],\"body\":\"x\",\"createdAt\":\"2026-04-17T12:00:00Z\"}]}"},
		{"bad timestamp", "{\"version\":1,\"filePath\":" + canonJSON + ",\"notes\":[{\"id\":\"n1\",\"elementIds\":[\"a\"],\"body\":\"x\",\"createdAt\":\"not-a-time\"}]}"},
	}

	for _, tc := range brokenCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(store.Path(), []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := store.Read(); !errors.Is(err, review.ErrUnavailable) {
				t.Errorf("Read() error = %v, want ErrUnavailable", err)
			}
			if _, err := store.Add(t.Context(), review.AddInput{ElementIDs: []string{"a"}, Body: "new"}); !errors.Is(err, review.ErrUnavailable) {
				t.Errorf("Add() error = %v, want ErrUnavailable", err)
			}
			if err := store.Delete(t.Context(), "n1"); !errors.Is(err, review.ErrUnavailable) {
				t.Errorf("Delete() error = %v, want ErrUnavailable", err)
			}
			if _, err := store.Clear(t.Context()); !errors.Is(err, review.ErrUnavailable) {
				t.Errorf("Clear() error = %v, want ErrUnavailable", err)
			}
			got, err := os.ReadFile(store.Path())
			if err != nil || string(got) != tc.body {
				t.Errorf("broken file mutated to %q (%v), want preserved %q", got, err, tc.body)
			}
		})
	}

	if os.Geteuid() != 0 {
		if err := os.WriteFile(store.Path(), []byte("{\"version\":1,\"filePath\":"+canonJSON+",\"notes\":[]}"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(store.Path(), 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(store.Path(), 0o600) })
		if _, err := store.Read(); !errors.Is(err, review.ErrUnavailable) {
			t.Errorf("Read(chmod 000) = %v, want ErrUnavailable", err)
		}
		_ = os.Chmod(store.Path(), 0o600)
	}

	if err := os.Remove(store.Path()); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if _, err := store.Add(t.Context(), review.AddInput{ElementIDs: []string{"a"}, Body: "orig"}); err != nil {
		t.Fatal(err)
	}
	movedDefault, err := review.NewStore(otherDiagram, "")
	if err != nil {
		t.Fatal(err)
	}
	if doc, err := movedDefault.Read(); err != nil || len(doc.Notes) != 0 {
		t.Fatalf("moved default Read = %+v, %v; want empty", doc, err)
	}
	movedOverride, err := review.NewStore(otherDiagram, store.Path())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := movedOverride.Read(); !errors.Is(err, review.ErrUnavailable) {
		t.Fatalf("moved override Read = %v, want ErrUnavailable", err)
	}
}

func TestTwoHandleContentionAndCancellation(t *testing.T) {
	_, diagram, _ := setupDiagram(t)
	s1, err := review.NewStore(diagram, "")
	if err != nil {
		t.Fatal(err)
	}
	s2, err := review.NewStore(diagram, "")
	if err != nil {
		t.Fatal(err)
	}

	if err := s1.EnsureDir(); err != nil {
		t.Fatal(err)
	}
	if _, err := s1.Add(t.Context(), review.AddInput{ElementIDs: []string{"seed"}, Body: "seed"}); err != nil {
		t.Fatal(err)
	}

	holder := flock.New(s1.Path() + ".lock")
	locked, err := holder.TryLock()
	if err != nil || !locked {
		t.Fatalf("holder TryLock = %v, %v", locked, err)
	}
	cancelCtx, cancel := context.WithCancel(t.Context())
	errCh := make(chan error, 1)
	go func() {
		_, addErr := s2.Add(cancelCtx, review.AddInput{ElementIDs: []string{"b"}, Body: "blocked"})
		errCh <- addErr
	}()
	time.Sleep(40 * time.Millisecond)
	cancel()
	select {
	case gotErr := <-errCh:
		if !errors.Is(gotErr, context.Canceled) {
			t.Fatalf("cancelled Add error = %v, want context.Canceled", gotErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled Add did not unblock")
	}
	if err := holder.Unlock(); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.Add(t.Context(), review.AddInput{ElementIDs: []string{"b"}, Body: "after-unlock"}); err != nil {
		t.Fatalf("Add after unlock: %v", err)
	}

	for range 5 {
		holder2 := flock.New(s1.Path() + ".lock")
		if ok, err := holder2.TryLock(); err != nil || !ok {
			t.Fatalf("holder2 TryLock = %v, %v", ok, err)
		}
		clearDone := make(chan error, 1)
		go func() {
			_, clearErr := s1.Clear(t.Context())
			clearDone <- clearErr
		}()
		select {
		case err := <-clearDone:
			t.Fatalf("Clear finished while lock held: %v", err)
		case <-time.After(25 * time.Millisecond):
		}
		if err := holder2.Unlock(); err != nil {
			t.Fatal(err)
		}
		if err := <-clearDone; err != nil {
			t.Fatalf("Clear error: %v", err)
		}
		if _, err := s2.Add(t.Context(), review.AddInput{ElementIDs: []string{"b"}, Body: "B"}); err != nil {
			t.Fatalf("Add B error: %v", err)
		}
		doc, err := s1.Read()
		if err != nil || len(doc.Notes) != 1 || doc.Notes[0].Body != "B" {
			t.Fatalf("clear -> add B doc = %+v, %v; want [B]", doc, err)
		}

		holder3 := flock.New(s2.Path() + ".lock")
		if ok, err := holder3.TryLock(); err != nil || !ok {
			t.Fatalf("holder3 TryLock = %v, %v", ok, err)
		}
		addDone := make(chan error, 1)
		go func() {
			_, addErr := s2.Add(t.Context(), review.AddInput{ElementIDs: []string{"b2"}, Body: "B2"})
			addDone <- addErr
		}()
		select {
		case err := <-addDone:
			t.Fatalf("Add finished while lock held: %v", err)
		case <-time.After(25 * time.Millisecond):
		}
		if err := holder3.Unlock(); err != nil {
			t.Fatal(err)
		}
		if err := <-addDone; err != nil {
			t.Fatalf("Add B2 error: %v", err)
		}
		if _, err := s1.Clear(t.Context()); err != nil {
			t.Fatalf("Clear error: %v", err)
		}
		doc, err = s2.Read()
		if err != nil || len(doc.Notes) != 0 {
			t.Fatalf("add -> clear doc = %+v, %v; want []", doc, err)
		}
	}

	const perHandle = 10
	var wg sync.WaitGroup
	wg.Add(2)
	addBatch := func(st *review.Store, tag string) {
		defer wg.Done()
		for range perHandle {
			if _, err := st.Add(t.Context(), review.AddInput{ElementIDs: []string{tag}, Body: tag}); err != nil {
				t.Errorf("concurrent Add(%s): %v", tag, err)
			}
		}
	}
	go addBatch(s1, "h1")
	go addBatch(s2, "h2")
	wg.Wait()
	doc, err := s1.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Notes) != 2*perHandle {
		t.Fatalf("concurrent notes len = %d, want %d", len(doc.Notes), 2*perHandle)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
