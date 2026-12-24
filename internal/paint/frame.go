package paint

import (
	"strings"

	"recursiveai.org/go/onerender"

	"recursiveai.org/go/onedocument/drawing"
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
