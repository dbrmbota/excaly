// Package precheck provides schema-agnostic pre-check validation for .excalidraw scenes.
package precheck

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"

	"github.com/dbrmbota/excaly/internal/paths"
)

type Severity string

const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
)

const (
	RuleInvalidJSON              = "invalid-json"
	RuleInvalidElements          = "invalid-elements"
	RuleInvalidElement           = "invalid-element"
	RuleInvalidID                = "invalid-id"
	RuleDuplicateID              = "duplicate-id"
	RuleInvalidGeometry          = "invalid-geometry"
	RuleInvalidFractionalIndex   = "invalid-fractional-index"
	RuleUnorderedFractionalIndex = "unordered-fractional-index"
)

type Diagnostic struct {
	Severity   Severity `json:"severity"`
	Rule       string   `json:"rule"`
	ElementIDs []string `json:"elementIds"`
	Message    string   `json:"message"`
	Hint       string   `json:"hint"`
}

type Result struct {
	Diagnostics []Diagnostic `json:"diagnostics"`
}

func (r Result) HasErrors() bool {
	for _, d := range r.Diagnostics {
		if d.Severity == SeverityError {
			return true
		}
	}
	return false
}

var numericFields = []string{"x", "y", "width", "height"}

func CheckFile(path string) (Result, error) {
	resolved, err := paths.Resolve(path)
	if err != nil {
		return Result{Diagnostics: []Diagnostic{}}, err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return Result{Diagnostics: []Diagnostic{}}, err
	}
	if !info.Mode().IsRegular() {
		return Result{Diagnostics: []Diagnostic{}}, fmt.Errorf("%s is not a regular file", resolved)
	}
	raw, err := os.ReadFile(resolved) //nolint:gosec // G304: path is resolved once by paths.Resolve
	if err != nil {
		return Result{Diagnostics: []Diagnostic{}}, err
	}
	return Check(raw), nil
}

func Check(raw []byte) Result {
	root, err := decodeSceneObject(raw)
	if err != nil {
		return singleDiag(
			RuleInvalidJSON,
			err.Error(),
			"Provide a single valid JSON object representing the Excalidraw scene.",
		)
	}

	rawElems, ok := root["elements"]
	if !ok {
		return singleDiag(
			RuleInvalidElements,
			`scene must contain an "elements" array`,
			`Add a top-level "elements": [] array to the scene object.`,
		)
	}
	trimmedElems := bytes.TrimSpace(rawElems)
	var elems []json.RawMessage
	if len(trimmedElems) == 0 || trimmedElems[0] != '[' || json.Unmarshal(trimmedElems, &elems) != nil {
		return singleDiag(
			RuleInvalidElements,
			`scene "elements" field must be a JSON array`,
			`Set "elements" to a JSON array of element objects.`,
		)
	}

	diags := []Diagnostic{}
	seenIDs := make(map[string]bool, len(elems))
	var maxValid, maxValidID string
	var hasMaxValid bool

	for i, rawEl := range elems {
		trimmedEl := bytes.TrimSpace(rawEl)
		var el map[string]json.RawMessage
		if len(trimmedEl) == 0 || trimmedEl[0] != '{' || json.Unmarshal(trimmedEl, &el) != nil {
			diags = append(diags, Diagnostic{
				Severity:   SeverityError,
				Rule:       RuleInvalidElement,
				ElementIDs: []string{},
				Message:    fmt.Sprintf("elements[%d] must be a JSON object", i),
				Hint:       `Ensure every entry in "elements" is a JSON object.`,
			})
			continue
		}

		id, ok := parseString(el["id"])
		if !ok || strings.TrimSpace(id) == "" {
			id = ""
			diags = append(diags, Diagnostic{
				Severity:   SeverityError,
				Rule:       RuleInvalidID,
				ElementIDs: []string{},
				Message:    fmt.Sprintf("elements[%d] is missing a non-empty string \"id\"", i),
				Hint:       `Set "id" on every element to a unique non-empty string.`,
			})
		} else if seenIDs[id] {
			diags = append(diags, Diagnostic{
				Severity:   SeverityError,
				Rule:       RuleDuplicateID,
				ElementIDs: []string{id},
				Message:    fmt.Sprintf("elements[%d] reuses duplicate id %q", i, id),
				Hint:       `Assign a unique "id" to every element.`,
			})
		} else {
			seenIDs[id] = true
		}

		// Excalidraw's arrayToMap and syncInvalidIndices operate on all elements,
		// so deleted tombstones skip geometry checks but still check IDs and indices.
		if !bytes.Equal(bytes.TrimSpace(el["isDeleted"]), []byte("true")) {
			diags = append(diags, checkElementGeometry(i, id, el)...)
		}

		if rawIdx, present := el["index"]; present {
			trimmedIdx := bytes.TrimSpace(rawIdx)
			if !bytes.Equal(trimmedIdx, []byte("null")) {
				key, ok := parseString(trimmedIdx)
				if !ok {
					diags = append(diags, Diagnostic{
						Severity:   SeverityError,
						Rule:       RuleInvalidFractionalIndex,
						ElementIDs: elementIDs(id),
						Message:    fmt.Sprintf("elements[%d].index must be a rocicorp base-62 string", i),
						Hint:       `Use valid rocicorp fractional-indexing base-62 keys (e.g. "a0", "a1") or omit "index".`,
					})
				} else if err := ValidateFractionalIndex(key); err != nil {
					diags = append(diags, Diagnostic{
						Severity:   SeverityError,
						Rule:       RuleInvalidFractionalIndex,
						ElementIDs: elementIDs(id),
						Message:    fmt.Sprintf("elements[%d].index %q is invalid: %v", i, key, err),
						Hint:       `Use valid rocicorp fractional-indexing base-62 keys (e.g. "a0", "a1") or omit "index".`,
					})
				} else if hasMaxValid && key <= maxValid {
					diags = append(diags, Diagnostic{
						Severity:   SeverityError,
						Rule:       RuleUnorderedFractionalIndex,
						ElementIDs: orderElementIDs(maxValidID, id),
						Message:    fmt.Sprintf("elements[%d].index %q must be strictly greater than preceding key %q", i, key, maxValid),
						Hint:       `Order elements with strictly increasing fractional-indexing keys or omit "index" to let Excalidraw assign them.`,
					})
				} else {
					maxValid = key
					maxValidID = id
					hasMaxValid = true
				}
			}
		}
	}

	return Result{Diagnostics: diags}
}

