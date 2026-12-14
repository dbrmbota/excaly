package headless

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dbrmbota/excaly/internal/render"
)

func makeExecutable(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("MkdirAll(%q): %v", path, err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil { //nolint:gosec // G306: executable test fixture
		t.Fatalf("WriteFile(%q): %v", path, err)
	}
	return path
}

func makeNonExecutable(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("MkdirAll(%q): %v", path, err)
	}
	if err := os.WriteFile(path, []byte("not executable"), 0o600); err != nil {
		t.Fatalf("WriteFile(%q): %v", path, err)
	}
	return path
}

func baseTestDeps(root string) discoveryDeps {
	env := map[string]string{}
	return discoveryDeps{
		goos:         "linux",
		goarch:       "amd64",
		getenv:       func(k string) string { return env[k] },
		lookPath:     func(name string) (string, error) { return "", exec.ErrNotFound },
		stat:         os.Stat,
		readDir:      os.ReadDir,
		systemApps:   filepath.Join(root, "Applications"),
		userHomeDir:  func() (string, error) { return filepath.Join(root, "home"), nil },
		userCacheDir: func() (string, error) { return filepath.Join(root, "cache"), nil },
		getwd:        func() (string, error) { return filepath.Join(root, "cwd"), nil },
	}
}

func withEnv(deps discoveryDeps, values map[string]string) discoveryDeps {
	deps.getenv = func(k string) string { return values[k] }
	return deps
}

func TestDiscoverOverrideStrictAndSpaces(t *testing.T) {
	t.Run("absolute path with spaces", func(t *testing.T) {
		root := t.TempDir()
		bin := makeExecutable(t, filepath.Join(root, "My Apps", "Google Chrome"))
		deps := baseTestDeps(root)
		deps.lookPath = exec.LookPath
		deps = withEnv(deps, map[string]string{browserEnv: bin})

		got, err := discoverBrowser("diagram.excalidraw", deps)
		if err != nil {
			t.Fatalf("discoverBrowser() error = %v", err)
		}
		if got != bin {
			t.Errorf("got = %q, want %q", got, bin)
		}
	})

	t.Run("PATH name with spaces preserved", func(t *testing.T) {
		root := t.TempDir()
		pathDir := filepath.Join(root, "bin")
		bin := makeExecutable(t, filepath.Join(pathDir, "custom chrome"))
		t.Setenv("PATH", pathDir)

		deps := baseTestDeps(root)
		deps.lookPath = exec.LookPath
		deps = withEnv(deps, map[string]string{browserEnv: "custom chrome"})

		got, err := discoverBrowser("diagram.excalidraw", deps)
		if err != nil {
			t.Fatalf("discoverBrowser() error = %v", err)
		}
		if got != bin {
			t.Errorf("got = %q, want %q", got, bin)
		}
	})

	t.Run("explicit relative path is absolutized", func(t *testing.T) {
		root := t.TempDir()
		wd := filepath.Join(root, "work")
		bin := makeExecutable(t, filepath.Join(wd, "sub dir", "chrome"))
		t.Chdir(wd)

		deps := baseTestDeps(root)
		deps.lookPath = exec.LookPath
		deps.getwd = os.Getwd
		deps = withEnv(deps, map[string]string{browserEnv: filepath.Join(".", "sub dir", "chrome")})

		got, err := discoverBrowser("diagram.excalidraw", deps)
		if err != nil {
			t.Fatalf("discoverBrowser() error = %v", err)
		}
		want, err := filepath.EvalSymlinks(bin)
		if err != nil {
			want = bin
		}
		gotResolved, err := filepath.EvalSymlinks(got)
		if err != nil {
			gotResolved = got
		}
		if !filepath.IsAbs(got) || gotResolved != want {
			t.Errorf("got = %q (resolved %q), want %q", got, gotResolved, want)
		}
	})

	t.Run("implicit current directory lookup rejected", func(t *testing.T) {
		root := t.TempDir()
		wd := filepath.Join(root, "work")
		makeExecutable(t, filepath.Join(wd, "chrome"))
		t.Chdir(wd)
		t.Setenv("PATH", ".")

		deps := baseTestDeps(root)
		deps.lookPath = exec.LookPath
		deps = withEnv(deps, map[string]string{browserEnv: "chrome"})

		if got, err := discoverBrowser("diagram.excalidraw", deps); err == nil {
			t.Fatalf("discoverBrowser() = %q, want error rejecting implicit cwd", got)
		}
	})

	t.Run("fake relative PATH lookup without slash rejected", func(t *testing.T) {
		root := t.TempDir()
		deps := baseTestDeps(root)
		deps.lookPath = func(string) (string, error) { return "chrome", nil }
		deps = withEnv(deps, map[string]string{browserEnv: "chrome"})

		if got, err := discoverBrowser("diagram.excalidraw", deps); err == nil {
			t.Fatalf("discoverBrowser() = %q, want error", got)
		}
	})

	t.Run("invalid override fails without substitution", func(t *testing.T) {
		root := t.TempDir()
		deps := baseTestDeps(root)
		deps.goos = "darwin"
		makeExecutable(t, filepath.Join(deps.systemApps, "Google Chrome.app", "Contents", "MacOS", "Google Chrome"))
		nonExec := makeNonExecutable(t, filepath.Join(root, "not-exec"))
		deps.lookPath = exec.LookPath

		for _, override := range []string{
			filepath.Join(root, "missing-chrome"),
			nonExec,
			root,
			"missing-chrome-bin",
			"   ",
		} {
			_, err := discoverBrowser("diagram.excalidraw", withEnv(deps, map[string]string{browserEnv: override}))
			if err == nil {
				t.Errorf("override %q succeeded, want error", override)
				continue
			}
			if !strings.Contains(err.Error(), browserEnv) {
				t.Errorf("override %q error = %q, want %s", override, err.Error(), browserEnv)
			}
		}
	})

	t.Run("empty override means unset", func(t *testing.T) {
		root := t.TempDir()
		deps := baseTestDeps(root)
		deps.goos = "darwin"
		sysChrome := makeExecutable(t, filepath.Join(deps.systemApps, "Google Chrome.app", "Contents", "MacOS", "Google Chrome"))
		deps = withEnv(deps, map[string]string{browserEnv: ""})

		got, err := discoverBrowser("diagram.excalidraw", deps)
		if err != nil || got != sysChrome {
			t.Fatalf("discoverBrowser() = (%q, %v), want (%q, nil)", got, err, sysChrome)
		}
	})
}

