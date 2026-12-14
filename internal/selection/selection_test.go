package selection_test

import (
	"errors"
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/dbrmbota/excaly/internal/selection"
)

func TestNewStateNormalizesAndCopies(t *testing.T) {
	inIDs := []string{"b", "a", "b"}
	inVP := &selection.Viewport{X: math.Copysign(0, -1), Y: -12, Width: 800, Height: 600, Zoom: 1.5}

	state, err := selection.NewState(inIDs, inVP)
	if err != nil {
		t.Fatalf("NewState() error: %v", err)
	}
	inIDs[0] = "mutated"
	inVP.X = 99

	want := selection.State{
		SelectedElementIDs: []string{"a", "b"},
		Viewport:           &selection.Viewport{X: 0, Y: -12, Width: 800, Height: 600, Zoom: 1.5},
	}
	if !reflect.DeepEqual(state, want) {
		t.Fatalf("state = %+v, want %+v", state, want)
	}
	if math.Signbit(state.Viewport.X) {
		t.Error("viewport.x preserved negative zero")
	}
}

func TestNewStateValidation(t *testing.T) {
	tooMany := make([]string, selection.MaxElementIDs+1)
	for i := range tooMany {
		tooMany[i] = "a"
	}

	cases := []struct {
		name string
		ids  []string
		vp   *selection.Viewport
	}{
		{"nil ids", nil, nil},
		{"empty id", []string{"ok", ""}, nil},
		{"too many ids", tooMany, nil},
		{"NaN x", []string{}, &selection.Viewport{X: math.NaN(), Width: 10, Height: 10, Zoom: 1}},
		{"Inf zoom", []string{}, &selection.Viewport{Width: 10, Height: 10, Zoom: math.Inf(1)}},
		{"negative width", []string{}, &selection.Viewport{Width: -1, Height: 10, Zoom: 1}},
		{"negative height", []string{}, &selection.Viewport{Width: 10, Height: -1, Zoom: 1}},
		{"zero zoom", []string{}, &selection.Viewport{Width: 10, Height: 10, Zoom: 0}},
		{"negative zoom", []string{}, &selection.Viewport{Width: 10, Height: 10, Zoom: -1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := selection.NewState(tc.ids, tc.vp)
			if !errors.Is(err, selection.ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestParseState(t *testing.T) {
	state, err := selection.ParseState(strings.NewReader(`{
		"selectedElementIds": ["b", "a", "b"],
		"viewport": {"x": -0, "y": 5, "width": 100, "height": 50, "zoom": 2}
	}`))
	if err != nil {
		t.Fatalf("ParseState() error: %v", err)
	}
	if !reflect.DeepEqual(state.SelectedElementIDs, []string{"a", "b"}) {
		t.Errorf("ids = %v, want [a b]", state.SelectedElementIDs)
	}
	if state.Viewport == nil || state.Viewport.X != 0 || math.Signbit(state.Viewport.X) || state.Viewport.Zoom != 2 {
		t.Errorf("viewport = %+v", state.Viewport)
	}

	if _, err := selection.ParseState(strings.NewReader(`{"selectedElementIds":[]}{}`)); !errors.Is(err, selection.ErrInvalid) {
		t.Errorf("trailing JSON err = %v, want ErrInvalid", err)
	}
	if _, err := selection.ParseState(strings.NewReader(`{"selectedElementIds":`)); err == nil {
		t.Error("expected decode error for truncated JSON")
	}
}

func TestStoreDefensiveCopiesResetAndConcurrency(t *testing.T) {
	store := selection.NewStore()
	if snap := store.Snapshot(); len(snap.SelectedElementIDs) != 0 || snap.SelectedElementIDs == nil || snap.Viewport != nil {
		t.Fatalf("initial snapshot = %+v, want empty non-nil slice and nil viewport", snap)
	}

	inputIDs := []string{"a", "b"}
	inputVP := &selection.Viewport{X: 1, Y: 2, Width: 300, Height: 200, Zoom: 1.5}
	store.Set(selection.State{SelectedElementIDs: inputIDs, Viewport: inputVP})

	inputIDs[0] = "mutated"
	inputVP.X = 999

	snap := store.Snapshot()
	if !reflect.DeepEqual(snap.SelectedElementIDs, []string{"a", "b"}) || snap.Viewport.X != 1 {
		t.Fatalf("input mutation leaked into store: %+v", snap)
	}

	snap.SelectedElementIDs[0] = "mutated2"
	snap.Viewport.Zoom = 99
	snap2 := store.Snapshot()
	if !reflect.DeepEqual(snap2.SelectedElementIDs, []string{"a", "b"}) || snap2.Viewport.Zoom != 1.5 {
		t.Fatalf("snapshot mutation leaked into store: %+v", snap2)
	}

	store.Reset()
	if reset := store.Snapshot(); len(reset.SelectedElementIDs) != 0 || reset.SelectedElementIDs == nil || reset.Viewport != nil {
		t.Fatalf("reset snapshot = %+v, want empty", reset)
	}

	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := range 50 {
				store.Set(selection.State{
					SelectedElementIDs: []string{"a", "b"},
					Viewport:           &selection.Viewport{X: float64(worker + i), Width: 10, Height: 10, Zoom: 1},
				})
				_ = store.Snapshot()
				if i%10 == 0 {
					store.Reset()
				}
			}
		}(g)
	}
	wg.Wait()
}
