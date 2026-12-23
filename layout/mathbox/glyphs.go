package mathbox

import (
	"recursiveai.org/go/onefont"

	"recursiveai.org/go/onedocument/layout/mathbox/mathtable"
)

// box is a piece of an equation, its parts placed from its own left edge and
// baseline.
type box struct {
	w, asc, desc Length
	glyphs       []Glyph
	rules        []Rule
	strokes      []Stroke
	// single tells that the box is one character, whose id and italics
	// correction then count for what is attached to it.
	single bool
	id     onefont.GlyphID
	ic     Length
	lines  int
}

// put places o at dx, dy (down) in b and grows b's height and depth to hold it.
// It does not change b's width.
func (l *layouter) put(b, o *box, dx, dy Length) {
	b.asc, b.desc = max(b.asc, o.asc-dy), max(b.desc, o.desc+dy)
	if l.drawn > 4_000_000 || len(b.glyphs)+len(o.glyphs) > maxGlyphs {
		l.note("math.limit")
		return
	}
	l.drawn += len(o.glyphs) + len(o.rules) + len(o.strokes)
	for _, g := range o.glyphs {
		g.X, g.Y = g.X+dx, g.Y+dy
		b.glyphs = append(b.glyphs, g)
	}
	for _, r := range o.rules {
		r.X, r.Y = r.X+dx, r.Y+dy
		b.rules = append(b.rules, r)
	}
	for _, s := range o.strokes {
		s.X1, s.Y1, s.X2, s.Y2 = s.X1+dx, s.Y1+dy, s.X2+dx, s.Y2+dy
		b.strokes = append(b.strokes, s)
	}
}

func (l *layouter) scaled(units int64, size Length) Length {
	return Length(mulDiv(units, int64(size), l.upem))
}

// glyph is the box of one glyph, its height and depth those of its ink.
func (l *layouter) glyph(face *onefont.Face, family string, id onefont.GlyphID, size Length, color, text string) *box {
	key := boundsKey{face, id}
	r, ok := l.bounds[key]
	if !ok {
		r, _, _ = face.GlyphBounds(id)
		l.bounds[key] = r
	}
	upem := int64(max(16, face.UnitsPerEm()))
	at := func(v int64) Length { return Length(mulDiv(v, int64(size), upem)) }
	b := &box{w: at(int64(face.Advance(id))), id: id}
	if !r.Empty() {
		b.asc, b.desc = at(units(r.MaxY)), -at(units(r.MinY))
	}
	if face == l.face && l.table != nil {
		b.ic = at(int64(l.table.ItalicsCorrection(id)))
	}
	b.glyphs = []Glyph{{Face: face, Family: family, ID: id, Size: size, Advance: b.w, Color: color, Text: text}}
	return b
}

// char is the box of a character in the face asked for, or in one that has it.
func (l *layouter) char(r rune, size Length, color string) *box {
	face, family := l.face, l.family
	id := face.GlyphIndex(r)
	if id == 0 {
		if f, name := l.o.Fonts.Covering(r, false, false); f != nil && f.GlyphIndex(r) != 0 {
			face, family, id = f, name, f.GlyphIndex(r)
		} else {
			l.note("math.glyph-missing")
		}
	}
	b := l.glyph(face, family, id, size, color, string(r))
	b.single = true
	return b
}

// stretch grows the glyph of r in height (or width) to at least target. Under
// is for accents, which take the widest form that does not pass the target.
func (l *layouter) stretch(r rune, target, size Length, color string, vertical, under bool) *box {
	base := l.char(r, size, color)
	base.single = false
	height := func(b *box) Length {
		if vertical {
			return b.asc + b.desc
		}
		return b.w
	}
	if base.glyphs[0].Face != l.face || !under && height(base) >= target {
		return base
	}
	if l.table == nil {
		// Without ready made forms the glyph is drawn larger.
		if h := height(base); vertical && h > 0 && target > h {
			bigger := Length(mulDiv(int64(size), int64(min(target, 8*h)), int64(h)))
			b := l.char(r, min(bigger, maxSize), color)
			b.single = false
			return b
		}
		return base
	}
	s := l.table.Vertical(base.id)
	if !vertical {
		s = l.table.Horizontal(base.id)
	}
	form := func(v mathtable.Variant) *box {
		if v.Glyph == base.id {
			return base
		}
		return l.glyph(l.face, l.family, v.Glyph, size, color, string(r))
	}
	if under {
		best := base
		for _, v := range s.Variants {
			if l.scaled(int64(v.Advance), size) <= target {
				best = form(v)
			}
		}
		return best
	}
	for _, v := range s.Variants {
		if l.scaled(int64(v.Advance), size) >= target {
			return form(v)
		}
	}
	if len(s.Parts) > 0 {
		if b := l.assemble(s.Parts, target, size, color, vertical); b != nil {
			return b
		}
	}
	if n := len(s.Variants); n > 0 {
		return form(s.Variants[n-1])
	}
	return base
}

// maxParts bounds the pieces of one assembled glyph.
const maxParts = 512

// assemble builds a glyph of at least target from its parts, repeating the
// extenders and overlapping all joints alike (OpenType specification, MATH
// table, "Glyph assembly"). A vertical one stands on the baseline.
func (l *layouter) assemble(parts []mathtable.Part, target, size Length, color string, vertical bool) *box {
	want := (int64(target)*l.upem + int64(size) - 1) / int64(size)
	overlap := int64(l.table.MinConnectorOverlap)
	var list []mathtable.Part
	var total int64
	for repeat := 0; ; repeat++ {
		list, total = list[:0], 0
		extenders := false
		for _, p := range parts {
			n := 1
			if p.Extender {
				n, extenders = repeat, true
			}
			for i := 0; i < n && len(list) < maxParts; i++ {
				list = append(list, p)
				total += int64(p.Advance)
			}
		}
		if total-int64(max(0, len(list)-1))*overlap >= want || !extenders || len(list) >= maxParts || repeat >= maxParts {
			break
		}
	}
	if len(list) == 0 {
		return nil
	}
	if joints := int64(len(list) - 1); joints > 0 {
		most := int64(1 << 30)
		for i := 1; i < len(list); i++ {
			most = min(most, int64(list[i-1].End), int64(list[i].Start))
		}
		overlap = max(overlap, min(most, (total-want)/joints))
	}
	out := &box{}
	var offset, end int64
	for _, p := range list {
		g := l.glyph(l.face, l.family, p.Glyph, size, color, "")
		if vertical {
			g.glyphs[0].Y = -l.scaled(offset, size)
			out.w = max(out.w, g.w)
		} else {
			g.glyphs[0].X = l.scaled(offset, size)
			out.asc, out.desc = max(out.asc, g.asc), max(out.desc, g.desc)
		}
		if len(out.glyphs) < maxGlyphs {
			out.glyphs = append(out.glyphs, g.glyphs[0])
		}
		end = offset + int64(p.Advance)
		offset = end - overlap
	}
	if vertical {
		out.asc = l.scaled(end, size)
	} else {
		out.w = l.scaled(end, size)
	}
	return out
}
