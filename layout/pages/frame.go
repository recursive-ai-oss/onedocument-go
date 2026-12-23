package pages

import (
	"recursiveai.org/go/onedocument/layout"
	"strconv"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/markup"
)

// Text frames and drop caps (ECMA-376 Part 1, 17.3.1.11) and floating tables
// (17.4.57): content set beside the flow of text.

// frameProps are the attributes of a w:framePr.
type frameProps struct {
	dropCap, wrap, hAnchor, vAnchor, xAlign, yAlign, hRule string
	w, h, x, y, hSpace, vSpace                             layout.Length
	hasY                                                   bool
}

// attributes reads the attributes of an element by their local names.
func attributes(n markup.Node) func(string) (string, bool) {
	space := n.NamespaceURI()
	return func(local string) (string, bool) { return n.Attr(space, local) }
}

func twipsAttr(get func(string) (string, bool), name string) layout.Length {
	s, _ := get(name)
	v, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return clampTwips(document.Twips(v), -maxPage, maxPage)
}

// frameOf returns the frame a paragraph states itself or takes from its style,
// or nil.
func (b *builder) frameOf(p document.Paragraph, styleID string) *frameProps {
	n := p.Node()
	space := n.NamespaceURI()
	pr := n.Child(space, "pPr").Child(space, "framePr")
	if pr.IsZero() && styleID != "" {
		if s, ok := b.doc.Styles().ByID(styleID); ok {
			style := s.Node()
			pr = style.Child(style.NamespaceURI(), "pPr").Child(style.NamespaceURI(), "framePr")
		}
	}
	if pr.IsZero() {
		return nil
	}
	get := attributes(pr)
	str := func(name string) string { v, _ := get(name); return v }
	_, hasY := get("y")
	return &frameProps{
		dropCap: str("dropCap"), wrap: str("wrap"), hAnchor: str("hAnchor"), vAnchor: str("vAnchor"),
		xAlign: str("xAlign"), yAlign: str("yAlign"), hRule: str("hRule"), hasY: hasY,
		w: max(0, twipsAttr(get, "w")), h: max(0, twipsAttr(get, "h")), x: twipsAttr(get, "x"), y: twipsAttr(get, "y"),
		hSpace: max(0, twipsAttr(get, "hSpace")), vSpace: max(0, twipsAttr(get, "vSpace")),
	}
}

// frame sets the paragraphs of one frame. The frame takes no room in the flow.
func (f *flow) frame(paras []*paraBlock) {
	if f.stopped() {
		return
	}
	p := paras[0].frame
	drop := p.dropCap == "drop" || p.dropCap == "margin"
	width := p.w
	if width == 0 {
		for _, pb := range paras {
			_, widest := pb.text().Widths()
			width = max(width, widest)
		}
		width = min(width, f.width())
	}
	width = max(width, layout.Point)
	var y layout.Length
	var prev spacing
	var frags []frag
	for _, pb := range paras {
		y += prev.gap(pb)
		lines, _ := paraLines(pb, 0, width, everything)
		for _, l := range lines {
			l.y = y
			y += l.h
			frags = append(frags, l)
		}
		prev = spacingOf(pb)
		pb.cached = nil
	}
	height := y
	switch {
	case p.hRule == "exact" && p.h > 0:
		height = p.h
	case p.h > 0:
		height = max(height, p.h)
	}

	at := f.y
	if !f.atTop {
		at += f.prev.after
	}
	textAnchored := drop || p.vAnchor == "text" || p.vAnchor == "" && !p.hasY && p.yAlign == ""
	if textAnchored && at+height > f.bottom && f.canMove() {
		f.newColumn(false)
		if f.stopped() {
			return
		}
		at = f.y
	}
	page := f.page
	colX := f.left + f.sec.cols[f.col].X
	var x layout.Length
	from, size := colX, f.width()
	switch p.hAnchor {
	case "page":
		from, size = 0, page.Width
	case "margin":
		from, size = f.left, f.sec.textW
	}
	switch p.xAlign {
	case "center":
		x = from + (size-width)/2
	case "right", "outside":
		x = from + size - width
	case "left", "inside":
		x = from
	default:
		x = from + p.x
	}
	top := at + p.y
	if !textAnchored {
		from, size = f.marginTop, f.marginBottom-f.marginTop
		if p.vAnchor == "page" {
			from, size = 0, page.Height
		}
		switch p.yAlign {
		case "center":
			top = from + (size-height)/2
		case "bottom", "outside":
			top = from + size - height
		case "top", "inside":
			top = from
		default:
			top = from + p.y
		}
	}
	if drop {
		x, top = colX, at
		if p.dropCap == "margin" {
			x = colX - width - p.hSpace
		}
	}
	lines := len(page.Body)
	emit(frags, x, top, sink{lines: &page.Body, tables: &page.Tables, fills: &f.fills})
	for _, l := range page.Body[lines:] {
		l.Column = f.col
	}
	if p.dropCap == "margin" || p.wrap == "none" || len(f.excl) >= maxExclusions {
		return
	}
	f.excl = append(f.excl, exclusion{top: top - p.vSpace, bottom: top + height + p.vSpace,
		left: x - p.hSpace, right: x + width + p.hSpace, side: "bothSides", topAndBottom: p.wrap == "notBeside"})
}

