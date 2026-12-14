package inspect

import (
	"math"
	"reflect"
	"testing"
)

func TestElementWorldGeometryRotationAndNegativeDims(t *testing.T) {
	// Negative width/height normalized cleanly.
	box, pts := elementWorldGeometry(100, 100, -40, -20, 0, nil)
	if pts != nil {
		t.Errorf("expected nil pts for box element")
	}
	want := aabb{minX: 60, minY: 80, maxX: 100, maxY: 100}
	if box != want {
		t.Errorf("negative dims aabb = %+v, want %+v", box, want)
	}

	// 200x100 rectangle rotated 90 degrees around center (100, 50) becomes 100x200 at [50..150, -50..150].
	rotBox, _ := elementWorldGeometry(0, 0, 200, 100, math.Pi/2, nil)
	gotBounds := rotBox.toBounds()
	wantBounds := Bounds{X: 50, Y: -50, Width: 100, Height: 200}
	if gotBounds != wantBounds {
		t.Errorf("90deg rotated bounds = %+v, want %+v", gotBounds, wantBounds)
	}

	// Linear element rotated 90 degrees around points bbox center (50, 0).
	_, rotPts := elementWorldGeometry(0, 0, 100, 0, math.Pi/2, []point{{0, 0}, {100, 0}})
	if len(rotPts) != 2 || math.Abs(rotPts[0].x-50) > 1e-6 || math.Abs(rotPts[0].y-(-50)) > 1e-6 ||
		math.Abs(rotPts[1].x-50) > 1e-6 || math.Abs(rotPts[1].y-50) > 1e-6 {
		t.Errorf("rotated points = %+v, want (50,-50)->(50,50)", rotPts)
	}
}

func makeCirclePoints(cx, cy, r float64, steps int) []point {
	pts := make([]point, steps+1)
	for i := range steps + 1 {
		theta := 2 * math.Pi * float64(i) / float64(steps)
		pts[i] = point{x: cx + r*math.Cos(theta), y: cy + r*math.Sin(theta)}
	}
	return pts
}

func TestFreedrawProximityScenarios(t *testing.T) {
	boxTarget := parsedElement{
		order:    0,
		id:       "box-1",
		kind:     kindNode,
		elemType: "rectangle",
		aabb:     aabb{minX: 80, minY: 80, maxX: 120, maxY: 120},
	}
	edgeTarget := parsedElement{
		order:       1,
		id:          "edge-1",
		kind:        kindEdge,
		elemType:    "arrow",
		aabb:        aabb{minX: 300, minY: 100, maxX: 400, maxY: 100},
		worldPoints: []point{{x: 300, y: 100}, {x: 400, y: 100}},
	}

	t.Run("circle loop containment without touching", func(t *testing.T) {
		circle := parsedElement{
			id:          "fd-circle",
			kind:        kindFreedraw,
			worldPoints: makeCirclePoints(100, 100, 60, 24),
		}
		circle.aabb = pointsAABB(circle.worldPoints)
		isLoop, overlaps, nearby := computeFreehandProximity(circle, []parsedElement{boxTarget, edgeTarget})
		if !isLoop {
			t.Fatal("expected circle stroke to be detected as closed loop")
		}
		if !reflect.DeepEqual(overlaps, []string{"box-1"}) {
			t.Errorf("overlaps = %v, want [box-1]", overlaps)
		}
		if len(nearby) != 0 {
			t.Errorf("nearby = %+v, want empty", nearby)
		}
	})

	t.Run("underline nearby", func(t *testing.T) {
		underline := parsedElement{
			id:          "fd-underline",
			kind:        kindFreedraw,
			worldPoints: []point{{x: 80, y: 135}, {x: 120, y: 135}},
		}
		underline.aabb = pointsAABB(underline.worldPoints)
		isLoop, overlaps, nearby := computeFreehandProximity(underline, []parsedElement{boxTarget})
		if isLoop {
			t.Error("expected underline not to be a loop")
		}
		if len(overlaps) != 0 {
			t.Errorf("overlaps = %v, want empty", overlaps)
		}
		want := []NearbyTarget{{ID: "box-1", Distance: 15}}
		if !reflect.DeepEqual(nearby, want) {
			t.Errorf("nearby = %+v, want %+v", nearby, want)
		}
	})

	t.Run("edge slash overlaps polyline", func(t *testing.T) {
		slash := parsedElement{
			id:          "fd-slash",
			kind:        kindFreedraw,
			worldPoints: []point{{x: 340, y: 80}, {x: 360, y: 120}},
		}
		slash.aabb = pointsAABB(slash.worldPoints)
		isLoop, overlaps, nearby := computeFreehandProximity(slash, []parsedElement{boxTarget, edgeTarget})
		if isLoop {
			t.Error("expected slash not to be a loop")
		}
		if !reflect.DeepEqual(overlaps, []string{"edge-1"}) {
			t.Errorf("overlaps = %v, want [edge-1]", overlaps)
		}
		if len(nearby) != 0 {
			t.Errorf("nearby = %+v, want empty", nearby)
		}
	})

	t.Run("L-stroke outside box is non-loop and non-overlap", func(t *testing.T) {
		lStroke := parsedElement{
			id:          "fd-l",
			kind:        kindFreedraw,
			worldPoints: []point{{x: 60, y: 60}, {x: 60, y: 140}, {x: 140, y: 140}, {x: 145, y: 140}},
		}
		lStroke.aabb = pointsAABB(lStroke.worldPoints)
		isLoop, overlaps, nearby := computeFreehandProximity(lStroke, []parsedElement{boxTarget})
		if isLoop {
			t.Error("expected L-stroke not to be detected as loop")
		}
		if len(overlaps) != 0 {
			t.Errorf("overlaps = %v, want empty", overlaps)
		}
		if len(nearby) != 1 || nearby[0].ID != "box-1" || nearby[0].Distance != 20 {
			t.Errorf("nearby = %+v, want box-1 at dist 20", nearby)
		}
	})

	t.Run("short diagonal non-loop", func(t *testing.T) {
		shortDiag := parsedElement{
			id:          "fd-short",
			kind:        kindFreedraw,
			worldPoints: []point{{x: 0, y: 0}, {x: 4, y: 4}, {x: 8, y: 8}, {x: 1, y: 1}},
		}
		shortDiag.aabb = pointsAABB(shortDiag.worldPoints)
		isLoop, _, _ := computeFreehandProximity(shortDiag, nil)
		if isLoop {
			t.Error("expected <=12px bbox stroke not to be detected as loop")
		}
	})

	t.Run("single-point freedraw falls back to AABB distance", func(t *testing.T) {
		dot := parsedElement{
			id:          "fd-dot",
			kind:        kindFreedraw,
			aabb:        aabb{minX: 100, minY: 130, maxX: 100, maxY: 130},
			worldPoints: []point{{x: 100, y: 130}},
		}
		isLoop, overlaps, nearby := computeFreehandProximity(dot, []parsedElement{boxTarget})
		if isLoop || len(overlaps) != 0 {
			t.Errorf("dot isLoop=%v overlaps=%v, want false/empty", isLoop, overlaps)
		}
		want := []NearbyTarget{{ID: "box-1", Distance: 10}}
		if !reflect.DeepEqual(nearby, want) {
			t.Errorf("nearby = %+v, want %+v", nearby, want)
		}
	})
}

