package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dbrmbota/excaly/internal/paths"
)

func TestDefaultLogDirMatchesCacheRoot(t *testing.T) {
	t.Setenv("EXCALY_CACHE_DIR", "/tmp/excaly-test-cache")
	root, err := paths.CacheRoot()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := defaultLogDir()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "logs"); dir != want {
		t.Errorf("defaultLogDir() override = %q, want %q", dir, want)
	}

	t.Setenv("EXCALY_CACHE_DIR", "")
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Skipf("UserCacheDir unavailable: %v", err)
	}
	root, err = paths.CacheRoot()
	if err != nil {
		t.Fatal(err)
	}
	dir, err = defaultLogDir()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(cache, "excaly", "logs"); dir != want || dir != filepath.Join(root, "logs") {
		t.Errorf("defaultLogDir() default = %q, want %q (root %q)", dir, want, root)
	}
}
