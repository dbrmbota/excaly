package inspect

import (
	"fmt"
	"os"
	"strings"

	"github.com/dbrmbota/excaly/internal/paths"
)

func InspectFile(path string, opts Options) (Summary, error) {
	resolved, err := paths.Resolve(path)
	if err != nil {
		return Summary{}, err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return Summary{}, err
	}
	if !info.Mode().IsRegular() {
		return Summary{}, fmt.Errorf("%s is not a regular file", resolved)
	}
	raw, err := os.ReadFile(resolved) //nolint:gosec // G304: path is resolved once by paths.Resolve
	if err != nil {
		return Summary{}, err
	}
	if opts.DisplayPath == "" {
		opts.DisplayPath = resolved
	}
	return InspectBytes(raw, opts)
}

func InspectBytes(raw []byte, opts Options) (Summary, error) {
	elems, err := parseScene(raw)
	if err != nil {
		return Summary{}, err
	}

	indexByID, boundToContainer, containerLabels := foldBoundText(elems)

	var frames, nodes, edges, freehand []parsedElement
	var targets []parsedElement
	for i := range elems {
		el := elems[i]
		if _, folded := boundToContainer[el.id]; folded {
			continue
		}
		switch el.kind {
		case kindFrame:
			frames = append(frames, el)
		case kindNode:
			nodes = append(nodes, el)
			targets = append(targets, el)
		case kindEdge:
			edges = append(edges, el)
			targets = append(targets, el)
		case kindFreedraw:
			freehand = append(freehand, el)
		}
	}

	type proximityResult struct {
		isLoop   bool
		overlaps []string
		nearby   []NearbyTarget
	}
	proxByID := make(map[string]proximityResult, len(freehand))
	for _, fd := range freehand {
		isLoop, overlaps, nearby := computeFreehandProximity(fd, targets)
		proxByID[fd.id] = proximityResult{
			isLoop:   isLoop,
			overlaps: overlaps,
			nearby:   nearby,
		}
	}

	var frameMembership map[string]bool
	var frameFilter string
	if opts.Frame != "" {
		matchedFrame, err := matchFrame(frames, opts.Frame)
		if err != nil {
			return Summary{}, err
		}
		frameFilter = opts.Frame
		frameMembership = computeFrameMembership(matchedFrame, nodes, edges, freehand)
	}

	var included map[string]bool
	var selSummary *SelectionSummary
	if opts.Selection != nil {
		resolvedIDs := []string{}
		unresolvedIDs := []string{}
		seenResolved := make(map[string]bool)
		seenUnresolved := make(map[string]bool)

		for _, rawID := range opts.Selection.SelectedElementIDs {
			if rawID == "" {
				continue
			}
			id := rawID
			if containerID, ok := boundToContainer[rawID]; ok {
				id = containerID
			}
			if _, exists := indexByID[id]; !exists {
				if !seenUnresolved[rawID] {
					seenUnresolved[rawID] = true
					unresolvedIDs = append(unresolvedIDs, rawID)
				}
				continue
			}
			if !seenResolved[id] {
				seenResolved[id] = true
				resolvedIDs = append(resolvedIDs, id)
			}
		}

		var vp *Viewport
		if opts.Selection.Viewport != nil {
			v := *opts.Selection.Viewport
			vp = &v
		}
		selSummary = &SelectionSummary{
			SelectedElementIDs: resolvedIDs,
			UnresolvedIDs:      unresolvedIDs,
			Viewport:           vp,
		}

		included = make(map[string]bool)
		if len(resolvedIDs) > 0 {
			for _, id := range resolvedIDs {
				el := elems[indexByID[id]]
				switch el.kind {
				case kindFrame:
					for memberID := range computeFrameMembership(el, nodes, edges, freehand) {
						included[memberID] = true
					}
				case kindNode:
					included[id] = true
				}
			}

			includedNodeIDs := make(map[string]bool)
			for id := range included {
				if elems[indexByID[id]].kind == kindNode {
					includedNodeIDs[id] = true
				}
			}
			for _, e := range edges {
				if includedNodeIDs[e.fromID] || includedNodeIDs[e.toID] {
					included[e.id] = true
				}
			}
			for _, fd := range freehand {
				p := proxByID[fd.id]
				if touchesAny(p.overlaps, p.nearby, includedNodeIDs) {
					included[fd.id] = true
				}
			}

			selectedEdgeIDs := make(map[string]bool)
			for _, id := range resolvedIDs {
				el := elems[indexByID[id]]
				if el.kind != kindEdge {
					continue
				}
				included[id] = true
				selectedEdgeIDs[id] = true
				if el.fromID != "" {
					if _, ok := indexByID[el.fromID]; ok {
						included[el.fromID] = true
					}
				}
				if el.toID != "" {
					if _, ok := indexByID[el.toID]; ok {
						included[el.toID] = true
					}
				}
			}
			if len(selectedEdgeIDs) > 0 {
				for _, fd := range freehand {
					p := proxByID[fd.id]
					if touchesAny(p.overlaps, p.nearby, selectedEdgeIDs) {
						included[fd.id] = true
					}
				}
			}

			for _, id := range resolvedIDs {
				el := elems[indexByID[id]]
				if el.kind != kindFreedraw {
					continue
				}
				included[id] = true
				p := proxByID[id]
				for _, tid := range p.overlaps {
					included[tid] = true
				}
				for _, nt := range p.nearby {
					included[nt.ID] = true
				}
			}

			if frameMembership != nil {
				for id := range included {
					if !frameMembership[id] {
						delete(included, id)
					}
				}
			}
		}
	} else if frameMembership != nil {
		included = frameMembership
	}

	keep := func(id string) bool {
		return included == nil || included[id]
	}

	outFrames := []FrameSummary{}
	outNodes := []NodeSummary{}
	outEdges := []EdgeSummary{}
	outFreehand := []FreehandSummary{}
	var boxes []aabb

	for _, f := range frames {
		if !keep(f.id) {
			continue
		}
		boxes = append(boxes, f.aabb)
		outFrames = append(outFrames, FrameSummary{
			ID:       f.id,
			Type:     f.elemType,
			Name:     f.name,
			Bounds:   f.aabb.toBounds(),
			FrameID:  f.frameID,
			GroupIDs: f.groupIDs,
		})
	}

	for _, n := range nodes {
		if !keep(n.id) {
			continue
		}
		boxes = append(boxes, n.aabb)
		label := strings.Join(containerLabels[n.id], "\n")
		if n.elemType == "text" {
			label = textLabel(&n)
		}
		outNodes = append(outNodes, NodeSummary{
			ID:       n.id,
			Type:     n.elemType,
			Label:    label,
			Bounds:   n.aabb.toBounds(),
			FrameID:  n.frameID,
			GroupIDs: n.groupIDs,
			FileID:   n.fileID,
			Link:     n.link,
		})
	}

	for _, e := range edges {
		if !keep(e.id) {
			continue
		}
		boxes = append(boxes, e.aabb)
		outEdges = append(outEdges, EdgeSummary{
			ID:             e.id,
			Type:           e.elemType,
			Label:          strings.Join(containerLabels[e.id], "\n"),
			Bounds:         e.aabb.toBounds(),
			From:           e.fromID,
			To:             e.toID,
			StartArrowhead: e.startArrowhead,
			EndArrowhead:   e.endArrowhead,
			FrameID:        e.frameID,
			GroupIDs:       e.groupIDs,
			Link:           e.link,
		})
	}

	for _, fd := range freehand {
		if !keep(fd.id) {
			continue
		}
		boxes = append(boxes, fd.aabb)
		p := proxByID[fd.id]
		outFreehand = append(outFreehand, FreehandSummary{
			ID:          fd.id,
			Bounds:      fd.aabb.toBounds(),
			StrokeColor: fd.strokeColor,
			FrameID:     fd.frameID,
			GroupIDs:    fd.groupIDs,
			IsLoop:      p.isLoop,
			Overlaps:    p.overlaps,
			Nearby:      p.nearby,
		})
	}

	finalIncluded := make(map[string]bool, len(outFrames)+len(outNodes)+len(outEdges)+len(outFreehand))
	for _, f := range outFrames {
		finalIncluded[f.ID] = true
	}
	for _, n := range outNodes {
		finalIncluded[n.ID] = true
	}
	for _, e := range outEdges {
		finalIncluded[e.ID] = true
	}
	for _, fd := range outFreehand {
		finalIncluded[fd.ID] = true
	}

	var notesOut []NoteSummary
	if opts.NotesError == "" {
		notesOut = projectNotes(opts.Notes, elems, indexByID, boundToContainer, containerLabels, included != nil, finalIncluded)
	}

	var bounds *Bounds
	if merged := mergeAABBs(boxes); merged != nil {
		b := merged.toBounds()
		bounds = &b
	}

	return Summary{
		Notice:      PromptInjectionNotice,
		File:        opts.DisplayPath,
		FrameFilter: frameFilter,
		Bounds:      bounds,
		Counts: Counts{
			Frames:   len(outFrames),
			Nodes:    len(outNodes),
			Edges:    len(outEdges),
			Freehand: len(outFreehand),
		},
		Selection:  selSummary,
		Frames:     outFrames,
		Nodes:      outNodes,
		Edges:      outEdges,
		Freehand:   outFreehand,
		Notes:      notesOut,
		NotesError: opts.NotesError,
	}, nil
}

