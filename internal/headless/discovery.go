// Package headless discovers and runs a local Chromium browser for one-shot rendering.
package headless

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

const (
	browserEnv                = "EXCALY_BROWSER"
	playwrightBrowsersPathEnv = "PLAYWRIGHT_BROWSERS_PATH"
	initCwdEnv                = "INIT_CWD"
)

type browserFamily int

const (
	familyFull browserFamily = iota
	familyHeadlessShell
)

type discoveryDeps struct {
	goos         string
	goarch       string
	getenv       func(string) string
	lookPath     func(string) (string, error)
	stat         func(string) (os.FileInfo, error)
	readDir      func(string) ([]os.DirEntry, error)
	systemApps   string
	userHomeDir  func() (string, error)
	userCacheDir func() (string, error)
	getwd        func() (string, error)
}

func defaultDiscoveryDeps() discoveryDeps {
	return discoveryDeps{
		goos:         runtime.GOOS,
		goarch:       runtime.GOARCH,
		getenv:       os.Getenv,
		lookPath:     exec.LookPath,
		stat:         os.Stat,
		readDir:      os.ReadDir,
		systemApps:   "/Applications",
		userHomeDir:  os.UserHomeDir,
		userCacheDir: os.UserCacheDir,
		getwd:        os.Getwd,
	}
}

func discoverBrowser(file string, deps discoveryDeps) (string, error) {
	if override := deps.getenv(browserEnv); override != "" {
		return resolveOverride(override, deps)
	}

	if path, ok := discoverSystemBrowser(deps); ok {
		return path, nil
	}

	path, playwrightSkipped, ok := discoverPlaywrightBrowser(deps)
	if ok {
		return path, nil
	}

	return "", missingBrowserError(file, playwrightSkipped)
}

func resolveOverride(override string, deps discoveryDeps) (string, error) {
	hasSep := strings.ContainsRune(override, '/') || (filepath.Separator != '/' && strings.ContainsRune(override, filepath.Separator))
	resolved, err := deps.lookPath(override)
	if errors.Is(err, exec.ErrDot) {
		return "", fmt.Errorf("invalid %s %q: implicit current-directory lookup is not allowed", browserEnv, override)
	}
	if err != nil {
		return "", fmt.Errorf("invalid %s %q: %w", browserEnv, override, err)
	}
	if !hasSep {
		if !filepath.IsAbs(resolved) {
			return "", fmt.Errorf("invalid %s %q: implicit current-directory lookup is not allowed", browserEnv, override)
		}
		return resolved, nil
	}
	if !filepath.IsAbs(resolved) {
		wd, err := deps.getwd()
		if err != nil {
			return "", fmt.Errorf("invalid %s %q: %w", browserEnv, override, err)
		}
		resolved = filepath.Clean(filepath.Join(wd, resolved))
	}
	return resolved, nil
}

func discoverSystemBrowser(deps discoveryDeps) (string, bool) {
	switch deps.goos {
	case "darwin":
		var roots []string
		if deps.systemApps != "" {
			roots = append(roots, deps.systemApps)
		}
		if home, err := deps.userHomeDir(); err == nil && home != "" {
			roots = append(roots, filepath.Join(home, "Applications"))
		}
		apps := []string{
			filepath.Join("Google Chrome.app", "Contents", "MacOS", "Google Chrome"),
			filepath.Join("Chromium.app", "Contents", "MacOS", "Chromium"),
		}
		for _, app := range apps {
			for _, root := range roots {
				candidate := filepath.Join(root, app)
				if isExecutableFile(deps, candidate) {
					return candidate, true
				}
			}
		}
	case "linux":
		for _, name := range []string{"google-chrome-stable", "google-chrome", "chromium", "chromium-browser"} {
			resolved, err := deps.lookPath(name)
			if err == nil && filepath.IsAbs(resolved) {
				return resolved, true
			}
		}
	}
	return "", false
}

type playwrightCandidate struct {
	revision uint64
	family   browserFamily
	dirName  string
}

func discoverPlaywrightBrowser(deps discoveryDeps) (string, bool, bool) {
	archSuffix, ok := playwrightArchSuffix(deps.goos, deps.goarch)
	if !ok {
		return "", false, false
	}

	cacheRoot, skipped, ok := resolvePlaywrightCacheRoot(deps)
	if !ok {
		return "", skipped, false
	}

	entries, err := deps.readDir(cacheRoot)
	if err != nil {
		return "", false, false
	}

	var candidates []playwrightCandidate
	for _, entry := range entries {
		if !isDirEntry(deps, cacheRoot, entry) {
			continue
		}
		if c, ok := parsePlaywrightDir(entry.Name()); ok {
			candidates = append(candidates, c)
		}
	}

	slices.SortFunc(candidates, func(a, b playwrightCandidate) int {
		if a.revision != b.revision {
			return cmp.Compare(b.revision, a.revision)
		}
		if a.family != b.family {
			return cmp.Compare(a.family, b.family)
		}
		return cmp.Compare(a.dirName, b.dirName)
	})

	for _, c := range candidates {
		for _, rel := range playwrightExecutablePaths(deps.goos, archSuffix, c.family) {
			candidate := filepath.Join(cacheRoot, c.dirName, rel)
			if isExecutableFile(deps, candidate) {
				return candidate, false, true
			}
		}
	}

	return "", false, false
}

