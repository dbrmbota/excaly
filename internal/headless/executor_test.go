package headless

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/dbrmbota/excaly/internal/render"
	"github.com/dbrmbota/excaly/internal/server"
)

const (
	execActionEnv  = "EXCALY_HEADLESS_EXEC_ACTION"
	execAuthURLEnv = "EXCALY_HEADLESS_EXEC_URL"
	execProfileEnv = "EXCALY_HEADLESS_EXEC_PROFILE"
)

func runExecutorHelper(mode string) {
	if mode != "exec" {
		os.Exit(2)
	}
	authURL := os.Getenv(execAuthURLEnv)
	action := os.Getenv(execActionEnv)
	profileDir := os.Getenv(execProfileEnv)
	jar, err := cookiejar.New(nil)
	if err != nil {
		os.Exit(3)
	}
	client := &http.Client{Jar: jar, Timeout: 5 * time.Second}

	bootResp, err := client.Get(authURL) //nolint:gosec // G107: loopback URL from test env
	if err != nil || bootResp.StatusCode != http.StatusOK {
		os.Exit(4)
	}
	bootBody, _ := io.ReadAll(bootResp.Body)
	_ = bootResp.Body.Close()
	if !strings.Contains(string(bootBody), "headless-render-page") {
		os.Exit(5)
	}

	u, _ := url.Parse(authURL)
	base := "http://" + u.Host

	assetResp, err := client.Get(base + "/assets/headless.js") //nolint:gosec // G107: loopback URL from test env
	if err != nil || assetResp.StatusCode != http.StatusOK {
		os.Exit(6)
	}
	_ = assetResp.Body.Close()

	inResp, err := client.Get(base + "/api/render/headless/input") //nolint:gosec // G107: loopback URL from test env
	if err != nil || inResp.StatusCode != http.StatusOK {
		os.Exit(7)
	}
	inBytes, _ := io.ReadAll(inResp.Body)
	_ = inResp.Body.Close()

	var gotInput render.Payload
	if err := json.Unmarshal(inBytes, &gotInput); err != nil {
		os.Exit(8)
	}

	postResult := func(contentType, width, height string, body []byte) int {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, base+"/api/render/headless/result", bytes.NewReader(body)) //nolint:gosec // G704: loopback test URL
		if err != nil {
			os.Exit(9)
		}
		req.Header.Set("Origin", base)
		req.Header.Set("Content-Type", contentType)
		if width != "" {
			req.Header.Set("X-Excaly-Width", width)
			req.Header.Set("X-Excaly-Height", height)
		}
		resp, err := client.Do(req) //nolint:gosec // G704: loopback test URL
		if err != nil {
			os.Exit(10)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}

	lockProfile := func() {
		locked := filepath.Join(profileDir, "locked")
		if err := os.MkdirAll(locked, 0o750); err != nil { //nolint:gosec // G703: test-owned temp profile path
			os.Exit(11)
		}
		if err := os.WriteFile(filepath.Join(locked, "keep"), []byte("x"), 0o600); err != nil { //nolint:gosec // G703: test-owned temp profile path
			os.Exit(12)
		}
		if err := os.Chmod(locked, 0o500); err != nil { //nolint:gosec // G302: intentionally trigger RemoveAll failure in test
			os.Exit(13)
		}
	}

	switch action {
	case "png":
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGTERM)
		if postResult("image/png", "800", "600", []byte("png-from-helper")) != http.StatusNoContent {
			os.Exit(14)
		}
		<-sigCh
		syscall.Exit(0)
	case "svg":
		if postResult("image/svg+xml", "123.5", "67.25", []byte("<svg>ok</svg>")) != http.StatusNoContent {
			os.Exit(14)
		}
		syscall.Exit(0)
	case "export-error":
		payload, _ := json.Marshal(map[string]string{"error": "frame \"Auth\" not found"})
		if postResult("application/json", "", "", payload) != http.StatusNoContent {
			os.Exit(14)
		}
		syscall.Exit(0)
	case "exit-after-post":
		cookies := jar.Cookies(u)
		if len(cookies) == 0 {
			os.Exit(15)
		}
		conn, err := net.Dial("tcp", u.Host) //nolint:gosec // G704: loopback test URL
		if err != nil {
			os.Exit(16)
		}
		body := "ok-no-ack"
		reqText := strings.Join([]string{
			"POST /api/render/headless/result HTTP/1.1",
			"Host: " + u.Host,
			"Origin: " + base,
			"Cookie: " + cookies[0].Name + "=" + cookies[0].Value,
			"Content-Type: image/png",
			"X-Excaly-Width: 10",
			"X-Excaly-Height: 20",
			"Content-Length: 9",
			"Connection: close",
			"",
			body,
		}, "\r\n")
		_, _ = io.WriteString(conn, reqText)
		var one [1]byte
		_, _ = conn.Read(one[:])
		_ = conn.Close()
		os.Exit(1)
	case "early-exit-0":
		syscall.Exit(0)
	case "early-exit-1":
		os.Exit(1)
	case "exit-during-upload":
		cookies := jar.Cookies(u)
		conn, err := net.Dial("tcp", u.Host) //nolint:gosec // G704: loopback test URL
		if err != nil {
			os.Exit(16)
		}
		reqText := strings.Join([]string{
			"POST /api/render/headless/result HTTP/1.1",
			"Host: " + u.Host,
			"Origin: " + base,
			"Cookie: " + cookies[0].Name + "=" + cookies[0].Value,
			"Content-Type: image/png",
			"X-Excaly-Width: 10",
			"X-Excaly-Height: 20",
			"Content-Length: 1000",
			"",
			"partial",
		}, "\r\n")
		_, _ = io.WriteString(conn, reqText)
		time.Sleep(15 * time.Millisecond)
		os.Exit(1)
	case "hang":
		f := os.NewFile(3, "ready")
		_, _ = f.Write([]byte("R"))
		_ = f.Close()
		select {}
	case "lock-profile-png":
		lockProfile()
		if postResult("image/png", "10", "10", []byte("png-with-warn")) != http.StatusNoContent {
			os.Exit(14)
		}
		syscall.Exit(0)
	case "lock-profile-error":
		lockProfile()
		payload, _ := json.Marshal(map[string]string{"error": "missing element"})
		if postResult("application/json", "", "", payload) != http.StatusNoContent {
			os.Exit(14)
		}
		syscall.Exit(0)
	default:
		os.Exit(2)
	}
}

