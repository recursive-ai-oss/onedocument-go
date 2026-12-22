package scrub

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// Tab is one entry of a workbook's sheet list.
type Tab struct {
	Node        markup.Node
	Name, State string
	ID          string    // the relationship id
	Part        *opc.Part // nil when the relationship leads nowhere
}

// Sheets lists the sheets of a workbook in order.
func (d *Doc) Sheets() []Tab {
	m := d.Pkg.MainPart()
	var out []Tab
	for _, n := range Find(d.Root(m).Child(NSS, "sheets"), NSS, "sheet") {
		id, _ := n.Attr(NSR, "id")
		out = append(out, Tab{n, Val(n, "name"), Val(n, "state"), id, d.Target(m, id)})
	}
	return out
}

// Range is a rectangle of cells, counted from 1 and inclusive.
type Range struct{ Col1, Row1, Col2, Row2 int }

// The largest column and row of a sheet (ECMA-376 Part 1, 18.3.1.73).
const (
	MaxCol = 16384
	MaxRow = 1048576
)

// Ref reads a cell, column or row reference; a part it does not have is 0.
func Ref(s string) (col, row int, ok bool) {
	s = strings.ReplaceAll(s, "$", "")
	i := 0
	for ; i < len(s) && col <= MaxCol; i++ {
		c := s[i] | 0x20
		if c < 'a' || c > 'z' {
			break
		}
		col = col*26 + int(c-'a'+1)
	}
	if i < len(s) {
		n, err := strconv.Atoi(s[i:])
		if err != nil || n < 1 || n > MaxRow {
			return 0, 0, false
		}
		row = n
	}
	return col, row, col <= MaxCol && (col > 0 || row > 0)
}

// ParseRange reads "B2", "A1:C3", "A:C" or "2:4".
func ParseRange(s string) (Range, bool) {
	a, b, two := strings.Cut(s, ":")
	if !two {
		b = a
	}
	c1, r1, ok1 := Ref(a)
	c2, r2, ok2 := Ref(b)
	if !ok1 || !ok2 {
		return Range{}, false
	}
	if c1 == 0 || c2 == 0 {
		c1, c2 = 1, MaxCol
	}
	if r1 == 0 || r2 == 0 {
		r1, r2 = 1, MaxRow
	}
	return Range{min(c1, c2), min(r1, r2), max(c1, c2), max(r1, r2)}, true
}

// Has reports whether the cell is in the range.
func (r Range) Has(col, row int) bool {
	return col >= r.Col1 && col <= r.Col2 && row >= r.Row1 && row <= r.Row2
}

// Overlaps reports whether two ranges share a cell.
func (r Range) Overlaps(o Range) bool {
	return r.Col1 <= o.Col2 && o.Col1 <= r.Col2 && r.Row1 <= o.Row2 && o.Row1 <= r.Row2
}

// Cell is a cell element with its position.
type Cell struct {
	Node     markup.Node
	Col, Row int
}

// Cells returns the cells of a worksheet. A row or cell without a reference
// follows the one before it (ECMA-376 Part 1, 18.3.1.4).
func (d *Doc) Cells(q *opc.Part) []Cell {
	var out []Cell
	row := 0
	for r := range d.Root(q).Child(NSS, "sheetData").Elements() {
		if _, n, ok := Ref(Val(r, "r")); ok {
			row = n
		} else {
			row++
		}
		col := 0
		for c := range r.Elements() {
			if n, _, ok := Ref(Val(c, "r")); ok {
				col = n
			} else {
				col++
			}
			out = append(out, Cell{c, col, row})
		}
	}
	return out
}

// Strings returns the items of the shared string table.
func (d *Doc) Strings() []markup.Node {
	var out []markup.Node
	if tables := d.Related(d.Pkg.MainPart(), "sharedStrings"); len(tables) > 0 {
		for n := range d.Root(tables[0]).Elements() {
			if n.LocalName() == "si" {
				out = append(out, n)
			}
		}
	}
	return out
}

