package smartart

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/markup"
)

// Text in a shape is one size: the largest at which it fits, between the
// primFontSz rule and the primFontSz constraint (21.4.2.24, 21.4.2.8).

const (
	defaultFontSize = 18
	defaultFontMin  = 5
	// Office writes diagram paragraphs with these, as parts of the size.
	lineSpacing  = 0.9
	spaceBetween = 0.35
	childSize    = 0.8
)

func formatInt(v float64) string { return strconv.FormatInt(int64(max(-1e12, min(v, 1e12))), 10) }

func fieldsOf(s string) []string { return strings.Fields(s) }

func readParagraph(n markup.Node) Paragraph {
	p := Paragraph{Text: paragraphText(n)}
	for c := range n.Elements() {
		switch c.LocalName() {
		case "pPr":
			p.Align = attr(c, "algn")
		case "r", "fld":
			for r := range c.Elements() {
				if r.LocalName() == "rPr" {
					p.Properties = drawing.ParseRunProperties(r)
					return p
				}
			}
		}
	}
	return p
}

type setting struct {
	c      *config
	setter *layout.Setter
	// budget bounds the characters shaped in one layout.
	budget int
}

// textArea is the room a geometry leaves to text, before its margins.
type textArea struct {
	it    *item
	outer rect
}

func (a textArea) inner(size float64) rect {
	margin := func(name string, or, most float64) float64 {
		if f, ok := a.it.shares[name]; ok {
			return max(0, float64(f*size))
		}
		if v, ok := a.it.prop(name); ok {
			return max(0, v)
		}
		return min(or, most)
	}
	// The DrawingML insets, less in a shape too small for them.
	l := margin("lMarg", 7.2, float64(a.outer.w/10))
	r := margin("rMarg", 7.2, float64(a.outer.w/10))
	t := margin("tMarg", 3.6, float64(a.outer.h/10))
	b := margin("bMarg", 3.6, float64(a.outer.h/10))
	return rect{a.outer.x + l, a.outer.y + t, max(0, a.outer.w-l-r), max(0, a.outer.h-t-b)}
}

// textRect is the part of a shape's box that its geometry leaves to text.
func textRect(s *Shape, box rect) rect {
	g, ok := drawing.LookupPreset(s.Geometry)
	if !ok || box.w <= 0 || box.h <= 0 {
		return box
	}
	r := g.Evaluate(drawing.EMU(float64(box.w*12700)), drawing.EMU(float64(box.h*12700)), s.Adjust).TextRect
	l, t, rr, b := r.Left/12700, r.Top/12700, r.Right/12700, r.Bottom/12700
	if !(rr > l && b > t && l > -box.w && t > -box.h && rr < 2*box.w && b < 2*box.h) {
		return box
	}
	return rect{box.x + l, box.y + t, rr - l, b - t}
}

func (s *setting) style(p *Paragraph, size float64, color string) *layout.Style {
	pr := p.Properties
	family := pr.Latin.Value.Typeface
	if family == "" {
		family = "+mn-lt"
	}
	if strings.HasPrefix(family, "+") {
		family = s.c.scheme.Typeface(family, "")
	}
	if family == "" {
		family = "Calibri"
	}
	l := emu(size)
	return &layout.Style{Font: family, EastAsiaFont: pr.EastAsian.Value.Typeface,
		ComplexFont: pr.ComplexScript.Value.Typeface, Size: l, SizeComplex: l, Color: color,
		Bold: pr.Bold.Value, Italic: pr.Italic.Value, BoldComplex: pr.Bold.Value, ItalicComplex: pr.Italic.Value,
		Language: pr.Language.Value}
}

// sizeAt is the size of a paragraph when the shape's text is size points.
func sizeAt(p *Paragraph, size float64, levels bool) float64 {
	if p.Properties.Size.Set {
		return max(1, min(float64(p.Properties.Size.Value)/100, 4000))
	}
	if levels && p.Level > 0 {
		return max(1, math.Round(float64(size*childSize)))
	}
	return size
}

func indentOf(p *Paragraph, size float64) float64 {
	return float64(float64(p.Level) * size * 0.9)
}

// set breaks the paragraphs into lines in a width and returns their height and
// whether every word fits. Lines are placed from the origin.
func (s *setting) set(sh *Shape, size, width float64, centred, keep bool) (lines []*layout.Line, height float64, fits bool) {
	fits = true
	levels := false
	for i := range sh.Paragraphs {
		levels = levels || sh.Paragraphs[i].Level > 0
	}
	for i := range sh.Paragraphs {
		p := &sh.Paragraphs[i]
		sz := sizeAt(p, size, levels)
		if i > 0 {
			height += float64(sz * spaceBetween)
		}
		room := max(0, width-indentOf(p, sz))
		n := utf8.RuneCountInString(p.Text)
		if s.budget -= n + 1; s.budget < 0 {
			// Too much to shape: the rest is taken not to fit.
			return lines, height, false
		}
		var shaped *layout.Shaped
		if s.setter != nil {
			in := layout.Paragraph{Mark: s.style(p, sz, s.c.colors(sh.TextColor.Color)),
				Spacing: layout.LineSpacing{Multiple: int(lineSpacing * 240)}, IndentStart: emu(indentOf(p, sz))}
			switch {
			case p.Align == "ctr" || p.Align == "" && centred && !levels:
				in.Align = layout.AlignCenter
			case p.Align == "r":
				in.Align = layout.AlignEnd
			case p.Align == "just":
				in.Align = layout.AlignJustify
			}
			for j, part := range strings.Split(p.Text, "\n") {
				if j > 0 {
					in.Spans = append(in.Spans, layout.Span{Kind: layout.LineBreakSpan, Style: in.Mark})
				}
				if part != "" {
					in.Spans = append(in.Spans, layout.Span{Text: part, Style: in.Mark})
				}
			}
			if levels && p.Level > 0 {
				in.Label = &layout.Label{Text: "•", Style: in.Mark, Suffix: layout.SuffixSpace}
			}
			shaped, _ = s.setter.Shape(in)
		}
		if shaped == nil {
			count, ok := estimate(p.Text, sz, room)
			fits = fits && ok
			height += float64(float64(count) * sz * 1.2 * lineSpacing)
			continue
		}
		if narrowest, _ := shaped.Widths(); toPoints(narrowest) > width+0.01 {
			fits = false
		}
		for at := 0; ; {
			l := shaped.Line(at, emu(width))
			if keep {
				l.Shift(0, emu(height))
				lines = append(lines, &l)
			}
			height += toPoints(l.Height)
			if l.Last || l.Next <= at {
				break
			}
			at = l.Next
		}
	}
	return lines, height, fits
}

