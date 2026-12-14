package sync_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	stdsync "sync"
	"testing"
	"time"

	"github.com/dbrmbota/excaly/internal/atomicfile"
	filesync "github.com/dbrmbota/excaly/internal/sync"
)

const (
	defaultSceneFormatted = `{
  "type": "excalidraw",
  "version": 2,
  "source": "excaly",
  "elements": [],
  "appState": {
    "viewBackgroundColor": "#ffffff"
  },
  "files": {}
}
`

	sceneCompactA   = `{"type":"excalidraw","version":2,"source":"test","elements":[{"id":"a"}],"appState":{},"files":{}}`
	sceneFormattedA = `{
  "type": "excalidraw",
  "version": 2,
  "source": "test",
  "elements": [
    {
      "id": "a"
    }
  ],
  "appState": {},
  "files": {}
}
`

	sceneCompactB   = `{"type":"excalidraw","version":2,"source":"test","elements":[{"id":"b"}],"appState":{},"files":{}}`
	sceneFormattedB = `{
  "type": "excalidraw",
  "version": 2,
  "source": "test",
  "elements": [
    {
      "id": "b"
    }
  ],
  "appState": {},
  "files": {}
}
`
)

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile(%q): %v", path, err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("Chmod(%q): %v", path, err)
	}
}

func mustOpen(t *testing.T, path string) *filesync.File {
	t.Helper()
	f, err := filesync.Open(path)
	if err != nil {
		t.Fatalf("Open(%q) error: %v", path, err)
	}
	return f
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path) //nolint:gosec // G304: test reads its own temp file
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", path, err)
	}
	return string(data)
}

func mustMode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("Lstat(%q): %v", path, err)
	}
	return info.Mode().Perm()
}

func mustSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("Symlink(%q, %q): %v", target, link, err)
	}
}

func mustEvalSymlinks(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("EvalSymlinks(%q): %v", path, err)
	}
	return resolved
}

func tempFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%q): %v", dir, err)
	}
	var names []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), atomicfile.TempFilePrefix) {
			names = append(names, entry.Name())
		}
	}
	return names
}

func requireConflict(t *testing.T, err error) *filesync.ConflictError {
	t.Helper()
	if !errors.Is(err, filesync.ErrConflict) {
		t.Fatalf("error = %v, want ErrConflict", err)
	}
	var conflict *filesync.ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("error = %v, want *ConflictError", err)
	}
	return conflict
}

func skipIfRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("permission checks are meaningless as root")
	}
}

func TestOpenAutoCreatesMissingFileWithDefaultTemplate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")

	f := mustOpen(t, path)

	state := f.Snapshot()
	if state.Status != filesync.StatusOK || state.Revision != 1 {
		t.Fatalf("Snapshot() status %q rev %d, want ok rev 1", state.Status, state.Revision)
	}
	if got := string(state.Content); got != defaultSceneFormatted {
		t.Errorf("Content = %q, want %q", got, defaultSceneFormatted)
	}
	if got := string(state.LastValid); got != defaultSceneFormatted {
		t.Errorf("LastValid = %q, want %q", got, defaultSceneFormatted)
	}
	if got := mustRead(t, path); got != defaultSceneFormatted {
		t.Errorf("disk = %q, want %q", got, defaultSceneFormatted)
	}
	if got := mustMode(t, path); got != 0o644 {
		t.Errorf("mode = %o, want 644", got)
	}
	if f.Mode() != 0o644 {
		t.Errorf("Mode() = %o, want 644", f.Mode())
	}
}

func TestOpenMissingParentFailsWithoutCreatingDirectory(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope")

	_, err := filesync.Open(filepath.Join(missing, "scene.excalidraw"))
	if err == nil {
		t.Fatal("Open() error = nil, want error")
	}
	if _, statErr := os.Stat(missing); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("parent directory state = %v, want not exist", statErr)
	}
}

