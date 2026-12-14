package inspect_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dbrmbota/excaly/internal/inspect"
)

const richSceneJSON = `{
	"type": "excalidraw",
	"version": 2,
	"elements": [
		{"id": "f1", "type": "frame", "name": " Auth Flow ", "x": 0, "y": 0, "width": 400, "height": 300},
		{"id": "f2", "type": "frame", "name": "Billing", "x": 600, "y": 0, "width": 300, "height": 300},
		{
			"id": "n1",
			"type": "rectangle",
			"x": 20,
			"y": 40,
			"width": 100,
			"height": 60,
			"frameId": "f1",
			"groupIds": ["g1"],
			"link": "https://example.com/auth"
		},
		{"id": "t1", "type": "text", "x": 30, "y": 50, "width": 80, "height": 20, "containerId": "n1", "text": "Login"},
		{"id": "t1b", "type": "text", "x": 30, "y": 70, "width": 80, "height": 20, "containerId": "n1", "text": "", "originalText": "Service"},
		{
			"id": "n2",
			"type": "ellipse",
			"x": 220,
			"y": 40,
			"width": 100,
			"height": 60,
			"frameId": "f1",
			"boundElements": [{"id": "t2", "type": "text"}]
		},
		{"id": "t2", "type": "text", "x": 230, "y": 60, "width": 80, "height": 20, "text": "Token Store"},
		{"id": "n3", "type": "image", "x": 650, "y": 50, "width": 80, "height": 80, "frameId": "f2", "fileId": "file-abc"},
		{"id": "t-standalone", "type": "text", "x": 20, "y": 450, "width": 90, "height": 20, "text": "Orphan note", "containerId": "missing-id"},
		{
			"id": "e1",
			"type": "arrow",
			"x": 120,
			"y": 70,
			"points": [[0, 0], [100, 0]],
			"startBinding": {"elementId": "n1"},
			"endBinding": {"elementId": "n2"},
			"endArrowhead": "arrow"
		},
		{"id": "e1-lbl", "type": "text", "x": 150, "y": 55, "width": 40, "height": 20, "containerId": "e1", "text": "issues"},
		{
			"id": "e2",
			"type": "arrow",
			"x": 320,
			"y": 70,
			"points": [[0, 0], [330, 0]],
			"startBinding": {"elementId": "n2"},
			"endBinding": {"elementId": "n3"}
		},
		{
			"id": "fd1",
			"type": "freedraw",
			"x": 20,
			"y": 115,
			"strokeColor": "#e03131",
			"points": [[0, 0], [100, 0]]
		},
		{
			"id": "fd2",
			"type": "freedraw",
			"x": 650,
			"y": 150,
			"strokeColor": "#2f9e44",
			"points": [[0, 0], [80, 0]]
		}
	]
}`

func TestInspectBytesFullScene(t *testing.T) {
	s, err := inspect.InspectBytes([]byte(richSceneJSON), inspect.Options{DisplayPath: "arch.excalidraw"})
	if err != nil {
		t.Fatalf("InspectBytes() error: %v", err)
	}
	if s.Notice != inspect.PromptInjectionNotice {
		t.Errorf("Notice = %q", s.Notice)
	}
	if s.File != "arch.excalidraw" {
		t.Errorf("File = %q", s.File)
	}
	if s.Counts != (inspect.Counts{Frames: 2, Nodes: 4, Edges: 2, Freehand: 2}) {
		t.Fatalf("Counts = %+v", s.Counts)
	}
	if s.Bounds == nil || *s.Bounds != (inspect.Bounds{X: 0, Y: 0, Width: 900, Height: 470}) {
		t.Errorf("Bounds = %+v", s.Bounds)
	}

	if s.Nodes[0].ID != "n1" || s.Nodes[0].Label != "Login\nService" || s.Nodes[0].Link != "https://example.com/auth" || !reflect.DeepEqual(s.Nodes[0].GroupIDs, []string{"g1"}) {
		t.Errorf("Nodes[0] = %+v", s.Nodes[0])
	}
	if s.Nodes[1].ID != "n2" || s.Nodes[1].Label != "Token Store" || len(s.Nodes[1].GroupIDs) != 0 {
		t.Errorf("Nodes[1] = %+v", s.Nodes[1])
	}
	if s.Nodes[2].ID != "n3" || s.Nodes[2].FileID != "file-abc" {
		t.Errorf("Nodes[2] = %+v", s.Nodes[2])
	}
	if s.Nodes[3].ID != "t-standalone" || s.Nodes[3].Label != "Orphan note" {
		t.Errorf("Nodes[3] = %+v", s.Nodes[3])
	}
	if s.Edges[0].ID != "e1" || s.Edges[0].From != "n1" || s.Edges[0].To != "n2" || s.Edges[0].Label != "issues" || s.Edges[0].EndArrowhead != "arrow" {
		t.Errorf("Edges[0] = %+v", s.Edges[0])
	}
	wantNearby := []inspect.NearbyTarget{{ID: "n1", Distance: 15}, {ID: "e1", Distance: 45}}
	if s.Freehand[0].ID != "fd1" || s.Freehand[0].StrokeColor != "#e03131" || !reflect.DeepEqual(s.Freehand[0].Nearby, wantNearby) {
		t.Errorf("Freehand[0] = %+v", s.Freehand[0])
	}
}

