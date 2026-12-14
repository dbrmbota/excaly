package session_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/dbrmbota/excaly/internal/paths"
	"github.com/dbrmbota/excaly/internal/session"
)

func setupRegistry(t *testing.T) (*session.Registry, string, string) {
	t.Helper()
	return setupRegistryWithClient(t, nil)
}

func setupRegistryWithClient(t *testing.T, client *session.Client) (*session.Registry, string, string) {
	t.Helper()
	dir := t.TempDir()
	cache := filepath.Join(dir, "cache")
	t.Setenv("EXCALY_CACHE_DIR", cache)
	scene := filepath.Join(dir, "scene.excalidraw")
	if err := os.WriteFile(scene, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	canonical, err := paths.Resolve(scene)
	if err != nil {
		t.Fatalf("paths.Resolve(): %v", err)
	}
	reg, err := session.NewRegistryWithClient(client)
	if err != nil {
		t.Fatalf("NewRegistryWithClient(): %v", err)
	}
	return reg, scene, canonical
}

func inodeOf(t *testing.T, path string) uint64 {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("stat type %T, want *syscall.Stat_t", info.Sys())
	}
	return stat.Ino
}

func modeOf(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func readDescFile(t *testing.T, path string) session.Descriptor {
	t.Helper()
	data, err := os.ReadFile(path) //nolint:gosec // G304: test-owned descriptor path
	if err != nil {
		t.Fatal(err)
	}
	var desc session.Descriptor
	if err := json.Unmarshal(data, &desc); err != nil {
		t.Fatalf("decode descriptor %q: %v", data, err)
	}
	return desc
}

func writeDescManual(t *testing.T, reg *session.Registry, canonical string, desc session.Descriptor) string {
	t.Helper()
	if err := os.MkdirAll(reg.SessionsDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	path := reg.DescriptorPath(canonical)
	data, err := json.Marshal(desc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func deadAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

func startStub(stub *stubControl, addr string) session.StartFunc {
	return func(canonical string) (session.Descriptor, error) {
		return makeDesc(canonical, addr, stub.token), nil
	}
}

func TestAcquireFreshWritesDescriptorThenReleaseTruncatesInPlace(t *testing.T) {
	reg, scene, canonical := setupRegistry(t)
	stub, addr := newStubControl(t, canonical)

	result, err := reg.Acquire(t.Context(), scene, startStub(stub, addr))
	if err != nil {
		t.Fatalf("Acquire(): %v", err)
	}
	if result.Reused {
		t.Error("Acquire() Reused = true, want false")
	}
	if result.Descriptor.FilePath != canonical || result.Descriptor.Token != stub.token {
		t.Errorf("Descriptor = %+v, want canonical %q token %q", result.Descriptor, canonical, stub.token)
	}
	path := reg.DescriptorPath(canonical)
	if got := modeOf(t, path); got != 0o600 {
		t.Errorf("descriptor mode = %o, want 600", got)
	}
	if got := modeOf(t, reg.SessionsDir()); got != 0o700 {
		t.Errorf("sessions dir mode = %o, want 700", got)
	}
	if stored := readDescFile(t, path); stored.Token != stub.token || stored.PID != os.Getpid() {
		t.Errorf("stored descriptor = %+v", stored)
	}
	ino := inodeOf(t, path)

	if err := result.Release(); err != nil {
		t.Fatalf("Release(): %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != 0 {
		t.Errorf("descriptor size after Release = %d, want 0", info.Size())
	}
	if got := inodeOf(t, path); got != ino {
		t.Errorf("inode changed on Release: %d -> %d, want stable", ino, got)
	}
	if err := result.Release(); err != nil {
		t.Errorf("second Release() = %v, want nil (idempotent)", err)
	}
}

func TestAcquireReusesHealthyAndReleaseChecksToken(t *testing.T) {
	reg, scene, canonical := setupRegistry(t)
	stub, addr := newStubControl(t, canonical)
	stub.setTabs(2)

	first, err := reg.Acquire(t.Context(), scene, startStub(stub, addr))
	if err != nil {
		t.Fatalf("first Acquire(): %v", err)
	}

	var startCalls atomic.Int32
	second, err := reg.Acquire(t.Context(), scene, func(c string) (session.Descriptor, error) {
		startCalls.Add(1)
		return makeDesc(c, addr, stub.token), nil
	})
	if err != nil {
		t.Fatalf("second Acquire(): %v", err)
	}
	if !second.Reused {
		t.Error("second Acquire() Reused = false, want true")
	}
	if startCalls.Load() != 0 {
		t.Errorf("startFn called %d times on reuse, want 0", startCalls.Load())
	}
	if second.Health.Tabs != 2 || second.Health.FilePath != canonical {
		t.Errorf("reused Health = %+v, want tabs 2 filePath canonical", second.Health)
	}

	// Overwriting with a different token makes both releases no-ops.
	other := makeDesc(canonical, addr, "other-token")
	path := writeDescManual(t, reg, canonical, other)
	if err := second.Release(); err != nil {
		t.Fatalf("Release() with mismatched token: %v", err)
	}
	if stored := readDescFile(t, path); stored.Token != "other-token" {
		t.Errorf("descriptor after mismatched Release token = %q, want other-token untouched", stored.Token)
	}
	if err := first.Release(); err != nil {
		t.Fatalf("first Release(): %v", err)
	}
	if stored := readDescFile(t, path); stored.Token != "other-token" {
		t.Errorf("descriptor after first Release token = %q, want other-token untouched", stored.Token)
	}
}

func TestAcquireRecoversStaleAndInvalidDescriptors(t *testing.T) {
	reg, scene, canonical := setupRegistry(t)
	stub, addr := newStubControl(t, canonical)

	stale := makeDesc(canonical, deadAddr(t), "dead-token")
	path := writeDescManual(t, reg, canonical, stale)
	ino := inodeOf(t, path)

	result, err := reg.Acquire(t.Context(), scene, startStub(stub, addr))
	if err != nil {
		t.Fatalf("Acquire(stale): %v", err)
	}
	if result.Reused {
		t.Error("Acquire(stale) Reused = true, want false")
	}
	if got := inodeOf(t, path); got != ino {
		t.Errorf("inode changed on stale overwrite: %d -> %d, want stable", ino, got)
	}
	if stored := readDescFile(t, path); stored.Token != stub.token {
		t.Errorf("stored token = %q, want fresh stub token", stored.Token)
	}
	_ = result.Release()

	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err = reg.Acquire(t.Context(), scene, startStub(stub, addr))
	if err != nil {
		t.Fatalf("Acquire(invalid): %v", err)
	}
	if result.Reused {
		t.Error("Acquire(invalid) Reused = true, want false")
	}
	_ = result.Release()
}

func TestLookupMissingStaleAndHealthy(t *testing.T) {
	reg, scene, canonical := setupRegistry(t)

	// Missing: ErrNotFound, and nothing created on disk.
	if _, _, err := reg.Lookup(t.Context(), scene); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("Lookup(missing) error = %v, want ErrNotFound", err)
	}
	if _, err := os.Lstat(reg.SessionsDir()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("sessions dir exists (%v) after read-only Lookup on missing session", err)
	}

	stub, addr := newStubControl(t, canonical)
	result, err := reg.Acquire(t.Context(), scene, startStub(stub, addr))
	if err != nil {
		t.Fatalf("Acquire(): %v", err)
	}
	defer func() { _ = result.Release() }()

	desc, health, err := reg.Lookup(t.Context(), scene)
	if err != nil {
		t.Fatalf("Lookup(healthy): %v", err)
	}
	if desc.Token != stub.token || health.Status != "ok" || health.FilePath != canonical {
		t.Errorf("Lookup = desc %+v health %+v", desc, health)
	}

	// Same descriptor, but health now reports a different file: stale.
	stub.setHealthFilePath(filepath.Join(canonical + "-other"))
	if _, _, err := reg.Lookup(t.Context(), scene); !errors.Is(err, session.ErrStale) {
		t.Fatalf("Lookup(mismatched health) error = %v, want ErrStale", err)
	}
}

func TestClearStale(t *testing.T) {
	reg, scene, canonical := setupRegistry(t)
	stub, addr := newStubControl(t, canonical)

	if err := reg.ClearStale(t.Context(), scene); err != nil {
		t.Fatalf("ClearStale(missing) = %v, want nil", err)
	}
	if _, err := os.Lstat(reg.SessionsDir()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("ClearStale(missing) created sessions dir (%v)", err)
	}

	path := writeDescManual(t, reg, canonical, makeDesc(canonical, deadAddr(t), "dead"))
	if err := reg.ClearStale(t.Context(), scene); err != nil {
		t.Fatalf("ClearStale(dead): %v", err)
	}
	if info, err := os.Stat(path); err != nil || info.Size() != 0 {
		t.Errorf("after ClearStale(dead) size/err = %v/%v, want 0/nil", info, err)
	}

	live := makeDesc(canonical, addr, stub.token)
	data, _ := json.Marshal(live)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := reg.ClearStale(t.Context(), scene); err != nil {
		t.Fatalf("ClearStale(healthy): %v", err)
	}
	if stored := readDescFile(t, path); stored.Token != stub.token {
		t.Errorf("healthy descriptor truncated by ClearStale, token = %q", stored.Token)
	}
}

func TestReadDescriptorEmptyAndMissing(t *testing.T) {
	reg, _, canonical := setupRegistry(t)
	if _, err := reg.ReadDescriptor(t.Context(), canonical); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("ReadDescriptor(missing) error = %v, want ErrNotFound", err)
	}
	if _, err := os.Lstat(reg.SessionsDir()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("ReadDescriptor(missing) created sessions dir (%v)", err)
	}

	path := writeDescManual(t, reg, canonical, makeDesc(canonical, deadAddr(t), "x"))
	if err := os.Truncate(path, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.ReadDescriptor(t.Context(), canonical); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("ReadDescriptor(empty) error = %v, want ErrNotFound", err)
	}
}

func TestWaitForExitRequiresHealthFailureAndDescriptorChange(t *testing.T) {
	reg, scene, canonical := setupRegistry(t)
	stub, addr := newStubControl(t, canonical)
	result, err := reg.Acquire(t.Context(), scene, startStub(stub, addr))
	if err != nil {
		t.Fatalf("Acquire(): %v", err)
	}
	desc := result.Descriptor

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- reg.WaitForExit(ctx, canonical, desc) }()

	// Still healthy and descriptor present: must not exit.
	select {
	case err := <-done:
		t.Fatalf("WaitForExit exited early: %v", err)
	case <-time.After(150 * time.Millisecond):
	}

	// Health fails (server gone) but descriptor still ours: must not exit yet.
	stub.srvClose()
	select {
	case err := <-done:
		t.Fatalf("WaitForExit exited on health failure alone: %v", err)
	case <-time.After(200 * time.Millisecond):
	}

	if err := result.Release(); err != nil {
		t.Fatalf("Release(): %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("WaitForExit() = %v, want nil", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("WaitForExit did not return after health failure + Release")
	}
}

func TestWaitForExitDifferentTokenAndTimeout(t *testing.T) {
	reg, scene, canonical := setupRegistry(t)
	stub, addr := newStubControl(t, canonical)
	result, err := reg.Acquire(t.Context(), scene, startStub(stub, addr))
	if err != nil {
		t.Fatalf("Acquire(): %v", err)
	}
	defer func() { _ = result.Release() }()
	desc := result.Descriptor

	// Timeout while healthy.
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	if err := reg.WaitForExit(ctx, canonical, desc); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("WaitForExit(healthy) error = %v, want DeadlineExceeded", err)
	}

	stub.srvClose()
	writeDescManual(t, reg, canonical, makeDesc(canonical, addr, "replacement"))
	ctx2, cancel2 := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel2()
	if err := reg.WaitForExit(ctx2, canonical, desc); err != nil {
		t.Fatalf("WaitForExit(different token, dead health) = %v, want nil", err)
	}
}

func TestAcquireLockSerializesConcurrentStart(t *testing.T) {
	reg, scene, canonical := setupRegistry(t)
	stub, addr := newStubControl(t, canonical)

	entered := make(chan struct{})
	proceed := make(chan struct{})
	var once sync.Once
	firstDone := make(chan error, 1)
	go func() {
		_, err := reg.Acquire(t.Context(), scene, func(c string) (session.Descriptor, error) {
			once.Do(func() { close(entered) })
			<-proceed
			return makeDesc(c, addr, stub.token), nil
		})
		firstDone <- err
	}()
	<-entered

	var secondStarts atomic.Int32
	secondDone := make(chan session.AcquireResult, 1)
	secondErr := make(chan error, 1)
	go func() {
		res, err := reg.Acquire(t.Context(), scene, func(c string) (session.Descriptor, error) {
			secondStarts.Add(1)
			return makeDesc(c, addr, stub.token), nil
		})
		if err != nil {
			secondErr <- err
			return
		}
		secondDone <- res
	}()

	select {
	case <-secondDone:
		t.Fatal("second Acquire returned while first still held the lock in startFn")
	case err := <-secondErr:
		t.Fatalf("second Acquire errored while waiting for lock: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if secondStarts.Load() != 0 {
		t.Fatalf("second startFn entered %d times while lock held, want 0", secondStarts.Load())
	}

	close(proceed)
	if err := <-firstDone; err != nil {
		t.Fatalf("first Acquire(): %v", err)
	}
	select {
	case res := <-secondDone:
		if !res.Reused {
			t.Error("second Acquire after first = not reused, want reused healthy")
		}
		_ = res.Release()
	case err := <-secondErr:
		t.Fatalf("second Acquire(): %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("second Acquire did not finish after first released lock")
	}
}

func TestAcquireLockContextCancel(t *testing.T) {
	reg, scene, canonical := setupRegistry(t)
	stub, addr := newStubControl(t, canonical)

	entered := make(chan struct{})
	proceed := make(chan struct{})
	var once sync.Once
	firstDone := make(chan error, 1)
	go func() {
		_, err := reg.Acquire(t.Context(), scene, func(c string) (session.Descriptor, error) {
			once.Do(func() { close(entered) })
			<-proceed
			return makeDesc(c, addr, stub.token), nil
		})
		firstDone <- err
	}()
	<-entered
	defer func() {
		close(proceed)
		if err := <-firstDone; err != nil {
			t.Errorf("blocked Acquire: %v", err)
		}
	}()

	ctx, cancel := context.WithCancel(t.Context())
	errCh := make(chan error, 1)
	go func() {
		_, err := reg.Acquire(ctx, scene, startStub(stub, addr))
		errCh <- err
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled Acquire error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled Acquire did not return")
	}
}

func TestPermissionsAutoTightenAndSymlinkRejection(t *testing.T) {
	reg, scene, canonical := setupRegistry(t)
	stub, addr := newStubControl(t, canonical)

	if err := os.MkdirAll(reg.SessionsDir(), 0o755); err != nil { //nolint:gosec // G301: test intentionally creates a loose dir
		t.Fatal(err)
	}
	if err := os.Chmod(reg.SessionsDir(), 0o755); err != nil { //nolint:gosec // G302: test intentionally loosens the dir
		t.Fatal(err)
	}
	path := reg.DescriptorPath(canonical)
	if err := os.WriteFile(path, []byte("garbage"), 0o644); err != nil { //nolint:gosec // G306: test intentionally creates a loose file
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil { //nolint:gosec // G302: test intentionally loosens the file
		t.Fatal(err)
	}

	result, err := reg.Acquire(t.Context(), scene, startStub(stub, addr))
	if err != nil {
		t.Fatalf("Acquire(loose modes): %v", err)
	}
	if got := modeOf(t, reg.SessionsDir()); got != 0o700 {
		t.Errorf("sessions dir mode after Acquire = %o, want 700 (auto-tightened)", got)
	}
	if got := modeOf(t, path); got != 0o600 {
		t.Errorf("descriptor mode after Acquire = %o, want 600 (auto-tightened)", got)
	}
	_ = result.Release()

	// Symlinked descriptor: Acquire must refuse, target must stay untouched.
	target := filepath.Join(filepath.Dir(scene), "target.json")
	if err := os.WriteFile(target, []byte("precious"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Acquire(t.Context(), scene, startStub(stub, addr)); err == nil {
		t.Error("Acquire(symlink descriptor) error = nil, want error")
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "precious" { //nolint:gosec // G304: test reads its own target file
		t.Errorf("symlink target after Acquire = %q, %v; want untouched", data, err)
	}
	if _, _, err := reg.Lookup(t.Context(), scene); !errors.Is(err, session.ErrStale) {
		t.Errorf("Lookup(symlink descriptor) error = %v, want ErrStale", err)
	}
}

func TestAcquireRejectsSymlinkedSessionsDir(t *testing.T) {
	reg, scene, canonical := setupRegistry(t)
	stub, addr := newStubControl(t, canonical)

	realDir := filepath.Join(filepath.Dir(scene), "real-sessions")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Dir(reg.SessionsDir())
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realDir, reg.SessionsDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Acquire(t.Context(), scene, startStub(stub, addr)); err == nil {
		t.Error("Acquire(symlinked sessions dir) error = nil, want error")
	}
	if entries, err := os.ReadDir(realDir); err != nil || len(entries) != 0 {
		t.Errorf("real sessions dir entries = %v, %v; want untouched empty", entries, err)
	}
	_ = canonical
}

func TestDescriptorFileNameIsSHA256Hex(t *testing.T) {
	reg, _, canonical := setupRegistry(t)
	name := filepath.Base(reg.DescriptorPath(canonical))
	if !strings.HasSuffix(name, ".json") || len(name) != 64+len(".json") {
		t.Fatalf("descriptor name = %q, want 64 hex chars + .json", name)
	}
	if got, want := strings.TrimSuffix(name, ".json"), paths.Hash(canonical); got != want {
		t.Errorf("descriptor hash = %q, want %q", got, want)
	}
}
