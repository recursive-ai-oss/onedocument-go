package odfchart

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/odf/internal/numstyle"
)

const (
	nsC = "http://schemas.openxmlformats.org/drawingml/2006/chart"
	nsA = "http://schemas.openxmlformats.org/drawingml/2006/main"
	nsR = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
)

// What one chart may hold.
const (
	maxReadCells  = 1 << 20
	maxReadSeries = 1024
	maxReadPoints = 1 << 20 // cached points over all series
	maxReadStyles = 20000
	maxReadText   = 1 << 23 // bytes of cell text, in the table and in the part
	maxLabelText  = 1024
)

// Cell is a cell of the table a chart document holds.
type Cell struct {
	Number   float64
	IsNumber bool
	Text     string
	desc     string
	// format is the format code of the cell's style.
	format string
}

// Chart is a chart document converted to a chart part.
type Chart struct {
	// XML is the c:chartSpace part.
	XML []byte
	// Table is the table of the chart document by row and column; the
	// references of XML name its cells on a sheet called Sheet1 when the chart
	// is not hosted.
	Table [][]Cell
}

// Document is a chart document found in an OpenDocument file.
type Document struct {
	chart   markup.Node
	styles  map[string]markup.Node
	dashes  map[string]markup.Node
	numbers numstyle.Reader
}

// Find returns the chart document of a draw:object element: the folder of the
// package it links to, or the office:document inside it in a flat file. It
// returns a nil Document for an object that is not a chart.
func Find(p *odf.Package, object markup.Node) (*Document, error) {
	var roots []markup.Node
	href, _ := object.Attr(odf.NSXLink, "href")
	switch {
	case href != "":
		dir := strings.TrimSuffix(strings.TrimPrefix(href, "./"), "/")
		if dir == "" || strings.Contains(dir, ":") || !p.Has(dir+"/"+odf.ContentPart) {
			return nil, nil
		}
		for _, name := range []string{odf.StylesPart, odf.ContentPart} {
			if !p.Has(dir + "/" + name) {
				continue
			}
			x, err := p.XML(dir + "/" + name)
			if err != nil {
				return nil, err
			}
			roots = append(roots, x.Root())
		}
	default:
		inline := object.Child(odf.NSOffice, "document")
		if inline.IsZero() {
			return nil, nil
		}
		roots = append(roots, inline)
	}
	d := &Document{styles: map[string]markup.Node{}, dashes: map[string]markup.Node{}, numbers: numstyle.NewReader()}
	count := 0
	for _, root := range roots {
		for _, section := range []string{"styles", "automatic-styles"} {
			for n := range root.Child(odf.NSOffice, section).Elements() {
				if count++; count > maxReadStyles {
					break
				}
				switch {
				case n.NamespaceURI() == odf.NSNumber:
					d.numbers.Nodes[attr(n, odf.NSStyle, "name")] = n
				case n.Is(odf.NSStyle, "style"):
					d.styles[attr(n, odf.NSStyle, "name")] = n
				case n.Is(odf.NSDraw, "stroke-dash"):
					d.dashes[attr(n, odf.NSDraw, "name")] = n
				}
			}
		}
		if c := root.Child(odf.NSOffice, "body").Child(odf.NSOffice, "chart").Child(odf.NSChart, "chart"); !c.IsZero() {
			d.chart = c
		}
	}
	if d.chart.IsZero() {
		return nil, nil
	}
	return d, nil
}

func attr(n markup.Node, space, local string) string {
	v, _ := n.Attr(space, local)
	return v
}

// look is the properties of a style and its parents, by local name.
type look struct {
	chart, graphic, text map[string]string
	separator            string
	number               string // the data style
}

