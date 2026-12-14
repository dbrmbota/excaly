package cli

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/dbrmbota/excaly/internal/paths"
)

const LogLevelEnv = "EXCALY_LOG_LEVEL"

// ParseLogLevel treats empty input as slog.LevelWarn and rejects unknown levels.
func ParseLogLevel(raw string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return slog.LevelWarn, nil
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("invalid log level %q: want debug, info, warn, or error", raw)
	}
}

// NewLogger treats a nil w as os.Stderr; detached children log to the per-file cache log for filePath, discard on failure.
func NewLogger(w io.Writer, level slog.Level, filePath string) *slog.Logger {
	if os.Getenv(detachChildEnv) == "1" {
		if logger := newChildFileLogger(level, filePath); logger != nil {
			return logger
		}
		return slog.New(slog.DiscardHandler)
	}
	if w == nil {
		w = os.Stderr
	}
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: level}))
}

// NewLoggerFromEnv fails fast on an invalid EXCALY_LOG_LEVEL.
func NewLoggerFromEnv(w io.Writer, filePath string) (*slog.Logger, error) {
	level, err := ParseLogLevel(os.Getenv(LogLevelEnv))
	if err != nil {
		return nil, err
	}
	return NewLogger(w, level, filePath), nil
}

func defaultLogDir() (string, error) {
	if dir := os.Getenv("EXCALY_CACHE_DIR"); dir != "" {
		return filepath.Join(dir, "logs"), nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, "excaly", "logs"), nil
}

func childLogPath(filePath string) (string, error) {
	canonical, err := paths.Resolve(filePath)
	if err != nil {
		return "", err
	}
	logsDir, err := defaultLogDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(logsDir, paths.Hash(canonical)+".log"), nil
}

// newChildFileLogger returns nil on any failure; the file stays open for the process lifetime.
func newChildFileLogger(level slog.Level, filePath string) *slog.Logger {
	logPath, err := childLogPath(filePath)
	if err != nil {
		return nil
	}
	logsDir := filepath.Dir(logPath)
	if info, err := os.Lstat(logsDir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return nil
		}
		if info.Mode().Perm() != 0o700 {
			if err := os.Chmod(logsDir, 0o700); err != nil { //nolint:gosec // G302: logs dir is owner-only by design
				return nil
			}
		}
	} else {
		if err := os.MkdirAll(logsDir, 0o700); err != nil {
			return nil
		}
	}
	if info, err := os.Lstat(logPath); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return nil
		}
		if info.Mode().Perm() != 0o600 {
			if err := os.Chmod(logPath, 0o600); err != nil {
				return nil
			}
		}
	}
	file, err := os.OpenFile(logPath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600) //nolint:gosec // G304: path is under the cache logs dir
	if err != nil {
		return nil
	}
	return slog.New(slog.NewTextHandler(file, &slog.HandlerOptions{Level: level}))
}