func TestOpenEmptyPathFails(t *testing.T) {
	if _, err := filesync.Open(""); err == nil {
		t.Fatal("Open(\"\") error = nil, want error")
	}
}

func TestOpenDirectoryTargetFails(t *testing.T) {
	if _, err := filesync.Open(t.TempDir()); err == nil {
		t.Fatal("Open(directory) error = nil, want error")
	}
}

func TestOpenRegularFileParentSegmentFails(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "file.txt"), sceneCompactA, 0o644)

	if _, err := filesync.Open(filepath.Join(dir, "file.txt", "scene.excalidraw")); err == nil {
		t.Fatal("Open(under regular file) error = nil, want error")
	}
}

func TestOpenExistingValidFilePreservesMode(t *testing.T) {
	for _, mode := range []os.FileMode{0o640, 0o600} {
		t.Run(fmt.Sprintf("%o", mode), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "scene.excalidraw")
			writeFile(t, path, sceneCompactA, mode)

			f := mustOpen(t, path)

			state := f.Snapshot()
			if state.Status != filesync.StatusOK || state.Revision != 1 {
				t.Errorf("Snapshot() status %q rev %d, want ok rev 1", state.Status, state.Revision)
			}
			if f.Mode() != mode {
				t.Errorf("Mode() = %o, want %o", f.Mode(), mode)
			}
			if got := mustMode(t, path); got != mode {
				t.Errorf("disk mode = %o, want %o", got, mode)
			}
		})
	}
}

func TestOpenInvalidOrEmptyFileStartsInvalid(t *testing.T) {
	cases := []struct {
		name    string
		content string
	}{
		{name: "empty", content: ""},
		{name: "truncated", content: `{"type":`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "scene.excalidraw")
			writeFile(t, path, tc.content, 0o644)

			f := mustOpen(t, path)

			state := f.Snapshot()
			if state.Status != filesync.StatusInvalid || state.Revision != 1 {
				t.Errorf("Snapshot() status %q rev %d, want invalid rev 1", state.Status, state.Revision)
			}
			if state.Content != nil || state.LastValid != nil {
				t.Errorf("Content = %q, LastValid = %q, want both nil", state.Content, state.LastValid)
			}
			if state.Error == "" {
				t.Error("Error is empty, want validation message")
			}
			if got := mustRead(t, path); got != tc.content {
				t.Errorf("disk = %q, want unchanged %q", got, tc.content)
			}
		})
	}
}

func TestOpenUnreadableFileFails(t *testing.T) {
	skipIfRoot(t)
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	writeFile(t, path, sceneCompactA, 0o644)
	if err := os.Chmod(path, 0); err != nil {
		t.Fatalf("Chmod(0): %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) }) //nolint:gosec // G302: test restores readable mode

	if _, err := filesync.Open(path); err == nil {
		t.Fatal("Open(unreadable) error = nil, want error")
	}
}

func TestOpenFollowsSymlinkChains(t *testing.T) {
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
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			real := filepath.Join(dir, "real.excalidraw")
			writeFile(t, real, sceneCompactA, 0o644)
			link := tc.link(t, dir, real)

			f := mustOpen(t, link)

			if got, want := f.TargetPath(), mustEvalSymlinks(t, real); got != want {
				t.Errorf("TargetPath() = %q, want %q", got, want)
			}
			if _, err := f.Save(1, json.RawMessage(sceneCompactB), false); err != nil {
				t.Fatalf("Save() error: %v", err)
			}
			if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
				t.Errorf("link is no longer a symlink: %v, %v", info, err)
			}
			if got := mustRead(t, real); got != sceneFormattedB {
				t.Errorf("real file = %q, want %q", got, sceneFormattedB)
			}
		})
	}
}