func (d *Document) look(n markup.Node) look {
	l := look{chart: map[string]string{}, graphic: map[string]string{}, text: map[string]string{}}
	name := attr(n, odf.NSChart, "style-name")
	for range 8 {
		s, ok := d.styles[name]
		if !ok {
			break
		}
		if l.number == "" {
			l.number = attr(s, odf.NSStyle, "data-style-name")
		}
		for props := range s.Elements() {
			var to map[string]string
			switch props.LocalName() {
			case "chart-properties":
				to = l.chart
				if sep := props.Child(odf.NSChart, "label-separator"); !sep.IsZero() && l.separator == "" {
					l.separator = paragraphText(sep)
				}
			case "graphic-properties":
				to = l.graphic
			case "text-properties":
				to = l.text
			default:
				continue
			}
			for a := range props.Attrs() {
				if _, ok := to[a.Name.Local]; !ok {
					to[a.Name.Local] = a.Value
				}
			}
		}
		name = attr(s, odf.NSStyle, "parent-style-name")
	}
	return l
}

func paragraphText(n markup.Node) string {
	var lines []string
	for p := range n.Elements() {
		if p.Is(odf.NSText, "p") && len(lines) < 100 {
			lines = append(lines, inlineText(p, 0))
		}
	}
	return strings.Join(lines, "\n")
}

func inlineText(n markup.Node, depth int) string {
	if depth > 16 {
		return ""
	}
	var b strings.Builder
	for c := n.FirstChild(); !c.IsZero(); c = c.Next() {
		switch c.Kind() {
		case markup.TextNode, markup.CDATANode:
			b.WriteString(c.Text())
		case markup.ElementNode:
			switch c.LocalName() {
			case "s":
				n, _ := strconv.Atoi(attr(c, odf.NSText, "c"))
				b.WriteString(strings.Repeat(" ", max(1, min(n, 1000))))
			case "tab":
				b.WriteByte('\t')
			case "line-break":
				b.WriteByte('\n')
			default:
				b.WriteString(inlineText(c, depth+1))
			}
		}
		if b.Len() > 32767 {
			break
		}
	}
	return b.String()
}

type reader struct {
	losses
	d      *Document
	hosted bool
	table  [][]Cell
	points int
	// text is the bytes of the values written into the part.
	text    int
	written int // data points with a format or label of their own
	// values says that the x axis of the chart measures values.
	values bool
	// next is the column of the table the next series reads when neither the
	// address nor the table says where its values are.
	next int
}

// Convert writes the chart as a chart part. hosted says that the references of
// the chart name cells of the document itself. A nil Chart has no counterpart;
// the losses say why.
func (d *Document) Convert(hosted bool) (*Chart, []Loss) {
	r := &reader{d: d, hosted: hosted, next: 1}
	r.readTable(d.chart.Child(odf.NSTable, "table"))
	body, ok := r.chartSpace()
	if !ok {
		return nil, r.list
	}
	return &Chart{XML: []byte(body), Table: r.table}, r.list
}

