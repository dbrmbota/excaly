// Package selection stores and validates live canvas selection and viewport state.
package selection

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"sync"
)

const (
	MaxPayloadBytes int64 = 64 << 10 // 64 KiB
	MaxElementIDs         = 10_000
)

var ErrInvalid = errors.New("invalid selection")

type Viewport struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
	Zoom   float64 `json:"zoom"`
}

type State struct {
	SelectedElementIDs []string  `json:"selectedElementIds"`
	Viewport           *Viewport `json:"viewport"`
}

func NewState(selectedElementIDs []string, viewport *Viewport) (State, error) {
	if selectedElementIDs == nil {
		return State{}, fmt.Errorf("%w: selectedElementIds is required", ErrInvalid)
	}
	if len(selectedElementIDs) > MaxElementIDs {
		return State{}, fmt.Errorf("%w: too many selectedElementIds", ErrInvalid)
	}
	for _, id := range selectedElementIDs {
		if id == "" {
			return State{}, fmt.Errorf("%w: selectedElementIds must not contain empty strings", ErrInvalid)
		}
	}

	ids := slices.Clone(selectedElementIDs)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) == 0 {
		ids = []string{}
	}

	var vp *Viewport
	if viewport != nil {
		v := *viewport
		if !isFinite(v.X) || !isFinite(v.Y) || !isFinite(v.Width) || !isFinite(v.Height) || !isFinite(v.Zoom) {
			return State{}, fmt.Errorf("%w: viewport fields must be finite numbers", ErrInvalid)
		}
		if v.Width < 0 || v.Height < 0 || v.Zoom <= 0 {
			return State{}, fmt.Errorf("%w: viewport dimensions must be non-negative and zoom must be positive", ErrInvalid)
		}
		v.X = normalizeZero(v.X)
		v.Y = normalizeZero(v.Y)
		v.Width = normalizeZero(v.Width)
		v.Height = normalizeZero(v.Height)
		vp = &v
	}

	return State{
		SelectedElementIDs: ids,
		Viewport:           vp,
	}, nil
}

func ParseState(r io.Reader) (State, error) {
	dec := json.NewDecoder(r)
	var raw State
	if err := dec.Decode(&raw); err != nil {
		return State{}, err
	}
	var trailing json.RawMessage
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err != nil {
			return State{}, err
		}
		return State{}, fmt.Errorf("%w: unexpected data after request body", ErrInvalid)
	}
	return NewState(raw.SelectedElementIDs, raw.Viewport)
}

type Store struct {
	mu    sync.RWMutex
	state State
}

func NewStore() *Store {
	return &Store{
		state: State{SelectedElementIDs: []string{}},
	}
}

func (s *Store) Set(state State) {
	cp := cloneState(state)
	s.mu.Lock()
	s.state = cp
	s.mu.Unlock()
}

func (s *Store) Snapshot() State {
	s.mu.RLock()
	cp := cloneState(s.state)
	s.mu.RUnlock()
	return cp
}

func (s *Store) Reset() {
	s.mu.Lock()
	s.state = State{SelectedElementIDs: []string{}}
	s.mu.Unlock()
}

func cloneState(state State) State {
	ids := make([]string, len(state.SelectedElementIDs))
	copy(ids, state.SelectedElementIDs)
	var vp *Viewport
	if state.Viewport != nil {
		v := *state.Viewport
		vp = &v
	}
	return State{
		SelectedElementIDs: ids,
		Viewport:           vp,
	}
}

func isFinite(f float64) bool {
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

func normalizeZero(f float64) float64 {
	if f == 0 {
		return 0
	}
	return f
}