func executorTestAssets() fstest.MapFS {
	return fstest.MapFS{
		"render.html":        {Data: []byte("<!doctype html><html><body>headless-render-page</body></html>")},
		"assets/headless.js": {Data: []byte("console.log('headless');")},
	}
}

func executorTestInput(format render.Format) render.Input {
	return render.Input{
		File: "/tmp/diagram.excalidraw",
		Payload: render.Payload{
			Scene: json.RawMessage(`{"type":"excalidraw","version":2,"elements":[{"id":"a"}]}`),
			Options: render.Options{
				Format:     format,
				Scale:      1,
				Background: render.BackgroundScene,
			},
		},
	}
}

func execHelperFactory(t *testing.T, action string, readyW *os.File, launches *atomic.Int32, lastProfile *string) commandFactory {
	t.Helper()
	return func(name string, args ...string) *exec.Cmd {
		if launches != nil {
			launches.Add(1)
		}
		profileDir := extractProfileDir(t, args)
		if lastProfile != nil {
			*lastProfile = profileDir
		}
		authURL := args[len(args)-1]
		cmd := exec.Command(os.Args[0], "-test.run=^TestHelperProcess$") //nolint:gosec // G204: re-exec test helper
		cmd.Env = append(os.Environ(),
			helperModeEnv+"=exec",
			execActionEnv+"="+action,
			execAuthURLEnv+"="+authURL,
			execProfileEnv+"="+profileDir,
		)
		if readyW != nil {
			cmd.ExtraFiles = []*os.File{readyW}
		}
		return cmd
	}
}

func TestExecutorSuccessFormatsAndCleanup(t *testing.T) {
	cases := []struct {
		name   string
		action string
		format render.Format
		want   render.Image
	}{
		{
			name: "png with graceful browser stop", action: "png", format: render.FormatPNG,
			want: render.Image{Bytes: []byte("png-from-helper"), Format: render.FormatPNG, Width: 800, Height: 600},
		},
		{
			name: "svg fractional with clean exit", action: "svg", format: render.FormatSVG,
			want: render.Image{Bytes: []byte("<svg>ok</svg>"), Format: render.FormatSVG, Width: 123.5, Height: 67.25},
		},
		{
			name: "publication wins over later exit 1", action: "exit-after-post", format: render.FormatPNG,
			want: render.Image{Bytes: []byte("ok-no-ack"), Format: render.FormatPNG, Width: 10, Height: 20},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tempRoot := t.TempDir()
			t.Setenv("TMPDIR", tempRoot)

			var launches atomic.Int32
			var warnings []error
			executor := Executor{
				Assets: executorTestAssets(),
				Warn:   func(err error) { warnings = append(warnings, err) },
				discover: func(string) (string, error) {
					return "/fake/chromium", nil
				},
				command: execHelperFactory(t, tc.action, nil, &launches, nil),
			}

			ctx, cancel := context.WithTimeout(t.Context(), processTestTimeout)
			defer cancel()
			got, err := executor.Execute(ctx, executorTestInput(tc.format))
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if got.Format != tc.want.Format || got.Width != tc.want.Width || got.Height != tc.want.Height || !bytes.Equal(got.Bytes, tc.want.Bytes) {
				t.Errorf("Execute() = %+v, want %+v", got, tc.want)
			}
			if launches.Load() != 1 {
				t.Errorf("launches = %d, want 1", launches.Load())
			}
			if len(warnings) != 0 {
				t.Errorf("unexpected warnings: %v", warnings)
			}
			entries, err := os.ReadDir(tempRoot)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Errorf("profile leftovers in tempRoot: %v", entries)
			}
		})
	}
}