func TestOpenDanglingSymlinkCreatesMissingTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "missing.excalidraw")
	link := filepath.Join(dir, "link.excalidraw")
	mustSymlink(t, target, link)

	f := mustOpen(t, link)

	state := f.Snapshot()
	if state.Status != filesync.StatusOK || state.Revision != 1 {
		t.Errorf("Snapshot() status %q rev %d, want ok rev 1", state.Status, state.Revision)
	}
	if got := mustRead(t, target); got != defaultSceneFormatted {
		t.Errorf("target = %q, want %q", got, defaultSceneFormatted)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("link is no longer a symlink: %v, %v", info, err)
	}
}

func TestOpenDanglingSymlinkWithMissingTargetParentFails(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "nope")
	link := filepath.Join(dir, "link.excalidraw")
	mustSymlink(t, filepath.Join(missing, "scene.excalidraw"), link)

	if _, err := filesync.Open(link); err == nil {
		t.Fatal("Open(dangling with missing parent) error = nil, want error")
	}
	if _, statErr := os.Stat(missing); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("target parent state = %v, want not exist", statErr)
	}
}

func TestOpenSymlinkLoopFails(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.excalidraw")
	b := filepath.Join(dir, "b.excalidraw")
	mustSymlink(t, filepath.Base(b), a)
	mustSymlink(t, filepath.Base(a), b)

	if _, err := filesync.Open(a); err == nil {
		t.Fatal("Open(loop) error = nil, want error")
	}
}

func TestOpenSymlinkChainBeyondHopLimitFails(t *testing.T) {
	const hops = 50
	dir := t.TempDir()
	real := filepath.Join(dir, "real.excalidraw")
	writeFile(t, real, sceneCompactA, 0o644)

	next := real
	for i := hops - 1; i >= 0; i-- {
		link := filepath.Join(dir, fmt.Sprintf("hop-%d.excalidraw", i))
		mustSymlink(t, next, link)
		next = link
	}

	if _, err := filesync.Open(next); err == nil {
		t.Fatalf("Open(%d-hop chain) error = nil, want error", hops)
	}
}

func TestOpenThroughSymlinkedParentDirectory(t *testing.T) {
	dir := t.TempDir()
	realDir := filepath.Join(dir, "realdir")
	if err := os.Mkdir(realDir, 0o750); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	linkDir := filepath.Join(dir, "linkdir")
	mustSymlink(t, "realdir", linkDir)

	f := mustOpen(t, filepath.Join(linkDir, "scene.excalidraw"))

	wantPath := filepath.Join(mustEvalSymlinks(t, realDir), "scene.excalidraw")
	if got := f.TargetPath(); got != wantPath {
		t.Errorf("TargetPath() = %q, want %q", got, wantPath)
	}
	if got := mustRead(t, filepath.Join(realDir, "scene.excalidraw")); got != defaultSceneFormatted {
		t.Errorf("created file = %q, want %q", got, defaultSceneFormatted)
	}
}

func TestSavePreservesFileModeAcrossSaves(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	writeFile(t, path, sceneCompactA, 0o640)
	f := mustOpen(t, path)

	rev, err := f.Save(1, json.RawMessage(sceneCompactB), false)
	if err != nil {
		t.Fatalf("Save() error: %v", err)
	}
	if _, err := f.Save(rev, json.RawMessage(sceneCompactA), false); err != nil {
		t.Fatalf("second Save() error: %v", err)
	}
	if got := mustMode(t, path); got != 0o640 {
		t.Errorf("mode = %o, want 640", got)
	}
}

func TestSaveLeavesNoTempFilesOnSuccess(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "scene.excalidraw")
	f := mustOpen(t, path)

	rev, err := f.Save(1, json.RawMessage(sceneCompactA), false)
	if err != nil {
		t.Fatalf("Save() error: %v", err)
	}
	if _, err := f.Save(rev, json.RawMessage(sceneCompactB), false); err != nil {
		t.Fatalf("second Save() error: %v", err)
	}
	if leftovers := tempFiles(t, dir); len(leftovers) != 0 {
		t.Errorf("leftover temp files: %v", leftovers)
	}
}

