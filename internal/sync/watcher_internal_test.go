package sync

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	stdsync "sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
)

const (
	internalPollInterval  = 10 * time.Millisecond
	internalCoalesceDelay = 5 * time.Millisecond
	internalWaitTimeout   = 5 * time.Second
	internalQuietWindow   = 200 * time.Millisecond
	internalSceneA        = `{"type":"excalidraw","version":2,"source":"test","elements":[{"id":"a"}],"appState":{},"files":{}}`
	internalSceneB        = `{"type":"excalidraw","version":2,"source":"test","elements":[{"id":"b"}],"appState":{},"files":{}}`
)

type captureHandler struct {
	mu       stdsync.Mutex
	warnings int
}

func (h *captureHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *captureHandler) Handle(_ context.Context, record slog.Record) error {
	if record.Level >= slog.LevelWarn {
		h.mu.Lock()
		h.warnings++
		h.mu.Unlock()
	}
	return nil
}

func (h *captureHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h *captureHandler) WithGroup(string) slog.Handler { return h }

func (h *captureHandler) warningCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.warnings
}

type fakeFSWatcher struct {
	events chan fsnotify.Event
	errs   chan error
	addErr error
	closed atomic.Int32
}

func (f *fakeFSWatcher) Add(string) error { return f.addErr }

func (f *fakeFSWatcher) Events() <-chan fsnotify.Event { return f.events }

func (f *fakeFSWatcher) Errors() <-chan error { return f.errs }

func (f *fakeFSWatcher) Close() error {
	f.closed.Add(1)
	return nil
}

type stateLog struct {
	mu     stdsync.Mutex
	states []State
}

func (l *stateLog) record(state State) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.states = append(l.states, state)
}

func (l *stateLog) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.states)
}

func (l *stateLog) waitFor(t *testing.T, match func(State) bool) State {
	t.Helper()
	deadline := time.Now().Add(internalWaitTimeout)
	for {
		l.mu.Lock()
		for _, state := range l.states {
			if match(state) {
				l.mu.Unlock()
				return state
			}
		}
		l.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for matching state")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (l *stateLog) waitForOKContent(t *testing.T, want string) {
	t.Helper()
	l.waitFor(t, func(s State) bool {
		return s.Status == StatusOK && string(s.Content) == want
	})
}

func inertFSWatcher() *fakeFSWatcher {
	return &fakeFSWatcher{}
}

func newInternalScene(t *testing.T, content string) (string, *File) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "scene.excalidraw")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	file, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return path, file
}

func startInternalWatcher(t *testing.T, file *File, log *stateLog, factory func() (fsWatcher, error), logger *slog.Logger, extra ...WatcherOption) *Watcher {
	t.Helper()
	opts := append([]WatcherOption{
		WithPollInterval(internalPollInterval),
		WithCoalesceDelay(internalCoalesceDelay),
		WithLogger(logger),
		withFSWatcherFactory(factory),
	}, extra...)
	w := StartWatcher(context.Background(), file, log.record, opts...)
	t.Cleanup(w.Close)
	return w
}