// estimate counts the lines of a text in a face of typical proportions.
func estimate(text string, size, width float64) (lines int, fits bool) {
	fits = true
	advance := float64(size * 0.5)
	for part := range strings.SplitSeq(text, "\n") {
		lines++
		x := 0.0
		for i, word := range strings.Split(part, " ") {
			w := float64(float64(utf8.RuneCountInString(word)) * advance)
			if w > width {
				fits = false
			}
			switch {
			case i == 0:
				x = w
			case x+advance/2+w <= width:
				x += float64(advance/2) + w
			default:
				lines++
				x = w
			}
		}
	}
	return lines, fits
}

// typeset chooses the font size of every shape with text, makes the shapes
// that a constraint binds share one, and sets the lines.
func (x *expander) typeset(all []drawn, c *config) error {
	s := &setting{c: c, budget: maxText}
	if c.fonts != nil {
		s.setter = c.fonts.Setter()
	}
	areas := make([]textArea, len(all))
	sizes := map[*item]float64{}
	shared := map[*constraint]float64{}
	for i, d := range all {
		sh := d.shape
		if len(sh.Paragraphs) == 0 {
			continue
		}
		if err := x.spend(1); err != nil {
			return err
		}
		it := d.text
		if it == d.it {
			areas[i] = textArea{it, textRect(sh, it.box)}
		} else {
			areas[i] = textArea{it, it.box}
		}
		// A size written on the text is the user's own and stays.
		own := 0.0
		for j := range sh.Paragraphs {
			if p := &sh.Paragraphs[j]; p.Properties.Size.Set && strings.TrimSpace(p.Text) != "" {
				own = sizeAt(p, 0, false)
				break
			}
		}
		if own > 0 {
			sh.FontSize = own
			continue
		}
		largest, ok := it.inherited("primFontSz")
		if !ok {
			largest = defaultFontSize
		}
		smallest := it.fontMin
		if smallest <= 0 {
			smallest = defaultFontMin
		}
		hi := int(max(1, min(math.Floor(largest), 400)))
		lo := int(max(1, min(math.Ceil(smallest), float64(hi))))
		for lo < hi {
			mid := (lo + hi + 1) / 2
			in := areas[i].inner(float64(mid))
			_, height, fits := s.set(sh, float64(mid), in.w, true, false)
			if fits && height <= in.h+0.01 {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		sizes[it] = float64(lo)
		if g := it.fontGroup; g != nil {
			if v, ok := shared[g]; !ok || float64(lo) < v {
				shared[g] = float64(lo)
			}
		}
	}
	for it := range sizes {
		if g := it.fontGroup; g != nil {
			sizes[it] = shared[g]
		}
	}
	// Bounds against other nodes, in shape order so that chains settle alike.
	for _, d := range all {
		for _, b := range d.text.fontBounds {
			if v, ok := sizes[d.text]; ok {
				if other, ok := sizes[b.of]; ok {
					sizes[d.text] = max(1, min(v, math.Floor(float64(other*b.fact))))
				}
			}
		}
	}
	for i, d := range all {
		sh := d.shape
		if len(sh.Paragraphs) == 0 {
			continue
		}
		if v, ok := sizes[d.text]; ok {
			sh.FontSize = v
		}
		in := areas[i].inner(sh.FontSize)
		sh.TextBox = layout.Rect{X: emu(in.x) + c.x, Y: emu(in.y) + c.y, Width: emu(in.w), Height: emu(in.h)}
		s.budget = max(s.budget, 0) + utf8.RuneCountInString(sh.Text()) + len(sh.Paragraphs)
		lines, height, _ := s.set(sh, sh.FontSize, in.w, true, true)
		dy := float64((in.h - height) / 2)
		switch d.text.param("txAnchorVert", "mid") {
		case "t":
			dy = 0
		case "b":
			dy = in.h - height
		}
		for _, l := range lines {
			l.Shift(sh.TextBox.X, sh.TextBox.Y+emu(dy))
		}
		sh.Lines = lines
	}
	if c.x != 0 || c.y != 0 {
		for _, d := range all {
			d.shape.move(c.x, c.y)
		}
	}
	return nil
}

func (s *Shape) move(dx, dy layout.Length) {
	s.Box.X += dx
	s.Box.Y += dy
	for i := range s.Path {
		s.Path[i].X += dx
		s.Path[i].Y += dy
	}
}
