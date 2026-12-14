// Package render captures a saved scene, delegates export to an Executor, and
// commits the image atomically.
package render

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dbrmbota/excaly/internal/atomicfile"
	"github.com/dbrmbota/excaly/internal/paths"
)

const (
	MinTimeout = time.Millisecond
	MaxTimeout = 5 * time.Minute

	// MaxSceneBytes caps the scene read from disk; the wire envelope shares the limit.
	MaxSceneBytes = 64 << 20

	newImageMode os.FileMode = 0o600
)

// ErrNoTab means no browser tab could take the request before dispatch.
var ErrNoTab = errors.New("no open browser tab")

type Format string

const (
	FormatPNG Format = "png"
	FormatSVG Format = "svg"
)

type Background string

const (
	BackgroundScene       Background = "scene"
	BackgroundTransparent Background = "transparent"
)

type Options struct {
	Format     Format     `json:"format"`
	Frame      string     `json:"frame,omitempty"`
	ElementIDs []string   `json:"elementIds,omitempty"`
	Scale      float64    `json:"scale"`
	Background Background `json:"background"`
}

type Payload struct {
	Scene   json.RawMessage `json:"scene"`
	Options Options         `json:"options"`
}

type Input struct {
	File    string
	Payload Payload
}

type Image struct {
	Bytes  []byte
	Format Format
	Width  float64
	Height float64
}

