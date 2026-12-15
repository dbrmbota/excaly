package sync_test

import (
	"context"
	"os"
	"path/filepath"
	stdsync "sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dbrmbota/excaly/internal/atomicfile"
	filesync "github.com/dbrmbota/excaly/internal/sync"
)

const (
	watcherWaitTimeout = 5 * time.Second
	watcherQuietWindow = 400 * time.Millisecond
)

type stateRecorder struct {
	mu     stdsync.Mutex
	states []filesync.State
}

func (r *stateRecorder) record(state filesync.State) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.states = append(r.states, state)
}

func (r *stateRecorder) snapshot() []filesync.State {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]filesync.State(nil), r.states...)
}

func startRecordedWatcher(t *testing.T, file *filesync.File, rec *stateRecorder, opts ...filesync.WatcherOption) *filesync.Watcher {
	t.Helper()
	opts = append([]filesync.WatcherOption{filesync.WithPollInterval(time.Hour)}, opts...)
	w := filesync.StartWatcher(context.Background(), file, rec.record, opts...)
	t.Cleanup(w.Close)
	return w
}

func waitForState(t *testing.T, rec *stateRecorder, match func(filesync.State) bool) filesync.State {
	t.Helper()
	deadline := time.Now().Add(watcherWaitTimeout)
	for {
		for _, state := range rec.snapshot() {
			if match(state) {
				return state
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for matching state; got %+v", rec.snapshot())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitForOKContent(t *testing.T, rec *stateRecorder, want string) filesync.State {
	t.Helper()
	return waitForState(t, rec, func(s filesync.State) bool {
		return s.Status == filesync.StatusOK && string(s.Content) == want
	})
}

func requireNoStates(t *testing.T, rec *stateRecorder, window time.Duration) {
	t.Helper()
	time.Sleep(window)
	if got := rec.snapshot(); len(got) != 0 {
		t.Fatalf("unexpected states: %+v", got)
	}
}

func TestWatcherDetectsInPlaceWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	writeFile(t, path, sceneCompactA, 0o644)
	file := mustOpen(t, path)
	rec := &stateRecorder{}
	startRecordedWatcher(t, file, rec)

	if err := os.WriteFile(path, []byte(sceneCompactB), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	waitForOKContent(t, rec, sceneCompactB)
}

func TestWatcherDetectsAtomicTempFileRename(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "scene.excalidraw")
	writeFile(t, path, sceneCompactA, 0o644)
	file := mustOpen(t, path)
	rec := &stateRecorder{}
	startRecordedWatcher(t, file, rec)

	tmp := filepath.Join(dir, atomicfile.TempFilePrefix+"manual")
	if err := os.WriteFile(tmp, []byte(sceneCompactB), 0o600); err != nil {
		t.Fatalf("WriteFile(tmp): %v", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatalf("Rename: %v", err)
	}

	waitForOKContent(t, rec, sceneCompactB)
}

func TestWatcherDetectsWritesThroughAndToSymlinkedTarget(t *testing.T) {
	targetDir := t.TempDir()
	linkDir := t.TempDir()
	target := filepath.Join(targetDir, "scene.excalidraw")
	writeFile(t, target, sceneCompactA, 0o644)
	link := filepath.Join(linkDir, "link.excalidraw")
	mustSymlink(t, target, link)

	file := mustOpen(t, link)
	rec := &stateRecorder{}
	startRecordedWatcher(t, file, rec)

	if err := os.WriteFile(link, []byte(sceneCompactB), 0o600); err != nil {
		t.Fatalf("WriteFile(link): %v", err)
	}
	waitForOKContent(t, rec, sceneCompactB)

	if err := os.WriteFile(target, []byte(sceneFormattedA), 0o600); err != nil {
		t.Fatalf("WriteFile(target): %v", err)
	}
	waitForOKContent(t, rec, sceneFormattedA)
}

func TestWatcherIgnoresSiblingAndTempFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "scene.excalidraw")
	writeFile(t, path, sceneCompactA, 0o644)
	file := mustOpen(t, path)
	rec := &stateRecorder{}
	startRecordedWatcher(t, file, rec)

	if err := os.WriteFile(filepath.Join(dir, "sibling.excalidraw"), []byte(sceneCompactB), 0o600); err != nil {
		t.Fatalf("WriteFile(sibling): %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, atomicfile.TempFilePrefix+"stray"), []byte(sceneCompactB), 0o600); err != nil {
		t.Fatalf("WriteFile(temp): %v", err)
	}

	requireNoStates(t, rec, watcherQuietWindow)
}

func TestWatcherCoalescesMultiChunkBurstWriteIntoSettledReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	writeFile(t, path, sceneCompactA, 0o644)
	file := mustOpen(t, path)
	rec := &stateRecorder{}
	startRecordedWatcher(t, file, rec)

	fd, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0o644) //nolint:gosec // G304: test writes its own temp file
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	chunks := []string{sceneFormattedB[:20], sceneFormattedB[20:60], sceneFormattedB[60:120], sceneFormattedB[120:]}
	for _, chunk := range chunks {
		if _, err := fd.WriteString(chunk); err != nil {
			t.Fatalf("WriteString: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := fd.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	waitForOKContent(t, rec, sceneFormattedB)
	time.Sleep(watcherQuietWindow)
	for _, state := range rec.snapshot() {
		if state.Status == filesync.StatusInvalid {
			t.Fatalf("spurious invalid state during burst write: %+v", state)
		}
	}
}

func TestWatcherTransitionsOKInvalidOKPreservingLastValid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	writeFile(t, path, sceneCompactA, 0o644)
	file := mustOpen(t, path)
	rec := &stateRecorder{}
	startRecordedWatcher(t, file, rec)

	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatalf("WriteFile(invalid): %v", err)
	}
	invalid := waitForState(t, rec, func(s filesync.State) bool {
		return s.Status == filesync.StatusInvalid
	})
	if string(invalid.LastValid) != sceneCompactA {
		t.Errorf("invalid LastValid = %s, want %s", invalid.LastValid, sceneCompactA)
	}

	if err := os.WriteFile(path, []byte(sceneCompactB), 0o600); err != nil {
		t.Fatalf("WriteFile(valid): %v", err)
	}
	valid := waitForOKContent(t, rec, sceneCompactB)
	if string(valid.LastValid) != sceneCompactB {
		t.Errorf("valid LastValid = %s, want %s", valid.LastValid, sceneCompactB)
	}

	var prev int64
	for _, state := range rec.snapshot() {
		if state.Revision <= prev {
			t.Fatalf("revision %d not greater than previous %d", state.Revision, prev)
		}
		prev = state.Revision
	}
}

func TestWatcherSelfWriteEchoEmitsOnceViaBroker(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	writeFile(t, path, sceneCompactA, 0o644)
	file := mustOpen(t, path)
	broker := filesync.NewBroker(file.Snapshot().Revision)
	sub, unsubscribe := broker.Subscribe()
	defer unsubscribe()
	w := filesync.StartWatcher(context.Background(), file, broker.Publish, filesync.WithPollInterval(time.Hour))
	t.Cleanup(w.Close)

	rev, err := file.Save(file.Snapshot().Revision, []byte(sceneCompactB), false)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	broker.Publish(file.Snapshot())

	select {
	case state := <-sub:
		if state.Revision != rev {
			t.Fatalf("revision = %d, want %d", state.Revision, rev)
		}
	case <-time.After(watcherWaitTimeout):
		t.Fatal("subscriber received no state after Save")
	}

	time.Sleep(watcherQuietWindow)
	select {
	case state := <-sub:
		t.Fatalf("duplicate state revision %d after self-write echo", state.Revision)
	default:
	}
}

func TestWatcherPreSaveConflictPublishesOnceAcrossSubscribers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	writeFile(t, path, sceneCompactA, 0o644)
	file := mustOpen(t, path)
	broker := filesync.NewBroker(file.Snapshot().Revision)
	sub, unsubscribe := broker.Subscribe()
	defer unsubscribe()
	w := filesync.StartWatcher(context.Background(), file, broker.Publish, filesync.WithPollInterval(time.Hour))
	t.Cleanup(w.Close)

	if err := os.WriteFile(path, []byte(sceneCompactB), 0o600); err != nil {
		t.Fatalf("WriteFile(external): %v", err)
	}
	_, err := file.Save(file.Snapshot().Revision, []byte(sceneFormattedA), false)
	conflict := requireConflict(t, err)
	broker.Publish(conflict.State)

	select {
	case state := <-sub:
		if state.Revision != conflict.State.Revision {
			t.Fatalf("revision = %d, want %d", state.Revision, conflict.State.Revision)
		}
	case <-time.After(watcherWaitTimeout):
		t.Fatal("subscriber received no conflict state")
	}

	time.Sleep(watcherQuietWindow)
	select {
	case state := <-sub:
		t.Fatalf("duplicate state revision %d after conflict publish", state.Revision)
	default:
	}
}

