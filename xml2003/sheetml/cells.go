package sheetml

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/xml2003/internal/common"
)

const (
	maxRows = spreadsheet.MaxRows
	maxCols = spreadsheet.MaxColumns

	// maxSpanned bounds the rows that exist only because a Row spans them, and
	// the blank cells made to complete merged and array ranges. A few bytes of
	// input can name millions of them.
	maxSpanned = 1 << 20
	// maxFill bounds the blank cells made to show the format of one merged
	// range.
	maxFill = 4096
)

// cell is one cell to write.
type cell struct {
	col, style int
	kind       string // the t attribute
	formula    string // stored form, without =
	array      string // the range of an array formula
	value      string // the content of v
	inline     string // the content of is, for a string
	node       markup.Node
}

type row struct {
	attrs string // of the row element, after r
	style int
	cells []cell
}

type area struct{ r1, c1, r2, c2 int }

func (a area) ref() string {
	from := spreadsheet.ColumnName(a.c1) + strconv.Itoa(a.r1)
	if a.r1 == a.r2 && a.c1 == a.c2 {
		return from
	}
	return from + ":" + spreadsheet.ColumnName(a.c2) + strconv.Itoa(a.r2)
}

func (a area) overlaps(b area) bool {
	return a.r1 <= b.r2 && b.r1 <= a.r2 && a.c1 <= b.c2 && b.c1 <= a.c2
}

type link struct {
	at                     area
	url, location, tooltip string
}

type comment struct {
	row, col     int
	author, text string
	rich         string // the content of the text element, for formatted text
}

type sheet struct {
	node markup.Node
	name string

	rows   map[int]*row
	merges []area
	// active are the merged ranges that reach the row being read, by column.
	active []area
	arrays []area

	links    []link
	comments []comment
	columns  []columnRange
	format   string // the sheetFormatPr element
}

type columnRange struct {
	min, max, style int
	attrs           string
}

// count charges cells and rows against the limit.
func (b *book) count() error {
	b.cells++
	if b.cells > b.c.Lim.MaxCells {
		return limits.Exceeded("MaxCells", int64(b.c.Lim.MaxCells), diag.Location{})
	}
	return nil
}

// spanned reports whether one more row or cell that no element of the file
// stands for may be made.
func (b *book) spanned(at markup.Node) (bool, error) {
	if b.made >= maxSpanned {
		b.c.Repaired(at, "too-many-blanks", "blank rows and cells past 1,048,576 are not written")
		return false, nil
	}
	b.made++
	err := b.count()
	return err == nil, err
}

func (s *sheet) row(n int) *row {
	r := s.rows[n]
	if r == nil {
		r = &row{}
		s.rows[n] = r
	}
	return r
}

// index reads ss:Index: the number of a row or column, which is past the one
// before it. next is the number without it.
func (b *book) index(n markup.Node, next int) int {
	v, ok := n.Attr(Namespace, "Index")
	if !ok {
		return next
	}
	i, exact, good := common.Int(v)
	switch {
	case !good || !exact || i < 1:
		b.c.Repaired(n, "bad-index", "an index that is not a number is left out")
		return next
	case i < int64(next):
		b.c.Repaired(n, "bad-index", "an index that goes backwards is left out")
		return next
	}
	return int(min(i, 1<<30))
}

// span reads a count of further rows, columns or cells, at most room.
func (b *book) span(n markup.Node, name string, room int) int {
	v, ok := n.Attr(Namespace, name)
	if !ok {
		return 0
	}
	i, exact, good := common.Int(v)
	if !good || !exact || i < 0 {
		b.c.Repaired(n, "bad-span", "a span that is not a count is left out")
		return 0
	}
	if i > int64(room) {
		b.c.Repaired(n, "past-the-sheet", "a span past the edge of the sheet is cut")
		return room
	}
	return int(i)
}

