package paint

import (
	"fmt"
	"strconv"
	"strings"

	"recursiveai.org/go/onerender"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/equation"
	"recursiveai.org/go/onedocument/internal/dmlmath"
	"recursiveai.org/go/onedocument/internal/textset"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/markup"
)

// Figure runs paint as a figure with the alternative text alt; without a text
// what is painted is decoration.
func (p *Painter) Figure(alt string, paint func()) {
	if alt == "" {
		paint()
		return
	}
	p.Tag(onerender.TagData{Role: onerender.TagFigure, Alt: alt}, nil, paint)
}

// Clip runs paint with what lies outside r left out.
func (p *Painter) Clip(r layout.Rect, paint func()) {
	if p.list == nil {
		return
	}
	q := pxRect(r)
	p.clipped(rectPath(q.X, q.Y, q.W, q.H), onerender.FillNonZero, paint)
}

// SheetObject paints the object of an anchor of a worksheet drawing (xdr:sp,
// xdr:pic, xdr:cxnSp, xdr:grpSp or xdr:graphicFrame) in its box, with the
// text of its shapes.
func (p *Painter) SheetObject(o *Objects, object markup.Node, box layout.Rect) {
	if p.list != nil && !object.IsZero() {
		p.object(o, object, box, placement{}, 0)
	}
}

// AlternativeText is the alternative text of a drawing object: the
// description, else the title, of its non-visual properties.
func AlternativeText(object markup.Node) string { return alternative(object) }

// alternative is the alternative text of the object n: the description, else
// the title, of its non-visual properties (ECMA-376 Part 1, 20.1.2.2.8).
func alternative(n markup.Node) string {
	for c := range n.Elements() {
		switch name := c.LocalName(); {
		case name == "cNvPr" || name == "docPr":
			if v, _ := c.Attr("", "descr"); v != "" {
				return v
			}
			v, _ := c.Attr("", "title")
			return v
		case len(name) > 2 && name[:2] == "nv":
			return alternative(c)
		}
	}
	return ""
}

