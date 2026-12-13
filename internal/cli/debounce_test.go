package cli_test

import (
	"testing"
	"time"

	"github.com/dbrmbota/excaly/internal/cli"
)

func TestParseTestSaveDebounce(t *testing.T) {
	valid := []struct {
		raw  string
		want time.Duration
	}{
		{"", 0},
		{"   ", 0},
		{"50", 50 * time.Millisecond},
		{" 3000 ", 3000 * time.Millisecond},
	}
	for _, tt := range valid {
		got, err := cli.ParseTestSaveDebounce(tt.raw)
		if err != nil {
			t.Errorf("ParseTestSaveDebounce(%q) error: %v", tt.raw, err)
			continue
		}
		if got != tt.want {
			t.Errorf("ParseTestSaveDebounce(%q) = %v, want %v", tt.raw, got, tt.want)
		}
	}

	for _, raw := range []string{"0", "-10", "abc", "1.5", "2s", "9223372036854775807"} {
		if _, err := cli.ParseTestSaveDebounce(raw); err == nil {
			t.Errorf("ParseTestSaveDebounce(%q) returned nil error, want error", raw)
		}
	}
}
