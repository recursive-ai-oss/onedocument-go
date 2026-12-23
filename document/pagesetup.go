package document

import "recursiveai.org/go/onedocument/markup"

// LineNumbering is how a section numbers its lines (ECMA-376 Part 1, 17.6.8).
type LineNumbering struct {
	// CountBy shows the number of every n-th line; 0 shows none.
	CountBy int
	// Start is the number of the first line, 1 where the section says nothing.
	Start int
	// Distance is that between the numbers and the text; 0 leaves it to the
	// application.
	Distance Twips
	// Restart says where counting starts again: "newPage" (also ""),
	// "newSection" or "continuous".
	Restart string
}

// PageBorders are the borders around the pages of a section (ECMA-376 Part 1,
// 17.6.10). Sides that are not [Border.Visible] are not drawn.
type PageBorders struct {
	Top, Left, Bottom, Right Border
	// OffsetFrom says what the space of each border is measured from: "text"
	// (also "") or "page", the edge of the page.
	OffsetFrom string
	// Display says which pages have them: "allPages" (also ""), "firstPage"
	// or "notFirstPage", which Word reads as every page but the first
	// ([MS-OI29500]).
	Display string
	// ZOrder is "front" (also "") or "back": whether the borders are drawn
	// over or under the text.
	ZOrder string
}

func parseLineNumbering(n markup.Node) LineNumbering {
	l := LineNumbering{Start: 1, Restart: "newPage", Distance: twipsAttr(n, "distance").Value}
	l.CountBy, _ = intAttr(n, "countBy")
	if v, ok := intAttr(n, "start"); ok {
		l.Start = v
	}
	if v, ok := attr(n, "restart"); ok {
		l.Restart = v
	}
	return l
}

func (d *Document) pageBorders(n markup.Node) PageBorders {
	b := PageBorders{OffsetFrom: "text", Display: "allPages", ZOrder: "front"}
	for _, x := range []struct {
		name string
		dst  *string
	}{{"offsetFrom", &b.OffsetFrom}, {"display", &b.Display}, {"zOrder", &b.ZOrder}} {
		if v, ok := attr(n, x.name); ok {
			*x.dst = v
		}
	}
	for c := range kids(n) {
		side := d.border(Set(parseBorder(c)))
		switch wName(c) {
		case "top":
			b.Top = side
		case "left", "start":
			b.Left = side
		case "bottom":
			b.Bottom = side
		case "right", "end":
			b.Right = side
		}
	}
	return b
}

// replace puts the element the writer returns in place of the section's one of
// that name; an empty string removes it.
func (s *Section) replace(local string, fragment func(t tag) string) error {
	sect, err := s.ensureSect()
	if err != nil {
		return err
	}
	return replaceChild(sect, sectPrOrder, local, fragment(writer(sect)))
}

// SetLineNumbering numbers the lines of the section. A CountBy of 0 removes
// line numbering.
func (s *Section) SetLineNumbering(l LineNumbering) error {
	if l.CountBy < 0 || l.Start < 0 || l.Distance < 0 {
		return invalid("docx.line-numbering", "line numbering has no negative values")
	}
	return s.replace("lnNumType", func(t tag) string {
		if l.CountBy == 0 {
			return ""
		}
		a := []string{"countBy", itoa(l.CountBy)}
		if l.Start != 0 {
			a = append(a, "start", itoa(l.Start))
		}
		if l.Distance != 0 {
			a = append(a, "distance", itoa(int(l.Distance)))
		}
		if l.Restart != "" {
			a = append(a, "restart", l.Restart)
		}
		return t.el("lnNumType", "", a...)
	})
}

// SetPageBorders draws borders around the pages of the section. With no side
// visible it removes them.
func (s *Section) SetPageBorders(b PageBorders) error {
	return s.replace("pgBorders", func(t tag) string {
		inner := ""
		for _, x := range []struct {
			name string
			side Border
		}{{"top", b.Top}, {"left", b.Left}, {"bottom", b.Bottom}, {"right", b.Right}} {
			if x.side.Visible() {
				inner += t.border(x.name, x.side)
			}
		}
		if inner == "" {
			return ""
		}
		var a []string
		for _, x := range [][2]string{{"zOrder", b.ZOrder}, {"display", b.Display}, {"offsetFrom", b.OffsetFrom}} {
			if x[1] != "" {
				a = append(a, x[0], x[1])
			}
		}
		return t.el("pgBorders", inner, a...)
	})
}

// SetDocumentGrid sets the grid that lines and East Asian characters are laid
// on (ECMA-376 Part 1, 17.6.5). kind is "default", "lines", "linesAndChars" or
// "snapToChars", linePitch the distance between lines, and charSpace the extra
// room of each character in 4096ths of a point. An empty kind removes the grid.
func (s *Section) SetDocumentGrid(kind string, linePitch Twips, charSpace int) error {
	if linePitch < 0 {
		return invalid("docx.document-grid", "a line pitch is not negative")
	}
	return s.replace("docGrid", func(t tag) string {
		if kind == "" {
			return ""
		}
		a := []string{"type", kind}
		if linePitch != 0 {
			a = append(a, "linePitch", itoa(int(linePitch)))
		}
		if charSpace != 0 {
			a = append(a, "charSpace", itoa(charSpace))
		}
		return t.el("docGrid", "", a...)
	})
}

// SetTextDirection sets the direction of text in the section, such as "lrTb"
// or "tbRl"; an empty string removes it.
func (s *Section) SetTextDirection(direction string) error {
	return s.replace("textDirection", func(t tag) string {
		if direction == "" {
			return ""
		}
		return t.el("textDirection", "", "val", direction)
	})
}

// SetRightToLeft lays out the columns of the section from right to left.
func (s *Section) SetRightToLeft(on bool) error {
	return s.replace("bidi", func(t tag) string {
		if !on {
			return ""
		}
		return t.el("bidi", "")
	})
}

// SetPageNumberFormat sets the number format of the page numbers, such as
// "lowerRoman"; an empty string leaves them decimal.
func (s *Section) SetPageNumberFormat(format string) error {
	if format != "" {
		return s.set("pgNumType", "fmt", format)
	}
	if n := s.sect.Child(nsW, "pgNumType"); !n.IsZero() {
		n.RemoveAttr(nsW, "fmt")
	}
	return nil
}