func TestWatcherIgnoresExternalRemoveAndDetectsRecreate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	writeFile(t, path, sceneCompactA, 0o644)
	file := mustOpen(t, path)
	rec := &stateRecorder{}
	startRecordedWatcher(t, file, rec)

	if err := os.Remove(path); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	requireNoStates(t, rec, watcherQuietWindow)

	if err := os.WriteFile(path, []byte(sceneCompactB), 0o600); err != nil {
		t.Fatalf("WriteFile(recreate): %v", err)
	}
	waitForOKContent(t, rec, sceneCompactB)
}

func TestWatcherDetectsChmodUnreadableThenRestored(t *testing.T) {
	skipIfRoot(t)
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	writeFile(t, path, sceneCompactA, 0o644)
	file := mustOpen(t, path)
	rec := &stateRecorder{}
	startRecordedWatcher(t, file, rec)
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) }) //nolint:gosec // G302: restores a readable test-file mode

	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatalf("Chmod(000): %v", err)
	}
	waitForState(t, rec, func(s filesync.State) bool {
		return s.Status == filesync.StatusInvalid
	})

	if err := os.Chmod(path, 0o644); err != nil { //nolint:gosec // G302: restores a readable test-file mode
		t.Fatalf("Chmod(644): %v", err)
	}
	waitForOKContent(t, rec, sceneCompactA)
}

func TestWatcherContextCancelStopsAndCloseIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	writeFile(t, path, sceneCompactA, 0o644)
	file := mustOpen(t, path)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := filesync.StartWatcher(ctx, file, nil, filesync.WithPollInterval(time.Hour))

	cancel()
	done := make(chan struct{})
	go func() {
		w.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(watcherWaitTimeout):
		t.Fatal("Wait did not return after context cancel")
	}

	w.Close()
	w.Close()
}

func TestWatcherPreCancelledContextStopsWithoutCallbacks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	writeFile(t, path, sceneCompactA, 0o644)
	file := mustOpen(t, path)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rec := &stateRecorder{}
	w := filesync.StartWatcher(ctx, file, rec.record, filesync.WithPollInterval(time.Hour))
	t.Cleanup(w.Close)

	done := make(chan struct{})
	go func() {
		w.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(watcherWaitTimeout):
		t.Fatal("Wait did not return for pre-cancelled context")
	}

	if err := os.WriteFile(path, []byte(sceneCompactB), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	requireNoStates(t, rec, watcherQuietWindow)
}

func TestWatcherEmitsNoCallbacksAfterClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	writeFile(t, path, sceneCompactA, 0o644)
	file := mustOpen(t, path)
	rec := &stateRecorder{}
	w := filesync.StartWatcher(context.Background(), file, rec.record, filesync.WithPollInterval(time.Hour))

	w.Close()
	countAtClose := len(rec.snapshot())

	if err := os.WriteFile(path, []byte(sceneCompactB), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	requireNoStates(t, rec, watcherQuietWindow)
	if got := len(rec.snapshot()); got != countAtClose {
		t.Fatalf("callbacks after Close: %d, want %d", got, countAtClose)
	}
}

func waitForCountAtLeast(t *testing.T, count *atomic.Int32, want int32) {
	t.Helper()
	deadline := time.Now().Add(watcherWaitTimeout)
	for count.Load() < want {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for callback count >= %d (got %d)", want, count.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func requireCountUnchanged(t *testing.T, count *atomic.Int32, want int32, window time.Duration) {
	t.Helper()
	time.Sleep(window)
	if got := count.Load(); got != want {
		t.Fatalf("callback count = %d, want %d", got, want)
	}
}

func TestPathWatcherDetectsReplacement(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "notes.json")
	writeFile(t, target, `{"v":1}`, 0o600)

	var calls atomic.Int32
	w := filesync.StartPathWatcher(context.Background(), target, func() { calls.Add(1) }, filesync.WithPollInterval(time.Hour))
	t.Cleanup(w.Close)

	if err := atomicfile.Write(context.Background(), target, []byte(`{"v":2}`), 0o600); err != nil {
		t.Fatalf("atomicfile.Write: %v", err)
	}
	waitForCountAtLeast(t, &calls, 1)
}