// textBody paints the text of an a:txBody or xdr:txBody in a box with the
// insets, anchor and alignment it states (ECMA-376 Part 1, 21.1.2). List
// styles and autofit are not applied.
func (p *Painter) textBody(o *Objects, body markup.Node, box layout.Rect) {
	attr := func(n markup.Node, name string) string {
		v, _ := n.Attr("", name)
		return v
	}
	properties := child(body, "bodyPr")
	inset := func(name string, def layout.Length) layout.Length {
		if v, err := strconv.ParseInt(attr(properties, name), 10, 32); err == nil {
			return layout.Length(v) * 10
		}
		return def
	}
	left, top := inset("lIns", 914400), inset("tIns", 457200)
	right, bottom := inset("rIns", 914400), inset("bIns", 457200)
	width := max(layout.Point, box.Width-left-right)
	if attr(properties, "wrap") == "none" {
		width = layout.Pt(1e6)
	}

	var lines []*layout.Line
	var height layout.Length
	runs := 0
	var setMath int
	for para := range body.Elements() {
		if para.LocalName() != "p" || runs > maxTextRuns {
			continue
		}
		var in layout.Paragraph
		switch attr(child(para, "pPr"), "algn") {
		case "ctr":
			in.Align = layout.AlignCenter
		case "r":
			in.Align = layout.AlignEnd
		case "just":
			in.Align = layout.AlignJustify
		}
		style := func(rPr markup.Node) *layout.Style {
			s := &layout.Style{Font: "Calibri", Size: layout.Pt(11), Color: "000000"}
			if v, err := strconv.Atoi(attr(rPr, "sz")); err == nil && v > 0 {
				s.Size = layout.Pt(float64(min(v, 400000)) / 100)
			}
			if v := attr(child(rPr, "latin"), "typeface"); v != "" && v[0] != '+' {
				s.Font = v
			}
			s.Bold = attr(rPr, "b") == "1" || attr(rPr, "b") == "true"
			s.Italic = attr(rPr, "i") == "1" || attr(rPr, "i") == "true"
			if fill := child(rPr, "solidFill"); !fill.IsZero() && o.Drawing != nil {
				if c, ok := drawingColor(o, fill); ok {
					s.Color = c
				}
			}
			return s
		}
		math := dmlmath.Read(para)
		equations := func(found []equation.Found, base *layout.Style) {
			if len(found) == 0 || setMath > maxEquations {
				return
			}
			setMath += len(found)
			s := dmlmath.Setter{Fonts: p.cfg.Fonts, Base: base, Owner: para, Note: func(string) {},
				Color: func(c drawing.Color) string {
					if o.Drawing == nil {
						return ""
					}
					return hexOf(c, o.Drawing.Colors(drawing.Color{}))
				}}
			in.Spans = s.Append(in.Spans, found)
		}
		run := func(r markup.Node) {
			switch r.LocalName() {
			case "r", "fld", "br":
			default:
				return
			}
			if math.Skip[r] {
				return
			}
			st := style(child(r, "rPr"))
			equations(math.Before[r], st)
			if r.LocalName() == "br" {
				in.Spans = append(in.Spans, layout.Span{Kind: layout.LineBreakSpan, Style: st})
			} else {
				in.Spans = append(in.Spans, layout.Span{Text: child(r, "t").Text(), Style: st})
			}
			runs++
		}
		for r := range para.Elements() {
			if r.LocalName() == "AlternateContent" {
				for c := range office.Children(para) {
					if c.Parent().Parent() == r {
						run(c)
					}
				}
				continue
			}
			run(r)
		}
		equations(math.After, style(child(para, "endParaRPr")))
		in.Spans = textset.SplitDisplayMath(in.Spans)
		// a:endParaRPr says how text typed after the last run would look
		// (ECMA-376 Part 1, 21.1.2.2.3): beside text it takes no room.
		if n := len(in.Spans); n == 0 || in.Spans[n-1].Kind != layout.TextSpan || in.Spans[n-1].Text == "" {
			in.Mark = style(child(para, "endParaRPr"))
		}
		shaped, err := p.setter.Shape(in)
		if err != nil {
			// Without a font there is no text to draw: that is an error
			// only when there is text.
			if len(in.Spans) > 0 && p.err == nil {
				p.err = err
			}
			continue
		}
		p.substituted(shaped.Substitutions())
		for at, n := 0, 0; n < maxTextRuns; n++ {
			line := shaped.Line(at, width)
			line.Shift(0, height)
			height += line.Height
			lines = append(lines, &line)
			if line.Next <= at || line.Last {
				break
			}
			at = line.Next
		}
	}
	y := box.Y + top
	switch attr(properties, "anchor") {
	case "ctr":
		y += (box.Height - top - bottom - height) / 2
	case "b":
		y += box.Height - top - bottom - height
	}
	if len(lines) == 0 {
		return
	}
	p.Tag(onerender.TagData{Role: onerender.TagP}, nil, func() {
		for _, line := range lines {
			line.Shift(box.X+left, y)
			fills := line.Decorate()
			p.Fills(fills, false)
			p.Line(line)
			p.Fills(fills, true)
		}
	})
}

// drawingColor is the colour of a solid fill, written RRGGBB.
func drawingColor(o *Objects, fill markup.Node) (string, bool) {
	c, ok := drawing.ParseFill(fill).Color.Resolve(o.Drawing.Colors(drawing.Color{}))
	return fmt.Sprintf("%02X%02X%02X", c.R, c.G, c.B), ok
}

// office reads the branch of an mc:AlternateContent that Office's own
// extensions make.
var office = markup.Consumer{Understands: func(ns string) bool {
	return strings.HasPrefix(ns, "http://schemas.openxmlformats.org/") || strings.HasPrefix(ns, "http://schemas.microsoft.com/office/")
}}

func hexOf(c drawing.Color, ctx drawing.ColorContext) string {
	v, ok := c.Resolve(ctx)
	if !ok {
		return ""
	}
	return drawing.RGB{R: v.R, G: v.G, B: v.B}.Hex()
}

// maxEquations bounds the equations of one text body.
const maxEquations = 1000

// maxTextRuns bounds the runs and the lines of one text body.
const maxTextRuns = 10_000