// size reads a width or a height in points.
func (b *book) size(n markup.Node, name string, most float64) (float64, bool) {
	v, ok := n.Attr(Namespace, name)
	if !ok {
		return 0, false
	}
	f, good := common.Float(v)
	if !good || f < 0 {
		b.c.Repaired(n, "bad-size", "a size that is not a length is left out")
		return 0, false
	}
	return min(f, most), true
}

func number(f float64) string { return strconv.FormatFloat(f, 'g', -1, 64) }

// columnWidth gives the width SpreadsheetML stores, in characters of the
// default font's digit (ECMA-376 Part 1, 18.3.1.13), for a width in points:
// the same whole number of pixels at 96 dpi and a digit of 7 pixels.
func columnWidth(points float64) float64 {
	pixels := int(points*4/3 + 0.5)
	return float64(min(pixels*256/7, 255*256)) / 256
}

func (b *book) table(s *sheet, table markup.Node) error {
	if !table.IsZero() {
		var format strings.Builder
		if v, ok := b.size(table, "DefaultColumnWidth", 1790); ok && v != 48 {
			format.WriteString(` defaultColWidth="` + number(columnWidth(v)) + `"`)
		}
		height, ok := b.size(table, "DefaultRowHeight", 409.5)
		if !ok {
			height = 15
		}
		if ok && height != 15 || format.Len() > 0 {
			custom := ""
			if height != 15 {
				custom = ` customHeight="1"`
			}
			s.format = "<sheetFormatPr" + format.String() + ` defaultRowHeight="` + number(height) + `"` + custom + "/>"
		}
	}
	tableStyle := attr(table, "StyleID")
	// A table may be placed away from the first cell.
	left, top := 1, 1
	if v, _, ok := common.Int(xattr(table, "LeftCell")); ok && v > 1 && v <= maxCols {
		left = int(v)
	}
	if v, _, ok := common.Int(xattr(table, "TopCell")); ok && v > 1 && v <= maxRows {
		top = int(v)
	}

	col := left
	for e := range table.Elements() {
		if e.LocalName() != "Column" || e.NamespaceURI() != Namespace {
			continue
		}
		col = b.index(e, col)
		if col > maxCols {
			b.c.Repaired(e, "past-the-sheet", "a column past the edge of the sheet is left out")
			break
		}
		last := col + b.span(e, "Span", maxCols-col)
		r := columnRange{min: col, max: last}
		var at strings.Builder
		if w, ok := b.size(e, "Width", 1790); ok {
			at.WriteString(` width="` + number(columnWidth(w)) + `" customWidth="1"`)
		}
		if flag(attr(e, "Hidden")) {
			at.WriteString(` hidden="1"`)
		}
		if id := attr(e, "StyleID"); id != "" {
			r.style = b.styles.of(id, false)
		} else if tableStyle != "" {
			r.style = b.styles.of(tableStyle, false)
		}
		r.attrs = at.String()
		if r.attrs != "" || r.style != 0 {
			s.columns = append(s.columns, r)
		}
		col = last + 1
	}

	next := top
	column := 0 // of s.columns, for the cells of a row
	for e := range table.Elements() {
		if err := b.c.Stop.Step(); err != nil {
			return err
		}
		if e.LocalName() != "Row" || e.NamespaceURI() != Namespace {
			continue
		}
		n := b.index(e, next)
		if n > maxRows {
			b.c.Repaired(e, "past-the-sheet", "a row past the edge of the sheet is left out")
			next = n
			continue
		}
		span := b.span(e, "Span", maxRows-n)
		next = n + span + 1

		var at strings.Builder
		if h, ok := b.size(e, "Height", 409.5); ok {
			at.WriteString(` ht="` + number(h) + `" customHeight="1"`)
		}
		if flag(attr(e, "Hidden")) {
			at.WriteString(` hidden="1"`)
		}
		rowStyle := attr(e, "StyleID")
		style := 0
		if rowStyle != "" {
			style = b.styles.of(rowStyle, false)
		}
		if at.Len() > 0 || style != 0 {
			for i := n; i <= n+span; i++ {
				if i == n {
					if err := b.count(); err != nil {
						return err
					}
				} else if ok, err := b.spanned(e); !ok {
					if err != nil {
						return err
					}
					break
				}
				r := s.row(i)
				r.attrs, r.style = at.String(), style
			}
		}
		s.active = slices.DeleteFunc(s.active, func(a area) bool { return a.r2 < n })
		column = 0
		col := left
		for c := range e.Elements() {
			if err := b.c.Stop.Step(); err != nil {
				return err
			}
			if c.LocalName() != "Cell" || c.NamespaceURI() != Namespace {
				continue
			}
			if _, explicit := c.Attr(Namespace, "Index"); explicit {
				col = b.index(c, col)
			} else {
				// A cell follows the merged ranges that cover its place.
				i, _ := slices.BinarySearchFunc(s.active, col, func(a area, col int) int { return a.c2 - col })
				for ; i < len(s.active) && s.active[i].c1 <= col; i++ {
					col = s.active[i].c2 + 1
				}
			}
			if col > maxCols {
				b.c.Repaired(c, "past-the-sheet", "a cell past the edge of the sheet is left out")
				break
			}
			id := attr(c, "StyleID")
			if id == "" {
				id = rowStyle
			}
			for column < len(s.columns) && s.columns[column].max < col {
				column++
			}
			inherited := 0
			if id == "" && column < len(s.columns) && s.columns[column].min <= col {
				inherited = s.columns[column].style
			}
			if id == "" && inherited == 0 {
				id = tableStyle
			}
			if id == "" && inherited == 0 {
				id = "Default"
			}
			across := b.span(c, "MergeAcross", maxCols-col)
			down := b.span(c, "MergeDown", maxRows-n)
			x, err := b.cell(s, c, n, col, id, inherited)
			if err != nil {
				return err
			}
			if across > 0 || down > 0 {
				if err := b.merge(s, c, area{n, col, n + down, col + across}, x.style); err != nil {
					return err
				}
			}
			col += across + 1
		}
	}
	return nil
}