func TestPathWatcherDetectsRemovalAndRecreation(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "notes.json")
	writeFile(t, target, `{"v":1}`, 0o600)

	var calls atomic.Int32
	w := filesync.StartPathWatcher(context.Background(), target, func() { calls.Add(1) }, filesync.WithPollInterval(time.Hour))
	t.Cleanup(w.Close)

	if err := os.Remove(target); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	waitForCountAtLeast(t, &calls, 1)
	afterRemove := calls.Load()

	if err := os.WriteFile(target, []byte(`{"v":2}`), 0o600); err != nil {
		t.Fatalf("WriteFile(recreate): %v", err)
	}
	waitForCountAtLeast(t, &calls, afterRemove+1)
}

func TestPathWatcherIgnoresUnrelatedAndTempFiles(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "notes.json")

	var calls atomic.Int32
	w := filesync.StartPathWatcher(context.Background(), target, func() { calls.Add(1) }, filesync.WithPollInterval(time.Hour))
	t.Cleanup(w.Close)

	for _, name := range []string{"other.json", "notes.json.lock", atomicfile.TempFilePrefix + "123"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatalf("WriteFile(%s): %v", name, err)
		}
	}
	requireCountUnchanged(t, &calls, 0, watcherQuietWindow)
}

func TestPathWatcherCoalescesBurstWrites(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "notes.json")
	writeFile(t, target, "0", 0o600)

	var calls atomic.Int32
	w := filesync.StartPathWatcher(
		context.Background(),
		target,
		func() { calls.Add(1) },
		filesync.WithPollInterval(time.Hour),
		filesync.WithCoalesceDelay(100*time.Millisecond),
	)
	t.Cleanup(w.Close)

	for i := 1; i <= 5; i++ {
		if err := os.WriteFile(target, []byte{byte('0' + i)}, 0o600); err != nil {
			t.Fatalf("WriteFile(%d): %v", i, err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	waitForCountAtLeast(t, &calls, 1)
	requireCountUnchanged(t, &calls, 1, watcherQuietWindow)
}

func TestPathWatcherAbsentDirectoryFallsBackToPolling(t *testing.T) {
	missingDir := filepath.Join(t.TempDir(), "missing", "notes")
	target := filepath.Join(missingDir, "notes.json")

	var calls atomic.Int32
	w := filesync.StartPathWatcher(
		context.Background(),
		target,
		func() { calls.Add(1) },
		filesync.WithPollInterval(15*time.Millisecond),
		filesync.WithCoalesceDelay(5*time.Millisecond),
	)
	t.Cleanup(w.Close)

	requireCountUnchanged(t, &calls, 0, 60*time.Millisecond)
	if err := os.MkdirAll(missingDir, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	requireCountUnchanged(t, &calls, 0, 60*time.Millisecond)

	if err := os.WriteFile(target, []byte(`{"v":1}`), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	waitForCountAtLeast(t, &calls, 1)
}

func TestPathWatcherCloseIsIdempotentAndEmitsNoCallbacksAfterClose(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "notes.json")
	writeFile(t, target, "1", 0o600)

	var calls atomic.Int32
	w := filesync.StartPathWatcher(context.Background(), target, func() { calls.Add(1) }, filesync.WithPollInterval(time.Hour))
	w.Close()
	w.Close()
	atClose := calls.Load()

	if err := os.WriteFile(target, []byte("2"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	requireCountUnchanged(t, &calls, atClose, watcherQuietWindow)
}

func TestPathWatcherPreCancelledContextStopsWithoutCallbacks(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "notes.json")
	writeFile(t, target, "1", 0o600)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var calls atomic.Int32
	w := filesync.StartPathWatcher(ctx, target, func() { calls.Add(1) }, filesync.WithPollInterval(time.Hour))
	t.Cleanup(w.Close)
	w.Wait()

	if err := os.WriteFile(target, []byte("2"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	requireCountUnchanged(t, &calls, 0, watcherQuietWindow)
}
