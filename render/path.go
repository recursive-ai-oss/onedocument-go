package render

import (
	"math"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/onerender"
)

// path builds an onerender.Path.
type path struct{ onerender.Path }

func (b *path) add(v onerender.PathVerb, coords ...float64) {
	for i, c := range coords {
		if math.IsNaN(c) || math.Abs(c) > 1e7 {
			coords[i] = 0
		}
	}
	b.Verbs = append(b.Verbs, v)
	b.Coords = append(b.Coords, coords...)
}

func (b *path) move(x, y float64) { b.add(onerender.VerbMove, x, y) }
func (b *path) line(x, y float64) { b.add(onerender.VerbLine, x, y) }
func (b *path) quad(x1, y1, x, y float64) {
	b.add(onerender.VerbQuad, x1, y1, x, y)
}
func (b *path) cubic(x1, y1, x2, y2, x, y float64) {
	b.add(onerender.VerbCubic, x1, y1, x2, y2, x, y)
}
func (b *path) close() { b.add(onerender.VerbClose) }

func (b *path) rect(x, y, w, h float64) {
	b.move(x, y)
	b.line(x+w, y)
	b.line(x+w, y+h)
	b.line(x, y+h)
	b.close()
}

func (b *path) append(q onerender.Path) {
	b.Verbs = append(b.Verbs, q.Verbs...)
	b.Coords = append(b.Coords, q.Coords...)
}

func rectPath(x, y, w, h float64) onerender.Path {
	var b path
	b.rect(x, y, w, h)
	return b.Path
}

// curves is the path as the image library holds it, which strokes and offsets
// paths.
func curves(p onerender.Path) (oneimage.Path, bool) {
	var b oneimage.PathBuilder
	c := p.Coords
	for _, v := range p.Verbs {
		switch v {
		case onerender.VerbMove:
			b.MoveTo(c[0], c[1])
			c = c[2:]
		case onerender.VerbLine:
			b.LineTo(c[0], c[1])
			c = c[2:]
		case onerender.VerbQuad:
			b.QuadTo(c[0], c[1], c[2], c[3])
			c = c[4:]
		case onerender.VerbCubic:
			b.CubicTo(c[0], c[1], c[2], c[3], c[4], c[5])
			c = c[6:]
		case onerender.VerbClose:
			b.Close()
		}
	}
	out, err := b.Path()
	return out, err == nil
}

// flatness is how far, in CSS pixels, a flattened curve may stray.
const flatness = 0.02

// polylines flattens a path.
func polylines(p onerender.Path) []oneimage.Polyline {
	q, ok := curves(p)
	if !ok {
		return nil
	}
	lines, err := q.Flatten(flatness)
	if err != nil {
		return nil
	}
	return lines
}

func polygons(lines []oneimage.Polyline) onerender.Path {
	var b path
	for _, l := range lines {
		for i, pt := range l.Points {
			if i == 0 {
				b.move(pt.X, pt.Y)
			} else {
				b.line(pt.X, pt.Y)
			}
		}
		if len(l.Points) > 0 {
			b.close()
		}
	}
	return b.Path
}
