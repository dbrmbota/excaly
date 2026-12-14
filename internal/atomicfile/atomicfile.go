// Package atomicfile replaces files by renaming a sibling temp file.
package atomicfile

import (
	"context"
	"os"
	"path/filepath"
)

// TempFilePrefix lets watchers ignore in-flight temp files.
const TempFilePrefix = ".excaly-tmp-"

func Write(ctx context.Context, target string, data []byte, mode os.FileMode) (err error) {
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
	if err = ctx.Err(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), target)
}
