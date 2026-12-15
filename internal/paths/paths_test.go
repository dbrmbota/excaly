package paths_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/dbrmbota/excaly/internal/paths"
)

func mustEval(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("EvalSymlinks(%q): %v", path, err)
	}
	return resolved
}

func mustSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("Symlink(%q, %q): %v", target, link, err)
	}
}

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("{}"), 0o644); err != nil { //nolint:gosec // G306: test fixture
		t.Fatalf("WriteFile(%q): %v", path, err)
	}
}

func TestResolveRelativeAndDotDot(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	got, err := paths.Resolve(filepath.Join("sub", "..", "scene.excalidraw"))
	if err != nil {
		t.Fatalf("Resolve(): %v", err)
	}
	want := filepath.Join(mustEval(t, dir), "scene.excalidraw")
	if got != want {
		t.Errorf("Resolve() = %q, want %q", got, want)
	}
}

func TestResolveParentSymlink(t *testing.T) {
	dir := t.TempDir()
	realDir := filepath.Join(dir, "real")
	if err := os.Mkdir(realDir, 0o750); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(dir, "linkdir")
	mustSymlink(t, realDir, linkDir)

	got, err := paths.Resolve(filepath.Join(linkDir, "scene.excalidraw"))
	if err != nil {
		t.Fatalf("Resolve(): %v", err)
	}
	want := filepath.Join(mustEval(t, realDir), "scene.excalidraw")
	if got != want {
		t.Errorf("Resolve() = %q, want %q", got, want)
	}
}

func TestResolveLeafSymlinks(t *testing.T) {
	cases := []struct {
		name string
		link func(t *testing.T, dir, real string) string
	}{
		{
			name: "relative",
			link: func(t *testing.T, dir, real string) string {
				link := filepath.Join(dir, "link.excalidraw")
				mustSymlink(t, filepath.Base(real), link)
				return link
			},
		},
		{
			name: "absolute",
			link: func(t *testing.T, dir, real string) string {
				link := filepath.Join(dir, "link.excalidraw")
				mustSymlink(t, real, link)
				return link
			},
		},
		{
			name: "chained",
			link: func(t *testing.T, dir, real string) string {
				mid := filepath.Join(dir, "mid.excalidraw")
				mustSymlink(t, real, mid)
				link := filepath.Join(dir, "link.excalidraw")
				mustSymlink(t, filepath.Base(mid), link)
				return link
			},
		},
		{
			name: "dangling",
			link: func(t *testing.T, dir, _ string) string {
				link := filepath.Join(dir, "link.excalidraw")
				mustSymlink(t, "missing.excalidraw", link)
				return link
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			real := filepath.Join(dir, "real.excalidraw")
			writeFile(t, real)
			link := tc.link(t, dir, real)
			got, err := paths.Resolve(link)
			if err != nil {
				t.Fatalf("Resolve(): %v", err)
			}
			want := filepath.Join(mustEval(t, dir), "real.excalidraw")
			if tc.name == "dangling" {
				want = filepath.Join(mustEval(t, dir), "missing.excalidraw")
			}
			if got != want {
				t.Errorf("Resolve() = %q, want %q", got, want)
			}
		})
	}
}

func TestResolveSymlinkLoop(t *testing.T) {
	dir := t.TempDir()
	mustSymlink(t, "b.excalidraw", filepath.Join(dir, "a.excalidraw"))
	mustSymlink(t, "a.excalidraw", filepath.Join(dir, "b.excalidraw"))
	_, err := paths.Resolve(filepath.Join(dir, "a.excalidraw"))
	if !errors.Is(err, paths.ErrSymlinkLoop) {
		t.Fatalf("Resolve() error = %v, want ErrSymlinkLoop", err)
	}
}

func TestResolveTooManyHops(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real.excalidraw")
	writeFile(t, real)
	prev := real
	for i := 0; i < 50; i++ {
		link := filepath.Join(dir, fmt.Sprintf("link%02d.excalidraw", i))
		mustSymlink(t, prev, link)
		prev = link
	}
	_, err := paths.Resolve(prev)
	if !errors.Is(err, paths.ErrSymlinkLoop) {
		t.Fatalf("Resolve() error = %v, want ErrSymlinkLoop", err)
	}
}

func TestResolveMissingParentAndEmpty(t *testing.T) {
	if _, err := paths.Resolve(""); err == nil {
		t.Fatal("Resolve(\"\") error = nil, want error")
	}
	missing := filepath.Join(t.TempDir(), "nope", "scene.excalidraw")
	if _, err := paths.Resolve(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Resolve(missing parent) error = %v, want ErrNotExist", err)
	}
}

func TestResolveParentNotDir(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file.txt")
	writeFile(t, file)
	if _, err := paths.Resolve(filepath.Join(file, "scene.excalidraw")); err == nil {
		t.Fatal("Resolve() error = nil, want error")
	}
}

func TestHash(t *testing.T) {
	if got := paths.Hash(""); got != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Errorf("Hash(\"\") = %q, want SHA-256 of empty string", got)
	}
	input := "/tmp/scene.excalidraw"
	sum := sha256.Sum256([]byte(input))
	want := hex.EncodeToString(sum[:])
	if got := paths.Hash(input); got != want || len(got) != 64 {
		t.Errorf("Hash(%q) = %q (len %d), want %q", input, got, len(got), want)
	}
}

func TestCacheRoot(t *testing.T) {
	t.Setenv("EXCALY_CACHE_DIR", "/tmp/excaly-test-cache")
	got, err := paths.CacheRoot()
	if err != nil {
		t.Fatalf("CacheRoot() override error: %v", err)
	}
	if want := "/tmp/excaly-test-cache"; got != want {
		t.Errorf("CacheRoot() override = %q, want %q", got, want)
	}

	t.Setenv("EXCALY_CACHE_DIR", "")
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Skipf("UserCacheDir unavailable: %v", err)
	}
	got, err = paths.CacheRoot()
	if err != nil {
		t.Fatalf("CacheRoot() default error: %v", err)
	}
	if want := filepath.Join(cache, "excaly"); got != want {
		t.Errorf("CacheRoot() default = %q, want %q", got, want)
	}
}