func resolvePlaywrightCacheRoot(deps discoveryDeps) (string, bool, bool) {
	pbPath := deps.getenv(playwrightBrowsersPathEnv)
	if pbPath == "0" {
		return "", true, false
	}
	if pbPath != "" {
		if filepath.IsAbs(pbPath) {
			return filepath.Clean(pbPath), false, true
		}
		base := deps.getenv(initCwdEnv)
		if base == "" {
			wd, err := deps.getwd()
			if err != nil || wd == "" {
				return "", false, false
			}
			base = wd
		} else if !filepath.IsAbs(base) {
			wd, err := deps.getwd()
			if err != nil || wd == "" {
				return "", false, false
			}
			base = filepath.Join(wd, base)
		}
		return filepath.Clean(filepath.Join(base, pbPath)), false, true
	}

	cacheDir, err := deps.userCacheDir()
	if err != nil || cacheDir == "" {
		return "", false, false
	}
	return filepath.Join(cacheDir, "ms-playwright"), false, true
}

func playwrightArchSuffix(goos, goarch string) (string, bool) {
	switch goos {
	case "darwin":
		switch goarch {
		case "amd64":
			return "x64", true
		case "arm64":
			return "arm64", true
		}
	case "linux":
		switch goarch {
		case "amd64":
			return "linux64", true
		case "arm64":
			return "linux-arm64", true
		}
	}
	return "", false
}

func parsePlaywrightDir(name string) (playwrightCandidate, bool) {
	var family browserFamily
	var rawRev string
	switch {
	case strings.HasPrefix(name, "chromium-"):
		family = familyFull
		rawRev = strings.TrimPrefix(name, "chromium-")
	case strings.HasPrefix(name, "chromium_headless_shell-"):
		family = familyHeadlessShell
		rawRev = strings.TrimPrefix(name, "chromium_headless_shell-")
	default:
		return playwrightCandidate{}, false
	}
	if rawRev == "" {
		return playwrightCandidate{}, false
	}
	for i := 0; i < len(rawRev); i++ {
		if rawRev[i] < '0' || rawRev[i] > '9' {
			return playwrightCandidate{}, false
		}
	}
	rev, err := strconv.ParseUint(rawRev, 10, 64)
	if err != nil {
		return playwrightCandidate{}, false
	}
	return playwrightCandidate{revision: rev, family: family, dirName: name}, true
}

func playwrightExecutablePaths(goos, archSuffix string, family browserFamily) [2]string {
	switch goos {
	case "darwin":
		switch family {
		case familyFull:
			return [2]string{
				filepath.Join("chrome-mac-"+archSuffix, "Google Chrome for Testing.app", "Contents", "MacOS", "Google Chrome for Testing"),
				filepath.Join("chrome-mac", "Chromium.app", "Contents", "MacOS", "Chromium"),
			}
		case familyHeadlessShell:
			return [2]string{
				filepath.Join("chrome-headless-shell-mac-"+archSuffix, "chrome-headless-shell"),
				filepath.Join("chrome-mac", "headless_shell"),
			}
		}
	case "linux":
		switch family {
		case familyFull:
			return [2]string{
				filepath.Join("chrome-"+archSuffix, "chrome"),
				filepath.Join("chrome-linux", "chrome"),
			}
		case familyHeadlessShell:
			return [2]string{
				filepath.Join("chrome-headless-shell-"+archSuffix, "chrome-headless-shell"),
				filepath.Join("chrome-linux", "headless_shell"),
			}
		}
	}
	return [2]string{}
}

func isDirEntry(deps discoveryDeps, root string, entry os.DirEntry) bool {
	if entry.IsDir() {
		return true
	}
	if entry.Type()&os.ModeSymlink != 0 {
		info, err := deps.stat(filepath.Join(root, entry.Name()))
		return err == nil && info.IsDir()
	}
	return false
}

func isExecutableFile(deps discoveryDeps, path string) bool {
	info, err := deps.stat(path)
	if err != nil {
		return false
	}
	return info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

func missingBrowserError(file string, playwrightSkipped bool) error {
	if file == "" {
		file = "<file>"
	}
	if playwrightSkipped {
		return fmt.Errorf("no local Chrome or Chromium browser found (PLAYWRIGHT_BROWSERS_PATH=0 skipped package-local cache); install Chrome/Chromium, set %s, or run: excaly open %s", browserEnv, file)
	}
	return fmt.Errorf("no local Chrome or Chromium browser found; install Chrome/Chromium, set %s, or run: excaly open %s", browserEnv, file)
}
