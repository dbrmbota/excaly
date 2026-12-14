package headless

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	helperModeEnv      = "EXCALY_HEADLESS_TEST_HELPER"
	helperMarkerEnv    = "EXCALY_HEADLESS_TEST_MARKER"
	helperPIDFileEnv   = "EXCALY_HEADLESS_TEST_PID_FILE"
	processTestTimeout = 5 * time.Second
)

func TestHelperProcess(t *testing.T) {
	mode := os.Getenv(helperModeEnv)
	if mode == "" {
		return
	}

	writeReady := func() {
		f := os.NewFile(3, "ready")
		_, _ = f.Write([]byte("R"))
		_ = f.Close()
	}

	switch mode {
	case "exit0":
		_, _ = os.Stdout.WriteString("noisy child stdout\n")
		_, _ = os.Stderr.WriteString("noisy child stderr\n")
		syscall.Exit(0)
	case "exit1":
		os.Exit(1)
	case "term-clean":
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGTERM)
		writeReady()
		<-sigCh
		if marker := os.Getenv(helperMarkerEnv); marker != "" {
			_ = os.WriteFile(marker, []byte("term"), 0o600) //nolint:gosec // G703: test helper path from test env
		}
		syscall.Exit(0)
	case "ignore-term":
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGTERM)
		writeReady()
		for {
			<-sigCh
		}
	case "spawn-survivor":
		r, w, err := os.Pipe()
		if err != nil {
			os.Exit(2)
		}
		child := exec.Command(os.Args[0], "-test.run=^TestHelperProcess$") //nolint:gosec // G204: re-exec test helper
		child.Env = append(os.Environ(), helperModeEnv+"=survivor-child")
		child.ExtraFiles = []*os.File{w}
		if err := child.Start(); err != nil {
			os.Exit(2)
		}
		_ = w.Close()
		if pidFile := os.Getenv(helperPIDFileEnv); pidFile != "" {
			_ = os.WriteFile(pidFile, []byte(strconv.Itoa(child.Process.Pid)), 0o600) //nolint:gosec // G703: test helper path from test env
		}
		var buf [1]byte
		_, _ = io.ReadFull(r, buf[:])
		_ = r.Close()
		writeReady()
		syscall.Exit(0)
	case "survivor-child":
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGTERM)
		writeReady()
		for {
			<-sigCh
		}
	default:
		runExecutorHelper(mode)
	}
}

func helperFactory(t *testing.T, mode string, extraEnv map[string]string) (commandFactory, *os.File, *[]string, *[]*exec.Cmd) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = r.Close()
		_ = w.Close()
	})

	var gotArgs []string
	var cmds []*exec.Cmd
	factory := func(name string, args ...string) *exec.Cmd {
		gotArgs = append([]string{name}, args...)
		cmd := exec.Command(os.Args[0], "-test.run=^TestHelperProcess$") //nolint:gosec // G204: re-exec test helper
		env := append(os.Environ(), helperModeEnv+"="+mode)
		for k, v := range extraEnv {
			env = append(env, k+"="+v)
		}
		cmd.Env = env
		cmd.ExtraFiles = []*os.File{w}
		cmds = append(cmds, cmd)
		return cmd
	}
	return factory, r, &gotArgs, &cmds
}

func waitReadyPipe(t *testing.T, r *os.File) {
	t.Helper()
	ch := make(chan error, 1)
	go func() {
		var buf [1]byte
		_, err := io.ReadFull(r, buf[:])
		ch <- err
	}()
	select {
	case err := <-ch:
		if err != nil {
			t.Fatalf("ready pipe: %v", err)
		}
	case <-time.After(processTestTimeout):
		t.Fatal("timed out waiting for helper process readiness")
	}
}

func extractProfileDir(t *testing.T, args []string) string {
	t.Helper()
	for _, arg := range args {
		if dir, ok := strings.CutPrefix(arg, "--user-data-dir="); ok {
			return dir
		}
	}
	t.Fatalf("missing --user-data-dir in args: %v", args)
	return ""
}