func (b *book) merge(s *sheet, at markup.Node, m area, style int) error {
	i, _ := slices.BinarySearchFunc(s.active, m.c1, func(a area, col int) int { return a.c2 - col })
	if i < len(s.active) && s.active[i].overlaps(m) {
		b.c.Repaired(at, "overlapping-merge", "a merged range that overlaps another is left out")
		return nil
	}
	s.active = slices.Insert(s.active, i, m)
	s.merges = append(s.merges, m)
	// The format of a merged range shows on each of its cells: blanks are made
	// for a format that shows on a blank.
	if st := b.styles.into.Style(style); style == 0 || st.Border == (spreadsheet.Border{}) && st.Fill == (spreadsheet.Fill{}) || (m.r2-m.r1+1) > maxFill/(m.c2-m.c1+1) {
		return nil
	}
	for r := m.r1; r <= m.r2; r++ {
		for c := m.c1; c <= m.c2; c++ {
			if r == m.r1 && c == m.c1 {
				continue
			}
			if ok, err := b.spanned(at); !ok {
				return err
			}
			x := s.row(r)
			x.cells = append(x.cells, cell{col: c, style: style})
		}
	}
	return nil
}

func (b *book) cell(s *sheet, n markup.Node, r, col int, id string, inherited int) (cell, error) {
	x := cell{col: col, node: n}
	var data markup.Node
	for e := range n.Elements() {
		switch e.LocalName() {
		case "Data":
			data = e
		case "Comment":
			b.comment(s, e, r, col)
		case "NamedCell":
		case "SmartTags":
			b.c.Omit(e, "smartTags", "smart tags are left out")
		default:
			b.c.Unmapped(e)
		}
	}
	if href := attr(n, "HRef"); href != "" {
		if _, ok := n.Attr(Namespace, "HRef"); ok {
			b.link(s, n, r, col, href)
		}
	}

	date := !data.IsZero() && attr(data, "Type") == "DateTime"
	if id != "" {
		x.style = b.styles.of(id, date)
		b.styleName(n, id)
	} else {
		x.style = inherited
	}

	origin := calc.Cell{Row: r, Column: col}
	if text, ok := n.Attr(Namespace, "Formula"); ok {
		x.formula, _ = b.formula(n, text, origin)
	}
	if text, ok := n.Attr(Namespace, "ArrayRange"); ok && x.formula != "" {
		r1, c1, r2, c2, _, good := reference(text, origin, maxRows, maxCols)
		a := area{r1, c1, r2, c2}
		switch {
		case !good || r1 != r || c1 != col:
			b.c.Repaired(n, "bad-array", "an array range that does not start at its cell is left out")
		case len(s.arrays) >= 10_000 || (r2-r1+1) > maxSpanned/(c2-c1+1):
			b.c.Repaired(n, "bad-array", "an array range too large to write is left out")
		case slices.ContainsFunc(s.arrays, a.overlaps):
			b.c.Repaired(n, "bad-array", "an array range that overlaps another is left out")
		default:
			x.array = a.ref()
			s.arrays = append(s.arrays, a)
		}
	}
	if !data.IsZero() {
		b.value(&x, data)
	}
	if x.formula != "" || x.value != "" || x.inline != "" || x.style != 0 {
		if err := b.count(); err != nil {
			return x, err
		}
		line := s.row(r)
		line.cells = append(line.cells, x)
	}
	return x, nil
}