func TestSaveWriteFailureLeavesNoTempFilesAndState(t *testing.T) {
	skipIfRoot(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "scene.excalidraw")
	writeFile(t, path, sceneCompactA, 0o644)
	f := mustOpen(t, path)
	before := f.Snapshot()

	if err := os.Chmod(dir, 0o500); err != nil { //nolint:gosec // G302: test makes dir read-only
		t.Fatalf("Chmod(dir): %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) }) //nolint:gosec // G302: test restores dir write mode

	if _, err := f.Save(1, json.RawMessage(sceneCompactB), false); err == nil {
		t.Fatal("Save() error = nil, want write error")
	} else if errors.Is(err, filesync.ErrConflict) || errors.Is(err, filesync.ErrInvalidContent) {
		t.Fatalf("Save() error = %v, want write error", err)
	}

	after := f.Snapshot()
	if after.Status != before.Status || after.Revision != before.Revision ||
		string(after.Content) != string(before.Content) || string(after.LastValid) != string(before.LastValid) {
		t.Errorf("state changed after failed write: before %+v, after %+v", before, after)
	}
	if got := mustRead(t, path); got != sceneCompactA {
		t.Errorf("disk = %q, want unchanged", got)
	}
	if leftovers := tempFiles(t, dir); len(leftovers) != 0 {
		t.Errorf("leftover temp files: %v", leftovers)
	}
}

func TestIsTempFileMatchesPrefixedNames(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{name: atomicfile.TempFilePrefix + "123", want: true},
		{name: filepath.Join("sub", atomicfile.TempFilePrefix+"abc"), want: true},
		{name: "scene.excalidraw", want: false},
		{name: "excaly-tmp-1", want: false},
		{name: "x" + atomicfile.TempFilePrefix, want: false},
	}
	for _, tc := range cases {
		if got := filesync.IsTempFile(tc.name); got != tc.want {
			t.Errorf("IsTempFile(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestSaveWritesTwoSpaceIndentedJSONWithTrailingNewline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	f := mustOpen(t, path)

	if _, err := f.Save(1, json.RawMessage(sceneCompactA), false); err != nil {
		t.Fatalf("Save() error: %v", err)
	}

	if got := string(f.Snapshot().Content); got != sceneFormattedA {
		t.Errorf("Content = %q, want %q", got, sceneFormattedA)
	}
	if got := mustRead(t, path); got != sceneFormattedA {
		t.Errorf("disk = %q, want %q", got, sceneFormattedA)
	}
}

func TestSavePreservesKeyOrderAndNumericPrecision(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	f := mustOpen(t, path)
	input := `{"version":2,"type":"excalidraw","elements":[{"id":"x","x":12345678901234567890.5,"z":1e3}],"appState":{},"files":{}}`
	want := `{
  "version": 2,
  "type": "excalidraw",
  "elements": [
    {
      "id": "x",
      "x": 12345678901234567890.5,
      "z": 1e3
    }
  ],
  "appState": {},
  "files": {}
}
`

	if _, err := f.Save(1, json.RawMessage(input), false); err != nil {
		t.Fatalf("Save() error: %v", err)
	}

	if got := mustRead(t, path); got != want {
		t.Errorf("disk = %q, want %q", got, want)
	}
}

func TestSaveDoesNotHTMLEscapeMarkupCharacters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	f := mustOpen(t, path)
	input := `{"type":"excalidraw","version":2,"elements":[],"appState":{"name":"<b>&</b>"},"files":{}}`

	if _, err := f.Save(1, json.RawMessage(input), false); err != nil {
		t.Fatalf("Save() error: %v", err)
	}

	if got := mustRead(t, path); !strings.Contains(got, `"name": "<b>&</b>"`) {
		t.Errorf("disk = %q, want literal <b>&</b>", got)
	}
}

func TestSaveRejectsInvalidSceneJSON(t *testing.T) {
	cases := []struct {
		name    string
		content string
	}{
		{name: "empty", content: ""},
		{name: "whitespace", content: "   \n\t"},
		{name: "null", content: "null"},
		{name: "array", content: "[]"},
		{name: "number", content: "42"},
		{name: "string", content: `"text"`},
		{name: "bool", content: "true"},
		{name: "truncated open brace", content: "{"},
		{name: "truncated object", content: `{"type":"excalidraw"`},
		{name: "two objects", content: "{}{}"},
		{name: "trailing junk", content: "{} junk"},
		{name: "UTF-8 BOM", content: "\xef\xbb\xbf{}"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "scene.excalidraw")
			f := mustOpen(t, path)

			rev, err := f.Save(1, json.RawMessage(tc.content), false)
			if !errors.Is(err, filesync.ErrInvalidContent) {
				t.Errorf("Save() error = %v, want ErrInvalidContent", err)
			}
			if rev != 0 {
				t.Errorf("Save() rev = %d, want 0", rev)
			}
			if got := f.Snapshot().Revision; got != 1 {
				t.Errorf("Revision = %d, want 1", got)
			}
			if got := mustRead(t, path); got != defaultSceneFormatted {
				t.Errorf("disk = %q, want unchanged", got)
			}
		})
	}
}

func TestSaveWithCurrentRevisionIncrementsRevision(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	f := mustOpen(t, path)

	rev, err := f.Save(1, json.RawMessage(sceneCompactA), false)
	if err != nil || rev != 2 {
		t.Fatalf("Save(1) = (%d, %v), want (2, nil)", rev, err)
	}
	rev, err = f.Save(2, json.RawMessage(sceneCompactB), false)
	if err != nil || rev != 3 {
		t.Fatalf("Save(2) = (%d, %v), want (3, nil)", rev, err)
	}

	state := f.Snapshot()
	if state.Status != filesync.StatusOK || state.Revision != 3 {
		t.Errorf("Snapshot() status %q rev %d, want ok rev 3", state.Status, state.Revision)
	}
	if got := string(state.Content); got != sceneFormattedB {
		t.Errorf("Content = %q, want %q", got, sceneFormattedB)
	}
	if got := mustRead(t, path); got != sceneFormattedB {
		t.Errorf("disk = %q, want %q", got, sceneFormattedB)
	}
}

func TestSaveStaleBaseRevisionReturnsConflict(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	f := mustOpen(t, path)
	if _, err := f.Save(1, json.RawMessage(sceneCompactA), false); err != nil {
		t.Fatalf("Save(1) error: %v", err)
	}

	_, err := f.Save(1, json.RawMessage(sceneCompactB), false)

	conflict := requireConflict(t, err)
	if conflict.State.Revision != 2 {
		t.Errorf("conflict revision = %d, want 2", conflict.State.Revision)
	}
	if got := string(conflict.State.Content); got != sceneFormattedA {
		t.Errorf("conflict content = %q, want %q", got, sceneFormattedA)
	}
	if got := mustRead(t, path); got != sceneFormattedA {
		t.Errorf("disk = %q, want unchanged", got)
	}
}

func TestSaveForceRejectedOnOKState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	f := mustOpen(t, path)

	_, err := f.Save(1, json.RawMessage(sceneCompactB), true)

	_ = requireConflict(t, err)
	if got := f.Snapshot().Revision; got != 1 {
		t.Errorf("Revision = %d, want 1", got)
	}
	if got := mustRead(t, path); got != defaultSceneFormatted {
		t.Errorf("disk = %q, want unchanged", got)
	}
}

