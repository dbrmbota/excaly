package inspect

import (
	"math"
	"sort"
)

const (
	nearbyMaxDist    = 48.0
	maxNearbyTargets = 5
)

type point struct {
	x float64
	y float64
}

type aabb struct {
	minX float64
	minY float64
	maxX float64
	maxY float64
}

func (b aabb) width() float64  { return b.maxX - b.minX }
func (b aabb) height() float64 { return b.maxY - b.minY }

func (b aabb) center() point {
	return point{x: (b.minX + b.maxX) / 2, y: (b.minY + b.maxY) / 2}
}

func (b aabb) overlaps(other aabb) bool {
	return b.minX <= other.maxX && b.maxX >= other.minX && b.minY <= other.maxY && b.maxY >= other.minY
}

func (b aabb) toBounds() Bounds {
	return Bounds{
		X:      int(math.Round(b.minX)),
		Y:      int(math.Round(b.minY)),
		Width:  int(math.Round(b.width())),
		Height: int(math.Round(b.height())),
	}
}

func mergeAABBs(boxes []aabb) *aabb {
	if len(boxes) == 0 {
		return nil
	}
	merged := boxes[0]
	for _, b := range boxes[1:] {
		merged.minX = min(merged.minX, b.minX)
		merged.minY = min(merged.minY, b.minY)
		merged.maxX = max(merged.maxX, b.maxX)
		merged.maxY = max(merged.maxY, b.maxY)
	}
	return &merged
}

func elementWorldGeometry(x, y, width, height, angle float64, pts []point) (aabb, []point) {
	if len(pts) > 0 {
		world := make([]point, len(pts))
		for i, p := range pts {
			world[i] = point{x: x + p.x, y: y + p.y}
		}
		if angle != 0 {
			center := pointsAABB(world).center()
			cos, sin := math.Cos(angle), math.Sin(angle)
			for i, p := range world {
				world[i] = rotatePoint(p, center, cos, sin)
			}
		}
		return pointsAABB(world), world
	}

	minX, maxX := x, x+width
	if minX > maxX {
		minX, maxX = maxX, minX
	}
	minY, maxY := y, y+height
	if minY > maxY {
		minY, maxY = maxY, minY
	}
	if angle == 0 {
		return aabb{minX: minX, minY: minY, maxX: maxX, maxY: maxY}, nil
	}

	center := point{x: (minX + maxX) / 2, y: (minY + maxY) / 2}
	cos, sin := math.Cos(angle), math.Sin(angle)
	corners := []point{
		rotatePoint(point{x: minX, y: minY}, center, cos, sin),
		rotatePoint(point{x: maxX, y: minY}, center, cos, sin),
		rotatePoint(point{x: maxX, y: maxY}, center, cos, sin),
		rotatePoint(point{x: minX, y: maxY}, center, cos, sin),
	}
	return pointsAABB(corners), nil
}

func rotatePoint(p, center point, cos, sin float64) point {
	dx := p.x - center.x
	dy := p.y - center.y
	return point{
		x: center.x + dx*cos - dy*sin,
		y: center.y + dx*sin + dy*cos,
	}
}

func pointsAABB(pts []point) aabb {
	box := aabb{minX: pts[0].x, minY: pts[0].y, maxX: pts[0].x, maxY: pts[0].y}
	for _, p := range pts[1:] {
		box.minX = min(box.minX, p.x)
		box.minY = min(box.minY, p.y)
		box.maxX = max(box.maxX, p.x)
		box.maxY = max(box.maxY, p.y)
	}
	return box
}

func isClosedLoop(pts []point, box aabb) bool {
	if len(pts) < 4 {
		return false
	}
	w, h := box.width(), box.height()
	if w <= 12 || h <= 12 {
		return false
	}
	diag := math.Hypot(w, h)
	if math.Hypot(pts[len(pts)-1].x-pts[0].x, pts[len(pts)-1].y-pts[0].y) > 0.45*diag {
		return false
	}
	pathLen := 0.0
	for i := 1; i < len(pts); i++ {
		pathLen += math.Hypot(pts[i].x-pts[i-1].x, pts[i].y-pts[i-1].y)
	}
	return pathLen >= 2.0*diag
}