func (r *reader) readTable(t markup.Node) {
	cells, text := 0, 0
	var rows func(n markup.Node, depth int)
	row := func(n markup.Node) {
		var out []Cell
		for c := range n.Elements() {
			if !c.Is(odf.NSTable, "table-cell") && !c.Is(odf.NSTable, "covered-table-cell") {
				continue
			}
			var cell Cell
			if st, ok := r.d.styles[attr(c, odf.NSTable, "style-name")]; ok {
				if name := attr(st, odf.NSStyle, "data-style-name"); name != "" {
					cell.format = r.d.numbers.Code(name)
					if !limits.FormatFits(cell.format, limits.NumberFormatLength) {
						r.lose("number-formats", "a number format of more than 254 characters is left out")
						cell.format = ""
					}
				}
			}
			switch attr(c, odf.NSOffice, "value-type") {
			case "float", "percentage", "currency":
				v, err := strconv.ParseFloat(attr(c, odf.NSOffice, "value"), 64)
				if err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
					cell.Number, cell.IsNumber = v, true
				}
			}
			cell.Text = paragraphText(c)
			if cell.IsNumber {
				if cell.Text == "" {
					cell.Text = num(cell.Number)
				}
			} else if attr(c, odf.NSOffice, "value-type") != "string" && cell.Text == "NaN" {
				cell.Text = ""
			}
			for g := range c.Elements() {
				if g.Is(odf.NSDraw, "g") {
					cell.desc = g.Child(odf.NSSVG, "desc").Text()
				}
			}
			repeat, _ := strconv.Atoi(attr(c, odf.NSTable, "number-columns-repeated"))
			for range max(1, min(repeat, maxColumn)) {
				text += len(cell.Text)
				if cells++; cells > maxReadCells || text > maxReadText {
					break
				}
				out = append(out, cell)
			}
		}
		repeat, _ := strconv.Atoi(attr(n, odf.NSTable, "number-rows-repeated"))
		for i := range max(1, min(repeat, maxRow)) {
			if i > 0 {
				cells += len(out) + 1
				for _, c := range out {
					text += len(c.Text)
				}
			}
			if cells > maxReadCells || text > maxReadText {
				r.lose("chart-size", "a chart with very much data keeps part of it")
				return
			}
			r.table = append(r.table, out)
		}
	}
	rows = func(n markup.Node, depth int) {
		for c := range n.Elements() {
			switch c.LocalName() {
			case "table-row":
				row(c)
			case "table-header-rows", "table-rows", "table-row-group":
				if depth < 4 {
					rows(c, depth+1)
				}
			}
		}
	}
	rows(t, 0)
}

func (r *reader) cell(row, col int) Cell {
	if row >= 1 && row <= len(r.table) && col >= 1 && col <= len(r.table[row-1]) {
		return r.table[row-1][col-1]
	}
	return Cell{}
}

// data is what one address of a series reads.
type data struct {
	ref   string
	cells []Cell
}

func (r *reader) take(cells int) bool {
	if r.points += cells; r.points > maxReadPoints {
		r.lose("chart-size", "a chart with very much data keeps part of it")
		return false
	}
	return true
}

func (r *reader) block(a area) []Cell {
	// Cells past the table hold nothing.
	a.lastRow, a.lastCol = min(a.lastRow, max(a.row, len(r.table))), min(a.lastCol, max(a.col, len(r.table)+1024))
	n := (a.lastRow - a.row + 1) * (a.lastCol - a.col + 1)
	if n <= 0 || n > maxReadPoints || !r.take(n) {
		return nil
	}
	out := make([]Cell, 0, n)
	for row := a.row; row <= a.lastRow; row++ {
		for col := a.col; col <= a.lastCol; col++ {
			out = append(out, r.cell(row, col))
		}
	}
	return out
}

// resolve reads a list of addresses. An address of the chart's own table is
// read there; one that names other cells is looked up in the description the
// table keeps of it, and else is taken to be the column fallback, from row top.
func (r *reader) resolve(list string, fallback, top int) data {
	var d data
	var refs []string
	for _, s := range addresses(list) {
		a, ok := parseAddress(s)
		if !ok {
			r.lose("chart-ranges", "a range of a chart that cannot be read is left out")
			continue
		}
		local := a
		if a.table != "" && a.table != "local-table" {
			rows, cols := a.lastRow-a.row+1, a.lastCol-a.col+1
			local = area{col: fallback, row: top, lastCol: fallback, lastRow: top + rows*cols - 1}
			found := false
			for i := 0; i < len(r.table) && i < 2 && !found; i++ {
				for j, c := range r.table[i] {
					if c.desc == s {
						local = area{col: j + 1, row: i + 1, lastCol: j + 1, lastRow: i + rows*cols}
						found = true
						break
					}
				}
			}
		}
		d.cells = append(d.cells, r.block(local)...)
		switch {
		case r.hosted && a.table != "" && a.table != "local-table":
			refs = append(refs, a.formula(a.table))
		default:
			refs = append(refs, local.formula("Sheet1"))
		}
	}
	switch len(refs) {
	case 0:
	case 1:
		d.ref = refs[0]
	default:
		d.ref = "(" + strings.Join(refs, ",") + ")"
	}
	return d
}