func requireAbsentPath(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Lstat(%q) = %v, want not exist", path, err)
	}
}

func TestBrowserProcessArgvProfileAndQuietStreams(t *testing.T) {
	authURL := "http://127.0.0.1:41234/?token=secret-token"
	browserBin := "/opt/browsers/Google Chrome"

	// Capture parent stdout/stderr to confirm child output is silenced.
	oldOut, oldErr := os.Stdout, os.Stderr
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout, os.Stderr = outW, errW
	defer func() {
		os.Stdout, os.Stderr = oldOut, oldErr
	}()

	var profileAtFactory string
	var gotCmd *exec.Cmd
	var gotName string
	var gotArgs []string
	factory := func(name string, args ...string) *exec.Cmd {
		gotName = name
		gotArgs = slices.Clone(args)
		profileAtFactory = extractProfileDir(t, args)
		if info, statErr := os.Stat(profileAtFactory); statErr != nil || !info.IsDir() {
			t.Errorf("profile dir %q missing before Start: %v", profileAtFactory, statErr)
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestHelperProcess$") //nolint:gosec // G204: re-exec test helper
		cmd.Env = append(os.Environ(), helperModeEnv+"=exit0")
		gotCmd = cmd
		return cmd
	}

	exitCh := make(chan error, 1)
	proc, err := startBrowserProcess(context.Background(), browserBin, authURL, factory, func(waitErr error) {
		exitCh <- waitErr
	})
	if err != nil {
		t.Fatalf("startBrowserProcess() error = %v", err)
	}

	select {
	case waitErr := <-exitCh:
		if waitErr != nil {
			t.Errorf("exit0 waitErr = %v, want nil", waitErr)
		}
	case <-time.After(processTestTimeout):
		t.Fatal("timed out waiting for exit0")
	}
	<-proc.Done()
	if err := proc.WaitErr(); err != nil {
		t.Errorf("WaitErr() = %v, want nil", err)
	}

	wantArgs := []string{
		"--headless",
		"--user-data-dir=" + profileAtFactory,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-background-networking",
		authURL,
	}
	if gotName != browserBin || !slices.Equal(gotArgs, wantArgs) {
		t.Errorf("command = (%q, %v), want (%q, %v)", gotName, gotArgs, browserBin, wantArgs)
	}
	if gotCmd.Stdin != nil || gotCmd.Stdout != nil || gotCmd.Stderr != nil {
		t.Errorf("child stdio streams must be nil")
	}

	sibling := filepath.Join(filepath.Dir(profileAtFactory), "keep-"+filepath.Base(profileAtFactory))
	if err := os.WriteFile(sibling, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(sibling) })

	if err := proc.stop(context.Background()); err != nil {
		t.Errorf("stop() error = %v", err)
	}
	requireAbsentPath(t, profileAtFactory)
	if data, err := os.ReadFile(sibling); err != nil || string(data) != "keep" { //nolint:gosec // G304: test-owned temp path
		t.Errorf("sibling file affected: %v, %q", err, string(data))
	}

	_ = outW.Close()
	_ = errW.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	gotOut, _ := io.ReadAll(outR)
	gotErr, _ := io.ReadAll(errR)
	_ = outR.Close()
	_ = errR.Close()
	if len(gotOut) != 0 || len(gotErr) != 0 {
		t.Errorf("child leaked output: stdout=%q stderr=%q", gotOut, gotErr)
	}
}