func TestStatPollDetectsValidWrite(t *testing.T) {
	path, file := newInternalScene(t, internalSceneA)
	log := &stateLog{}
	startInternalWatcher(t, file, log, func() (fsWatcher, error) { return inertFSWatcher(), nil }, slog.New(&captureHandler{}))

	if err := os.WriteFile(path, []byte(internalSceneB), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	log.waitForOKContent(t, internalSceneB)
}

func TestStatPollDetectsInvalidWrite(t *testing.T) {
	path, file := newInternalScene(t, internalSceneA)
	log := &stateLog{}
	startInternalWatcher(t, file, log, func() (fsWatcher, error) { return inertFSWatcher(), nil }, slog.New(&captureHandler{}))

	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	log.waitFor(t, func(s State) bool { return s.Status == StatusInvalid })
}

func TestStatPollIgnoresIdenticalBytesTouch(t *testing.T) {
	path, file := newInternalScene(t, internalSceneA)
	log := &stateLog{}
	startInternalWatcher(t, file, log, func() (fsWatcher, error) { return inertFSWatcher(), nil }, slog.New(&captureHandler{}))

	if err := os.WriteFile(path, []byte(internalSceneA), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}
	time.Sleep(internalQuietWindow)
	if got := log.count(); got != 0 {
		t.Fatalf("callbacks for identical-byte touch: %d, want 0", got)
	}
}

func TestStatPollDetectsDeleteAndRecreate(t *testing.T) {
	path, file := newInternalScene(t, internalSceneA)
	log := &stateLog{}
	startInternalWatcher(t, file, log, func() (fsWatcher, error) { return inertFSWatcher(), nil }, slog.New(&captureHandler{}))

	if err := os.Remove(path); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	time.Sleep(internalQuietWindow)
	if got := log.count(); got != 0 {
		t.Fatalf("callbacks after delete: %d, want 0", got)
	}

	if err := os.WriteFile(path, []byte(internalSceneB), 0o600); err != nil {
		t.Fatalf("WriteFile(recreate): %v", err)
	}
	log.waitForOKContent(t, internalSceneB)
}

func TestStatPollDetectsChmodUnreadableThenRestored(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission checks are meaningless as root")
	}
	path, file := newInternalScene(t, internalSceneA)
	log := &stateLog{}
	startInternalWatcher(t, file, log, func() (fsWatcher, error) { return inertFSWatcher(), nil }, slog.New(&captureHandler{}))
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) }) //nolint:gosec // G302: restores a readable test-file mode

	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatalf("Chmod(000): %v", err)
	}
	log.waitFor(t, func(s State) bool { return s.Status == StatusInvalid })

	if err := os.Chmod(path, 0o644); err != nil { //nolint:gosec // G302: restores a readable test-file mode
		t.Fatalf("Chmod(644): %v", err)
	}
	log.waitForOKContent(t, internalSceneA)
}

