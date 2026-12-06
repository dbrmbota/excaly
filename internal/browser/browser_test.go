package browser

import (
	"bytes"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	helperExitEnv      = "EXCALY_BROWSER_HELPER_EXIT"
	testRawURL         = "http://127.0.0.1:4000/?token=secret"
	chromeAppPath      = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
	browserWaitTimeout = 5 * time.Second
)

func fakeLookPath(available ...string) func(string) (string, error) {
	return func(name string) (string, error) {
		if slices.Contains(available, name) {
			return name, nil
		}
		return "", exec.ErrNotFound
	}
}

func assertCommand(t *testing.T, got Command, err error, want Command) {
	t.Helper()
	if err != nil {
		t.Fatalf("resolve() error: %v", err)
	}
	if got.Name != want.Name || !slices.Equal(got.Args, want.Args) {
		t.Errorf("resolve() = %+v, want %+v", got, want)
	}
}

func testLogger(w *bytes.Buffer) *slog.Logger {
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

func helperCommand(t *testing.T, exitCode int) Command {
	t.Helper()
	t.Setenv(helperExitEnv, strconv.Itoa(exitCode))
	return Command{Name: os.Args[0], Args: []string{"-test.run=^TestHelperProcess$"}}
}

func waitForExit(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(browserWaitTimeout):
		t.Fatal("browser process was not reaped in time")
	}
}

func TestResolveRejectsInvalidURLs(t *testing.T) {
	invalid := []string{
		"",
		"/relative/path",
		"127.0.0.1:4000/?token=secret",
		"file:///etc/passwd",
		"http://",
		"ftp://example.com/file",
		"javascript:alert(1)",
	}
	for _, raw := range invalid {
		if _, err := resolve(raw, "linux", "", fakeLookPath("xdg-open")); err == nil {
			t.Errorf("resolve(%q) returned nil error, want error", raw)
		}
	}
}

func TestResolveAcceptsHTTPAndHTTPSURLs(t *testing.T) {
	for _, raw := range []string{testRawURL, "https://example.com/diagram"} {
		got, err := resolve(raw, "linux", "", fakeLookPath("xdg-open"))
		assertCommand(t, got, err, Command{Name: "xdg-open", Args: []string{raw}})
	}
}

func TestResolveOSDefaults(t *testing.T) {
	tests := []struct {
		name      string
		goos      string
		available []string
		want      Command
	}{
		{"darwin uses open", "darwin", []string{"open"}, Command{Name: "open", Args: []string{testRawURL}}},
		{"linux uses xdg-open", "linux", []string{"xdg-open"}, Command{Name: "xdg-open", Args: []string{testRawURL}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolve(testRawURL, tt.goos, "", fakeLookPath(tt.available...))
			assertCommand(t, got, err, tt.want)
		})
	}
}

func TestResolveOSDefaultErrors(t *testing.T) {
	tests := []struct {
		name      string
		goos      string
		available []string
	}{
		{"unsupported OS", "windows", []string{"open", "xdg-open"}},
		{"darwin missing open", "darwin", nil},
		{"linux missing xdg-open", "linux", []string{"open"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := resolve(testRawURL, tt.goos, "", fakeLookPath(tt.available...)); err == nil {
				t.Error("resolve() returned nil error, want error")
			}
		})
	}
}

func TestResolveBrowserEnvMatrix(t *testing.T) {
	tests := []struct {
		name       string
		goos       string
		browserEnv string
		available  []string
		want       Command
		wantErr    bool
	}{
		{
			name: "single binary", goos: "linux", browserEnv: "firefox", available: []string{"firefox"},
			want: Command{Name: "firefox", Args: []string{testRawURL}},
		},
		{
			name: "path with spaces", goos: "darwin", browserEnv: chromeAppPath, available: []string{chromeAppPath},
			want: Command{Name: chromeAppPath, Args: []string{testRawURL}},
		},
		{
			name: "command with flags", goos: "darwin", browserEnv: "open -a Firefox", available: []string{"open"},
			want: Command{Name: "open", Args: []string{"-a", "Firefox", testRawURL}},
		},
		{
			name: "placeholder inside argument", goos: "linux", browserEnv: "chromium --app=%s", available: []string{"chromium"},
			want: Command{Name: "chromium", Args: []string{"--app=" + testRawURL}},
		},
		{
			name: "standalone placeholder", goos: "linux", browserEnv: "chromium --new-window %s", available: []string{"chromium"},
			want: Command{Name: "chromium", Args: []string{"--new-window", testRawURL}},
		},
		{
			name: "colon fallback", goos: "linux", browserEnv: "missing:firefox:chromium", available: []string{"firefox", "chromium"},
			want: Command{Name: "firefox", Args: []string{testRawURL}},
		},
		{
			name: "empty segments skipped", goos: "linux", browserEnv: "::chromium:", available: []string{"chromium"},
			want: Command{Name: "chromium", Args: []string{testRawURL}},
		},
		{
			name: "whitespace-only BROWSER uses OS default", goos: "darwin", browserEnv: "   ", available: []string{"open"},
			want: Command{Name: "open", Args: []string{testRawURL}},
		},
		{
			name: "all entries missing never falls back to OS default", goos: "darwin", browserEnv: "missing1:missing2", available: []string{"open"},
			wantErr: true,
		},
		{
			name: "BROWSER overrides unsupported OS", goos: "windows", browserEnv: "firefox", available: []string{"firefox"},
			want: Command{Name: "firefox", Args: []string{testRawURL}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolve(testRawURL, tt.goos, tt.browserEnv, fakeLookPath(tt.available...))
			if tt.wantErr {
				if err == nil {
					t.Errorf("resolve() = %+v, want error", got)
				}
				return
			}
			assertCommand(t, got, err, tt.want)
		})
	}
}

func TestStartExitZeroLogsNothing(t *testing.T) {
	var logs bytes.Buffer
	done, err := start(helperCommand(t, 0), testLogger(&logs))
	if err != nil {
		t.Fatalf("start() error: %v", err)
	}
	waitForExit(t, done)
	if logs.Len() != 0 {
		t.Errorf("logs = %q, want none", logs.String())
	}
}

func TestStartNonZeroExitWarnsAfterDone(t *testing.T) {
	var logs bytes.Buffer
	done, err := start(helperCommand(t, 3), testLogger(&logs))
	if err != nil {
		t.Fatalf("start() error: %v", err)
	}
	waitForExit(t, done)
	if !strings.Contains(logs.String(), "level=WARN") {
		t.Errorf("logs = %q, want a WARN record", logs.String())
	}
}

func TestStartMissingBinaryReturnsError(t *testing.T) {
	missing := Command{Name: filepath.Join(t.TempDir(), "no-such-browser")}
	var logs bytes.Buffer
	if _, err := start(missing, testLogger(&logs)); err == nil {
		t.Error("start() with missing binary returned nil error, want error")
	}
}

func TestStartNilLoggerDoesNotPanic(t *testing.T) {
	done, err := start(helperCommand(t, 3), nil)
	if err != nil {
		t.Fatalf("start() error: %v", err)
	}
	waitForExit(t, done)
}

// TestHelperProcess is re-executed by the start tests; it exits with the code in helperExitEnv.
func TestHelperProcess(t *testing.T) {
	raw, ok := os.LookupEnv(helperExitEnv)
	if !ok {
		return
	}
	code, err := strconv.Atoi(raw)
	if err != nil {
		os.Exit(2)
	}
	os.Exit(code)
}
