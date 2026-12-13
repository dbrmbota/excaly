package cli

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

const TestSaveDebounceEnv = "EXCALY_TEST_SAVE_DEBOUNCE_MS"

// ParseTestSaveDebounce treats empty input as no override and rejects non-positive or overflowing millisecond values.
func ParseTestSaveDebounce(raw string) (time.Duration, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, nil
	}
	ms, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || ms <= 0 || ms > math.MaxInt64/int64(time.Millisecond) {
		return 0, fmt.Errorf("invalid %s %q: want positive integer milliseconds", TestSaveDebounceEnv, raw)
	}
	return time.Duration(ms) * time.Millisecond, nil
}

func testSaveDebounceFromEnv() (time.Duration, error) {
	return ParseTestSaveDebounce(os.Getenv(TestSaveDebounceEnv))
}
