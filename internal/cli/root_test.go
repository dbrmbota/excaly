package cli

import (
	"bytes"
	"testing"
)

func runRoot(t *testing.T, info BuildInfo, args ...string) (string, error) {
	t.Helper()
	cmd := NewRootCmd(info)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestVersionPrintsBuildInfo(t *testing.T) {
	info := BuildInfo{Version: "0.1.0", Commit: "abc1234", Date: "2026-01-01T00:00:00Z"}

	got, err := runRoot(t, info, "version")
	if err != nil {
		t.Fatalf("version returned error: %v", err)
	}

	want := "excaly 0.1.0\ncommit: abc1234\ndate: 2026-01-01T00:00:00Z\n"
	if got != want {
		t.Errorf("version output = %q, want %q", got, want)
	}
}

func TestVersionDefaultsEmptyFieldsToDev(t *testing.T) {
	got, err := runRoot(t, BuildInfo{}, "version")
	if err != nil {
		t.Fatalf("version returned error: %v", err)
	}

	want := "excaly dev\ncommit: dev\ndate: dev\n"
	if got != want {
		t.Errorf("version output = %q, want %q", got, want)
	}
}

func TestVersionRejectsPositionalArgs(t *testing.T) {
	if _, err := runRoot(t, BuildInfo{Version: "0.1.0"}, "version", "extra"); err == nil {
		t.Error("version with positional argument returned nil error, want error")
	}
}

func TestRootDoesNotRegisterVersionFlag(t *testing.T) {
	cmd := NewRootCmd(BuildInfo{Version: "0.1.0"})

	if cmd.Flags().Lookup("version") != nil {
		t.Error("root registers --version, want no version flag")
	}
	if cmd.Flags().ShorthandLookup("v") != nil {
		t.Error("root registers -v, want no version shorthand")
	}
}
