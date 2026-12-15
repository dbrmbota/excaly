// Package paths provides stdlib-only canonical path resolution and hashing.
package paths

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

var ErrSymlinkLoop = errors.New("too many symbolic links")

const maxSymlinkHops = 40

// Resolve canonicalises path without requiring the leaf to exist: the parent
// directory must exist, and leaf symlinks are followed for up to 40 hops.
func Resolve(path string) (string, error) {
	if path == "" {
		return "", errors.New("path is empty")
	}
	cur, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	for hops := 0; ; hops++ {
		dir, err := filepath.EvalSymlinks(filepath.Dir(cur))
		if err != nil {
			return "", err
		}
		parent, err := os.Stat(dir)
		if err != nil {
			return "", err
		}
		if !parent.IsDir() {
			return "", fmt.Errorf("parent of %s is not a directory", cur)
		}
		cur = filepath.Join(dir, filepath.Base(cur))
		info, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			return cur, nil
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink == 0 {
			return cur, nil
		}
		if hops == maxSymlinkHops {
			return "", ErrSymlinkLoop
		}
		link, err := os.Readlink(cur)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(link) {
			link = filepath.Join(dir, link)
		}
		cur = link
	}
}

// Hash returns the 64-char lowercase hex SHA-256 of canonicalPath.
func Hash(canonicalPath string) string {
	sum := sha256.Sum256([]byte(canonicalPath))
	return hex.EncodeToString(sum[:])
}

// CacheRoot returns EXCALY_CACHE_DIR when nonempty, else <os.UserCacheDir()>/excaly.
func CacheRoot() (string, error) {
	if dir := os.Getenv("EXCALY_CACHE_DIR"); dir != "" {
		return dir, nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, "excaly"), nil
}