func SummarizeTargets(raw []byte, ids []string) ([]Target, []string, error) {
	elems, err := parseScene(raw)
	if err != nil {
		return []Target{}, dedupeNonBlankIDs(ids), err
	}
	indexByID, boundToContainer, containerLabels := foldBoundText(elems)
	targets, unresolved := summarizeTargets(elems, indexByID, boundToContainer, containerLabels, ids)
	return targets, unresolved, nil
}

func foldBoundText(elems []parsedElement) (map[string]int, map[string]string, map[string][]string) {
	indexByID := make(map[string]int, len(elems))
	for i := range elems {
		indexByID[elems[i].id] = i
	}

	fallbackContainer := make(map[string]string)
	for i := range elems {
		if elems[i].elemType == "text" {
			continue
		}
		for _, tid := range elems[i].boundTextIDs {
			if fallbackContainer[tid] == "" {
				fallbackContainer[tid] = elems[i].id
			}
		}
	}

	boundToContainer := make(map[string]string)
	containerLabels := make(map[string][]string)
	for i := range elems {
		el := &elems[i]
		if el.elemType != "text" {
			continue
		}
		var targetID string
		if el.containerID != "" {
			if idx, ok := indexByID[el.containerID]; ok && el.containerID != el.id && elems[idx].elemType != "text" {
				targetID = el.containerID
			}
		} else if fb := fallbackContainer[el.id]; fb != "" {
			if idx, ok := indexByID[fb]; ok && fb != el.id && elems[idx].elemType != "text" {
				targetID = fb
			}
		}
		if targetID == "" {
			continue
		}
		boundToContainer[el.id] = targetID
		if lbl := textLabel(el); lbl != "" {
			containerLabels[targetID] = append(containerLabels[targetID], lbl)
		}
	}
	return indexByID, boundToContainer, containerLabels
}