func TestFreedrawProximityTop5CapAndTieBreaking(t *testing.T) {
	stroke := parsedElement{
		id:          "fd",
		kind:        kindFreedraw,
		worldPoints: []point{{x: 0, y: 0}, {x: 10, y: 0}},
	}
	stroke.aabb = pointsAABB(stroke.worldPoints)

	// 7 targets: one out of range (49), two tied at dist 20, four closer/further within 48.
	targets := []parsedElement{
		{order: 0, id: "t-far", kind: kindNode, aabb: aabb{minX: 0, minY: 49, maxX: 10, maxY: 59}},
		{order: 1, id: "t-20-first", kind: kindNode, aabb: aabb{minX: 0, minY: 20, maxX: 10, maxY: 30}},
		{order: 2, id: "t-5", kind: kindNode, aabb: aabb{minX: 0, minY: 5, maxX: 10, maxY: 15}},
		{order: 3, id: "t-20-second", kind: kindNode, aabb: aabb{minX: 0, minY: -30, maxX: 10, maxY: -20}},
		{order: 4, id: "t-30", kind: kindNode, aabb: aabb{minX: 0, minY: 30, maxX: 10, maxY: 40}},
		{order: 5, id: "t-10", kind: kindNode, aabb: aabb{minX: 0, minY: 10, maxX: 10, maxY: 20}},
		{order: 6, id: "t-48", kind: kindNode, aabb: aabb{minX: 0, minY: 48, maxX: 10, maxY: 58}},
	}

	_, overlaps, nearby := computeFreehandProximity(stroke, targets)
	if len(overlaps) != 0 {
		t.Errorf("overlaps = %v, want empty", overlaps)
	}
	want := []NearbyTarget{
		{ID: "t-5", Distance: 5},
		{ID: "t-10", Distance: 10},
		{ID: "t-20-first", Distance: 20},
		{ID: "t-20-second", Distance: 20},
		{ID: "t-30", Distance: 30},
	}
	if !reflect.DeepEqual(nearby, want) {
		t.Fatalf("nearby = %+v, want %+v", nearby, want)
	}
}