func TestBrowserProcessStartFailureAndNonZeroExit(t *testing.T) {
	tempRoot := t.TempDir()
	t.Setenv("TMPDIR", tempRoot)

	authURL := "http://127.0.0.1:45555/?token=super-secret-token"
	_, err := startBrowserProcess(context.Background(), filepath.Join(tempRoot, "missing-chrome"), authURL, nil, nil)
	if err == nil {
		t.Fatal("startBrowserProcess() succeeded, want error")
	}
	if strings.Contains(err.Error(), "super-secret-token") || strings.Contains(err.Error(), "--user-data-dir") {
		t.Errorf("start error leaked secret or argv: %v", err)
	}
	entries, err := os.ReadDir(tempRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("tempRoot not cleaned after Start failure: %v", entries)
	}

	factory, _, _, _ := helperFactory(t, "exit1", nil)
	proc, err := startBrowserProcess(context.Background(), "/fake/chrome", authURL, factory, nil)
	if err != nil {
		t.Fatalf("startBrowserProcess(exit1) error = %v", err)
	}
	select {
	case <-proc.Done():
	case <-time.After(processTestTimeout):
		t.Fatal("timed out waiting for exit1")
	}
	var exitErr *exec.ExitError
	if !errors.As(proc.WaitErr(), &exitErr) || exitErr.ExitCode() != 1 {
		t.Errorf("WaitErr() = %v, want ExitError(1)", proc.WaitErr())
	}
	if err := proc.stop(context.Background()); err != nil {
		t.Errorf("stop() error = %v", err)
	}
	requireAbsentPath(t, proc.profileDir)
}

func TestBrowserProcessGracefulTERM(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "term.marker")
	factory, readyR, _, cmds := helperFactory(t, "term-clean", map[string]string{helperMarkerEnv: marker})

	var exitCalls int
	var mu sync.Mutex
	proc, err := startBrowserProcess(context.Background(), "/fake/chrome", "http://127.0.0.1:1/?token=t", factory, func(error) {
		mu.Lock()
		exitCalls++
		mu.Unlock()
	})
	if err != nil {
		t.Fatalf("startBrowserProcess() error = %v", err)
	}
	_ = (*cmds)[0].ExtraFiles[0].Close()
	waitReadyPipe(t, readyR)

	start := time.Now()
	if err := proc.stop(context.Background()); err != nil {
		t.Fatalf("stop() error = %v", err)
	}
	elapsed := time.Since(start)
	if elapsed >= defaultStopGrace {
		t.Errorf("graceful TERM took %s, expected fast exit below %s", elapsed, defaultStopGrace)
	}
	if err := proc.WaitErr(); err != nil {
		t.Errorf("WaitErr() = %v, want clean exit 0 on SIGTERM", err)
	}

	data, err := os.ReadFile(marker) //nolint:gosec // G304: test-owned temp path
	if err != nil || string(data) != "term" {
		t.Errorf("marker = (%q, %v), want term", string(data), err)
	}
	if err := syscall.Kill(proc.pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("Kill(pid, 0) = %v, want ESRCH (reaped)", err)
	}
	requireAbsentPath(t, proc.profileDir)
	mu.Lock()
	gotCalls := exitCalls
	mu.Unlock()
	if gotCalls != 1 {
		t.Errorf("onExit calls = %d, want 1", gotCalls)
	}
}

func TestBrowserProcessIgnoredTERMKilledAfterGrace(t *testing.T) {
	factory, readyR, _, cmds := helperFactory(t, "ignore-term", nil)
	proc, err := startBrowserProcess(context.Background(), "/fake/chrome", "http://127.0.0.1:1/?token=t", factory, nil)
	if err != nil {
		t.Fatalf("startBrowserProcess() error = %v", err)
	}
	_ = (*cmds)[0].ExtraFiles[0].Close()
	waitReadyPipe(t, readyR)

	start := time.Now()
	if err := proc.stop(context.Background()); err != nil {
		t.Fatalf("stop() error = %v", err)
	}
	if elapsed := time.Since(start); elapsed < 200*time.Millisecond {
		t.Errorf("stop() returned too fast (%s), expected grace before KILL", elapsed)
	}
	if err := syscall.Kill(proc.pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("Kill(pid, 0) = %v, want ESRCH", err)
	}
	requireAbsentPath(t, proc.profileDir)
}

