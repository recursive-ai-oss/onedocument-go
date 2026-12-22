package render

import (
	"image/color"
	"math"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/onerender"

	"recursiveai.org/go/onedocument/drawing"
)

// dashPatterns are the preset dashes in line widths, on and off in turn
// (ECMA-376 Part 1, 20.1.10.49).
var dashPatterns = map[string][]float64{
	"dot":           {1, 3},
	"dash":          {4, 3},
	"lgDash":        {8, 3},
	"dashDot":       {4, 3, 1, 3},
	"lgDashDot":     {8, 3, 1, 3},
	"lgDashDotDot":  {8, 3, 1, 3, 1, 3},
	"sysDash":       {3, 1},
	"sysDot":        {1, 1},
	"sysDashDot":    {3, 1, 1, 1},
	"sysDashDotDot": {3, 1, 1, 1, 1, 1},
}

// compoundBands are the lines of a compound line: the offset of the middle and
// the width of each, as parts of the whole width. Negative offsets are outside
// a shape whose outline runs clockwise.
var compoundBands = map[string][][2]float64{
	"dbl":       {{-1.0 / 3, 1.0 / 3}, {1.0 / 3, 1.0 / 3}},
	"thickThin": {{-0.2, 0.6}, {0.4, 0.2}},
	"thinThick": {{-0.4, 0.2}, {0.2, 0.6}},
	"tri":       {{-5.0 / 12, 1.0 / 6}, {0, 1.0 / 3}, {5.0 / 12, 1.0 / 6}},
}

const maxDashes = 20000

// strokeButt is a plain line with ends cut square where it stops.
var strokeButt = drawing.Line{}

func lineWidth(l drawing.Line) float64 {
	w := float64(l.Width.Or(9525)) * pxPerEMU
	if !(w > 0) {
		w = 0.5
	}
	return min(w, 3000)
}

func visible(f drawing.Fill) bool {
	return f.Kind == drawing.SolidFill || f.Kind == drawing.GradientFill || f.Kind == drawing.PatternFill
}

// dashedOutline is a plain line with dashes of the given lengths.
func dashedOutline(lines []oneimage.Polyline, width float64, dashes []float64) onerender.Path {
	l := drawing.Line{}
	for i := 0; i+1 < len(dashes); i += 2 {
		l.CustomDash = append(l.CustomDash, drawing.DashStop{
			Dash:  drawing.Percentage(dashes[i] / width * float64(drawing.Percent100)),
			Space: drawing.Percentage(dashes[i+1] / width * float64(drawing.Percent100)),
		})
	}
	return strokeOutline(lines, l, width)
}