// ---- writing the cached values ----

// within returns d while the part has room for its values, and d without them
// once a file names the same large values over and over.
func (r *reader) within(d data) data {
	for _, c := range d.cells {
		if r.text += len(c.Text) + 32; r.text > 4*maxReadText {
			r.lose("chart-size", "a chart with very much data keeps part of it")
			d.cells = nil
			break
		}
	}
	return d
}

func tag(name string, inner ...string) string {
	s := strings.Join(inner, "")
	if s == "" {
		return "<" + name + "/>"
	}
	end, _, _ := strings.Cut(name, " ")
	return "<" + name + ">" + s + "</" + end + ">"
}

func val(name, v string) string { return "<c:" + name + ` val="` + escape(v) + `"/>` }

func flag(name string, v bool) string {
	if v {
		return val(name, "1")
	}
	return val(name, "0")
}

func numbers(d data) string {
	format := "General"
	if i := slices.IndexFunc(d.cells, func(c Cell) bool { return c.IsNumber }); i >= 0 && d.cells[i].format != "" {
		format = d.cells[i].format
	}
	var b strings.Builder
	b.WriteString("<c:formatCode>" + escape(format) + "</c:formatCode>" + val("ptCount", strconv.Itoa(len(d.cells))))
	for i, c := range d.cells {
		if c.IsNumber {
			b.WriteString(`<c:pt idx="` + strconv.Itoa(i) + `"><c:v>` + num(c.Number) + "</c:v></c:pt>")
		}
	}
	return b.String()
}

func texts(d data) string {
	var b strings.Builder
	b.WriteString(val("ptCount", strconv.Itoa(len(d.cells))))
	for i, c := range d.cells {
		if c.Text != "" {
			b.WriteString(`<c:pt idx="` + strconv.Itoa(i) + `"><c:v>` + escape(c.Text) + "</c:v></c:pt>")
		}
	}
	return b.String()
}

// numberData is a c:val or c:yVal of the name.
func numberData(name string, d data) string {
	if d.ref == "" && len(d.cells) == 0 {
		return ""
	}
	if d.ref == "" {
		return tag("c:"+name, tag("c:numLit", numbers(d)))
	}
	return tag("c:"+name, tag("c:numRef", tag("c:f", escape(d.ref)), tag("c:numCache", numbers(d))))
}

// categoryData is a c:cat or c:xVal: numbers where every cell is one.
func categoryData(name string, d data) string {
	if len(d.cells) == 0 {
		return ""
	}
	numeric := !slices.ContainsFunc(d.cells, func(c Cell) bool { return !c.IsNumber && c.Text != "" }) &&
		slices.ContainsFunc(d.cells, func(c Cell) bool { return c.IsNumber })
	kind, cache, lit, body := "strRef", "strCache", "strLit", texts(d)
	if numeric {
		kind, cache, lit, body = "numRef", "numCache", "numLit", numbers(d)
	}
	if d.ref == "" {
		return tag("c:"+name, tag("c:"+lit, body))
	}
	return tag("c:"+name, tag("c:"+kind, tag("c:f", escape(d.ref)), tag("c:"+cache, body)))
}

func joined(d data) string {
	var parts []string
	for _, c := range d.cells {
		if c.Text != "" && len(parts) < 64 {
			parts = append(parts, c.Text)
		}
	}
	text := strings.Join(parts, " ")
	return strings.ToValidUTF8(text[:min(len(text), 32767)], "")
}

func textReference(d data) string {
	text := data{cells: []Cell{{Text: joined(d)}}}
	return tag("c:strRef", tag("c:f", escape(d.ref)), tag("c:strCache", texts(text)))
}