func decodeSceneObject(raw []byte) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, errors.New("scene must be a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	var root map[string]json.RawMessage
	if err := dec.Decode(&root); err != nil {
		return nil, err
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected data after scene JSON object")
	}
	return root, nil
}

func checkElementGeometry(idx int, id string, el map[string]json.RawMessage) []Diagnostic {
	var diags []Diagnostic
	for _, field := range numericFields {
		raw, present := el[field]
		if !present {
			continue
		}
		if _, ok := parseFiniteNumber(raw); !ok {
			diags = append(diags, Diagnostic{
				Severity:   SeverityError,
				Rule:       RuleInvalidGeometry,
				ElementIDs: elementIDs(id),
				Message:    fmt.Sprintf("elements[%d].%s must be a finite number", idx, field),
				Hint:       fmt.Sprintf("Set %q to a finite JSON number or omit it.", field),
			})
		}
	}
	if rawAngle, present := el["angle"]; present {
		trimmed := bytes.TrimSpace(rawAngle)
		if !bytes.Equal(trimmed, []byte("null")) {
			if _, ok := parseFiniteNumber(trimmed); !ok {
				diags = append(diags, Diagnostic{
					Severity:   SeverityError,
					Rule:       RuleInvalidGeometry,
					ElementIDs: elementIDs(id),
					Message:    fmt.Sprintf("elements[%d].angle must be a finite number", idx),
					Hint:       `Set "angle" to a finite JSON number, null, or omit it.`,
				})
			}
		}
	}
	if rawPoints, present := el["points"]; present {
		if d, invalid := checkPoints(idx, id, rawPoints); invalid {
			diags = append(diags, d)
		}
	}
	return diags
}

func checkPoints(idx int, id string, raw json.RawMessage) (Diagnostic, bool) {
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		return Diagnostic{}, false
	}
	var pts []json.RawMessage
	if len(trimmed) == 0 || trimmed[0] != '[' || json.Unmarshal(trimmed, &pts) != nil {
		return Diagnostic{
			Severity:   SeverityError,
			Rule:       RuleInvalidGeometry,
			ElementIDs: elementIDs(id),
			Message:    fmt.Sprintf("elements[%d].points must be an array of [dx, dy] tuples", idx),
			Hint:       `Set "points" to an array of [dx, dy] finite number pairs, null, or omit it.`,
		}, true
	}
	for j, rawPt := range pts {
		trimmedPt := bytes.TrimSpace(rawPt)
		var coords []json.RawMessage
		if len(trimmedPt) == 0 || trimmedPt[0] != '[' || json.Unmarshal(trimmedPt, &coords) != nil || len(coords) < 2 {
			return Diagnostic{
				Severity:   SeverityError,
				Rule:       RuleInvalidGeometry,
				ElementIDs: elementIDs(id),
				Message:    fmt.Sprintf("elements[%d].points[%d] must be a [dx, dy, ...] tuple", idx, j),
				Hint:       `Ensure each point in "points" has at least two finite numbers [dx, dy].`,
			}, true
		}
		if _, ok := parseFiniteNumber(coords[0]); !ok {
			return Diagnostic{
				Severity:   SeverityError,
				Rule:       RuleInvalidGeometry,
				ElementIDs: elementIDs(id),
				Message:    fmt.Sprintf("elements[%d].points[%d][0] must be a finite number", idx, j),
				Hint:       `Ensure each point coordinate in "points" is a finite JSON number.`,
			}, true
		}
		if _, ok := parseFiniteNumber(coords[1]); !ok {
			return Diagnostic{
				Severity:   SeverityError,
				Rule:       RuleInvalidGeometry,
				ElementIDs: elementIDs(id),
				Message:    fmt.Sprintf("elements[%d].points[%d][1] must be a finite number", idx, j),
				Hint:       `Ensure each point coordinate in "points" is a finite JSON number.`,
			}, true
		}
	}
	return Diagnostic{}, false
}

func parseString(raw json.RawMessage) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '"' {
		return "", false
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return "", false
	}
	return s, true
}

// Guard against Go json.Unmarshal silently coercing JSON null into 0.
func parseFiniteNumber(raw json.RawMessage) (float64, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || (trimmed[0] != '-' && (trimmed[0] < '0' || trimmed[0] > '9')) {
		return 0, false
	}
	var v float64
	if err := json.Unmarshal(trimmed, &v); err != nil {
		return 0, false
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func singleDiag(rule, msg, hint string) Result {
	return Result{
		Diagnostics: []Diagnostic{
			{
				Severity:   SeverityError,
				Rule:       rule,
				ElementIDs: []string{},
				Message:    msg,
				Hint:       hint,
			},
		},
	}
}

func elementIDs(id string) []string {
	if id == "" {
		return []string{}
	}
	return []string{id}
}

func orderElementIDs(prevID, curID string) []string {
	ids := make([]string, 0, 2)
	if prevID != "" {
		ids = append(ids, prevID)
	}
	if curID != "" && curID != prevID {
		ids = append(ids, curID)
	}
	return ids
}