// strokeOutline is the area a line along the path covers, without its arrow
// heads.
func strokeOutline(lines []oneimage.Polyline, l drawing.Line, width float64) onerender.Path {
	cap := oneimage.CapButt
	switch l.Cap.Value {
	case "rnd":
		cap = oneimage.CapRound
	case "sq":
		cap = oneimage.CapSquare
	}
	join := oneimage.JoinRound
	switch l.Join.Value {
	case "bevel":
		join = oneimage.JoinBevel
	case "miter":
		join = oneimage.JoinMiter
	}
	miter := 8.0
	if l.MiterLimit.Set {
		miter = max(1, min(fraction(l.MiterLimit.Value), 100))
	}
	var dashes []float64
	if len(l.CustomDash) > 0 {
		for _, d := range l.CustomDash[:min(len(l.CustomDash), 16)] {
			dashes = append(dashes, max(0, fraction(d.Dash))*width, max(0, fraction(d.Space))*width)
		}
	} else {
		for _, d := range dashPatterns[l.Dash.Value] {
			dashes = append(dashes, d*width)
		}
	}
	var period, length float64
	for _, d := range dashes {
		period += d
	}
	for _, line := range lines {
		for i := 1; i < len(line.Points); i++ {
			length += math.Hypot(line.Points[i].X-line.Points[i-1].X, line.Points[i].Y-line.Points[i-1].Y)
		}
	}
	// Dashes too short to see, or too many to draw, make a solid line.
	if period < 0.05 || length/period > maxDashes {
		dashes = nil
	}
	stroke := func(lines []oneimage.Polyline, width float64) onerender.Path {
		pen := oneimage.SolidPen(color.NRGBA{A: 255}, width).WithCap(cap).WithJoin(join).WithMiterLimit(miter)
		if dashes != nil {
			pen = pen.WithDash(dashes, 0)
		}
		var b oneimage.PathBuilder
		for _, line := range lines {
			for i, pt := range line.Points {
				if i == 0 {
					b.MoveTo(pt.X, pt.Y)
				} else {
					b.LineTo(pt.X, pt.Y)
				}
			}
			if line.Closed {
				b.Close()
			}
		}
		q, err := b.Path()
		if err != nil {
			return onerender.Path{}
		}
		out, err := q.Outline(pen, flatness)
		if err != nil {
			return onerender.Path{}
		}
		flat, err := out.Flatten(flatness)
		if err != nil {
			return onerender.Path{}
		}
		return polygons(flat)
	}
	bands := compoundBands[l.Compound.Value]
	if bands == nil {
		return stroke(lines, width)
	}
	var all path
	for _, band := range bands {
		shifted := make([]oneimage.Polyline, len(lines))
		for i, line := range lines {
			shifted[i] = offsetLine(line, band[0]*width)
		}
		all.append(stroke(shifted, band[1]*width))
	}
	return all.Path
}

// offsetLine moves a polyline sideways, to its right on the screen for a
// positive distance, with mitred corners.
func offsetLine(l oneimage.Polyline, d float64) oneimage.Polyline {
	pts := l.Points
	if l.Closed && len(pts) > 1 && pts[0] == pts[len(pts)-1] {
		pts = pts[:len(pts)-1]
	}
	n := len(pts)
	if n < 2 {
		return l
	}
	normal := func(a, b oneimage.Vec2) (float64, float64, bool) {
		dx, dy := b.X-a.X, b.Y-a.Y
		k := math.Hypot(dx, dy)
		if k < 1e-9 {
			return 0, 0, false
		}
		return -dy / k, dx / k, true
	}
	out := oneimage.Polyline{Closed: l.Closed, Points: make([]oneimage.Vec2, n)}
	for i, pt := range pts {
		var ax, ay, bx, by float64
		var before, after bool
		if i > 0 || l.Closed {
			ax, ay, before = normal(pts[(i+n-1)%n], pt)
		}
		if i < n-1 || l.Closed {
			bx, by, after = normal(pt, pts[(i+1)%n])
		}
		if !before {
			ax, ay = bx, by
		}
		if !after {
			bx, by = ax, ay
		}
		k := 1 + float64(ax*bx) + float64(ay*by)
		k = max(k, 0.25)
		out.Points[i] = oneimage.Vec2{X: pt.X + d*(ax+bx)/k, Y: pt.Y + d*(ay+by)/k}
	}
	return out
}

// arrowSize is the multiple of the line width that "sm", "med" and "lg" name.
func arrowSize(s drawing.Opt[string]) float64 {
	switch s.Value {
	case "sm":
		return 2
	case "lg":
		return 5
	}
	return 3
}

