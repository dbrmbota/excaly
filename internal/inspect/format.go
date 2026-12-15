package inspect

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
)

func FormatJSON(w io.Writer, s Summary) error {
	if s.Notice == "" {
		s.Notice = PromptInjectionNotice
	}
	if s.Frames == nil {
		s.Frames = []FrameSummary{}
	}
	if s.Nodes == nil {
		s.Nodes = []NodeSummary{}
	}
	if s.Edges == nil {
		s.Edges = []EdgeSummary{}
	}
	if s.Freehand == nil {
		s.Freehand = []FreehandSummary{}
	} else {
		cp := make([]FreehandSummary, len(s.Freehand))
		copy(cp, s.Freehand)
		for i := range cp {
			if cp[i].Overlaps == nil {
				cp[i].Overlaps = []string{}
			}
			if cp[i].Nearby == nil {
				cp[i].Nearby = []NearbyTarget{}
			}
		}
		s.Freehand = cp
	}
	if s.Selection != nil {
		sel := *s.Selection
		if sel.SelectedElementIDs == nil {
			sel.SelectedElementIDs = []string{}
		}
		if sel.UnresolvedIDs == nil {
			sel.UnresolvedIDs = []string{}
		}
		s.Selection = &sel
	}
	if s.NotesError != "" {
		s.Notes = nil
	} else if s.Notes == nil {
		s.Notes = []NoteSummary{}
	} else {
		cp := make([]NoteSummary, len(s.Notes))
		copy(cp, s.Notes)
		for i := range cp {
			if cp[i].ElementIDs == nil {
				cp[i].ElementIDs = []string{}
			}
			if cp[i].Targets == nil {
				cp[i].Targets = []Target{}
			}
		}
		s.Notes = cp
	}

	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(s)
}