func summarizeTargets(
	elems []parsedElement,
	indexByID map[string]int,
	boundToContainer map[string]string,
	containerLabels map[string][]string,
	ids []string,
) ([]Target, []string) {
	targets := []Target{}
	unresolved := []string{}
	seen := make(map[string]bool, len(ids))
	for _, rawID := range ids {
		if strings.TrimSpace(rawID) == "" || seen[rawID] {
			continue
		}
		seen[rawID] = true
		idx, exists := indexByID[rawID]
		if !exists {
			unresolved = append(unresolved, rawID)
			continue
		}
		el := &elems[idx]
		targets = append(targets, buildTarget(el, boundToContainer, containerLabels))
	}
	return targets, unresolved
}

func buildTarget(el *parsedElement, boundToContainer map[string]string, containerLabels map[string][]string) Target {
	var label string
	switch {
	case el.kind == kindFrame:
		label = el.name
		if label == "" {
			label = strings.Join(containerLabels[el.id], "\n")
		}
	case el.elemType == "text":
		label = textLabel(el)
	default:
		label = strings.Join(containerLabels[el.id], "\n")
	}
	return Target{
		ID:          el.id,
		Type:        el.elemType,
		Label:       label,
		ContainerID: boundToContainer[el.id],
	}
}

func dedupeNonBlankIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if strings.TrimSpace(id) == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func projectNotes(
	notes []NoteInput,
	elems []parsedElement,
	indexByID map[string]int,
	boundToContainer map[string]string,
	containerLabels map[string][]string,
	filtered bool,
	finalIncluded map[string]bool,
) []NoteSummary {
	out := []NoteSummary{}
	for _, note := range notes {
		matched := !filtered
		var unresolved []string
		var excluded []string
		seenUnresolved := make(map[string]bool)
		seenExcluded := make(map[string]bool)

		for _, rawID := range note.ElementIDs {
			if strings.TrimSpace(rawID) == "" {
				continue
			}
			resolvedID := rawID
			if cid, ok := boundToContainer[rawID]; ok {
				resolvedID = cid
			}
			if _, exists := indexByID[resolvedID]; !exists {
				if !seenUnresolved[rawID] {
					seenUnresolved[rawID] = true
					unresolved = append(unresolved, rawID)
				}
				continue
			}
			if filtered {
				if finalIncluded[resolvedID] {
					matched = true
				} else if !seenExcluded[rawID] {
					seenExcluded[rawID] = true
					excluded = append(excluded, rawID)
				}
			}
		}

		if !matched {
			continue
		}
		targets, _ := summarizeTargets(elems, indexByID, boundToContainer, containerLabels, note.ElementIDs)
		elemIDs := make([]string, len(note.ElementIDs))
		copy(elemIDs, note.ElementIDs)
		out = append(out, NoteSummary{
			ID:            note.ID,
			ElementIDs:    elemIDs,
			Body:          note.Body,
			CreatedAt:     note.CreatedAt,
			Targets:       targets,
			UnresolvedIDs: unresolved,
			ExcludedIDs:   excluded,
		})
	}
	return out
}

