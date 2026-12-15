package sync

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/fsnotify/fsnotify"
)

const (
	DefaultCoalesceDelay = 75 * time.Millisecond
	DefaultPollInterval  = 500 * time.Millisecond
)

const fsnotifyReloadOps = fsnotify.Write | fsnotify.Create | fsnotify.Rename | fsnotify.Remove | fsnotify.Chmod

type WatcherOption func(*watcherConfig)

type watcherConfig struct {
	coalesceDelay time.Duration
	pollInterval  time.Duration
	logger        *slog.Logger
	newFSWatcher  func() (fsWatcher, error)
}

// WithCoalesceDelay ignores d <= 0.
func WithCoalesceDelay(d time.Duration) WatcherOption {
	return func(cfg *watcherConfig) {
		if d > 0 {
			cfg.coalesceDelay = d
		}
	}
}

// WithPollInterval ignores d <= 0.
func WithPollInterval(d time.Duration) WatcherOption {
	return func(cfg *watcherConfig) {
		if d > 0 {
			cfg.pollInterval = d
		}
	}
}

// WithLogger maps nil to a discard logger.
func WithLogger(logger *slog.Logger) WatcherOption {
	return func(cfg *watcherConfig) {
		if logger == nil {
			logger = slog.New(slog.DiscardHandler)
		}
		cfg.logger = logger
	}
}

func withFSWatcherFactory(factory func() (fsWatcher, error)) WatcherOption {
	return func(cfg *watcherConfig) {
		cfg.newFSWatcher = factory
	}
}

func defaultWatcherConfig() watcherConfig {
	return watcherConfig{
		coalesceDelay: DefaultCoalesceDelay,
		pollInterval:  DefaultPollInterval,
		logger:        slog.New(slog.DiscardHandler),
		newFSWatcher:  newFSNotifyWatcher,
	}
}

// fsWatcher is the subset of *fsnotify.Watcher used by the watcher.
type fsWatcher interface {
	Add(name string) error
	Events() <-chan fsnotify.Event
	Errors() <-chan error
	Close() error
}

// fsnotifyWatcher adapts *fsnotify.Watcher, whose Events and Errors are fields.
type fsnotifyWatcher struct {
	watcher *fsnotify.Watcher
}

func newFSNotifyWatcher() (fsWatcher, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	return &fsnotifyWatcher{watcher: w}, nil
}

func (w *fsnotifyWatcher) Add(name string) error {
	return w.watcher.Add(name)
}

func (w *fsnotifyWatcher) Events() <-chan fsnotify.Event {
	return w.watcher.Events
}

func (w *fsnotifyWatcher) Errors() <-chan error {
	return w.watcher.Errors
}

func (w *fsnotifyWatcher) Close() error {
	return w.watcher.Close()
}

type fileStat struct {
	exists  bool
	modTime time.Time
	size    int64
	mode    os.FileMode
	errText string
}

func statTarget(path string) fileStat {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return fileStat{}
	}
	if err != nil {
		return fileStat{errText: err.Error()}
	}
	return fileStat{exists: true, modTime: info.ModTime(), size: info.Size(), mode: info.Mode()}
}

func (s fileStat) changedFrom(other fileStat) bool {
	return s.exists != other.exists ||
		!s.modTime.Equal(other.modTime) ||
		s.size != other.size ||
		s.mode != other.mode ||
		s.errText != other.errText
}

func isRelevantEvent(ev fsnotify.Event, baseName string) bool {
	if IsTempFile(ev.Name) || filepath.Base(ev.Name) != baseName {
		return false
	}
	return ev.Op&fsnotifyReloadOps != 0
}

func openFSWatcher(cfg watcherConfig, dir string) (fsWatcher, error) {
	fw, err := cfg.newFSWatcher()
	if err != nil {
		return nil, err
	}
	if err := fw.Add(dir); err != nil {
		_ = fw.Close()
		return nil, err
	}
	return fw, nil
}

type watchLoop struct {
	ctx           context.Context
	target        string
	baseName      string
	onChange      func()
	cfg           watcherConfig
	fsw           fsWatcher
	lastStat      fileStat
	pollTicker    *time.Ticker
	coalesceTimer *time.Timer
	coalesceArmed bool
}