func TestSavePreSaveCheckDetectsExternalEditWithoutOverwrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	f := mustOpen(t, path)
	writeFile(t, path, sceneCompactB, 0o644)

	_, err := f.Save(1, json.RawMessage(sceneCompactA), false)

	conflict := requireConflict(t, err)
	if conflict.State.Revision != 2 {
		t.Errorf("conflict revision = %d, want 2", conflict.State.Revision)
	}
	if got := string(conflict.State.Content); got != sceneCompactB {
		t.Errorf("conflict content = %q, want external %q", got, sceneCompactB)
	}
	if got := mustRead(t, path); got != sceneCompactB {
		t.Errorf("disk = %q, want external edit kept", got)
	}
}

func TestSaveUnforcedOnInvalidStateReturnsConflict(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	writeFile(t, path, "{bad", 0o644)
	f := mustOpen(t, path)

	_, err := f.Save(1, json.RawMessage(sceneCompactA), false)

	_ = requireConflict(t, err)
	if got := mustRead(t, path); got != "{bad" {
		t.Errorf("disk = %q, want invalid bytes kept", got)
	}
}

func TestSaveForceSucceedsOnMatchingInvalidRevisionAfterOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	writeFile(t, path, "{bad", 0o644)
	f := mustOpen(t, path)

	rev, err := f.Save(1, json.RawMessage(sceneCompactA), true)
	if err != nil || rev != 2 {
		t.Fatalf("Save(1, force) = (%d, %v), want (2, nil)", rev, err)
	}

	state := f.Snapshot()
	if state.Status != filesync.StatusOK || string(state.Content) != sceneFormattedA || string(state.LastValid) != sceneFormattedA {
		t.Errorf("Snapshot() = %+v, want ok with formatted A", state)
	}
	if got := mustRead(t, path); got != sceneFormattedA {
		t.Errorf("disk = %q, want %q", got, sceneFormattedA)
	}
}

