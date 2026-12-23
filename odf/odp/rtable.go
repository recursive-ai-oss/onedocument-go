package odp

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/odf"
)

type column struct{ width int64 }

type cell struct {
	node       markup.Node // zero for a cell the file leaves out
	style      string
	span, rows int
	hMerge     bool
	vMerge     bool
}

// table converts a table of a frame (Part 3, 9).
func (t *tree) table(frame, table markup.Node) (box, bool, error) {
	r := t.r
	var widths []column
	var heights []int64
	var rows [][]cell
	exceeded := func() error {
		return limits.Exceeded("MaxCells", maxCells, diag.Location{Part: odf.ContentPart})
	}
	repeat := func(n markup.Node, local string) int {
		v, err := strconv.Atoi(attr(n, odf.NSTable, local))
		if err != nil {
			return 1
		}
		return max(1, min(v, maxCells+1))
	}
	property := func(family string, n markup.Node, element, local string) string {
		v, _ := r.s.chain(family, attr(n, odf.NSTable, "style-name"), t.master).get(element, odf.NSStyle, local)
		return v
	}
	var walk func(n markup.Node, depth int) error
	walk = func(n markup.Node, depth int) error {
		if depth > maxDepth {
			return tooDeep()
		}
		for c := range n.Elements() {
			if c.NamespaceURI() != odf.NSTable {
				continue
			}
			switch c.LocalName() {
			case "table-column":
				w := emu(property("table-column", c, "table-column-properties", "column-width"))
				for range repeat(c, "number-columns-repeated") {
					if len(widths) >= 1000 {
						return exceeded()
					}
					widths = append(widths, column{w})
				}
			case "table-row":
				height := emu(property("table-row", c, "table-row-properties", "row-height"))
				var cells []cell
				for e := range c.Elements() {
					covered := e.Is(odf.NSTable, "covered-table-cell")
					if !covered && !e.Is(odf.NSTable, "table-cell") {
						continue
					}
					one := cell{node: e, style: attr(e, odf.NSTable, "style-name"), span: 1, rows: 1, hMerge: covered}
					if !covered {
						one.span = min(repeat(e, "number-columns-spanned"), 1000)
						one.rows = min(repeat(e, "number-rows-spanned"), 1000)
					}
					for range repeat(e, "number-columns-repeated") {
						if len(cells) >= 1000 {
							return exceeded()
						}
						cells = append(cells, one)
					}
				}
				for range repeat(c, "number-rows-repeated") {
					if r.cells += max(len(cells), 1); r.cells > maxCells {
						return exceeded()
					}
					rows, heights = append(rows, append([]cell(nil), cells...)), append(heights, height)
				}
			case "table-columns", "table-header-columns", "table-column-group", "table-rows", "table-header-rows",
				"table-row-group":
				if err := walk(c, depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(table, 0); err != nil {
		return box{}, false, err
	}
	columns := len(widths)
	for _, row := range rows {
		columns = max(columns, len(row))
	}
	if columns == 0 || len(rows) == 0 {
		r.defect("empty-table", "a table without cells was left out")
		return box{}, false, nil
	}
	if columns*len(rows) > maxCells {
		return box{}, false, exceeded()
	}
	for len(widths) < columns {
		widths = append(widths, column{})
	}
	b := t.bounds(frame)
	for i := range widths {
		if widths[i].width <= 0 {
			widths[i].width = max(b.cx/int64(columns), 1)
		}
	}
	// A covered cell merges with the cell to its left or above, whichever
	// spans over it.
	merged := make([]struct{ h, v bool }, columns*len(rows))
	spans := make([][2]int, columns*len(rows))
	budget := 4 * maxCells
	for i, row := range rows {
		for j, c := range row {
			if c.hMerge || c.span == 1 && c.rows == 1 {
				continue
			}
			w, h := min(c.span, columns-j), min(c.rows, len(rows)-i)
			if budget -= w * h; budget < 0 {
				return box{}, false, exceeded()
			}
			spans[i*columns+j] = [2]int{w, h}
			for di := range h {
				for dj := range w {
					merged[(i+di)*columns+j+dj] = struct{ h, v bool }{dj > 0, di > 0}
				}
			}
		}
	}

	var out strings.Builder
	first := attr(table, odf.NSTable, "use-first-row-styles") == "true" || !table.Child(odf.NSTable, "table-header-rows").IsZero()
	out.WriteString("<a:tblPr")
	if first {
		out.WriteString(` firstRow="1"`)
	}
	if attr(table, odf.NSTable, "use-banding-rows-styles") == "true" {
		out.WriteString(` bandRow="1"`)
	}
	out.WriteString("/><a:tblGrid>")
	total := int64(0)
	for _, c := range widths {
		total += c.width
		out.WriteString(`<a:gridCol w="` + itoa(c.width) + `"/>`)
	}
	out.WriteString("</a:tblGrid>")
	shape, textStyle, _ := t.look(frame)
	height := int64(0)
	for i := range rows {
		h := heights[i]
		if h <= 0 {
			h = max(b.cy/int64(len(rows)), 1)
		}
		height += h
		out.WriteString(`<a:tr h="` + itoa(h) + `">`)
		for j := range columns {
			var c cell
			if j < len(rows[i]) {
				c = rows[i][j]
			}
			m := merged[i*columns+j]
			out.WriteString("<a:tc")
			if s := spans[i*columns+j]; s[0] > 1 {
				out.WriteString(` gridSpan="` + itoa(int64(s[0])) + `"`)
			}
			if s := spans[i*columns+j]; s[1] > 1 {
				out.WriteString(` rowSpan="` + itoa(int64(s[1])) + `"`)
			}
			if m.h {
				out.WriteString(` hMerge="1"`)
			}
			if m.v {
				out.WriteString(` vMerge="1"`)
			}
			out.WriteString(">")
			name := c.style
			if name == "" {
				name = attr(table, odf.NSTable, "default-cell-style-name")
			}
			look := r.s.chain("table-cell", name, t.master)
			words := "<a:txBody><a:bodyPr/><a:lstStyle/><a:p/></a:txBody>"
			if !c.node.IsZero() && !m.h && !m.v {
				var err error
				if words, err = t.body("a:txBody", &text{t: t, shape: join(look, shape), box: textStyle}, "<a:bodyPr/>", c.node); err != nil {
					return box{}, false, err
				}
				if err := r.grow(len(words)); err != nil {
					return box{}, false, err
				}
			}
			pr, err := t.cellProps(look)
			if err != nil {
				return box{}, false, err
			}
			out.WriteString(words + pr + "</a:tc>")
		}
		out.WriteString("</a:tr>")
		if t.out.Len()+out.Len() > 1<<26 {
			return box{}, false, exceeded()
		}
	}
	if b.cx <= 0 {
		b.cx = total
	}
	if b.cy <= 0 {
		b.cy = height
	}
	id := t.number(frame)
	name, err := t.cNvPr(frame, id, "Table")
	if err != nil {
		return box{}, false, err
	}
	ph := ""
	if class := attr(frame, odf.NSPresentation, "class"); class != "" {
		ph = t.placeholder(class, b)
	}
	t.out.WriteString("<p:graphicFrame><p:nvGraphicFramePr>" + name +
		`<p:cNvGraphicFramePr><a:graphicFrameLocks noGrp="1"/></p:cNvGraphicFramePr><p:nvPr>` + ph + "</p:nvPr></p:nvGraphicFramePr>" +
		b.xfrm("p:xfrm") + `<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/table"><a:tbl>` +
		out.String() + "</a:tbl></a:graphicData></a:graphic></p:graphicFrame>")
	return b, true, nil
}

var cellMargins = [...][2]string{{"left", "marL"}, {"right", "marR"}, {"top", "marT"}, {"bottom", "marB"}}

// cellProps is the a:tcPr of a cell style.
func (t *tree) cellProps(look cascade) (string, error) {
	var a, inner strings.Builder
	property := func(space, local string) string {
		for _, element := range []string{"table-cell-properties", "graphic-properties"} {
			if v, ok := look.get(element, space, local); ok {
				return v
			}
		}
		return ""
	}
	for _, side := range cellMargins {
		v := property(odf.NSFO, "padding-"+side[0])
		if v == "" {
			v = property(odf.NSFO, "padding")
		}
		if e, ok := lengthEMU(v); ok {
			a.WriteString(" " + side[1] + `="` + itoa(max(0, min(e, 51206400))) + `"`)
		}
	}
	switch look.draw("textarea-vertical-align") + property(odf.NSStyle, "vertical-align") {
	case "middle", "middlemiddle":
		a.WriteString(` anchor="ctr"`)
	case "bottom", "bottombottom":
		a.WriteString(` anchor="b"`)
	}
	for _, side := range [...][2]string{{"left", "a:lnL"}, {"right", "a:lnR"}, {"top", "a:lnT"}, {"bottom", "a:lnB"}} {
		v := property(odf.NSFO, "border-"+side[0])
		if v == "" {
			v = property(odf.NSFO, "border")
		}
		width, color := int64(0), ""
		none := false
		for _, f := range strings.Fields(v) {
			if c, ok := rgb(f); ok {
				color = c
			} else if e, ok := lengthEMU(f); ok {
				width = max(0, min(e, 20116800))
			} else if f == "none" || f == "hidden" {
				none = true
			}
		}
		switch {
		case none:
			inner.WriteString("<" + side[1] + "><a:noFill/></" + side[1] + ">")
		case color != "":
			inner.WriteString("<" + side[1] + ` w="` + itoa(width) + `">` + solidXML(color, -1) + "</" + side[1] + ">")
		}
	}
	fill, err := t.fill(look, "graphic-properties")
	if err != nil {
		return "", err
	}
	if c, ok := rgb(property(odf.NSFO, "background-color")); ok && fill == "" {
		fill = solidXML(c, -1)
	}
	inner.WriteString(fill)
	return "<a:tcPr" + a.String() + ">" + inner.String() + "</a:tcPr>", nil
}