func (l *watchLoop) run() {
	l.pollTicker = time.NewTicker(l.cfg.pollInterval)
	for {
		var fsEvents <-chan fsnotify.Event
		var fsErrors <-chan error
		if l.fsw != nil {
			fsEvents = l.fsw.Events()
			fsErrors = l.fsw.Errors()
		}
		var coalesce <-chan time.Time
		if l.coalesceArmed {
			coalesce = l.coalesceTimer.C
		}

		select {
		case <-l.ctx.Done():
			l.stop()
			return
		case ev, ok := <-fsEvents:
			if !ok {
				l.degradeToPoll("events channel closed")
				continue
			}
			l.handleFSEvent(ev)
		case err, ok := <-fsErrors:
			if !ok {
				l.degradeToPoll("errors channel closed")
				continue
			}
			l.handleFSError(err)
		case <-l.pollTicker.C:
			l.handlePollTick()
		case <-coalesce:
			l.fire()
		}
	}
}

func (l *watchLoop) handleFSEvent(ev fsnotify.Event) {
	if isRelevantEvent(ev, l.baseName) {
		l.armCoalesce()
	}
}

func (l *watchLoop) handleFSError(err error) {
	l.cfg.logger.Warn("fsnotify error; scheduling reload", "error", err)
	l.armCoalesce()
}

func (l *watchLoop) handlePollTick() {
	if l.coalesceArmed {
		return
	}
	if statTarget(l.target).changedFrom(l.lastStat) {
		l.armCoalesce()
	}
}

func (l *watchLoop) armCoalesce() {
	// Go 1.23+ timers: Reset discards any unreceived tick, so no drain is needed.
	if l.coalesceTimer == nil {
		l.coalesceTimer = time.NewTimer(l.cfg.coalesceDelay)
	} else {
		l.coalesceTimer.Reset(l.cfg.coalesceDelay)
	}
	l.coalesceArmed = true
}

func (l *watchLoop) fire() {
	l.coalesceArmed = false
	l.lastStat = statTarget(l.target)
	if l.ctx.Err() == nil && l.onChange != nil {
		l.onChange()
	}
}

func (l *watchLoop) degradeToPoll(reason string) {
	l.cfg.logger.Warn("fsnotify stopped; falling back to stat polling", "reason", reason)
	_ = l.fsw.Close()
	l.fsw = nil
}

func (l *watchLoop) stop() {
	l.pollTicker.Stop()
	if l.coalesceTimer != nil {
		l.coalesceTimer.Stop()
	}
	if l.fsw != nil {
		_ = l.fsw.Close()
	}
}

type Watcher struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// StartPathWatcher watches target for path changes, coalescing events and
// degrading to stat-poll if fsnotify fails. onChange runs on the watcher
// goroutine and must not block.
func StartPathWatcher(ctx context.Context, target string, onChange func(), opts ...WatcherOption) *Watcher {
	if target == "" {
		panic("sync: StartPathWatcher requires a non-empty target")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cfg := defaultWatcherConfig()
	for _, opt := range opts {
		opt(&cfg)
	}

	clean := filepath.Clean(target)
	dir := filepath.Dir(clean)
	fsw, err := openFSWatcher(cfg, dir)
	if err != nil {
		cfg.logger.Warn("fsnotify unavailable; falling back to stat polling", "dir", dir, "error", err)
	}

	loopCtx, cancel := context.WithCancel(ctx)
	loop := &watchLoop{
		ctx:      loopCtx,
		target:   clean,
		baseName: filepath.Base(clean),
		onChange: onChange,
		cfg:      cfg,
		fsw:      fsw,
		lastStat: statTarget(clean),
	}
	w := &Watcher{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(w.done)
		defer cancel()
		loop.run()
	}()
	return w
}

// StartWatcher panics on a nil file and degrades to stat-poll if fsnotify fails.
// onChange runs on the watcher goroutine and must not block.
func StartWatcher(ctx context.Context, file *File, onChange func(State), opts ...WatcherOption) *Watcher {
	if file == nil {
		panic("sync: StartWatcher requires a non-nil file")
	}
	return StartPathWatcher(ctx, file.TargetPath(), func() {
		state, changed := file.ReloadFromDisk()
		if changed && onChange != nil {
			onChange(state)
		}
	}, opts...)
}

func (w *Watcher) Close() {
	w.cancel()
	w.Wait()
}

func (w *Watcher) Wait() {
	<-w.done
}
