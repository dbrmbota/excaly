package render

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadSceneEnforcesLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	scene := `{"elements":[]}`
	if err := os.WriteFile(path, []byte(scene), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := readScene(path, int64(len(scene))); err != nil {
		t.Fatalf("readScene at limit: %v", err)
	}
	_, err := readScene(path, int64(len(scene))-1)
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("readScene over limit error = %v", err)
	}
}