type Report struct {
	Path   string  `json:"path"`
	Format Format  `json:"format"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type Request struct {
	Source  string
	Output  string
	Options Options
	Timeout time.Duration
}

type Executor interface {
	Execute(ctx context.Context, in Input) (Image, error)
}

type Service struct {
	Live     Executor
	Fallback Executor
}

func (s Service) Run(ctx context.Context, req Request) (Report, error) {
	opts, err := req.validate()
	if err != nil {
		return Report{}, err
	}
	if s.Live == nil {
		return Report{}, errors.New("render: no live executor configured")
	}
	ctx, cancel := context.WithTimeout(ctx, req.Timeout)
	defer cancel()

	source, err := resolveSource(req.Source)
	if err != nil {
		return Report{}, err
	}
	if _, _, err := checkDestination(req.Output, source.info, source.path); err != nil {
		return Report{}, err
	}
	scene, err := readScene(source.path, MaxSceneBytes)
	if err != nil {
		return Report{}, err
	}
	if err := ctx.Err(); err != nil {
		return Report{}, runError(req, err)
	}

	in := Input{File: source.path, Payload: Payload{Scene: scene, Options: opts}}
	img, err := s.execute(ctx, in)
	if cerr := ctx.Err(); cerr != nil {
		return Report{}, runError(req, cerr)
	}
	if err != nil {
		return Report{}, runError(req, err)
	}
	if err := validateImage(img, opts.Format); err != nil {
		return Report{}, err
	}

	target, mode, err := checkDestination(req.Output, source.info, source.path)
	if err != nil {
		return Report{}, err
	}
	if err := atomicfile.Write(ctx, target, img.Bytes, mode); err != nil {
		return Report{}, runError(req, err)
	}
	return Report{Path: req.Output, Format: img.Format, Width: img.Width, Height: img.Height}, nil
}

func (s Service) execute(ctx context.Context, in Input) (Image, error) {
	img, err := s.Live.Execute(ctx, in)
	if !errors.Is(err, ErrNoTab) || ctx.Err() != nil || s.Fallback == nil {
		return img, err
	}
	return s.Fallback.Execute(ctx, in)
}

func (r Request) validate() (Options, error) {
	opts := r.Options
	if r.Source == "" {
		return opts, errors.New("source file is required")
	}
	format, err := formatForOutput(r.Output)
	if err != nil {
		return opts, err
	}
	opts.Format = format
	if r.Timeout < MinTimeout || r.Timeout > MaxTimeout {
		return opts, fmt.Errorf("timeout %s out of range (%s to %s)", r.Timeout, MinTimeout, MaxTimeout)
	}
	if opts.Frame != "" && strings.TrimSpace(opts.Frame) == "" {
		return opts, errors.New("frame must not be blank")
	}
	if opts.Frame != "" && len(opts.ElementIDs) > 0 {
		return opts, errors.New("frame and elements cannot be combined")
	}
	for _, id := range opts.ElementIDs {
		if id == "" {
			return opts, errors.New("element IDs must not be empty")
		}
	}
	if math.IsNaN(opts.Scale) || math.IsInf(opts.Scale, 0) || opts.Scale <= 0 {
		return opts, fmt.Errorf("scale %v must be a finite positive number", opts.Scale)
	}
	switch opts.Background {
	case "":
		opts.Background = BackgroundScene
	case BackgroundScene, BackgroundTransparent:
	default:
		return opts, fmt.Errorf("background %q must be scene or transparent", opts.Background)
	}
	return opts, nil
}

func formatForOutput(output string) (Format, error) {
	if output == "" {
		return "", errors.New("output path is required")
	}
	switch strings.ToLower(filepath.Ext(output)) {
	case ".png":
		return FormatPNG, nil
	case ".svg":
		return FormatSVG, nil
	default:
		return "", fmt.Errorf("unsupported output extension %q (use .png or .svg)", filepath.Ext(output))
	}
}

type sourceFile struct {
	path string
	info os.FileInfo
}

func resolveSource(path string) (sourceFile, error) {
	resolved, err := paths.Resolve(path)
	if err != nil {
		return sourceFile{}, fmt.Errorf("resolve %s: %w", path, err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return sourceFile{}, fmt.Errorf("source %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return sourceFile{}, fmt.Errorf("source %s is not a regular file", path)
	}
	return sourceFile{path: resolved, info: info}, nil
}

func readScene(path string, limit int64) (json.RawMessage, error) {
	f, err := os.Open(path) //nolint:gosec // G304: path is resolved once by paths.Resolve
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("scene exceeds %d bytes", limit)
	}
	if err := checkScene(raw); err != nil {
		return nil, fmt.Errorf("%s is not a renderable scene: %w", path, err)
	}
	return raw, nil
}

func checkScene(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	var obj map[string]json.RawMessage
	if err := dec.Decode(&obj); err != nil || obj == nil {
		return errors.New("top-level value must be a JSON object")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("unexpected data after JSON object")
	}
	elements := bytes.TrimSpace(obj["elements"])
	if len(elements) == 0 || elements[0] != '[' {
		return errors.New("\"elements\" must be an array")
	}
	return nil
}

// checkDestination resolves the parent only, so a symlinked leaf is rejected rather than followed.
func checkDestination(output string, source os.FileInfo, sourcePath string) (string, os.FileMode, error) {
	abs, err := filepath.Abs(output)
	if err != nil {
		return "", 0, err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return "", 0, fmt.Errorf("output directory: %w", err)
	}
	parentInfo, err := os.Stat(parent)
	if err != nil {
		return "", 0, fmt.Errorf("output directory: %w", err)
	}
	if !parentInfo.IsDir() {
		return "", 0, fmt.Errorf("output parent %s is not a directory", parent)
	}
	target := filepath.Join(parent, filepath.Base(abs))
	if target == sourcePath {
		return "", 0, fmt.Errorf("output %s is the source file", output)
	}
	info, err := os.Lstat(target)
	if errors.Is(err, os.ErrNotExist) {
		return target, newImageMode, nil
	}
	if err != nil {
		return "", 0, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", 0, fmt.Errorf("output %s is a symlink", output)
	}
	if !info.Mode().IsRegular() {
		return "", 0, fmt.Errorf("output %s is not a regular file", output)
	}
	if os.SameFile(source, info) {
		return "", 0, fmt.Errorf("output %s is the source file", output)
	}
	return target, info.Mode().Perm(), nil
}

func validateImage(img Image, want Format) error {
	if len(img.Bytes) == 0 {
		return errors.New("renderer returned an empty image")
	}
	if img.Format != want {
		return fmt.Errorf("renderer returned %q image, want %q", img.Format, want)
	}
	return nil
}

func runError(req Request, err error) error {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("render timed out after %s: %w", req.Timeout, err)
	case errors.Is(err, ErrNoTab):
		return fmt.Errorf("%w for %s (run: excaly open %s)", ErrNoTab, req.Source, req.Source)
	default:
		return err
	}
}