func TestFSNotifyConstructorErrorLogsWarnAndDegradesToStatPoll(t *testing.T) {
	path, file := newInternalScene(t, internalSceneA)
	log := &stateLog{}
	handler := &captureHandler{}
	factory := func() (fsWatcher, error) { return nil, errors.New("create failed") }
	startInternalWatcher(t, file, log, factory, slog.New(handler))

	if got := handler.warningCount(); got < 1 {
		t.Fatalf("warnings = %d, want at least 1", got)
	}
	if err := os.WriteFile(path, []byte(internalSceneB), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	log.waitForOKContent(t, internalSceneB)
}

func TestFSNotifyAddErrorLogsWarnClosesHandleAndDegradesToStatPoll(t *testing.T) {
	path, file := newInternalScene(t, internalSceneA)
	log := &stateLog{}
	handler := &captureHandler{}
	fake := &fakeFSWatcher{addErr: errors.New("add failed")}
	startInternalWatcher(t, file, log, func() (fsWatcher, error) { return fake, nil }, slog.New(handler))

	if got := handler.warningCount(); got < 1 {
		t.Fatalf("warnings = %d, want at least 1", got)
	}
	if got := fake.closed.Load(); got != 1 {
		t.Fatalf("fsnotify handle Close calls = %d, want 1", got)
	}
	if err := os.WriteFile(path, []byte(internalSceneB), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	log.waitForOKContent(t, internalSceneB)
}

func TestFSNotifyRuntimeErrorTriggersCoalescedReload(t *testing.T) {
	path, file := newInternalScene(t, internalSceneA)
	log := &stateLog{}
	handler := &captureHandler{}
	fake := &fakeFSWatcher{errs: make(chan error, 1)}
	startInternalWatcher(t, file, log, func() (fsWatcher, error) { return fake, nil }, slog.New(handler),
		WithPollInterval(time.Hour))

	if err := os.WriteFile(path, []byte(internalSceneB), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	fake.errs <- fsnotify.ErrEventOverflow

	log.waitForOKContent(t, internalSceneB)
	if got := handler.warningCount(); got < 1 {
		t.Fatalf("warnings = %d, want at least 1", got)
	}
}

func TestFSNotifyChannelCloseWarnsOnceAndDegradesWithoutSpin(t *testing.T) {
	path, file := newInternalScene(t, internalSceneA)
	log := &stateLog{}
	handler := &captureHandler{}
	fake := &fakeFSWatcher{events: make(chan fsnotify.Event), errs: make(chan error)}
	startInternalWatcher(t, file, log, func() (fsWatcher, error) { return fake, nil }, slog.New(handler))

	close(fake.events)
	close(fake.errs)
	time.Sleep(internalQuietWindow)

	if got := handler.warningCount(); got != 1 {
		t.Fatalf("warnings = %d, want exactly 1", got)
	}
	if err := os.WriteFile(path, []byte(internalSceneB), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	log.waitForOKContent(t, internalSceneB)
	if got := handler.warningCount(); got != 1 {
		t.Fatalf("warnings after degrade = %d, want exactly 1", got)
	}
}

func waitForAtomicCount(t *testing.T, count *atomic.Int32, want int32) {
	t.Helper()
	deadline := time.Now().Add(internalWaitTimeout)
	for count.Load() < want {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for callback count >= %d (got %d)", want, count.Load())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestPathWatcherFailedFSNotifyDegradesToPolling(t *testing.T) {
	for _, tc := range []struct {
		name    string
		factory func(closed *atomic.Int32) func() (fsWatcher, error)
		wantCl  int32
	}{
		{
			name: "constructor error",
			factory: func(_ *atomic.Int32) func() (fsWatcher, error) {
				return func() (fsWatcher, error) { return nil, errors.New("boom") }
			},
			wantCl: 0,
		},
		{
			name: "add error",
			factory: func(_ *atomic.Int32) func() (fsWatcher, error) {
				fake := &fakeFSWatcher{addErr: errors.New("add failed")}
				return func() (fsWatcher, error) { return fake, nil }
			},
			wantCl: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "notes.json")
			handler := &captureHandler{}
			var calls atomic.Int32

			var closed atomic.Int32
			var fake *fakeFSWatcher
			factory := tc.factory(&closed)
			if tc.name == "add error" {
				f, _ := factory()
				fake = f.(*fakeFSWatcher)
				factory = func() (fsWatcher, error) { return fake, nil }
			}

			w := StartPathWatcher(
				context.Background(),
				target,
				func() { calls.Add(1) },
				WithPollInterval(internalPollInterval),
				WithCoalesceDelay(internalCoalesceDelay),
				WithLogger(slog.New(handler)),
				withFSWatcherFactory(factory),
			)
			t.Cleanup(w.Close)

			if got := handler.warningCount(); got < 1 {
				t.Fatalf("warnings = %d, want >= 1", got)
			}
			if fake != nil && fake.closed.Load() != tc.wantCl {
				t.Fatalf("fsnotify Close calls = %d, want %d", fake.closed.Load(), tc.wantCl)
			}

			if err := os.WriteFile(target, []byte(`{"v":1}`), 0o600); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}
			waitForAtomicCount(t, &calls, 1)
		})
	}
}

func TestPathWatcherPollingDetectsCreateModifyAndRemove(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "notes.json")
	var calls atomic.Int32

	w := StartPathWatcher(
		context.Background(),
		target,
		func() { calls.Add(1) },
		WithPollInterval(internalPollInterval),
		WithCoalesceDelay(internalCoalesceDelay),
		withFSWatcherFactory(func() (fsWatcher, error) { return inertFSWatcher(), nil }),
	)
	t.Cleanup(w.Close)

	if err := os.WriteFile(target, []byte(`{"v":1}`), 0o600); err != nil {
		t.Fatalf("WriteFile(create): %v", err)
	}
	waitForAtomicCount(t, &calls, 1)
	afterCreate := calls.Load()

	if err := os.WriteFile(target, []byte(`{"v":22}`), 0o600); err != nil {
		t.Fatalf("WriteFile(modify): %v", err)
	}
	waitForAtomicCount(t, &calls, afterCreate+1)
	afterModify := calls.Load()

	if err := os.Remove(target); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	waitForAtomicCount(t, &calls, afterModify+1)
}
