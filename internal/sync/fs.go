package sync

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const defaultSceneMode os.FileMode = 0o644

const maxSymlinkHops = 40

var errSymlinkLoop = errors.New("too many symbolic links")

func defaultSceneJSON() ([]byte, error) {
	return formatJSON([]byte(`{"type":"excalidraw","version":2,"source":"excaly","elements":[],"appState":{"viewBackgroundColor":"#ffffff"},"files":{}}`))
}

func resolveTarget(path string) (string, error) {
	if path == "" {
		return "", errors.New("scene path is empty")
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
			return "", errSymlinkLoop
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

func atomicWrite(target string, data []byte, mode os.FileMode) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(target), TempFilePrefix+"*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Chmod(mode); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), target)
}
