package cli

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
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

// NewLogger treats a nil w as os.Stderr.
func NewLogger(w io.Writer, level slog.Level) *slog.Logger {
	if w == nil {
		w = os.Stderr
	}
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: level}))
}

// NewLoggerFromEnv fails fast on an invalid EXCALY_LOG_LEVEL.
func NewLoggerFromEnv(w io.Writer) (*slog.Logger, error) {
	level, err := ParseLogLevel(os.Getenv(LogLevelEnv))
	if err != nil {
		return nil, err
	}
	return NewLogger(w, level), nil
}