func TestBrowserProcessCanceledGraceSkipsWait(t *testing.T) {
	t.Run("canceled during grace", func(t *testing.T) {
		factory, readyR, _, cmds := helperFactory(t, "ignore-term", nil)
		proc, err := startBrowserProcess(context.Background(), "/fake/chrome", "http://127.0.0.1:1/?token=t", factory, nil)
		if err != nil {
			t.Fatalf("startBrowserProcess() error = %v", err)
		}
		_ = (*cmds)[0].ExtraFiles[0].Close()
		waitReadyPipe(t, readyR)

		ctx, cancel := context.WithCancel(context.Background())
		stopDone := make(chan error, 1)
		start := time.Now()
		go func() {
			stopDone <- proc.stop(ctx)
		}()
		time.Sleep(15 * time.Millisecond)
		cancel()

		select {
		case err := <-stopDone:
			if err != nil {
				t.Fatalf("stop() error = %v", err)
			}
		case <-time.After(processTestTimeout):
			t.Fatal("stop() did not return")
		}
		if elapsed := time.Since(start); elapsed >= 180*time.Millisecond {
			t.Errorf("canceled grace took %s, expected immediate KILL", elapsed)
		}
		if err := syscall.Kill(proc.pid, 0); !errors.Is(err, syscall.ESRCH) {
			t.Errorf("Kill(pid, 0) = %v, want ESRCH", err)
		}
		requireAbsentPath(t, proc.profileDir)
	})

	t.Run("already canceled skips grace", func(t *testing.T) {
		factory, readyR, _, cmds := helperFactory(t, "ignore-term", nil)
		proc, err := startBrowserProcess(context.Background(), "/fake/chrome", "http://127.0.0.1:1/?token=t", factory, nil)
		if err != nil {
			t.Fatalf("startBrowserProcess() error = %v", err)
		}
		_ = (*cmds)[0].ExtraFiles[0].Close()
		waitReadyPipe(t, readyR)

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		start := time.Now()
		if err := proc.stop(ctx); err != nil {
			t.Fatalf("stop() error = %v", err)
		}
		if elapsed := time.Since(start); elapsed >= 150*time.Millisecond {
			t.Errorf("already-canceled stop() took %s, expected zero grace", elapsed)
		}
		requireAbsentPath(t, proc.profileDir)
	})
}

func TestBrowserProcessKillsSurvivingGroupMemberAfterLeaderExit(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "survivor.pid")
	factory, readyR, _, cmds := helperFactory(t, "spawn-survivor", map[string]string{helperPIDFileEnv: pidFile})
	proc, err := startBrowserProcess(context.Background(), "/fake/chrome", "http://127.0.0.1:1/?token=t", factory, nil)
	if err != nil {
		t.Fatalf("startBrowserProcess() error = %v", err)
	}
	_ = (*cmds)[0].ExtraFiles[0].Close()
	waitReadyPipe(t, readyR)

	select {
	case <-proc.Done():
	case <-time.After(processTestTimeout):
		t.Fatal("leader did not exit")
	}

	rawPID, err := os.ReadFile(pidFile) //nolint:gosec // G304: test-owned temp path
	if err != nil {
		t.Fatalf("read survivor pid: %v", err)
	}
	survivorPID, err := strconv.Atoi(strings.TrimSpace(string(rawPID)))
	if err != nil || survivorPID <= 0 {
		t.Fatalf("invalid survivor pid %q: %v", string(rawPID), err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(survivorPID, syscall.SIGKILL)
	})

	if err := syscall.Kill(survivorPID, 0); err != nil {
		t.Fatalf("expected survivor pid %d to still be alive: %v", survivorPID, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := proc.stop(ctx); err != nil {
		t.Fatalf("stop() error = %v", err)
	}

	deadline := time.Now().Add(processTestTimeout)
	for {
		err := syscall.Kill(survivorPID, 0)
		if errors.Is(err, syscall.ESRCH) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("survivor pid %d still alive after group kill: %v", survivorPID, err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	requireAbsentPath(t, proc.profileDir)
}