func pointInPolygon(pt point, poly []point) bool {
	if len(poly) < 3 {
		return false
	}
	inside := false
	j := len(poly) - 1
	for i := range poly {
		pi, pj := poly[i], poly[j]
		if (pi.y > pt.y) != (pj.y > pt.y) {
			xIntersect := pj.x + (pt.y-pj.y)*(pi.x-pj.x)/(pi.y-pj.y)
			if pt.x < xIntersect {
				inside = !inside
			}
		}
		j = i
	}
	return inside
}

func polylineMidpoint(pts []point) point {
	if len(pts) == 0 {
		return point{}
	}
	if len(pts) == 1 {
		return pts[0]
	}
	totalLen := 0.0
	for i := 1; i < len(pts); i++ {
		totalLen += math.Hypot(pts[i].x-pts[i-1].x, pts[i].y-pts[i-1].y)
	}
	if totalLen == 0 {
		return pts[0]
	}
	half := totalLen / 2
	acc := 0.0
	for i := 1; i < len(pts); i++ {
		segLen := math.Hypot(pts[i].x-pts[i-1].x, pts[i].y-pts[i-1].y)
		if acc+segLen >= half && segLen > 0 {
			t := (half - acc) / segLen
			return point{
				x: pts[i-1].x + t*(pts[i].x-pts[i-1].x),
				y: pts[i-1].y + t*(pts[i].y-pts[i-1].y),
			}
		}
		acc += segLen
	}
	return pts[len(pts)-1]
}

func pointInAABB(p point, box aabb) bool {
	return p.x >= box.minX && p.x <= box.maxX && p.y >= box.minY && p.y <= box.maxY
}

func aabbToAABBDist(a, b aabb) float64 {
	dx := max(0.0, max(a.minX-b.maxX, b.minX-a.maxX))
	dy := max(0.0, max(a.minY-b.maxY, b.minY-a.maxY))
	return math.Hypot(dx, dy)
}

func pointToSegmentDist(p, a, b point) float64 {
	dx := b.x - a.x
	dy := b.y - a.y
	lenSq := dx*dx + dy*dy
	if lenSq == 0 {
		return math.Hypot(p.x-a.x, p.y-a.y)
	}
	t := ((p.x-a.x)*dx + (p.y-a.y)*dy) / lenSq
	t = max(0.0, min(1.0, t))
	return math.Hypot(p.x-(a.x+t*dx), p.y-(a.y+t*dy))
}

func segmentsIntersect(a1, a2, b1, b2 point) bool {
	if max(a1.x, a2.x) < min(b1.x, b2.x) || max(b1.x, b2.x) < min(a1.x, a2.x) ||
		max(a1.y, a2.y) < min(b1.y, b2.y) || max(b1.y, b2.y) < min(a1.y, a2.y) {
		return false
	}
	d1 := cross(b1, b2, a1)
	d2 := cross(b1, b2, a2)
	d3 := cross(a1, a2, b1)
	d4 := cross(a1, a2, b2)

	if ((d1 > 0 && d2 < 0) || (d1 < 0 && d2 > 0)) &&
		((d3 > 0 && d4 < 0) || (d3 < 0 && d4 > 0)) {
		return true
	}
	return (d1 == 0 && onSegmentBox(b1, b2, a1)) ||
		(d2 == 0 && onSegmentBox(b1, b2, a2)) ||
		(d3 == 0 && onSegmentBox(a1, a2, b1)) ||
		(d4 == 0 && onSegmentBox(a1, a2, b2))
}

func cross(a, b, c point) float64 {
	return (b.x-a.x)*(c.y-a.y) - (b.y-a.y)*(c.x-a.x)
}