func TestDiscoverDarwinSystemOrder(t *testing.T) {
	root := t.TempDir()
	sysApps := filepath.Join(root, "Applications")
	home := filepath.Join(root, "home")
	cache := filepath.Join(root, "cache")

	sysChrome := filepath.Join(sysApps, "Google Chrome.app", "Contents", "MacOS", "Google Chrome")
	homeChrome := filepath.Join(home, "Applications", "Google Chrome.app", "Contents", "MacOS", "Google Chrome")
	sysChromium := filepath.Join(sysApps, "Chromium.app", "Contents", "MacOS", "Chromium")
	homeChromium := filepath.Join(home, "Applications", "Chromium.app", "Contents", "MacOS", "Chromium")
	pw := filepath.Join(cache, "ms-playwright", "chromium-1259", "chrome-mac-arm64", "Google Chrome for Testing.app", "Contents", "MacOS", "Google Chrome for Testing")

	// Populate in reverse priority order; verify each higher-priority location wins.
	makeExecutable(t, pw)
	for _, want := range []string{homeChromium, sysChromium, homeChrome, sysChrome} {
		makeExecutable(t, want)
		deps := baseTestDeps(root)
		deps.goos = "darwin"
		deps.goarch = "arm64"
		got, err := discoverBrowser("a.excalidraw", deps)
		if err != nil || got != want {
			t.Fatalf("got = (%q, %v), want (%q, nil)", got, err, want)
		}
	}
}