// arrowHead draws the head of an end at tip, pointing away from from, and
// returns how much of the line it covers (ECMA-376 Part 1, 20.1.8.38).
func arrowHead(out *path, end drawing.LineEnd, l drawing.Line, width float64, tip, from oneimage.Vec2) float64 {
	dx, dy := tip.X-from.X, tip.Y-from.Y
	k := math.Hypot(dx, dy)
	if k < 1e-9 {
		return 0
	}
	dx, dy = dx/k, dy/k
	// A head on a thin line is as large as on one of 2 points.
	unit := max(width, 8.0/3)
	length, half := arrowSize(end.Length)*unit, arrowSize(end.Width)*unit/2
	// at is the point back along the line and to the side.
	at := func(back, side float64) (float64, float64) {
		return tip.X - dx*back - dy*side, tip.Y - dy*back + dx*side
	}
	polygon := func(points ...float64) {
		for i := 0; i < len(points); i += 2 {
			x, y := at(points[i], points[i+1])
			if i == 0 {
				out.move(x, y)
			} else {
				out.line(x, y)
			}
		}
		out.close()
	}
	switch end.Type.Value {
	case "triangle":
		polygon(0, 0, length, half, length, -half)
		return length * 0.8
	case "stealth":
		polygon(0, 0, length, half, length*0.6, 0, length, -half)
		return length * 0.5
	case "diamond":
		polygon(-length/2, 0, 0, half, length/2, 0, 0, -half)
	case "oval":
		const c = 0.5522847498307936
		rx, ry := length/2, half
		x, y := at(-rx, 0)
		out.move(x, y)
		curve := func(a, b, c, d, e, f float64) {
			x1, y1 := at(a, b)
			x2, y2 := at(c, d)
			x3, y3 := at(e, f)
			out.cubic(x1, y1, x2, y2, x3, y3)
		}
		curve(-rx, ry*c, -rx*c, ry, 0, ry)
		curve(rx*c, ry, rx, ry*c, rx, 0)
		curve(rx, -ry*c, rx*c, -ry, 0, -ry)
		curve(-rx*c, -ry, -rx, -ry*c, -rx, 0)
		out.close()
	case "arrow":
		ax, ay := at(length, half)
		bx, by := at(length, -half)
		chevron := oneimage.Polyline{Points: []oneimage.Vec2{{X: ax, Y: ay}, tip, {X: bx, Y: by}}}
		out.append(strokeOutline([]oneimage.Polyline{chevron}, drawing.Line{}, width))
		return width
	}
	return 0
}

// trim shortens the start of a polyline by d.
func trim(pts []oneimage.Vec2, d float64) []oneimage.Vec2 {
	for len(pts) > 1 && d > 0 {
		dx, dy := pts[1].X-pts[0].X, pts[1].Y-pts[0].Y
		k := math.Hypot(dx, dy)
		if k > d {
			pts[0] = oneimage.Vec2{X: pts[0].X + dx*d/k, Y: pts[0].Y + dy*d/k}
			break
		}
		d -= k
		pts = pts[1:]
	}
	return pts
}

func reverse(pts []oneimage.Vec2) {
	for i, j := 0, len(pts)-1; i < j; i, j = i+1, j-1 {
		pts[i], pts[j] = pts[j], pts[i]
	}
}

// lineArea is all that a line along the paths covers, arrow heads included.
func lineArea(paths []onerender.Path, l drawing.Line, width float64) onerender.Path {
	var all, heads path
	var lines []oneimage.Polyline
	for _, q := range paths {
		for _, line := range polylines(q) {
			if len(line.Points) < 2 {
				continue
			}
			if !line.Closed {
				// The head of the line is at its start and the tail at its end.
				pts := append([]oneimage.Vec2(nil), line.Points...)
				if l.Head.Type.Value != "" && l.Head.Type.Value != "none" {
					tip := pts[0]
					pts = trim(pts, arrowHead(&heads, l.Head, l, width, tip, inward(pts)))
				}
				if l.Tail.Type.Value != "" && l.Tail.Type.Value != "none" && len(pts) > 1 {
					reverse(pts)
					tip := pts[0]
					pts = trim(pts, arrowHead(&heads, l.Tail, l, width, tip, inward(pts)))
					reverse(pts)
				}
				line.Points = pts
			}
			if len(line.Points) > 1 {
				lines = append(lines, line)
			}
		}
	}
	all.append(strokeOutline(lines, l, width))
	all.append(heads.Path)
	return all.Path
}

// inward is the first point of the polyline that is apart from its start, which
// gives the direction at that end.
func inward(pts []oneimage.Vec2) oneimage.Vec2 {
	for _, q := range pts[1:] {
		if math.Hypot(q.X-pts[0].X, q.Y-pts[0].Y) > 0.5 {
			return q
		}
	}
	return pts[len(pts)-1]
}
