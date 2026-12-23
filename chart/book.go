package chart

import (
	"bytes"
	"math"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// book is the workbook embedded beside a chart, opened to write the data of
// the chart into its cells.
type book struct {
	pkg     *opc.Package
	lim     diag.Limits
	sheets  map[string]*bookSheet // by lower-case name
	changed bool
}

type bookSheet struct {
	part  *opc.Part
	doc   *markup.Document
	data  markup.Node // sheetData
	rows  map[int]markup.Node
	last  int // the last column used
	dirty bool
}

// area is a range of one sheet, columns and rows from 1.
type area struct {
	sheet          string
	c1, r1, c2, r2 int
}

func parseArea(ref string) (area, bool) {
	i := strings.LastIndexByte(ref, '!')
	if i < 0 {
		return area{}, false
	}
	a := area{sheet: ref[:i]}
	if n := len(a.sheet); n > 1 && a.sheet[0] == '\'' && a.sheet[n-1] == '\'' {
		a.sheet = strings.ReplaceAll(a.sheet[1:n-1], "''", "'")
	}
	from, to, two := strings.Cut(strings.ReplaceAll(ref[i+1:], "$", ""), ":")
	if !two {
		to = from
	}
	var ok1, ok2 bool
	a.c1, a.r1, ok1 = parseCellName(from)
	a.c2, a.r2, ok2 = parseCellName(to)
	return a, ok1 && ok2 && a.c1 <= a.c2 && a.r1 <= a.r2
}

func parseCellName(s string) (column, row int, ok bool) {
	i := 0
	for ; i < len(s) && i < 3 && (s[i]|0x20) >= 'a' && (s[i]|0x20) <= 'z'; i++ {
		column = column*26 + int((s[i]|0x20)-'a') + 1
	}
	row, err := strconv.Atoi(s[i:])
	return column, row, err == nil && i > 0 && column <= 16384 && row >= 1 && row <= 1048576
}

func (a area) String() string {
	sheet := a.sheet
	if strings.ContainsFunc(sheet, func(r rune) bool { return !(r == '_' || r >= '0' && r <= '9' || r|0x20 >= 'a' && r|0x20 <= 'z') }) {
		sheet = "'" + strings.ReplaceAll(sheet, "'", "''") + "'"
	}
	out := sheet + "!$" + columnLetters(a.c1) + "$" + strconv.Itoa(a.r1)
	if a.c1 != a.c2 || a.r1 != a.r2 {
		out += ":$" + columnLetters(a.c2) + "$" + strconv.Itoa(a.r2)
	}
	return out
}

func (a area) overlaps(b area) bool {
	return strings.EqualFold(a.sheet, b.sheet) && a.c1 <= b.c2 && b.c1 <= a.c2 && a.r1 <= b.r2 && b.r1 <= a.r2
}

func (a area) contains(c, r int) bool { return c >= a.c1 && c <= a.c2 && r >= a.r1 && r <= a.r2 }
func (a area) size() int              { return (a.c2 - a.c1 + 1) * (a.r2 - a.r1 + 1) }

func openBook(data []byte, lim diag.Limits) (*book, error) {
	pkg, err := opc.OpenBytes(data, opc.WithLimits(lim))
	if err != nil {
		return nil, err
	}
	return &book{pkg: pkg, lim: lim, sheets: map[string]*bookSheet{}}, nil
}

func bookError(msg string) error {
	return diag.NewError(diag.ErrFormat, "chart.workbook", diag.Location{}, "the embedded workbook "+msg)
}

func (b *book) parse(p *opc.Part) (*markup.Document, error) {
	data, err := p.Data()
	if err != nil {
		return nil, err
	}
	return markup.Parse(slices.Clone(data), markup.WithLimits(b.lim), markup.WithPart(p.Name()))
}

func (b *book) sheet(name string) (*bookSheet, error) {
	key := strings.ToLower(name)
	if s := b.sheets[key]; s != nil {
		return s, nil
	}
	main := b.pkg.MainPart()
	if main == nil {
		return nil, bookError("has no main part")
	}
	doc, err := b.parse(main)
	if err != nil {
		return nil, err
	}
	rels, err := main.Relationships()
	if err != nil {
		return nil, err
	}
	var part *opc.Part
	for n := range doc.Root().Descendants() {
		if n.LocalName() != "sheet" {
			continue
		}
		if v, _ := n.Attr("", "name"); !strings.EqualFold(v, name) {
			continue
		}
		for a := range n.Attrs() {
			if a.Name.Local == "id" {
				if rel, ok := rels.ByID(a.Value); ok {
					part = rels.Part(rel)
				}
			}
		}
	}
	if part == nil {
		return nil, bookError("has no sheet " + strconv.Quote(name))
	}
	s := &bookSheet{part: part, rows: map[int]markup.Node{}}
	if s.doc, err = b.parse(part); err != nil {
		return nil, err
	}
	for n := range s.doc.Root().Elements() {
		if n.LocalName() == "sheetData" {
			s.data = n
		}
	}
	if s.data.IsZero() {
		return nil, bookError("has a sheet without cells")
	}
	row := 0
	for n := range s.data.Elements() {
		if v, ok := n.Attr("", "r"); ok {
			row, _ = strconv.Atoi(v)
		} else {
			row++
		}
		s.rows[row] = n
		column := 0
		for c := range n.Elements() {
			column = columnOf(c, column)
			s.last = max(s.last, column)
		}
	}
	b.sheets[key] = s
	return s, nil
}

// columnOf is the column of a cell that follows one in the column before.
func columnOf(c markup.Node, before int) int {
	if v, ok := c.Attr("", "r"); ok {
		if column, _, ok := parseCellName(v); ok {
			return column
		}
	}
	return before + 1
}

// cell returns the cell, or the zero Node, and the first cell after it in its
// row.
func (s *bookSheet) cell(column, row int) (cell, next markup.Node) {
	at := 0
	for c := range s.rows[row].Elements() {
		if at = columnOf(c, at); at == column {
			return c, markup.Node{}
		} else if at > column {
			return markup.Node{}, c
		}
	}
	return markup.Node{}, markup.Node{}
}

func (s *bookSheet) empty(column, row int) bool {
	c, _ := s.cell(column, row)
	return c.IsZero() || c.FirstElement().IsZero()
}

// set writes a cell: a text, a number, or nothing for "" and NaN. The style of
// the cell stays.
func (b *book) set(s *bookSheet, column, row int, number float64, text string, isText bool) error {
	name := columnLetters(column) + strconv.Itoa(row)
	cell, next := s.cell(column, row)
	style := 0
	if !cell.IsZero() {
		if v, ok := cell.Attr("", "s"); ok {
			style, _ = strconv.Atoi(v)
		}
	}
	xml := cellXML(name, style, number, text, isText)
	if xml == "" && style > 0 {
		xml = `<c r="` + name + `" s="` + strconv.Itoa(style) + `"/>`
	}
	// Fragments take the namespace of the sheet, which may be prefixed.
	if p := s.data.Prefix(); p != "" {
		xml = strings.NewReplacer("<c ", "<"+p+":c ", "</c>", "</"+p+":c>", "<v>", "<"+p+":v>", "</v>", "</"+p+":v>",
			"<is>", "<"+p+":is>", "</is>", "</"+p+":is>", "<t ", "<"+p+":t ", "</t>", "</"+p+":t>").Replace(xml)
	}
	s.dirty, b.changed = true, true
	s.last = max(s.last, column)
	var err error
	switch {
	case !cell.IsZero() && xml == "":
		err = cell.Remove()
	case !cell.IsZero():
		_, err = cell.ReplaceXML(xml)
	case xml == "":
	case !next.IsZero():
		_, err = next.InsertXMLBefore(xml)
	default:
		r := s.rows[row]
		if r.IsZero() {
			if r, err = s.addRow(row); err != nil {
				return err
			}
		}
		_, err = r.AppendXML(xml)
	}
	return err
}

func (s *bookSheet) addRow(row int) (markup.Node, error) {
	p := s.data.Prefix()
	if p != "" {
		p += ":"
	}
	xml := "<" + p + `row r="` + strconv.Itoa(row) + `"/>`
	after := 0
	for n := range s.rows {
		if n > row && (after == 0 || n < after) {
			after = n
		}
	}
	var n markup.Node
	var err error
	if after != 0 {
		n, err = s.rows[after].InsertXMLBefore(xml)
	} else {
		n, err = s.data.AppendXML(xml)
	}
	if err == nil {
		s.rows[row] = n
	}
	return n, err
}

// write puts values into cells and returns their reference. They take the
// place of those at old when there is room for them there and none of the
// others reads those cells, and a new column otherwise. Cells of old that
// nothing refers to any more are emptied.
func (b *book) write(old string, v Values, others []string) (string, error) {
	n := max(v.len(), 1)
	var kept []area
	for _, ref := range others {
		if a, ok := parseArea(ref); ok {
			kept = append(kept, a)
		}
	}
	was, haveOld := parseArea(old)
	haveOld = haveOld && (was.c1 == was.c2 || was.r1 == was.r2) && was.size() <= maxPoints &&
		!slices.ContainsFunc(kept, was.overlaps)
	var s *bookSheet
	var err error
	to := area{}
	if haveOld {
		if s, err = b.sheet(was.sheet); err != nil {
			return "", err
		}
		to = was
		across := was.r1 == was.r2 && was.c1 != was.c2
		if across {
			to.c2 = was.c1 + n - 1
		} else {
			to.r2 = was.r1 + n - 1
		}
		for c := to.c1; c <= to.c2; c++ {
			for r := to.r1; r <= to.r2; r++ {
				if !was.contains(c, r) && !s.empty(c, r) || c > 16384 || r > 1048576 {
					haveOld = false
				}
			}
		}
	}
	if !haveOld {
		name := EmbeddedSheet
		if a, ok := parseArea(old); ok {
			name = a.sheet
		} else {
			for _, a := range kept {
				name = a.sheet
				break
			}
		}
		if s, err = b.sheet(name); err != nil {
			return "", err
		}
		column := s.last + 1
		if column > 16384 || n >= 1048576 {
			return "", bookError("has no room")
		}
		to = area{name, column, 2, column, n + 1}
	}
	i := 0
	for r := to.r1; r <= to.r2; r++ {
		for c := to.c1; c <= to.c2; c++ {
			var err error
			switch {
			case i < len(v.Texts):
				err = b.set(s, c, r, 0, v.Texts[i], true)
			case i < len(v.Numbers):
				err = b.set(s, c, r, v.Numbers[i], "", false)
			default:
				err = b.set(s, c, r, math.NaN(), "", false)
			}
			if err != nil {
				return "", err
			}
			i++
		}
	}
	if a, ok := parseArea(old); ok && strings.EqualFold(a.sheet, to.sheet) && a.size() <= maxPoints {
		for r := a.r1; r <= a.r2; r++ {
			for c := a.c1; c <= a.c2; c++ {
				used := to.contains(c, r) || slices.ContainsFunc(kept, func(k area) bool {
					return strings.EqualFold(k.sheet, a.sheet) && k.contains(c, r)
				})
				if !used && !s.empty(c, r) {
					if err := b.set(s, c, r, math.NaN(), "", false); err != nil {
						return "", err
					}
				}
			}
		}
	}
	return to.String(), nil
}

// header is the cell above the first of a column of values, "" where there is
// none.
func (b *book) header(ref string) string {
	a, ok := parseArea(ref)
	if !ok || a.r1 < 2 || a.c1 != a.c2 {
		return ""
	}
	a.r1--
	a.r2 = a.r1
	return a.String()
}

// setText writes the name of a series into its cell, and into the column of a
// table whose header the cell is, which Excel requires to agree.
func (b *book) setText(ref, text string) error {
	a, ok := parseArea(ref)
	if !ok {
		return bookError("has no cell " + strconv.Quote(ref))
	}
	s, err := b.sheet(a.sheet)
	if err != nil {
		return err
	}
	if err := b.set(s, a.c1, a.r1, 0, text, true); err != nil {
		return err
	}
	rels, err := s.part.Relationships()
	if err != nil {
		return err
	}
	for rel := range rels.All() {
		p := rels.Part(rel)
		if p == nil || !strings.HasSuffix(rel.Type, "/table") {
			continue
		}
		doc, err := b.parse(p)
		if err != nil {
			return err
		}
		v, _ := doc.Root().Attr("", "ref")
		t, ok := parseArea("x!" + v)
		if !ok || a.r1 != t.r1 || a.c1 < t.c1 || a.c1 > t.c2 {
			continue
		}
		var columns []markup.Node
		for n := range doc.Root().Descendants() {
			if n.LocalName() == "tableColumn" {
				columns = append(columns, n)
			}
		}
		if i := a.c1 - t.c1; i < len(columns) && text != "" {
			if err := columns[i].SetAttr("", "name", text); err != nil {
				return err
			}
			p.SetData(doc.Bytes())
		}
	}
	return nil
}

func (b *book) bytes() ([]byte, error) {
	for _, s := range b.sheets {
		if s.dirty {
			s.part.SetData(slices.Clone(s.doc.Bytes()))
		}
	}
	var out bytes.Buffer
	if _, err := b.pkg.WriteTo(&out); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