func TestDiscoverLinuxPATHOrder(t *testing.T) {
	order := []string{"google-chrome-stable", "google-chrome", "chromium", "chromium-browser"}
	for i, target := range order {
		t.Run(target, func(t *testing.T) {
			root := t.TempDir()
			deps := baseTestDeps(root)
			deps.goos = "linux"
			deps.goarch = "amd64"
			available := order[i:]
			deps.lookPath = func(name string) (string, error) {
				if slices.Contains(available, name) {
					return "/usr/bin/" + name, nil
				}
				return "", exec.ErrNotFound
			}
			got, err := discoverBrowser("a.excalidraw", deps)
			if err != nil || got != "/usr/bin/"+target {
				t.Fatalf("got = (%q, %v), want /usr/bin/%s", got, err, target)
			}
		})
	}

	t.Run("skips implicit cwd in PATH and falls back to Playwright", func(t *testing.T) {
		root := t.TempDir()
		deps := baseTestDeps(root)
		deps.goos = "linux"
		deps.goarch = "amd64"
		deps.lookPath = func(name string) (string, error) {
			if name == "chromium" {
				return "./chromium", exec.ErrDot
			}
			return "", exec.ErrNotFound
		}
		pw := makeExecutable(t, filepath.Join(root, "cache", "ms-playwright", "chromium-1200", "chrome-linux64", "chrome"))
		got, err := discoverBrowser("a.excalidraw", deps)
		if err != nil || got != pw {
			t.Fatalf("got = (%q, %v), want %q", got, err, pw)
		}
	})
}

func TestDiscoverPlaywrightOSArchAndLayouts(t *testing.T) {
	cases := []struct {
		name    string
		goos    string
		goarch  string
		dir     string
		relPath string
	}{
		{
			name: "darwin amd64 current full", goos: "darwin", goarch: "amd64",
			dir:     "chromium-1259",
			relPath: filepath.Join("chrome-mac-x64", "Google Chrome for Testing.app", "Contents", "MacOS", "Google Chrome for Testing"),
		},
		{
			name: "darwin arm64 current full", goos: "darwin", goarch: "arm64",
			dir:     "chromium-1259",
			relPath: filepath.Join("chrome-mac-arm64", "Google Chrome for Testing.app", "Contents", "MacOS", "Google Chrome for Testing"),
		},
		{
			name: "darwin amd64 current shell", goos: "darwin", goarch: "amd64",
			dir:     "chromium_headless_shell-1259",
			relPath: filepath.Join("chrome-headless-shell-mac-x64", "chrome-headless-shell"),
		},
		{
			name: "darwin arm64 current shell", goos: "darwin", goarch: "arm64",
			dir:     "chromium_headless_shell-1259",
			relPath: filepath.Join("chrome-headless-shell-mac-arm64", "chrome-headless-shell"),
		},
		{
			name: "darwin legacy full", goos: "darwin", goarch: "arm64",
			dir:     "chromium-1187",
			relPath: filepath.Join("chrome-mac", "Chromium.app", "Contents", "MacOS", "Chromium"),
		},
		{
			name: "darwin legacy shell", goos: "darwin", goarch: "amd64",
			dir:     "chromium_headless_shell-1187",
			relPath: filepath.Join("chrome-mac", "headless_shell"),
		},
		{
			name: "linux amd64 current full", goos: "linux", goarch: "amd64",
			dir:     "chromium-1259",
			relPath: filepath.Join("chrome-linux64", "chrome"),
		},
		{
			name: "linux arm64 current full", goos: "linux", goarch: "arm64",
			dir:     "chromium-1259",
			relPath: filepath.Join("chrome-linux-arm64", "chrome"),
		},
		{
			name: "linux amd64 current shell", goos: "linux", goarch: "amd64",
			dir:     "chromium_headless_shell-1259",
			relPath: filepath.Join("chrome-headless-shell-linux64", "chrome-headless-shell"),
		},
		{
			name: "linux arm64 current shell", goos: "linux", goarch: "arm64",
			dir:     "chromium_headless_shell-1259",
			relPath: filepath.Join("chrome-headless-shell-linux-arm64", "chrome-headless-shell"),
		},
		{
			name: "linux legacy full", goos: "linux", goarch: "amd64",
			dir:     "chromium-1187",
			relPath: filepath.Join("chrome-linux", "chrome"),
		},
		{
			name: "linux legacy shell", goos: "linux", goarch: "arm64",
			dir:     "chromium_headless_shell-1187",
			relPath: filepath.Join("chrome-linux", "headless_shell"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			deps := baseTestDeps(root)
			deps.goos = tc.goos
			deps.goarch = tc.goarch
			want := makeExecutable(t, filepath.Join(root, "cache", "ms-playwright", tc.dir, tc.relPath))

			got, err := discoverBrowser("a.excalidraw", deps)
			if err != nil || got != want {
				t.Fatalf("got = (%q, %v), want (%q, nil)", got, err, want)
			}
		})
	}

	t.Run("prefers current layout over legacy in same revision dir", func(t *testing.T) {
		root := t.TempDir()
		deps := baseTestDeps(root)
		deps.goos = "linux"
		deps.goarch = "amd64"
		revDir := filepath.Join(root, "cache", "ms-playwright", "chromium-1250")
		makeExecutable(t, filepath.Join(revDir, "chrome-linux", "chrome"))
		current := makeExecutable(t, filepath.Join(revDir, "chrome-linux64", "chrome"))

		got, err := discoverBrowser("a.excalidraw", deps)
		if err != nil || got != current {
			t.Fatalf("got = (%q, %v), want %q", got, err, current)
		}
	})
}