func FormatText(w io.Writer, s Summary) error {
	notice := s.Notice
	if notice == "" {
		notice = PromptInjectionNotice
	}
	var b strings.Builder
	fmt.Fprintf(&b, "NOTE: %s\n", notice)
	if s.File != "" {
		fmt.Fprintf(&b, "File: %s\n", safeToken(s.File))
	}
	if s.FrameFilter != "" {
		fmt.Fprintf(&b, "Frame: %s\n", strconv.Quote(s.FrameFilter))
	}
	fmt.Fprintf(&b, "Summary: frames=%d nodes=%d edges=%d freehand=%d",
		s.Counts.Frames, s.Counts.Nodes, s.Counts.Edges, s.Counts.Freehand)
	if s.Bounds != nil {
		fmt.Fprintf(&b, " bounds=(%d,%d %dx%d)", s.Bounds.X, s.Bounds.Y, s.Bounds.Width, s.Bounds.Height)
	}
	b.WriteByte('\n')

	if s.Selection != nil {
		fmt.Fprintf(&b, "Selection: ids=[%s]", formatTokenList(s.Selection.SelectedElementIDs))
		if len(s.Selection.UnresolvedIDs) > 0 {
			fmt.Fprintf(&b, " unresolved=[%s]", formatTokenList(s.Selection.UnresolvedIDs))
		}
		b.WriteByte('\n')
		if vp := s.Selection.Viewport; vp != nil {
			fmt.Fprintf(&b, "Viewport: x=%g y=%g width=%g height=%g zoom=%g\n",
				vp.X, vp.Y, vp.Width, vp.Height, vp.Zoom)
		}
	}

	if len(s.Frames) > 0 {
		b.WriteString("Frames:\n")
		for _, f := range s.Frames {
			fmt.Fprintf(&b, "  - %s (%s)", safeToken(f.ID), safeToken(f.Type))
			if f.Name != "" {
				fmt.Fprintf(&b, " name=%s", strconv.Quote(f.Name))
			}
			fmt.Fprintf(&b, " bounds=(%d,%d %dx%d)", f.Bounds.X, f.Bounds.Y, f.Bounds.Width, f.Bounds.Height)
			writeContextAttrs(&b, f.FrameID, f.GroupIDs)
			b.WriteByte('\n')
		}
	}

	if len(s.Nodes) > 0 {
		b.WriteString("Nodes:\n")
		for _, n := range s.Nodes {
			fmt.Fprintf(&b, "  - %s (%s)", safeToken(n.ID), safeToken(n.Type))
			if n.Label != "" {
				fmt.Fprintf(&b, " label=%s", strconv.Quote(n.Label))
			}
			fmt.Fprintf(&b, " bounds=(%d,%d %dx%d)", n.Bounds.X, n.Bounds.Y, n.Bounds.Width, n.Bounds.Height)
			writeContextAttrs(&b, n.FrameID, n.GroupIDs)
			if n.FileID != "" {
				fmt.Fprintf(&b, " fileId=%s", strconv.Quote(n.FileID))
			}
			if n.Link != "" {
				fmt.Fprintf(&b, " link=%s", strconv.Quote(n.Link))
			}
			b.WriteByte('\n')
		}
	}

	if len(s.Edges) > 0 {
		b.WriteString("Edges:\n")
		for _, e := range s.Edges {
			fmt.Fprintf(&b, "  - %s (%s)", safeToken(e.ID), safeToken(e.Type))
			if e.From != "" || e.To != "" {
				from := e.From
				if from == "" {
					from = "?"
				} else {
					from = safeToken(from)
				}
				to := e.To
				if to == "" {
					to = "?"
				} else {
					to = safeToken(to)
				}
				fmt.Fprintf(&b, " %s->%s", from, to)
			}
			if e.Label != "" {
				fmt.Fprintf(&b, " label=%s", strconv.Quote(e.Label))
			}
			fmt.Fprintf(&b, " bounds=(%d,%d %dx%d)", e.Bounds.X, e.Bounds.Y, e.Bounds.Width, e.Bounds.Height)
			if e.StartArrowhead != "" || e.EndArrowhead != "" {
				fmt.Fprintf(&b, " arrowheads=%s/%s", safeToken(e.StartArrowhead), safeToken(e.EndArrowhead))
			}
			writeContextAttrs(&b, e.FrameID, e.GroupIDs)
			if e.Link != "" {
				fmt.Fprintf(&b, " link=%s", strconv.Quote(e.Link))
			}
			b.WriteByte('\n')
		}
	}

	if len(s.Freehand) > 0 {
		b.WriteString("Freehand:\n")
		for _, fd := range s.Freehand {
			fmt.Fprintf(&b, "  - %s bounds=(%d,%d %dx%d)", safeToken(fd.ID), fd.Bounds.X, fd.Bounds.Y, fd.Bounds.Width, fd.Bounds.Height)
			if fd.StrokeColor != "" {
				fmt.Fprintf(&b, " color=%s", strconv.Quote(fd.StrokeColor))
			}
			if fd.IsLoop {
				b.WriteString(" loop")
			}
			if len(fd.Overlaps) > 0 {
				fmt.Fprintf(&b, " overlaps=[%s]", formatTokenList(fd.Overlaps))
			}
			if len(fd.Nearby) > 0 {
				parts := make([]string, len(fd.Nearby))
				for i, nt := range fd.Nearby {
					parts[i] = fmt.Sprintf("%s@%g", safeToken(nt.ID), nt.Distance)
				}
				fmt.Fprintf(&b, " nearby=[%s]", strings.Join(parts, ", "))
			}
			writeContextAttrs(&b, fd.FrameID, fd.GroupIDs)
			b.WriteByte('\n')
		}
	}

	if s.NotesError != "" {
		fmt.Fprintf(&b, "NotesError: %s\n", strconv.Quote(s.NotesError))
	} else if len(s.Notes) > 0 {
		b.WriteString("Notes:\n")
		for _, n := range s.Notes {
			fmt.Fprintf(&b, "  - %s targets=[%s]", safeToken(n.ID), formatTokenList(n.ElementIDs))
			if len(n.Targets) > 0 {
				fmt.Fprintf(&b, " resolved=[%s]", formatTargetList(n.Targets))
			}
			if len(n.UnresolvedIDs) > 0 {
				fmt.Fprintf(&b, " unresolved=[%s]", formatTokenList(n.UnresolvedIDs))
			}
			if len(n.ExcludedIDs) > 0 {
				fmt.Fprintf(&b, " excluded=[%s]", formatTokenList(n.ExcludedIDs))
			}
			if n.CreatedAt != "" {
				fmt.Fprintf(&b, " createdAt=%s", safeToken(n.CreatedAt))
			}
			fmt.Fprintf(&b, " body=%s\n", strconv.Quote(n.Body))
		}
	}

	_, err := io.WriteString(w, b.String())
	return err
}

func writeContextAttrs(b *strings.Builder, frameID string, groupIDs []string) {
	if frameID != "" {
		fmt.Fprintf(b, " frame=%s", safeToken(frameID))
	}
	if len(groupIDs) > 0 {
		fmt.Fprintf(b, " groups=[%s]", formatTokenList(groupIDs))
	}
}

func formatTargetList(targets []Target) string {
	if len(targets) == 0 {
		return ""
	}
	parts := make([]string, len(targets))
	for i, t := range targets {
		var sb strings.Builder
		sb.WriteString(safeToken(t.ID))
		sb.WriteByte('(')
		sb.WriteString(safeToken(t.Type))
		if t.ContainerID != "" {
			sb.WriteString("->")
			sb.WriteString(safeToken(t.ContainerID))
		}
		if t.Label != "" {
			sb.WriteByte(':')
			sb.WriteString(strconv.Quote(t.Label))
		}
		sb.WriteByte(')')
		parts[i] = sb.String()
	}
	return strings.Join(parts, ", ")
}

func formatTokenList(items []string) string {
	if len(items) == 0 {
		return ""
	}
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = safeToken(item)
	}
	return strings.Join(out, ", ")
}

// safeToken quotes strings containing whitespace or control characters so untrusted
// IDs/paths cannot inject fake lines or sections into text output.
func safeToken(s string) string {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == ' ' {
			return strconv.Quote(s)
		}
	}
	return s
}