func TestInspectFileErrorsAndSymlinks(t *testing.T) {
	dir := t.TempDir()
	if _, err := inspect.InspectFile(filepath.Join(dir, "missing.excalidraw"), inspect.Options{}); err == nil {
		t.Error("expected error for missing file")
	}
	if _, err := inspect.InspectFile(dir, inspect.Options{}); err == nil {
		t.Error("expected error for directory")
	}

	target := filepath.Join(dir, "real.excalidraw")
	if err := os.WriteFile(target, []byte(`{"elements":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.excalidraw")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	s, err := inspect.InspectFile(link, inspect.Options{DisplayPath: "link.excalidraw"})
	if err != nil {
		t.Fatalf("InspectFile(symlink) error: %v", err)
	}
	if s.File != "link.excalidraw" || s.Bounds != nil {
		t.Errorf("symlink summary = %+v", s)
	}

	sDefault, err := inspect.InspectFile(link, inspect.Options{})
	if err != nil {
		t.Fatalf("InspectFile(symlink default path) error: %v", err)
	}
	if sDefault.File == "" || !strings.HasSuffix(sDefault.File, "real.excalidraw") {
		t.Errorf("expected resolved path as default File, got %q", sDefault.File)
	}
}

func TestInspectFrameFiltering(t *testing.T) {
	s, err := inspect.InspectBytes([]byte(richSceneJSON), inspect.Options{Frame: "  auth flow "})
	if err != nil {
		t.Fatalf("InspectBytes(--frame) error: %v", err)
	}
	if s.FrameFilter != "  auth flow " {
		t.Errorf("FrameFilter = %q", s.FrameFilter)
	}
	if s.Counts != (inspect.Counts{Frames: 1, Nodes: 2, Edges: 2, Freehand: 1}) {
		t.Fatalf("frame Counts = %+v, want 1 frame, 2 nodes, 2 edges, 1 freehand", s.Counts)
	}
	if s.Freehand[0].ID != "fd1" {
		t.Errorf("expected fd1 overlapping f1, got %+v", s.Freehand)
	}

	collisionScene := `{
		"elements": [
			{"id": "alpha", "type": "frame", "name": "First", "x": 0, "y": 0, "width": 100, "height": 100},
			{"id": "f-other", "type": "frame", "name": "alpha", "x": 500, "y": 0, "width": 100, "height": 100}
		]
	}`
	sID, err := inspect.InspectBytes([]byte(collisionScene), inspect.Options{Frame: "alpha"})
	if err != nil {
		t.Fatalf("InspectBytes(frame ID collision) error: %v", err)
	}
	if len(sID.Frames) != 1 || sID.Frames[0].ID != "alpha" {
		t.Errorf("expected exact ID match 'alpha', got %+v", sID.Frames)
	}

	if _, err := inspect.InspectBytes([]byte(richSceneJSON), inspect.Options{Frame: "nope"}); err == nil {
		t.Error("expected error for missing frame")
	}
	if _, err := inspect.InspectBytes([]byte(richSceneJSON), inspect.Options{Frame: "   "}); err == nil {
		t.Error("expected error for whitespace-only frame")
	}
	ambigScene := `{
		"elements": [
			{"id": "a", "type": "frame", "name": "Dup", "x": 0, "y": 0, "width": 10, "height": 10},
			{"id": "b", "type": "frame", "name": "dup", "x": 20, "y": 0, "width": 10, "height": 10}
		]
	}`
	if _, err := inspect.InspectBytes([]byte(ambigScene), inspect.Options{Frame: "DUP"}); err == nil {
		t.Error("expected error for ambiguous frame name")
	}
}

func TestInspectSelectedExpansion(t *testing.T) {
	vp := &inspect.Viewport{X: 10, Y: 20, Width: 800, Height: 600, Zoom: 1.5}

	t.Run("bound text promotion + node expansion + unresolved ids", func(t *testing.T) {
		s, err := inspect.InspectBytes([]byte(richSceneJSON), inspect.Options{
			Selection: &inspect.LiveSelection{
				SelectedElementIDs: []string{"t1", "unsaved-1"},
				Viewport:           vp,
			},
		})
		if err != nil {
			t.Fatalf("InspectBytes() error: %v", err)
		}
		if !reflect.DeepEqual(s.Selection.SelectedElementIDs, []string{"n1"}) {
			t.Errorf("SelectedElementIDs = %v, want [n1]", s.Selection.SelectedElementIDs)
		}
		if !reflect.DeepEqual(s.Selection.UnresolvedIDs, []string{"unsaved-1"}) {
			t.Errorf("UnresolvedIDs = %v, want [unsaved-1]", s.Selection.UnresolvedIDs)
		}
		if s.Selection.Viewport == nil || *s.Selection.Viewport != *vp {
			t.Errorf("Viewport = %+v, want %+v", s.Selection.Viewport, vp)
		}
		if s.Counts != (inspect.Counts{Frames: 0, Nodes: 1, Edges: 1, Freehand: 1}) {
			t.Fatalf("Counts = %+v", s.Counts)
		}
		if s.Nodes[0].ID != "n1" || s.Edges[0].ID != "e1" || s.Freehand[0].ID != "fd1" {
			t.Errorf("unexpected expanded elements: nodes=%+v edges=%+v freehand=%+v", s.Nodes, s.Edges, s.Freehand)
		}
	})

	t.Run("empty resolved selection returns empty elements with live viewport", func(t *testing.T) {
		s, err := inspect.InspectBytes([]byte(richSceneJSON), inspect.Options{
			Selection: &inspect.LiveSelection{
				SelectedElementIDs: []string{"only-missing"},
				Viewport:           vp,
			},
		})
		if err != nil {
			t.Fatalf("InspectBytes() error: %v", err)
		}
		if len(s.Frames)+len(s.Nodes)+len(s.Edges)+len(s.Freehand) != 0 || s.Bounds != nil {
			t.Errorf("expected empty elements and nil bounds, got %+v", s)
		}
		if s.Selection == nil || s.Selection.Viewport == nil || *s.Selection.Viewport != *vp {
			t.Errorf("expected live viewport preserved: %+v", s.Selection)
		}
		if !reflect.DeepEqual(s.Selection.UnresolvedIDs, []string{"only-missing"}) {
			t.Errorf("UnresolvedIDs = %v", s.Selection.UnresolvedIDs)
		}
	})

	t.Run("selected edge expands to endpoint nodes and nearby freehand", func(t *testing.T) {
		s, err := inspect.InspectBytes([]byte(richSceneJSON), inspect.Options{
			Selection: &inspect.LiveSelection{SelectedElementIDs: []string{"e2"}},
		})
		if err != nil {
			t.Fatalf("InspectBytes() error: %v", err)
		}
		if s.Counts != (inspect.Counts{Frames: 0, Nodes: 2, Edges: 1, Freehand: 0}) {
			t.Fatalf("Counts = %+v", s.Counts)
		}
		if s.Nodes[0].ID != "n2" || s.Nodes[1].ID != "n3" || s.Edges[0].ID != "e2" {
			t.Errorf("unexpected elements: nodes=%+v edges=%+v", s.Nodes, s.Edges)
		}
	})

	t.Run("selected freehand expands to nearby targets", func(t *testing.T) {
		s, err := inspect.InspectBytes([]byte(richSceneJSON), inspect.Options{
			Selection: &inspect.LiveSelection{SelectedElementIDs: []string{"fd2"}},
		})
		if err != nil {
			t.Fatalf("InspectBytes() error: %v", err)
		}
		if s.Counts != (inspect.Counts{Frames: 0, Nodes: 1, Edges: 0, Freehand: 1}) {
			t.Fatalf("Counts = %+v", s.Counts)
		}
		if s.Nodes[0].ID != "n3" || s.Freehand[0].ID != "fd2" {
			t.Errorf("unexpected elements: nodes=%+v freehand=%+v", s.Nodes, s.Freehand)
		}
	})

	t.Run("selected frame expands to M(F) plus attached edges", func(t *testing.T) {
		s, err := inspect.InspectBytes([]byte(richSceneJSON), inspect.Options{
			Selection: &inspect.LiveSelection{SelectedElementIDs: []string{"f1"}},
		})
		if err != nil {
			t.Fatalf("InspectBytes() error: %v", err)
		}
		if s.Counts != (inspect.Counts{Frames: 1, Nodes: 2, Edges: 2, Freehand: 1}) {
			t.Fatalf("Counts = %+v", s.Counts)
		}
	})

	t.Run("selected combined with frame validates frame first then intersects", func(t *testing.T) {
		if _, err := inspect.InspectBytes([]byte(richSceneJSON), inspect.Options{
			Frame:     "missing",
			Selection: &inspect.LiveSelection{SelectedElementIDs: []string{}},
		}); err == nil {
			t.Error("expected frame validation error even when selection is empty")
		}

		s, err := inspect.InspectBytes([]byte(richSceneJSON), inspect.Options{
			Frame:     "Billing",
			Selection: &inspect.LiveSelection{SelectedElementIDs: []string{"n2"}},
		})
		if err != nil {
			t.Fatalf("InspectBytes() error: %v", err)
		}
		if s.Counts != (inspect.Counts{Frames: 0, Nodes: 0, Edges: 1, Freehand: 0}) || s.Edges[0].ID != "e2" {
			t.Fatalf("expected only e2 in Billing intersection, got %+v", s)
		}
	})
}
