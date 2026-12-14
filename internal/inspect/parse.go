package inspect

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
)

type elementKind int

const (
	kindNode elementKind = iota
	kindFrame
	kindEdge
	kindFreedraw
)

type parsedElement struct {
	order          int
	id             string
	elemType       string
	kind           elementKind
	name           string
	text           string
	originalText   string
	containerID    string
	boundTextIDs   []string
	frameID        string
	groupIDs       []string
	fileID         string
	link           string
	strokeColor    string
	fromID         string
	toID           string
	startArrowhead string
	endArrowhead   string
	aabb           aabb
	worldPoints    []point
}

func parseScene(raw []byte) ([]parsedElement, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, errors.New("scene must be a JSON object")
	}

	dec := json.NewDecoder(bytes.NewReader(trimmed))
	var root map[string]json.RawMessage
	if err := dec.Decode(&root); err != nil {
		return nil, fmt.Errorf("invalid scene JSON: %w", err)
	}
	var trailing json.RawMessage
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected data after scene JSON object")
	}

	rawElems, ok := root["elements"]
	if !ok {
		return nil, errors.New(`scene must contain an "elements" array`)
	}
	trimmedElems := bytes.TrimSpace(rawElems)
	var elems []json.RawMessage
	if len(trimmedElems) == 0 || trimmedElems[0] != '[' || json.Unmarshal(trimmedElems, &elems) != nil {
		return nil, errors.New(`scene "elements" field must be a JSON array`)
	}

	parsed := make([]parsedElement, 0, len(elems))
	seenIDs := make(map[string]bool, len(elems))
	for _, rawEl := range elems {
		trimmedEl := bytes.TrimSpace(rawEl)
		var fields map[string]json.RawMessage
		if len(trimmedEl) == 0 || trimmedEl[0] != '{' || json.Unmarshal(trimmedEl, &fields) != nil {
			continue
		}
		if parseBool(fields["isDeleted"]) {
			continue
		}

		elemType := parseString(fields["type"])
		if elemType == "selection" {
			continue
		}
		if elemType == "" {
			elemType = "unknown"
		}

		id := parseString(fields["id"])
		if strings.TrimSpace(id) == "" || seenIDs[id] {
			continue
		}
		seenIDs[id] = true

		x := parseFiniteFloat(fields["x"])
		y := parseFiniteFloat(fields["y"])
		width := parseFiniteFloat(fields["width"])
		height := parseFiniteFloat(fields["height"])
		angle := parseFiniteFloat(fields["angle"])
		pts := parsePoints(fields["points"])
		box, worldPts := elementWorldGeometry(x, y, width, height, angle, pts)

		parsed = append(parsed, parsedElement{
			order:          len(parsed),
			id:             id,
			elemType:       elemType,
			kind:           classifyType(elemType),
			name:           parseString(fields["name"]),
			text:           parseString(fields["text"]),
			originalText:   parseString(fields["originalText"]),
			containerID:    parseString(fields["containerId"]),
			boundTextIDs:   parseBoundTextIDs(fields["boundElements"]),
			frameID:        parseString(fields["frameId"]),
			groupIDs:       parseStringSlice(fields["groupIds"]),
			fileID:         parseString(fields["fileId"]),
			link:           parseString(fields["link"]),
			strokeColor:    parseString(fields["strokeColor"]),
			fromID:         parseBindingID(fields["startBinding"]),
			toID:           parseBindingID(fields["endBinding"]),
			startArrowhead: parseString(fields["startArrowhead"]),
			endArrowhead:   parseString(fields["endArrowhead"]),
			aabb:           box,
			worldPoints:    worldPts,
		})
	}
	return parsed, nil
}

func classifyType(elemType string) elementKind {
	switch elemType {
	case "frame", "magicframe":
		return kindFrame
	case "arrow", "line":
		return kindEdge
	case "freedraw":
		return kindFreedraw
	default:
		return kindNode
	}
}

func parseBool(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("true"))
}

func parseString(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '"' {
		return ""
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return ""
	}
	return s
}

func parseFiniteFloat(raw json.RawMessage) float64 {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || (trimmed[0] != '-' && (trimmed[0] < '0' || trimmed[0] > '9')) {
		return 0
	}
	var v float64
	if err := json.Unmarshal(trimmed, &v); err != nil {
		return 0
	}
	if math.IsNaN(v) || math.IsInf(v, 0) || v == 0 {
		return 0
	}
	return v
}

func parsePoints(raw json.RawMessage) []point {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil
	}
	var entries []json.RawMessage
	if json.Unmarshal(trimmed, &entries) != nil {
		return nil
	}
	pts := make([]point, 0, len(entries))
	for _, entry := range entries {
		trimmedPt := bytes.TrimSpace(entry)
		var coords []json.RawMessage
		if len(trimmedPt) == 0 || trimmedPt[0] != '[' || json.Unmarshal(trimmedPt, &coords) != nil || len(coords) < 2 {
			continue
		}
		pts = append(pts, point{
			x: parseFiniteFloat(coords[0]),
			y: parseFiniteFloat(coords[1]),
		})
	}
	return pts
}

func parseStringSlice(raw json.RawMessage) []string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil
	}
	var entries []json.RawMessage
	if json.Unmarshal(trimmed, &entries) != nil {
		return nil
	}
	var out []string
	for _, entry := range entries {
		if s := parseString(entry); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func parseBindingID(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return ""
	}
	var binding map[string]json.RawMessage
	if json.Unmarshal(trimmed, &binding) != nil {
		return ""
	}
	return parseString(binding["elementId"])
}

func parseBoundTextIDs(raw json.RawMessage) []string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil
	}
	var entries []json.RawMessage
	if json.Unmarshal(trimmed, &entries) != nil {
		return nil
	}
	var out []string
	for _, entry := range entries {
		trimmedEntry := bytes.TrimSpace(entry)
		if len(trimmedEntry) == 0 || trimmedEntry[0] != '{' {
			continue
		}
		var item map[string]json.RawMessage
		if json.Unmarshal(trimmedEntry, &item) != nil {
			continue
		}
		if parseString(item["type"]) == "text" {
			if id := parseString(item["id"]); id != "" {
				out = append(out, id)
			}
		}
	}
	return out
}