func onSegmentBox(a, b, p point) bool {
	return p.x >= min(a.x, b.x) && p.x <= max(a.x, b.x) &&
		p.y >= min(a.y, b.y) && p.y <= max(a.y, b.y)
}

func segmentToSegmentDist(a1, a2, b1, b2 point) float64 {
	if segmentsIntersect(a1, a2, b1, b2) {
		return 0
	}
	return min(
		pointToSegmentDist(a1, b1, b2),
		pointToSegmentDist(a2, b1, b2),
		pointToSegmentDist(b1, a1, a2),
		pointToSegmentDist(b2, a1, a2),
	)
}

func segmentToAABBDist(a, b point, box aabb) float64 {
	if pointInAABB(a, box) || pointInAABB(b, box) {
		return 0
	}
	tl := point{x: box.minX, y: box.minY}
	tr := point{x: box.maxX, y: box.minY}
	br := point{x: box.maxX, y: box.maxY}
	bl := point{x: box.minX, y: box.maxY}
	return min(
		segmentToSegmentDist(a, b, tl, tr),
		segmentToSegmentDist(a, b, tr, br),
		segmentToSegmentDist(a, b, br, bl),
		segmentToSegmentDist(a, b, bl, tl),
	)
}

func polylineToPolylineDist(a, b []point) float64 {
	best := math.Inf(1)
	for i := 1; i < len(a); i++ {
		for j := 1; j < len(b); j++ {
			best = min(best, segmentToSegmentDist(a[i-1], a[i], b[j-1], b[j]))
			if best == 0 {
				return 0
			}
		}
	}
	return best
}

func polylineToAABBDist(pts []point, box aabb) float64 {
	best := math.Inf(1)
	for i := 1; i < len(pts); i++ {
		best = min(best, segmentToAABBDist(pts[i-1], pts[i], box))
		if best == 0 {
			return 0
		}
	}
	return best
}

type scoredNearby struct {
	id         string
	dist       float64
	sceneOrder int
}

func computeFreehandProximity(stroke parsedElement, targets []parsedElement) (bool, []string, []NearbyTarget) {
	hasPoly := len(stroke.worldPoints) >= 2
	isLoop := false
	if hasPoly {
		isLoop = isClosedLoop(stroke.worldPoints, stroke.aabb)
	}

	overlaps := []string{}
	var candidates []scoredNearby

	for _, t := range targets {
		var dist float64
		var center point
		if t.kind == kindEdge && len(t.worldPoints) >= 2 {
			if hasPoly {
				dist = polylineToPolylineDist(stroke.worldPoints, t.worldPoints)
			} else {
				dist = aabbToAABBDist(stroke.aabb, t.aabb)
			}
			center = polylineMidpoint(t.worldPoints)
		} else {
			if hasPoly {
				dist = polylineToAABBDist(stroke.worldPoints, t.aabb)
			} else {
				dist = aabbToAABBDist(stroke.aabb, t.aabb)
			}
			center = t.aabb.center()
		}

		if dist == 0 || (isLoop && pointInPolygon(center, stroke.worldPoints)) {
			overlaps = append(overlaps, t.id)
			continue
		}
		if dist > 0 && dist <= nearbyMaxDist {
			candidates = append(candidates, scoredNearby{
				id:         t.id,
				dist:       dist,
				sceneOrder: t.order,
			})
		}
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].dist != candidates[j].dist {
			return candidates[i].dist < candidates[j].dist
		}
		return candidates[i].sceneOrder < candidates[j].sceneOrder
	})
	if len(candidates) > maxNearbyTargets {
		candidates = candidates[:maxNearbyTargets]
	}

	nearby := make([]NearbyTarget, len(candidates))
	for i, c := range candidates {
		nearby[i] = NearbyTarget{
			ID:       c.id,
			Distance: math.Round(c.dist*10) / 10,
		}
	}
	return isLoop, overlaps, nearby
}