func TestSaveForceSucceedsAfterReloadMadeInvalid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	f := mustOpen(t, path)
	writeFile(t, path, "{bad", 0o644)
	if _, changed := f.ReloadFromDisk(); !changed {
		t.Fatal("ReloadFromDisk() changed = false, want true")
	}

	rev, err := f.Save(2, json.RawMessage(sceneCompactB), true)
	if err != nil || rev != 3 {
		t.Fatalf("Save(2, force) = (%d, %v), want (3, nil)", rev, err)
	}
	if got := mustRead(t, path); got != sceneFormattedB {
		t.Errorf("disk = %q, want %q", got, sceneFormattedB)
	}
	if got := string(f.Snapshot().LastValid); got != sceneFormattedB {
		t.Errorf("LastValid = %q, want %q", got, sceneFormattedB)
	}
}

func TestSaveForceRejectedOnStaleInvalidRevision(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	writeFile(t, path, "{bad", 0o644)
	f := mustOpen(t, path)
	writeFile(t, path, "{worse", 0o644)
	if _, changed := f.ReloadFromDisk(); !changed {
		t.Fatal("ReloadFromDisk() changed = false, want true")
	}

	_, err := f.Save(1, json.RawMessage(sceneCompactA), true)

	_ = requireConflict(t, err)
	if got := f.Snapshot().Revision; got != 2 {
		t.Errorf("Revision = %d, want 2", got)
	}
	if got := mustRead(t, path); got != "{worse" {
		t.Errorf("disk = %q, want unchanged", got)
	}
}

func TestReloadIgnoresSelfWriteEcho(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	f := mustOpen(t, path)
	if _, err := f.Save(1, json.RawMessage(sceneCompactA), false); err != nil {
		t.Fatalf("Save() error: %v", err)
	}

	state, changed := f.ReloadFromDisk()

	if changed {
		t.Error("ReloadFromDisk() changed = true, want false for self-write echo")
	}
	if state.Revision != 2 {
		t.Errorf("Revision = %d, want 2", state.Revision)
	}
}

