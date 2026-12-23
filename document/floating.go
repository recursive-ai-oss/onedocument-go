package document

import "recursiveai.org/go/onedocument/markup"

// TablePosition places a floating table (w:tblpPr, ECMA-376 Part 1, 17.4.57).
type TablePosition struct {
	// HorizontalAnchor and VerticalAnchor say what the position is relative
	// to: "text", "margin" or "page". Word takes "text" across and "margin"
	// down where nothing is said ([MS-OI29500]).
	HorizontalAnchor, VerticalAnchor string
	// X and Y are the offsets from the anchors, not used along an axis that
	// has an alignment.
	X, Y Twips
	// XAlign is "left", "center", "right", "inside" or "outside", and YAlign
	// "inline", "top", "center", "bottom", "inside" or "outside"; "" for none.
	XAlign, YAlign string
	// The distances kept from the text that flows around the table.
	LeftFromText, RightFromText, TopFromText, BottomFromText Twips
}

// parsePosition reads w:tblpPr. Word ignores one without attributes, and one
// that puts the table where it would be anyway ([MS-OI29500], 17.4.57).
func parsePosition(n markup.Node) (TablePosition, bool) {
	p := TablePosition{HorizontalAnchor: "text", VerticalAnchor: "margin", XAlign: attrS(n, "tblpXSpec"), YAlign: attrS(n, "tblpYSpec")}
	stated := false
	for range n.Attrs() {
		stated = true
		break
	}
	if v, ok := attr(n, "horzAnchor"); ok {
		p.HorizontalAnchor = v
	}
	if v, ok := attr(n, "vertAnchor"); ok {
		p.VerticalAnchor = v
	}
	// Word stores offsets one twip larger than they are.
	offset := func(name string) (Twips, bool) {
		v := twipsAttr(n, name).Value
		if v > 0 {
			v--
		}
		return v, v == 0
	}
	var xZero, yZero bool
	p.X, xZero = offset("tblpX")
	p.Y, yZero = offset("tblpY")
	p.LeftFromText, p.RightFromText = twipsAttr(n, "leftFromText").Value, twipsAttr(n, "rightFromText").Value
	p.TopFromText, p.BottomFromText = twipsAttr(n, "topFromText").Value, twipsAttr(n, "bottomFromText").Value
	ignored := xZero && yZero && p.XAlign == "" && p.YAlign == "" && p.HorizontalAnchor == "text" && p.VerticalAnchor != "text"
	return p, stated && !ignored
}

func (t tag) position(p TablePosition) string {
	var a []string
	add := func(name string, v Twips) {
		if v != 0 {
			a = append(a, name, itoa(int(v)))
		}
	}
	add("leftFromText", p.LeftFromText)
	add("rightFromText", p.RightFromText)
	add("topFromText", p.TopFromText)
	add("bottomFromText", p.BottomFromText)
	for _, x := range [][2]string{{"vertAnchor", p.VerticalAnchor}, {"horzAnchor", p.HorizontalAnchor}, {"tblpXSpec", p.XAlign}, {"tblpYSpec", p.YAlign}} {
		if x[1] != "" {
			a = append(a, x[0], x[1])
		}
	}
	offset := func(name string, v Twips, align string) {
		if align != "" {
			return
		}
		if v >= 0 {
			v++
		}
		a = append(a, name, itoa(int(v)))
	}
	offset("tblpX", p.X, p.XAlign)
	offset("tblpY", p.Y, p.YAlign)
	return t.el("tblpPr", "", a...)
}

// floats reports whether the table stands where Word honours a position: not in
// a text box, note or comment.
func (t Table) floats() bool {
	for n := t.node.Parent(); n.Kind() == markup.ElementNode; n = n.Parent() {
		switch wName(n) {
		case "txbxContent", "footnote", "endnote", "comment":
			return false
		}
	}
	return true
}

// Inserted reports whether the row is a tracked insertion.
func (r Row) Inserted() bool { return !r.node.Child(nsW, "trPr").Child(nsW, "ins").IsZero() }

// Deleted reports whether the row is a tracked deletion: it is not part of the
// document as it reads with every change accepted.
func (r Row) Deleted() bool { return !r.node.Child(nsW, "trPr").Child(nsW, "del").IsZero() }