// tableFloat places a floating table.
type tableFloat struct {
	horz, vert, xSpec, ySpec string
	x, y                     layout.Length
	left, right, top, bottom layout.Length
}

// floatingTable reads w:tblpPr, nil where the table is in the flow. Word
// ignores one with no attribute ([MS-OI29500] 2.1.162).
func floatingTable(t document.Table) *tableFloat {
	n := t.Node()
	space := n.NamespaceURI()
	pr := n.Child(space, "tblPr").Child(space, "tblpPr")
	if pr.IsZero() {
		return nil
	}
	get := attributes(pr)
	str := func(name string) string { v, _ := get(name); return v }
	stated := false
	for _, name := range []string{"horzAnchor", "vertAnchor", "tblpX", "tblpY", "tblpXSpec", "tblpYSpec",
		"leftFromText", "rightFromText", "topFromText", "bottomFromText"} {
		_, ok := get(name)
		stated = stated || ok
	}
	if !stated {
		return nil
	}
	return &tableFloat{
		horz: str("horzAnchor"), vert: str("vertAnchor"), xSpec: str("tblpXSpec"), ySpec: str("tblpYSpec"),
		x: twipsAttr(get, "tblpX"), y: twipsAttr(get, "tblpY"),
		left: max(0, twipsAttr(get, "leftFromText")), right: max(0, twipsAttr(get, "rightFromText")),
		top: max(0, twipsAttr(get, "topFromText")), bottom: max(0, twipsAttr(get, "bottomFromText")),
	}
}

// floatTable sets a floating table, which text goes around. It is not split
// over pages.
func (f *flow) floatTable(tb *tableBlock) {
	if f.stopped() {
		return
	}
	p := tb.float
	t := tb.layout(f.width())
	var height layout.Length
	for _, r := range t.all() {
		height += r.height
	}
	at := f.y
	if !f.atTop {
		at += f.prev.after
	}
	if p.vert == "text" && at+p.y+height > f.bottom && f.canMove() {
		f.newColumn(false)
		if f.stopped() {
			return
		}
		at = f.y
		t = tb.layout(f.width())
		t.all()
	}
	page := f.page
	from, size := f.left+f.sec.cols[f.col].X, f.width()
	switch p.horz {
	case "page":
		from, size = 0, page.Width
	case "margin":
		from, size = f.left, f.sec.textW
	}
	var x layout.Length
	switch p.xSpec {
	case "center":
		x = from + (size-t.width)/2
	case "right", "outside":
		x = from + size - t.width
	case "left", "inside":
		x = from
	default:
		x = from + p.x
	}
	from, size = f.marginTop, f.marginBottom-f.marginTop
	switch p.vert {
	case "page":
		from, size = 0, page.Height
	case "text":
		from, size = at, 0
	}
	var top layout.Length
	switch p.ySpec {
	case "center":
		top = from + (size-height)/2
	case "bottom", "outside":
		top = from + size - height
	case "top", "inside":
		top = from
	default:
		top = from + p.y
	}
	// newTable and emitRow add the table's own offset from the column.
	x -= t.x
	out := t.newTable(x, top)
	page.Tables = append(page.Tables, out)
	y := top
	for _, r := range t.rows {
		t.emitRow(out, r, x, y, r.height, false, sink{fills: &f.fills, place: f.placeInCell})
		y += r.height
	}
	if len(f.excl) >= maxExclusions {
		f.b.note("layout.float-wrap-skipped")
		return
	}
	f.excl = append(f.excl, exclusion{top: top - p.top, bottom: y + p.bottom,
		left: out.X - p.left, right: out.X + out.Width + p.right, side: "bothSides"})
}

// placeInCell places the objects of a paragraph in a table cell, which the
// text of the cell does not go around.
func (f *flow) placeInCell(a *anchor, x, top, width layout.Length) {
	r := f.region()
	r.paraTop, r.lineTop, r.charX = top, top, x
	if a.inCell {
		r.colX, r.colW = x, width
	}
	f.float(a, r, false)
}

// under returns the lowest bottom of the exclusions that meet the rectangle.
func under(list []exclusion, left, right, top, bottom layout.Length) (edge layout.Length, ok bool) {
	for i := range list {
		if l, r, meets := list[i].extent(top, bottom); meets && r > left && l < right {
			edge, ok = max(edge, list[i].bottom), true
		}
	}
	return edge, ok
}