func TestDiscoverPlaywrightSortingTiesAndMalformed(t *testing.T) {
	t.Run("numeric revision sorting and full-first tie breaker", func(t *testing.T) {
		root := t.TempDir()
		deps := baseTestDeps(root)
		deps.goos = "linux"
		deps.goarch = "amd64"
		ms := filepath.Join(root, "cache", "ms-playwright")

		// 999 vs 1000 checks numeric sorting (not lexicographical).
		makeExecutable(t, filepath.Join(ms, "chromium-999", "chrome-linux", "chrome"))
		shell1000 := makeExecutable(t, filepath.Join(ms, "chromium_headless_shell-1000", "chrome-headless-shell-linux64", "chrome-headless-shell"))
		got, err := discoverBrowser("a.excalidraw", deps)
		if err != nil || got != shell1000 {
			t.Fatalf("got = (%q, %v), want %q", got, err, shell1000)
		}

		// Adding full chromium-1000 beats headless shell 1000 on tie.
		full1000 := makeExecutable(t, filepath.Join(ms, "chromium-1000", "chrome-linux64", "chrome"))
		got, err = discoverBrowser("a.excalidraw", deps)
		if err != nil || got != full1000 {
			t.Fatalf("got = (%q, %v), want %q", got, err, full1000)
		}

		// Higher headless shell 1001 beats full 1000.
		shell1001 := makeExecutable(t, filepath.Join(ms, "chromium_headless_shell-1001", "chrome-headless-shell-linux64", "chrome-headless-shell"))
		got, err = discoverBrowser("a.excalidraw", deps)
		if err != nil || got != shell1001 {
			t.Fatalf("got = (%q, %v), want %q", got, err, shell1001)
		}
	})

	t.Run("skips malformed names, non-dirs, directories named chrome, and non-executables", func(t *testing.T) {
		root := t.TempDir()
		deps := baseTestDeps(root)
		deps.goos = "linux"
		deps.goarch = "amd64"
		ms := filepath.Join(root, "cache", "ms-playwright")

		// Malformed and non-directory entries with higher numbers or bad names.
		for _, bad := range []string{"chromium-", "chromium-abc", "chromium-12a", "chromium--99", "chromium-+99", "ffmpeg-9999", ".links"} {
			makeExecutable(t, filepath.Join(ms, bad, "chrome-linux64", "chrome"))
		}
		// Regular file named chromium-9999 instead of a directory.
		makeExecutable(t, filepath.Join(ms, "chromium-9999"))
		// Highest valid dir has only a non-executable file.
		makeNonExecutable(t, filepath.Join(ms, "chromium-2000", "chrome-linux64", "chrome"))
		// Second-highest has a directory where the executable should be.
		if err := os.MkdirAll(filepath.Join(ms, "chromium-1500", "chrome-linux64", "chrome"), 0o750); err != nil {
			t.Fatal(err)
		}
		// Valid fallback at lower revision.
		want := makeExecutable(t, filepath.Join(ms, "chromium-1200", "chrome-linux64", "chrome"))

		got, err := discoverBrowser("a.excalidraw", deps)
		if err != nil || got != want {
			t.Fatalf("got = (%q, %v), want %q", got, err, want)
		}
	})
}