var errorValues = map[string]bool{"#NULL!": true, "#DIV/0!": true, "#VALUE!": true, "#REF!": true, "#NAME?": true,
	"#NUM!": true, "#N/A": true, "#GETTING_DATA": true, "#SPILL!": true, "#CALC!": true}

// serial converts a date of the form 2024-03-05T00:00:00.000.
func (b *book) serial(text string) (float64, bool) {
	t, err := time.Parse("2006-01-02T15:04:05", strings.TrimSpace(text))
	if err != nil {
		if t, err = time.Parse("2006-01-02", strings.TrimSpace(text)); err != nil {
			return 0, false
		}
	}
	// Excel writes a time of day alone as the last day of 1899.
	if t.Year() == 1899 && t.Month() == time.December && t.Day() == 31 && b.dates == numfmt.Date1900 {
		return float64(t.Hour()*3600+t.Minute()*60+t.Second())/86400 +
			float64(t.Nanosecond()/1e6)/86400000, true
	}
	return b.dates.FromTime(t)
}

func (b *book) value(x *cell, data markup.Node) {
	kind := attr(data, "Type")
	text := data.Text()
	asText := func(message string) {
		if message != "" {
			b.c.Repaired(data, "bad-value", message)
		}
		if x.formula != "" {
			x.kind, x.value = "str", xstring(b.cellText(data, text))
			return
		}
		x.kind, x.inline = "inlineStr", textElement(b.cellText(data, text))
	}
	switch kind {
	case "Number":
		f, ok := common.Float(text)
		if !ok {
			asText("a number that is not one is kept as text")
			return
		}
		x.value = number(f)
	case "DateTime":
		f, ok := b.serial(text)
		if !ok {
			asText("a date that is not one is kept as text")
			return
		}
		x.value = number(f)
	case "Boolean":
		switch strings.TrimSpace(text) {
		case "1", "true", "TRUE":
			x.kind, x.value = "b", "1"
		case "0", "false", "FALSE":
			x.kind, x.value = "b", "0"
		default:
			asText("a truth value that is not one is kept as text")
		}
	case "Error":
		if !errorValues[text] {
			asText("an error value that is not one is kept as text")
			return
		}
		x.kind, x.value = "e", common.Escape(text)
	case "String":
		if x.formula == "" && !data.FirstElement().IsZero() {
			x.kind, x.inline = "inlineStr", b.richText(data, x.style)
			return
		}
		asText("")
	default:
		asText("a value of an unknown type is kept as text")
	}
}