func TestReloadIgnoresIdenticalRewriteAndTouch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	writeFile(t, path, sceneCompactA, 0o644)
	f := mustOpen(t, path)

	writeFile(t, path, sceneCompactA, 0o644)
	if _, changed := f.ReloadFromDisk(); changed {
		t.Error("ReloadFromDisk() after identical rewrite changed = true, want false")
	}

	touched := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, touched, touched); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}
	state, changed := f.ReloadFromDisk()
	if changed {
		t.Error("ReloadFromDisk() after touch changed = true, want false")
	}
	if state.Revision != 1 {
		t.Errorf("Revision = %d, want 1", state.Revision)
	}
}

func TestReloadDetectsExternalValidEdit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	writeFile(t, path, sceneCompactA, 0o644)
	f := mustOpen(t, path)
	writeFile(t, path, sceneCompactB, 0o644)

	state, changed := f.ReloadFromDisk()

	if !changed {
		t.Fatal("ReloadFromDisk() changed = false, want true")
	}
	if state.Status != filesync.StatusOK || state.Revision != 2 {
		t.Errorf("state status %q rev %d, want ok rev 2", state.Status, state.Revision)
	}
	if got := string(state.Content); got != sceneCompactB {
		t.Errorf("Content = %q, want %q", got, sceneCompactB)
	}
}

func TestReloadDetectsExternalRevertToEarlierVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	writeFile(t, path, sceneCompactA, 0o644)
	f := mustOpen(t, path)
	if _, err := f.Save(1, json.RawMessage(sceneCompactB), false); err != nil {
		t.Fatalf("Save() error: %v", err)
	}
	writeFile(t, path, sceneCompactA, 0o644)

	state, changed := f.ReloadFromDisk()

	if !changed {
		t.Fatal("ReloadFromDisk() after revert changed = false, want true")
	}
	if state.Revision != 3 {
		t.Errorf("Revision = %d, want 3", state.Revision)
	}
}

func TestReloadTransitionsOKInvalidOKPreservingLastValid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	writeFile(t, path, sceneCompactA, 0o644)
	f := mustOpen(t, path)

	steps := []struct {
		content string
		status  filesync.Status
		rev     int64
	}{
		{content: "{bad", status: filesync.StatusInvalid, rev: 2},
		{content: "{worse", status: filesync.StatusInvalid, rev: 3},
		{content: sceneCompactB, status: filesync.StatusOK, rev: 4},
	}
	for _, step := range steps {
		writeFile(t, path, step.content, 0o644)
		state, changed := f.ReloadFromDisk()
		if !changed {
			t.Fatalf("ReloadFromDisk() with %q changed = false, want true", step.content)
		}
		if state.Status != step.status || state.Revision != step.rev {
			t.Errorf("state status %q rev %d, want %q rev %d", state.Status, state.Revision, step.status, step.rev)
		}
		if got := string(state.LastValid); step.status == filesync.StatusInvalid && got != sceneCompactA {
			t.Errorf("LastValid = %q, want preserved %q", got, sceneCompactA)
		}
	}
	if got := string(f.Snapshot().LastValid); got != sceneCompactB {
		t.Errorf("final LastValid = %q, want %q", got, sceneCompactB)
	}
}

func TestReloadIgnoresExternalDeletionAndSaveRecreatesWithPreservedMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	writeFile(t, path, sceneCompactA, 0o640)
	f := mustOpen(t, path)
	if err := os.Remove(path); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	state, changed := f.ReloadFromDisk()
	if changed {
		t.Error("ReloadFromDisk() after deletion changed = true, want false")
	}
	if state.Status != filesync.StatusOK || state.Revision != 1 {
		t.Errorf("state status %q rev %d, want ok rev 1", state.Status, state.Revision)
	}

	rev, err := f.Save(1, json.RawMessage(sceneCompactB), false)
	if err != nil || rev != 2 {
		t.Fatalf("Save() = (%d, %v), want (2, nil)", rev, err)
	}
	if got := mustRead(t, path); got != sceneFormattedB {
		t.Errorf("recreated disk = %q, want %q", got, sceneFormattedB)
	}
	if got := mustMode(t, path); got != 0o640 {
		t.Errorf("recreated mode = %o, want 640", got)
	}
}

