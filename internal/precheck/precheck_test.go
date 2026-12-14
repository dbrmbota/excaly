package precheck_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dbrmbota/excaly/internal/precheck"
)

func TestCheckValidScenes(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{
			name: "empty_elements",
			raw:  `{"elements": []}`,
		},
		{
			name: "unknown_fields_and_schema_agnostic",
			raw:  `{"customMeta": 123, "elements": [{"id": "r1", "type": "rectangle", "extra": true, "x": 10, "y": 20, "width": 100, "height": 50, "angle": 0, "index": "a0"}]}`,
		},
		{
			name: "omitted_and_null_indices",
			raw:  `{"elements": [{"id": "e1"}, {"id": "e2", "index": null}, {"id": "e3", "index": "a0"}, {"id": "e4", "index": null}, {"id": "e5", "index": "a1"}]}`,
		},
		{
			name: "negative_dims_coords_and_neg_zero",
			raw:  `{"elements": [{"id": "e1", "x": -10.5, "y": -0, "width": -20, "height": -5.25, "angle": -1.57}]}`,
		},
		{
			name: "omitted_geometry_and_null_angle_points",
			raw:  `{"elements": [{"id": "e1", "angle": null, "points": null}]}`,
		},
		{
			name: "empty_and_valid_points",
			raw:  `{"elements": [{"id": "l1", "points": []}, {"id": "l2", "points": [[0, 0], [10.5, -20.25, 0.5]]}]}`,
		},
		{
			name: "deleted_tombstone_skips_geometry",
			raw:  `{"elements": [{"id": "d1", "isDeleted": true, "x": null, "width": "bad", "angle": "bad", "points": "bad", "index": "a0"}]}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := precheck.Check([]byte(tc.raw))
			if res.HasErrors() {
				t.Fatalf("Check() HasErrors = true, diags = %+v", res.Diagnostics)
			}
			if len(res.Diagnostics) != 0 {
				t.Fatalf("Check() len(Diagnostics) = %d, want 0 (%+v)", len(res.Diagnostics), res.Diagnostics)
			}
		})
	}
}

func TestCheckAllRules(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		wantRule string
		wantIDs  []string
	}{
		{
			name:     "invalid_json_empty",
			raw:      "",
			wantRule: precheck.RuleInvalidJSON,
			wantIDs:  []string{},
		},
		{
			name:     "invalid_json_array_root",
			raw:      "[]",
			wantRule: precheck.RuleInvalidJSON,
			wantIDs:  []string{},
		},
		{
			name:     "invalid_json_null_root",
			raw:      "null",
			wantRule: precheck.RuleInvalidJSON,
			wantIDs:  []string{},
		},
		{
			name:     "invalid_json_trailing_tokens",
			raw:      `{"elements": []} {"extra": 1}`,
			wantRule: precheck.RuleInvalidJSON,
			wantIDs:  []string{},
		},
		{
			name:     "invalid_json_syntax_error",
			raw:      `{"elements": [}`,
			wantRule: precheck.RuleInvalidJSON,
			wantIDs:  []string{},
		},
		{
			name:     "invalid_elements_missing",
			raw:      `{"type": "excalidraw"}`,
			wantRule: precheck.RuleInvalidElements,
			wantIDs:  []string{},
		},
		{
			name:     "invalid_elements_null",
			raw:      `{"elements": null}`,
			wantRule: precheck.RuleInvalidElements,
			wantIDs:  []string{},
		},
		{
			name:     "invalid_elements_object",
			raw:      `{"elements": {}}`,
			wantRule: precheck.RuleInvalidElements,
			wantIDs:  []string{},
		},
		{
			name:     "invalid_element_null",
			raw:      `{"elements": [null]}`,
			wantRule: precheck.RuleInvalidElement,
			wantIDs:  []string{},
		},
		{
			name:     "invalid_element_number",
			raw:      `{"elements": [42]}`,
			wantRule: precheck.RuleInvalidElement,
			wantIDs:  []string{},
		},
		{
			name:     "invalid_id_missing",
			raw:      `{"elements": [{"type": "rectangle"}]}`,
			wantRule: precheck.RuleInvalidID,
			wantIDs:  []string{},
		},
		{
			name:     "invalid_id_null",
			raw:      `{"elements": [{"id": null}]}`,
			wantRule: precheck.RuleInvalidID,
			wantIDs:  []string{},
		},
		{
			name:     "invalid_id_number",
			raw:      `{"elements": [{"id": 123}]}`,
			wantRule: precheck.RuleInvalidID,
			wantIDs:  []string{},
		},
		{
			name:     "invalid_id_whitespace",
			raw:      `{"elements": [{"id": "   \t "}]}`,
			wantRule: precheck.RuleInvalidID,
			wantIDs:  []string{},
		},
		{
			name:     "duplicate_id",
			raw:      `{"elements": [{"id": "dup"}, {"id": "dup"}]}`,
			wantRule: precheck.RuleDuplicateID,
			wantIDs:  []string{"dup"},
		},
		{
			name:     "duplicate_id_deleted",
			raw:      `{"elements": [{"id": "dup"}, {"id": "dup", "isDeleted": true}]}`,
			wantRule: precheck.RuleDuplicateID,
			wantIDs:  []string{"dup"},
		},
		{
			name:     "invalid_geometry_null_x",
			raw:      `{"elements": [{"id": "e1", "x": null}]}`,
			wantRule: precheck.RuleInvalidGeometry,
			wantIDs:  []string{"e1"},
		},
		{
			name:     "invalid_geometry_string_width",
			raw:      `{"elements": [{"id": "e1", "width": "100"}]}`,
			wantRule: precheck.RuleInvalidGeometry,
			wantIDs:  []string{"e1"},
		},
		{
			name:     "invalid_geometry_overflow_1e400",
			raw:      `{"elements": [{"id": "e1", "x": 1e400}]}`,
			wantRule: precheck.RuleInvalidGeometry,
			wantIDs:  []string{"e1"},
		},
		{
			name:     "invalid_geometry_angle_string",
			raw:      `{"elements": [{"id": "e1", "angle": "0"}]}`,
			wantRule: precheck.RuleInvalidGeometry,
			wantIDs:  []string{"e1"},
		},
		{
			name:     "invalid_geometry_angle_overflow",
			raw:      `{"elements": [{"id": "e1", "angle": -1e400}]}`,
			wantRule: precheck.RuleInvalidGeometry,
			wantIDs:  []string{"e1"},
		},
		{
			name:     "invalid_geometry_points_non_array",
			raw:      `{"elements": [{"id": "e1", "points": "0,0"}]}`,
			wantRule: precheck.RuleInvalidGeometry,
			wantIDs:  []string{"e1"},
		},
		{
			name:     "invalid_geometry_points_short_tuple",
			raw:      `{"elements": [{"id": "e1", "points": [[1]]}]}`,
			wantRule: precheck.RuleInvalidGeometry,
			wantIDs:  []string{"e1"},
		},
		{
			name:     "invalid_geometry_points_null_coord",
			raw:      `{"elements": [{"id": "e1", "points": [[0, null]]}]}`,
			wantRule: precheck.RuleInvalidGeometry,
			wantIDs:  []string{"e1"},
		},
		{
			name:     "invalid_geometry_points_overflow_coord",
			raw:      `{"elements": [{"id": "e1", "points": [[1e400, 0]]}]}`,
			wantRule: precheck.RuleInvalidGeometry,
			wantIDs:  []string{"e1"},
		},
		{
			name:     "non_boolean_isDeleted_runs_geometry",
			raw:      `{"elements": [{"id": "e1", "isDeleted": "true", "x": null}]}`,
			wantRule: precheck.RuleInvalidGeometry,
			wantIDs:  []string{"e1"},
		},
		{
			name:     "invalid_fractional_index_number",
			raw:      `{"elements": [{"id": "e1", "index": 1}]}`,
			wantRule: precheck.RuleInvalidFractionalIndex,
			wantIDs:  []string{"e1"},
		},
		{
			name:     "invalid_fractional_index_bad_key",
			raw:      `{"elements": [{"id": "e1", "index": "1"}]}`,
			wantRule: precheck.RuleInvalidFractionalIndex,
			wantIDs:  []string{"e1"},
		},
		{
			name:     "invalid_fractional_index_on_deleted",
			raw:      `{"elements": [{"id": "e1", "isDeleted": true, "index": "a00"}]}`,
			wantRule: precheck.RuleInvalidFractionalIndex,
			wantIDs:  []string{"e1"},
		},
		{
			name:     "unordered_fractional_index",
			raw:      `{"elements": [{"id": "e1", "index": "a1"}, {"id": "e2", "index": "a0"}]}`,
			wantRule: precheck.RuleUnorderedFractionalIndex,
			wantIDs:  []string{"e1", "e2"},
		},
		{
			name:     "unordered_fractional_index_on_deleted",
			raw:      `{"elements": [{"id": "e1", "index": "a1"}, {"id": "e2", "isDeleted": true, "index": "a1"}]}`,
			wantRule: precheck.RuleUnorderedFractionalIndex,
			wantIDs:  []string{"e1", "e2"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := precheck.Check([]byte(tc.raw))
			if !res.HasErrors() {
				t.Fatalf("Check() HasErrors = false, want true")
			}
			if len(res.Diagnostics) != 1 {
				t.Fatalf("len(Diagnostics) = %d, want 1 (%+v)", len(res.Diagnostics), res.Diagnostics)
			}
			d := res.Diagnostics[0]
			if d.Severity != precheck.SeverityError {
				t.Errorf("Severity = %q, want %q", d.Severity, precheck.SeverityError)
			}
			if d.Rule != tc.wantRule {
				t.Errorf("Rule = %q, want %q", d.Rule, tc.wantRule)
			}
			if !reflect.DeepEqual(d.ElementIDs, tc.wantIDs) {
				t.Errorf("ElementIDs = %#v, want %#v", d.ElementIDs, tc.wantIDs)
			}
			if d.Message == "" || d.Hint == "" {
				t.Errorf("Message=%q Hint=%q must both be non-empty", d.Message, d.Hint)
			}
		})
	}
}

func TestCheckDeterministicGeometryOrderAndPointsCap(t *testing.T) {
	raw := `{
		"elements": [{
			"id": "bad",
			"points": [[0, 0], [null, 1], ["bad", 2], [3]],
			"angle": "nope",
			"height": null,
			"width": false,
			"y": {},
			"x": []
		}]
	}`

	res := precheck.Check([]byte(raw))
	if len(res.Diagnostics) != 6 {
		t.Fatalf("len(Diagnostics) = %d, want 6 (%+v)", len(res.Diagnostics), res.Diagnostics)
	}

	wantSubstrings := []string{".x ", ".y ", ".width ", ".height ", ".angle ", ".points[1][0] "}
	for i, want := range wantSubstrings {
		d := res.Diagnostics[i]
		if d.Rule != precheck.RuleInvalidGeometry {
			t.Errorf("diag[%d].Rule = %q, want %q", i, d.Rule, precheck.RuleInvalidGeometry)
		}
		if !strings.Contains(d.Message, want) {
			t.Errorf("diag[%d].Message = %q, want substring %q", i, d.Message, want)
		}
	}
}

func TestCheckHighWaterIndexTraceAndElementIDs(t *testing.T) {
	raw := `{
		"elements": [
			{"id": "e0", "index": "a0"},
			{"id": "e1", "index": null},
			{"id": "e2", "index": "1"},
			{"id": "e3", "index": "a2"},
			{"id": "e4", "index": "a1"},
			{"id": "e5", "index": "a2"},
			{"id": "e6", "index": "a3"}
		]
	}`

	res := precheck.Check([]byte(raw))
	if len(res.Diagnostics) != 3 {
		t.Fatalf("len(Diagnostics) = %d, want 3 (%+v)", len(res.Diagnostics), res.Diagnostics)
	}

	want := []struct {
		rule string
		ids  []string
	}{
		{rule: precheck.RuleInvalidFractionalIndex, ids: []string{"e2"}},
		{rule: precheck.RuleUnorderedFractionalIndex, ids: []string{"e3", "e4"}},
		{rule: precheck.RuleUnorderedFractionalIndex, ids: []string{"e3", "e5"}},
	}
	for i, w := range want {
		if res.Diagnostics[i].Rule != w.rule {
			t.Errorf("diag[%d].Rule = %q, want %q", i, res.Diagnostics[i].Rule, w.rule)
		}
		if !reflect.DeepEqual(res.Diagnostics[i].ElementIDs, w.ids) {
			t.Errorf("diag[%d].ElementIDs = %#v, want %#v", i, res.Diagnostics[i].ElementIDs, w.ids)
		}
	}
}

func TestCheckOrderElementIDsDedupAndMissingIDs(t *testing.T) {
	// Duplicate IDs on unordered elements deduplicate [maxValidID, id].
	resDup := precheck.Check([]byte(`{"elements": [{"id": "same", "index": "a1"}, {"id": "same", "index": "a0"}]}`))
	if len(resDup.Diagnostics) != 2 {
		t.Fatalf("len(Diagnostics) = %d, want 2 (%+v)", len(resDup.Diagnostics), resDup.Diagnostics)
	}
	if d := resDup.Diagnostics[1]; d.Rule != precheck.RuleUnorderedFractionalIndex || !reflect.DeepEqual(d.ElementIDs, []string{"same"}) {
		t.Errorf("duplicate unordered diag = %+v, want rule=%q ids=[same]", d, precheck.RuleUnorderedFractionalIndex)
	}

	// Both elements missing IDs produce empty []string{} on unordered diagnostic.
	resNoID := precheck.Check([]byte(`{"elements": [{"index": "a1"}, {"index": "a0"}]}`))
	if len(resNoID.Diagnostics) != 3 {
		t.Fatalf("len(Diagnostics) = %d, want 3 (%+v)", len(resNoID.Diagnostics), resNoID.Diagnostics)
	}
	if d := resNoID.Diagnostics[2]; d.Rule != precheck.RuleUnorderedFractionalIndex || d.ElementIDs == nil || len(d.ElementIDs) != 0 {
		t.Errorf("missing-id unordered diag = %+v, want non-nil empty ElementIDs", d)
	}
}

func TestCheckJSONContractAndHasErrors(t *testing.T) {
	res := precheck.Check([]byte(`{"elements": []}`))
	if res.Diagnostics == nil {
		t.Fatal("empty Result.Diagnostics is nil, want non-nil slice")
	}
	data, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	if string(data) != `{"diagnostics":[]}` {
		t.Errorf("json.Marshal(empty) = %s, want {\"diagnostics\":[]}", data)
	}

	warnOnly := precheck.Result{
		Diagnostics: []precheck.Diagnostic{
			{
				Severity:   precheck.SeverityWarning,
				Rule:       "some-warning",
				ElementIDs: []string{},
				Message:    "warn",
				Hint:       "hint",
			},
		},
	}
	if warnOnly.HasErrors() {
		t.Error("HasErrors() on warning-only Result = true, want false")
	}

	errRes := precheck.Check([]byte(`{"elements": [1]}`))
	errData, err := json.Marshal(errRes)
	if err != nil {
		t.Fatalf("json.Marshal(errRes) error = %v", err)
	}
	if !strings.Contains(string(errData), `"elementIds":[]`) {
		t.Errorf("json.Marshal(errRes) = %s, want \"elementIds\":[]", errData)
	}
}

func TestCheckFile(t *testing.T) {
	dir := t.TempDir()

	validPath := filepath.Join(dir, "valid.excalidraw")
	if err := os.WriteFile(validPath, []byte(`{"elements": [{"id": "r1", "index": "a0"}]}`), 0o644); err != nil { //nolint:gosec // G306: test fixture
		t.Fatal(err)
	}
	res, err := precheck.CheckFile(validPath)
	if err != nil {
		t.Fatalf("CheckFile(valid) error = %v", err)
	}
	if res.HasErrors() {
		t.Fatalf("CheckFile(valid) HasErrors = true: %+v", res.Diagnostics)
	}

	invalidPath := filepath.Join(dir, "invalid.excalidraw")
	if err := os.WriteFile(invalidPath, []byte(`{"elements": [{"id": "r1", "index": "1"}]}`), 0o644); err != nil { //nolint:gosec // G306: test fixture
		t.Fatal(err)
	}
	res, err = precheck.CheckFile(invalidPath)
	if err != nil {
		t.Fatalf("CheckFile(invalid scene) error = %v, want nil", err)
	}
	if !res.HasErrors() || len(res.Diagnostics) != 1 || res.Diagnostics[0].Rule != precheck.RuleInvalidFractionalIndex {
		t.Fatalf("CheckFile(invalid scene) = %+v, want 1 invalid-fractional-index", res)
	}

	linkPath := filepath.Join(dir, "link.excalidraw")
	if err := os.Symlink(validPath, linkPath); err != nil {
		t.Fatal(err)
	}
	res, err = precheck.CheckFile(linkPath)
	if err != nil {
		t.Fatalf("CheckFile(symlink) error = %v", err)
	}
	if res.HasErrors() {
		t.Fatalf("CheckFile(symlink) HasErrors = true: %+v", res.Diagnostics)
	}

	if _, err := precheck.CheckFile(filepath.Join(dir, "missing.excalidraw")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("CheckFile(missing) error = %v, want ErrNotExist", err)
	}

	if _, err := precheck.CheckFile(dir); err == nil {
		t.Fatal("CheckFile(dir) error = nil, want non-nil")
	}
}
