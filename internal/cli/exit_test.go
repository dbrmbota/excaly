package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
)

func TestExitCode(t *testing.T) {
	plain := errors.New("boom")
	classified := newInvocationError(plain)

	tests := []struct {
		name string
		err  error
		want int
	}{
		{"nil", nil, 0},
		{"ordinary", plain, 1},
		{"wrapped ordinary", fmt.Errorf("ctx: %w", plain), 1},
		{"classified", classified, 2},
		{"wrapped classified", fmt.Errorf("ctx: %w", classified), 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ExitCode(tt.err); got != tt.want {
				t.Errorf("ExitCode(%v) = %d, want %d", tt.err, got, tt.want)
			}
		})
	}
}

func TestInvocationErrorPreservesCause(t *testing.T) {
	err := newInvocationError(fmt.Errorf("open x: %w", fs.ErrNotExist))

	if !errors.Is(err, fs.ErrNotExist) {
		t.Error("errors.Is(err, fs.ErrNotExist) = false, want true")
	}
	if got, want := err.Error(), "open x: "+fs.ErrNotExist.Error(); got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

func TestNewInvocationErrorNil(t *testing.T) {
	if err := newInvocationError(nil); err != nil {
		t.Errorf("newInvocationError(nil) = %v, want nil", err)
	}
}

func TestExistingCommandFailureIsSingleStderrErrorWithStatusOne(t *testing.T) {
	root := NewRootCmd(BuildInfo{Version: "0.1.0"})
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{"version", "extra"})

	err := root.Execute()

	if got := ExitCode(err); got != 1 {
		t.Errorf("ExitCode = %d, want 1 (err = %v)", got, err)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want empty", stdout.String())
	}
	if got := strings.Count(stderr.String(), "Error:"); got != 1 {
		t.Errorf("stderr has %d Error: lines, want 1: %q", got, stderr.String())
	}
}