func TestDiscoverPlaywrightBrowsersPathVariants(t *testing.T) {
	t.Run("absolute PLAYWRIGHT_BROWSERS_PATH overrides default cache", func(t *testing.T) {
		root := t.TempDir()
		deps := baseTestDeps(root)
		makeExecutable(t, filepath.Join(root, "cache", "ms-playwright", "chromium-9000", "chrome-linux64", "chrome"))
		custom := filepath.Join(root, "custom-pw")
		want := makeExecutable(t, filepath.Join(custom, "chromium-1000", "chrome-linux64", "chrome"))
		deps = withEnv(deps, map[string]string{playwrightBrowsersPathEnv: custom})

		got, err := discoverBrowser("a.excalidraw", deps)
		if err != nil || got != want {
			t.Fatalf("got = (%q, %v), want %q", got, err, want)
		}
	})

	t.Run("relative PLAYWRIGHT_BROWSERS_PATH resolves from INIT_CWD then cwd", func(t *testing.T) {
		root := t.TempDir()
		deps := baseTestDeps(root)
		initCwd := filepath.Join(root, "init")
		fromInit := makeExecutable(t, filepath.Join(initCwd, "pw-rel", "chromium-1000", "chrome-linux64", "chrome"))
		fromCwd := makeExecutable(t, filepath.Join(root, "cwd", "pw-rel", "chromium-1000", "chrome-linux64", "chrome"))

		got, err := discoverBrowser("a.excalidraw", withEnv(deps, map[string]string{
			playwrightBrowsersPathEnv: "pw-rel",
			initCwdEnv:                initCwd,
		}))
		if err != nil || got != fromInit {
			t.Fatalf("with INIT_CWD: got = (%q, %v), want %q", got, err, fromInit)
		}

		got, err = discoverBrowser("a.excalidraw", withEnv(deps, map[string]string{
			playwrightBrowsersPathEnv: "pw-rel",
		}))
		if err != nil || got != fromCwd {
			t.Fatalf("without INIT_CWD: got = (%q, %v), want %q", got, err, fromCwd)
		}
	})

	t.Run("PLAYWRIGHT_BROWSERS_PATH=0 skips Playwright cache and suggests EXCALY_BROWSER", func(t *testing.T) {
		root := t.TempDir()
		deps := baseTestDeps(root)
		makeExecutable(t, filepath.Join(root, "cache", "ms-playwright", "chromium-1200", "chrome-linux64", "chrome"))
		deps = withEnv(deps, map[string]string{playwrightBrowsersPathEnv: "0"})

		_, err := discoverBrowser("my/diagram.excalidraw", deps)
		if err == nil {
			t.Fatal("discoverBrowser() succeeded, want error")
		}
		if errors.Is(err, render.ErrNoTab) {
			t.Errorf("error must not wrap render.ErrNoTab: %v", err)
		}
		for _, sub := range []string{"Chrome", "Chromium", browserEnv, "excaly open my/diagram.excalidraw"} {
			if !strings.Contains(err.Error(), sub) {
				t.Errorf("error %q missing %q", err.Error(), sub)
			}
		}
	})
}

func TestDiscoverMissingBrowserAndUnavailableLocations(t *testing.T) {
	root := t.TempDir()
	deps := baseTestDeps(root)
	deps.goos = "darwin"
	deps.goarch = "arm64"
	deps.userHomeDir = func() (string, error) { return "", errors.New("no home") }
	deps.userCacheDir = func() (string, error) { return "", errors.New("no cache") }

	_, err := discoverBrowser("arch.excalidraw", deps)
	if err == nil {
		t.Fatal("discoverBrowser() succeeded, want error")
	}
	if errors.Is(err, render.ErrNoTab) {
		t.Errorf("error must not wrap render.ErrNoTab: %v", err)
	}
	for _, sub := range []string{"Chrome", "Chromium", browserEnv, "excaly open arch.excalidraw"} {
		if !strings.Contains(err.Error(), sub) {
			t.Errorf("error %q missing %q", err.Error(), sub)
		}
	}
}
