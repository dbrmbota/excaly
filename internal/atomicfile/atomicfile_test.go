package atomicfile_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dbrmbota/excaly/internal/atomicfile"
)

func TestWriteCreatesFileWithMode(t *testing.T) {
	target := filepath.Join(t.TempDir(), "out.png")
	if err := atomicfile.Write(context.Background(), target, []byte("data"), 0o600); err != nil {
		t.Fatalf("Write: %v", err)
	}
	requireContent(t, target, "data")
	requireMode(t, target, 0o600)
	requireNoTempFiles(t, filepath.Dir(target))
}

func TestWriteReplacesExistingFileAndAppliesMode(t *testing.T) {
	target := filepath.Join(t.TempDir(), "out.png")
	if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := atomicfile.Write(context.Background(), target, []byte("new"), 0o640); err != nil {
		t.Fatalf("Write: %v", err)
	}
	requireContent(t, target, "new")
	requireMode(t, target, 0o640)
	requireNoTempFiles(t, filepath.Dir(target))
}

func TestWriteCanceledContextKeepsTargetAndCleansUp(t *testing.T) {
	target := filepath.Join(t.TempDir(), "out.png")
	if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := atomicfile.Write(ctx, target, []byte("new"), 0o600)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	requireContent(t, target, "old")
	requireNoTempFiles(t, filepath.Dir(target))
}

func TestWriteCanceledContextDoesNotCreateTarget(t *testing.T) {
	target := filepath.Join(t.TempDir(), "out.png")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := atomicfile.Write(ctx, target, []byte("new"), 0o600); err == nil {
		t.Fatal("Write succeeded with canceled context")
	}
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Lstat error = %v, want not exist", err)
	}
	requireNoTempFiles(t, filepath.Dir(target))
}

func TestWriteRenameFailureCleansUp(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "out.png")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}

	if err := atomicfile.Write(context.Background(), target, []byte("new"), 0o600); err == nil {
		t.Fatal("Write onto a directory succeeded")
	}
	requireNoTempFiles(t, dir)
}

func TestWriteMissingParentFails(t *testing.T) {
	target := filepath.Join(t.TempDir(), "missing", "out.png")
	if err := atomicfile.Write(context.Background(), target, []byte("x"), 0o600); err == nil {
		t.Fatal("Write with missing parent succeeded")
	}
}

func requireContent(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path) //nolint:gosec // G304: test-controlled path
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(got) != want {
		t.Fatalf("content = %q, want %q", got, want)
	}
}

func requireMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("mode = %o, want %o", got, want)
	}
}

func requireNoTempFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), atomicfile.TempFilePrefix) {
			t.Fatalf("leftover temp file %q", entry.Name())
		}
	}
}
