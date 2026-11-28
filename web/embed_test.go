package web_test

import (
	"io/fs"
	"testing"

	"github.com/dbrmbota/excaly/web"
)

func TestFSContainsGitkeep(t *testing.T) {
	if _, err := fs.Stat(web.FS, "dist/.gitkeep"); err != nil {
		t.Errorf("fs.Stat(web.FS, \"dist/.gitkeep\") error: %v", err)
	}
}