// StringIndex returns the shared string a cell shows.
func StringIndex(c markup.Node) (int, bool) {
	if Val(c, "t") != "s" {
		return 0, false
	}
	i, err := strconv.Atoi(strings.TrimSpace(c.Child(NSS, "v").Text()))
	return i, err == nil && i >= 0
}

// StringUse counts the cells that show each shared string.
func (d *Doc) StringUse() map[int]int {
	use := map[int]int{}
	for _, s := range d.Sheets() {
		for _, c := range d.Cells(s.Part) {
			if i, ok := StringIndex(c.Node); ok {
				use[i]++
			}
		}
	}
	return use
}

// ShownText is the text of a string item without its phonetic reading.
func ShownText(si markup.Node) string {
	var b strings.Builder
	for _, t := range Find(si, NSS, "t") {
		if t.Parent().LocalName() != "rPh" {
			b.WriteString(t.Text())
		}
	}
	return b.String()
}

// EmptyString empties a shared string in place, so that the indexes of the
// others hold.
func EmptyString(si markup.Node) {
	for c := si.FirstChild(); !c.IsZero(); {
		next := c.Next()
		_ = c.Remove()
		c = next
	}
	_, _ = si.AppendXML("<" + Qualify(si, "t") + "/>")
}

// Qualify returns local with the prefix of n.
func Qualify(n markup.Node, local string) string {
	if p := n.Prefix(); p != "" {
		return p + ":" + local
	}
	return local
}

// ClearCell removes a cell's value and formula, keeping its style.
func ClearCell(c markup.Node) {
	for _, local := range []string{"f", "v", "is"} {
		if n := c.Child(NSS, local); !n.IsZero() {
			_ = n.Remove()
		}
	}
	c.RemoveAttr("", "t")
}

// DropCalcChain removes the calculation chain, which names cells that hold
// formulas and is rebuilt by the application.
func (d *Doc) DropCalcChain() {
	d.dropKind(d.Pkg.MainPart(), "calcChain")
}

func (d *Doc) dropKind(q *opc.Part, kind string) {
	rels := d.Rels(q)
	if rels == nil {
		return
	}
	var ids []string
	for r := range rels.All() {
		if RelType(r.Type) == kind {
			ids = append(ids, r.ID)
		}
	}
	for _, id := range ids {
		d.DropRel(q, id)
	}
}

// DropTitles removes the lists of sheet, slide and part titles from the
// extended properties, which would go on naming what has been removed.
func (d *Doc) DropTitles() {
	for _, q := range d.Related(nil, "extended-properties") {
		for n := range d.Root(q).Elements() {
			if l := n.LocalName(); l == "TitlesOfParts" || l == "HeadingPairs" {
				_ = n.Remove()
			}
		}
	}
}

// NSExcel is the namespace of the data of a note's box in the legacy drawing.
const NSExcel = "urn:schemas-microsoft-com:office:excel"

// DropNoteShapes removes the boxes of the accepted cell notes from a sheet's
// legacy drawing, and the drawing when nothing else is in it. Rows and
// columns are counted from 1.
func (d *Doc) DropNoteShapes(sheet *opc.Part, accept func(col, row int) bool) {
	rels := d.Rels(sheet)
	if rels == nil {
		return
	}
	var empty []string
	for rel := range rels.All() {
		if RelType(rel.Type) != "vmlDrawing" || rel.External {
			continue
		}
		root := d.Root(rels.Part(rel))
		shapes, removed := 0, 0
		for _, e := range Find(root, NSVML, "shape") {
			shapes++
			data := e.Child(NSExcel, "ClientData")
			if kind, _ := data.Attr("", "ObjectType"); kind != "Note" {
				continue
			}
			row, err1 := strconv.Atoi(strings.TrimSpace(data.Child(NSExcel, "Row").Text()))
			col, err2 := strconv.Atoi(strings.TrimSpace(data.Child(NSExcel, "Column").Text()))
			if err1 == nil && err2 == nil && accept(col+1, row+1) && e.Remove() == nil {
				removed++
			}
		}
		if removed > 0 && removed == shapes {
			empty = append(empty, rel.ID)
		}
	}
	for _, id := range empty {
		d.DropRel(sheet, id)
	}
}