func textLabel(el *parsedElement) string {
	if el.text != "" {
		return el.text
	}
	return el.originalText
}

func matchFrame(frames []parsedElement, query string) (parsedElement, error) {
	for _, f := range frames {
		if f.id == query {
			return f, nil
		}
	}
	want := strings.ToLower(strings.TrimSpace(query))
	if want == "" {
		return parsedElement{}, fmt.Errorf("frame %q not found", query)
	}
	var matches []parsedElement
	for _, f := range frames {
		if strings.ToLower(strings.TrimSpace(f.name)) == want {
			matches = append(matches, f)
		}
	}
	switch len(matches) {
	case 0:
		return parsedElement{}, fmt.Errorf("frame %q not found", query)
	case 1:
		return matches[0], nil
	default:
		return parsedElement{}, fmt.Errorf("frame %q is ambiguous (%d matches); specify frame ID", query, len(matches))
	}
}

func computeFrameMembership(frame parsedElement, nodes, edges, freehand []parsedElement) map[string]bool {
	m := map[string]bool{frame.id: true}
	frameNodes := make(map[string]bool)
	for _, n := range nodes {
		if n.frameID == frame.id {
			m[n.id] = true
			frameNodes[n.id] = true
		}
	}
	for _, e := range edges {
		if e.frameID == frame.id || (e.frameID == "" && (frameNodes[e.fromID] || frameNodes[e.toID])) {
			m[e.id] = true
		}
	}
	for _, fd := range freehand {
		if fd.frameID == frame.id || (fd.frameID == "" && fd.aabb.overlaps(frame.aabb)) {
			m[fd.id] = true
		}
	}
	return m
}

func touchesAny(overlaps []string, nearby []NearbyTarget, set map[string]bool) bool {
	for _, id := range overlaps {
		if set[id] {
			return true
		}
	}
	for _, nt := range nearby {
		if set[nt.ID] {
			return true
		}
	}
	return false
}