func TestExecutorEarlyExitAndUploadAbortNoRelaunch(t *testing.T) {
	cases := []struct {
		name   string
		action string
	}{
		{"early exit 0", "early-exit-0"},
		{"early exit 1", "early-exit-1"},
		{"exit during upload", "exit-during-upload"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tempRoot := t.TempDir()
			t.Setenv("TMPDIR", tempRoot)

			var launches atomic.Int32
			executor := Executor{
				Assets: executorTestAssets(),
				discover: func(string) (string, error) {
					return "/fake/chromium", nil
				},
				command: execHelperFactory(t, tc.action, nil, &launches, nil),
			}

			ctx, cancel := context.WithTimeout(t.Context(), processTestTimeout)
			defer cancel()
			start := time.Now()
			_, err := executor.Execute(ctx, executorTestInput(render.FormatPNG))
			if err == nil {
				t.Fatal("Execute() succeeded, want error")
			}
			if errors.Is(err, render.ErrNoTab) {
				t.Errorf("error must not wrap ErrNoTab: %v", err)
			}
			if time.Since(start) >= 2*time.Second {
				t.Errorf("Execute() took %s, expected prompt failure on exit", time.Since(start))
			}
			if launches.Load() != 1 {
				t.Errorf("launches = %d, want 1 (no relaunch)", launches.Load())
			}
			entries, err := os.ReadDir(tempRoot)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Errorf("profile leftovers: %v", entries)
			}
		})
	}
}

func TestExecutorSetupStartExportErrorsAndBudget(t *testing.T) {
	t.Run("missing browser uses in.File only for advice", func(t *testing.T) {
		executor := Executor{
			Assets: executorTestAssets(),
			discover: func(file string) (string, error) {
				return discoverBrowser(file, withEnv(baseTestDeps(t.TempDir()), map[string]string{}))
			},
		}
		_, err := executor.Execute(t.Context(), executorTestInput(render.FormatPNG))
		if err == nil || errors.Is(err, render.ErrNoTab) || !strings.Contains(err.Error(), "/tmp/diagram.excalidraw") {
			t.Errorf("Execute() err = %v", err)
		}
	})

	t.Run("missing render assets fails before launch", func(t *testing.T) {
		var discovered atomic.Bool
		executor := Executor{
			Assets: fstest.MapFS{},
			discover: func(string) (string, error) {
				discovered.Store(true)
				return "/fake/chromium", nil
			},
		}
		_, err := executor.Execute(t.Context(), executorTestInput(render.FormatPNG))
		if !errors.Is(err, server.ErrMissingRenderAssets) {
			t.Errorf("Execute() err = %v, want ErrMissingRenderAssets", err)
		}
		if !discovered.Load() {
			t.Error("expected discovery before server setup")
		}
	})

	t.Run("start failure runs once and cleans profile", func(t *testing.T) {
		tempRoot := t.TempDir()
		t.Setenv("TMPDIR", tempRoot)
		var launches atomic.Int32
		executor := Executor{
			Assets: executorTestAssets(),
			discover: func(string) (string, error) {
				return filepath.Join(tempRoot, "no-such-browser"), nil
			},
			command: func(name string, args ...string) *exec.Cmd {
				launches.Add(1)
				return defaultCommandFactory(name, args...)
			},
		}
		_, err := executor.Execute(t.Context(), executorTestInput(render.FormatPNG))
		if err == nil || !strings.Contains(err.Error(), "start headless browser") {
			t.Errorf("Execute() err = %v, want start failure", err)
		}
		if launches.Load() != 1 {
			t.Errorf("launches = %d, want 1", launches.Load())
		}
		entries, err := os.ReadDir(tempRoot)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Errorf("profile leftovers: %v", entries)
		}
	})

	t.Run("export error preserved without relaunch", func(t *testing.T) {
		var launches atomic.Int32
		executor := Executor{
			Assets:   executorTestAssets(),
			discover: func(string) (string, error) { return "/fake/chromium", nil },
			command:  execHelperFactory(t, "export-error", nil, &launches, nil),
		}
		_, err := executor.Execute(t.Context(), executorTestInput(render.FormatPNG))
		if err == nil || err.Error() != `browser export failed: frame "Auth" not found` {
			t.Errorf("Execute() err = %v", err)
		}
		if launches.Load() != 1 {
			t.Errorf("launches = %d, want 1", launches.Load())
		}
	})

	t.Run("shares original service deadline", func(t *testing.T) {
		tempRoot := t.TempDir()
		t.Setenv("TMPDIR", tempRoot)
		executor := Executor{
			Assets:   executorTestAssets(),
			discover: func(string) (string, error) { return "/fake/chromium", nil },
			command:  execHelperFactory(t, "hang", nil, nil, nil),
		}
		// Use a fake ready pipe via command wrapper so hang doesn't fail on missing fd 3.
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
		executor.command = execHelperFactory(t, "hang", w, nil, nil)

		ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err = executor.Execute(ctx, executorTestInput(render.FormatPNG))
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Execute() err = %v, want DeadlineExceeded", err)
		}
		if elapsed := time.Since(start); elapsed >= 450*time.Millisecond {
			t.Errorf("Execute() took %s, expected shared deadline teardown", elapsed)
		}
		entries, err := os.ReadDir(tempRoot)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Errorf("profile leftovers: %v", entries)
		}
	})

	t.Run("cancellation during execution skips grace and cleans up", func(t *testing.T) {
		tempRoot := t.TempDir()
		t.Setenv("TMPDIR", tempRoot)
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close(); _ = w.Close() })

		executor := Executor{
			Assets:   executorTestAssets(),
			discover: func(string) (string, error) { return "/fake/chromium", nil },
			command:  execHelperFactory(t, "hang", w, nil, nil),
		}

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			_, err := executor.Execute(ctx, executorTestInput(render.FormatPNG))
			done <- err
		}()

		waitReadyPipe(t, r)
		cancel()

		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("Execute() err = %v, want Canceled", err)
			}
		case <-time.After(processTestTimeout):
			t.Fatal("Execute() did not return on cancel")
		}
		entries, err := os.ReadDir(tempRoot)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Errorf("profile leftovers: %v", entries)
		}
	})
}