func TestReloadUnreadableTransitionsOnceAndRecovers(t *testing.T) {
	skipIfRoot(t)
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	writeFile(t, path, sceneCompactA, 0o644)
	f := mustOpen(t, path)
	if err := os.Chmod(path, 0); err != nil {
		t.Fatalf("Chmod(0): %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) }) //nolint:gosec // G302: test restores readable mode

	state, changed := f.ReloadFromDisk()
	if !changed {
		t.Fatal("first ReloadFromDisk() on unreadable changed = false, want true")
	}
	if state.Status != filesync.StatusInvalid || state.Revision != 2 || state.Error == "" {
		t.Errorf("state = %+v, want invalid rev 2 with error", state)
	}
	if got := string(state.LastValid); got != sceneCompactA {
		t.Errorf("LastValid = %q, want preserved %q", got, sceneCompactA)
	}

	if _, changed := f.ReloadFromDisk(); changed {
		t.Error("repeated ReloadFromDisk() on unreadable changed = true, want false")
	}
	if got := f.Snapshot().Revision; got != 2 {
		t.Errorf("Revision after repeated read error = %d, want 2", got)
	}

	if err := os.Chmod(path, 0o644); err != nil { //nolint:gosec // G302: test restores readable mode
		t.Fatalf("Chmod(0644): %v", err)
	}
	state, changed = f.ReloadFromDisk()
	if !changed {
		t.Fatal("ReloadFromDisk() after restoring read permission changed = false, want true")
	}
	if state.Status != filesync.StatusOK || state.Revision != 3 || string(state.Content) != sceneCompactA {
		t.Errorf("state = %+v, want ok rev 3 with unchanged bytes", state)
	}
}

func TestSnapshotReturnsDefensiveCopies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	writeFile(t, path, sceneCompactA, 0o644)
	f := mustOpen(t, path)

	first := f.Snapshot()
	for i := range first.Content {
		first.Content[i] = 'x'
	}
	for i := range first.LastValid {
		first.LastValid[i] = 'x'
	}

	second := f.Snapshot()
	if got := string(second.Content); got != sceneCompactA {
		t.Errorf("Content mutated through snapshot: %q", got)
	}
	if got := string(second.LastValid); got != sceneCompactA {
		t.Errorf("LastValid mutated through snapshot: %q", got)
	}
}

func TestConcurrentSnapshotSaveReloadAndExternalWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	f := mustOpen(t, path)
	const iterations = 40

	var wg stdsync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		for i := 0; i < iterations; i++ {
			_ = f.Snapshot()
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < iterations; i++ {
			rev := f.Snapshot().Revision
			content := fmt.Sprintf(`{"type":"excalidraw","version":2,"elements":[{"id":"save-%d"}],"appState":{},"files":{}}`, i)
			if _, err := f.Save(rev, json.RawMessage(content), false); err != nil && !errors.Is(err, filesync.ErrConflict) {
				t.Errorf("Save() unexpected error: %v", err)
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < iterations; i++ {
			_, _ = f.ReloadFromDisk()
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < iterations; i++ {
			content := fmt.Sprintf(`{"type":"excalidraw","version":2,"elements":[{"id":"ext-%d"}],"appState":{},"files":{}}`, i)
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Errorf("external WriteFile: %v", err)
			}
		}
	}()
	wg.Wait()

	state, _ := f.ReloadFromDisk()
	if disk := mustRead(t, path); state.Status != filesync.StatusOK || string(state.Content) != disk {
		t.Errorf("after quiescence status %q, Content = %q, disk = %q", state.Status, state.Content, disk)
	}
}
