package cli_test

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dbrmbota/excaly/internal/cli"
	"github.com/dbrmbota/excaly/internal/paths"
)

func TestParseLogLevelEmptyDefaultsToWarn(t *testing.T) {
	got, err := cli.ParseLogLevel("")
	if err != nil {
		t.Fatalf("ParseLogLevel(\"\") error: %v", err)
	}
	if got != slog.LevelWarn {
		t.Errorf("ParseLogLevel(\"\") = %v, want %v", got, slog.LevelWarn)
	}
}

func TestParseLogLevelAcceptsNamesCaseInsensitiveAndTrimmed(t *testing.T) {
	tests := []struct {
		raw  string
		want slog.Level
	}{
		{"debug", slog.LevelDebug},
		{"info", slog.LevelInfo},
		{"warn", slog.LevelWarn},
		{"warning", slog.LevelWarn},
		{"error", slog.LevelError},
		{"DEBUG", slog.LevelDebug},
		{"  Info  ", slog.LevelInfo},
		{"\tWARNING\n", slog.LevelWarn},
		{"Error", slog.LevelError},
	}
	for _, tt := range tests {
		got, err := cli.ParseLogLevel(tt.raw)
		if err != nil {
			t.Errorf("ParseLogLevel(%q) error: %v", tt.raw, err)
			continue
		}
		if got != tt.want {
			t.Errorf("ParseLogLevel(%q) = %v, want %v", tt.raw, got, tt.want)
		}
	}
}

func TestParseLogLevelRejectsUnknownValues(t *testing.T) {
	for _, raw := range []string{"verbose", "trace", "fatal"} {
		if _, err := cli.ParseLogLevel(raw); err == nil {
			t.Errorf("ParseLogLevel(%q) returned nil error, want error", raw)
		}
	}
}

func TestNewLoggerFiltersBelowLevelAndWritesTextFormat(t *testing.T) {
	var buf bytes.Buffer
	logger := cli.NewLogger(&buf, slog.LevelWarn, "")

	logger.Info("hidden message")
	logger.Warn("visible message", "key", "value")

	out := buf.String()
	if strings.Contains(out, "hidden message") {
		t.Errorf("Info record written at Warn level: %q", out)
	}
	for _, want := range []string{"level=WARN", "msg=\"visible message\"", "key=value"} {
		if !strings.Contains(out, want) {
			t.Errorf("output %q missing %q", out, want)
		}
	}
}

func TestNewLoggerDetachChildWritesToCacheFileNotWriter(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("EXCALY_CACHE_DIR", cache)
	t.Setenv("EXCALY_DETACH_CHILD", "1")
	scene := filepath.Join(cache, "scene.excalidraw")
	if err := os.WriteFile(scene, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	canonical, err := paths.Resolve(scene)
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	logger := cli.NewLogger(&buf, slog.LevelWarn, scene)
	logger.Warn("child visible marker")

	if buf.Len() != 0 {
		t.Errorf("writer received %q, want nothing in detached child", buf.String())
	}
	logPath := filepath.Join(cache, "logs", paths.Hash(canonical)+".log")
	data, err := os.ReadFile(logPath) //nolint:gosec // G304: test reads its own child log file
	if err != nil {
		t.Fatalf("read child log file: %v", err)
	}
	if !strings.Contains(string(data), "child visible marker") {
		t.Errorf("child log = %q, want marker", data)
	}
	if info, err := os.Stat(logPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("child log mode/err = %v/%v, want 0600", info, err)
	}
}

func TestNewLoggerFromEnvUnsetDefaultsToWarn(t *testing.T) {
	t.Setenv(cli.LogLevelEnv, "")
	if err := os.Unsetenv(cli.LogLevelEnv); err != nil {
		t.Fatalf("Unsetenv: %v", err)
	}

	var buf bytes.Buffer
	logger, err := cli.NewLoggerFromEnv(&buf, "")
	if err != nil {
		t.Fatalf("NewLoggerFromEnv error: %v", err)
	}
	logger.Info("hidden message")
	logger.Warn("visible message")

	out := buf.String()
	if strings.Contains(out, "hidden message") {
		t.Errorf("Info record written with unset env: %q", out)
	}
	if !strings.Contains(out, "visible message") {
		t.Errorf("Warn record missing with unset env: %q", out)
	}
}

func TestNewLoggerFromEnvValidLevelEnablesRecords(t *testing.T) {
	t.Setenv(cli.LogLevelEnv, "debug")

	var buf bytes.Buffer
	logger, err := cli.NewLoggerFromEnv(&buf, "")
	if err != nil {
		t.Fatalf("NewLoggerFromEnv error: %v", err)
	}
	logger.Debug("debug visible")

	if !strings.Contains(buf.String(), "debug visible") {
		t.Errorf("Debug record missing with %s=debug: %q", cli.LogLevelEnv, buf.String())
	}
}

func TestNewLoggerFromEnvFailsFastOnInvalidLevel(t *testing.T) {
	t.Setenv(cli.LogLevelEnv, "verbose")

	var buf bytes.Buffer
	logger, err := cli.NewLoggerFromEnv(&buf, "")
	if err == nil {
		t.Fatal("NewLoggerFromEnv with invalid level returned nil error, want error")
	}
	if logger != nil {
		t.Errorf("NewLoggerFromEnv with invalid level returned logger %v, want nil", logger)
	}
}