func TestExecutorWarningsPreserveImageOrPrimaryError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses 0500 directory removal check")
	}

	unlockLater := func(t *testing.T, profile string) {
		t.Helper()
		t.Cleanup(func() {
			_ = os.Chmod(filepath.Join(profile, "locked"), 0o700) //nolint:gosec // G302: restore cleanup permissions
			_ = os.RemoveAll(profile)
		})
	}

	t.Run("cleanup warning preserves valid image", func(t *testing.T) {
		var lastProfile string
		var warnMu sync.Mutex
		var warnings []error
		executor := Executor{
			Assets: executorTestAssets(),
			Warn: func(err error) {
				warnMu.Lock()
				warnings = append(warnings, err)
				warnMu.Unlock()
			},
			discover: func(string) (string, error) { return "/fake/chromium", nil },
			command:  execHelperFactory(t, "lock-profile-png", nil, nil, &lastProfile),
		}
		img, err := executor.Execute(t.Context(), executorTestInput(render.FormatPNG))
		unlockLater(t, lastProfile)
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		if string(img.Bytes) != "png-with-warn" {
			t.Errorf("img.Bytes = %q", img.Bytes)
		}
		warnMu.Lock()
		w := slicesCloneErrors(warnings)
		warnMu.Unlock()
		if len(w) != 1 || !strings.Contains(w[0].Error(), "remove headless browser profile") {
			t.Errorf("warnings = %v, want 1 profile cleanup warning", w)
		}
	})

	t.Run("cleanup warning preserves primary export error", func(t *testing.T) {
		var lastProfile string
		var warnings []error
		executor := Executor{
			Assets:   executorTestAssets(),
			Warn:     func(err error) { warnings = append(warnings, err) },
			discover: func(string) (string, error) { return "/fake/chromium", nil },
			command:  execHelperFactory(t, "lock-profile-error", nil, nil, &lastProfile),
		}
		_, err := executor.Execute(t.Context(), executorTestInput(render.FormatPNG))
		unlockLater(t, lastProfile)
		if err == nil || err.Error() != "browser export failed: missing element" {
			t.Fatalf("Execute() err = %v", err)
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0].Error(), "remove headless browser profile") {
			t.Errorf("warnings = %v, want 1 profile cleanup warning", warnings)
		}
	})
}

func slicesCloneErrors(errs []error) []error {
	out := make([]error, len(errs))
	copy(out, errs)
	return out
}
