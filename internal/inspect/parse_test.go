package inspect

import (
	"reflect"
	"testing"
)

func TestParseSceneErrors(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"whitespace", "   \n\t  "},
		{"null root", "null"},
		{"array root", "[]"},
		{"malformed JSON", `{"elements": [`},
		{"trailing JSON", `{"elements": []} {}`},
		{"missing elements", `{"type": "excalidraw"}`},
		{"null elements", `{"elements": null}`},
		{"object elements", `{"elements": {}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseScene([]byte(tc.raw)); err == nil {
				t.Fatalf("parseScene(%q) error = nil, want error", tc.raw)
			}
		})
	}
}

func TestParseSceneResilienceAndFiltering(t *testing.T) {
	raw := `{
		"type": "excalidraw",
		"version": 2,
		"elements": [
			null,
			42,
			"bad",
			[],
			{"id": "del-1", "type": "rectangle", "isDeleted": true, "x": 0, "y": 0, "width": 10, "height": 10},
			{"id": "sel-1", "type": "selection", "x": 0, "y": 0, "width": 10, "height": 10},
			{"type": "rectangle", "x": 0, "y": 0},
			{"id": "", "type": "rectangle"},
			{"id": "   ", "type": "rectangle"},
			{
				"id": "dup-1",
				"type": "rectangle",
				"x": 10,
				"y": 20,
				"width": 100,
				"height": 50,
				"groupIds": ["g1", 123, "g2"],
				"boundElements": [{"id": "txt-1", "type": "text"}, {"id": "arr-1", "type": "arrow"}]
			},
			{"id": "dup-1", "type": "ellipse", "x": 999, "y": 999, "width": 999, "height": 999},
			{
				"id": "custom-1",
				"type": "future-widget",
				"x": "bad",
				"y": null,
				"width": 1e500,
				"height": 40,
				"angle": false
			},
			{
				"id": "arr-1",
				"type": "arrow",
				"x": 110,
				"y": 45,
				"points": [[0, 0], ["bad", 1e500], [50, 0]],
				"startBinding": {"elementId": "dup-1"},
				"endBinding": {"elementId": "custom-1"},
				"startArrowhead": "dot",
				"endArrowhead": "arrow"
			}
		]
	}`

	elems, err := parseScene([]byte(raw))
	if err != nil {
		t.Fatalf("parseScene() error: %v", err)
	}
	if len(elems) != 3 {
		t.Fatalf("len(elems) = %d, want 3: %+v", len(elems), elems)
	}

	// First-wins duplicate ID.
	if elems[0].id != "dup-1" || elems[0].elemType != "rectangle" || elems[0].kind != kindNode {
		t.Errorf("elems[0] = %+v, want first dup-1 rectangle", elems[0])
	}
	if !reflect.DeepEqual(elems[0].groupIDs, []string{"g1", "g2"}) {
		t.Errorf("elems[0].groupIDs = %v, want [g1 g2]", elems[0].groupIDs)
	}
	if !reflect.DeepEqual(elems[0].boundTextIDs, []string{"txt-1"}) {
		t.Errorf("elems[0].boundTextIDs = %v, want [txt-1]", elems[0].boundTextIDs)
	}

	// Unknown type preserved as node; non-finite / non-numeric fields default to 0.
	if elems[1].id != "custom-1" || elems[1].elemType != "future-widget" || elems[1].kind != kindNode {
		t.Errorf("elems[1] = %+v, want custom-1 node", elems[1])
	}
	wantBox := aabb{minX: 0, minY: 0, maxX: 0, maxY: 40}
	if elems[1].aabb != wantBox {
		t.Errorf("elems[1].aabb = %+v, want %+v", elems[1].aabb, wantBox)
	}

	// Edge bindings and points fallback.
	if elems[2].id != "arr-1" || elems[2].kind != kindEdge {
		t.Errorf("elems[2] = %+v, want arr-1 edge", elems[2])
	}
	if elems[2].fromID != "dup-1" || elems[2].toID != "custom-1" || elems[2].startArrowhead != "dot" || elems[2].endArrowhead != "arrow" {
		t.Errorf("elems[2] bindings/arrowheads = %+v", elems[2])
	}
	wantPts := []point{{x: 110, y: 45}, {x: 110, y: 45}, {x: 160, y: 45}}
	if !reflect.DeepEqual(elems[2].worldPoints, wantPts) {
		t.Errorf("elems[2].worldPoints = %+v, want %+v", elems[2].worldPoints, wantPts)
	}
}
