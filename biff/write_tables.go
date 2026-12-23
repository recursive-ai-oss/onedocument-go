package biff

import (
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/calc/tokens"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

// outTable is a table to be written ([MS-XLS] 2.4.114).
type outTable struct {
	id, sheet          int
	name               string
	at                 area
	headerRows, totals int
	columns            []string
	root               markup.Node
}

const (
	isfList        = 5  // the shared feature that is a table
	featureHead    = 12 // an FrtHeader or FrtRefHeaderU
	continuedBytes = MaxRecordData - featureHead
)

// totalsFunctions are the functions of a totals row, at the numbers of the
// ilta field ([MS-XLS] 2.5.113).
var totalsFunctions = []string{"none", "average", "count", "countNums", "max", "min", "sum", "stdDev", "var", "custom"}

// readTables reads the tables of the sheets before any formula is encoded,
// since formulas may name them.
func (e *exporter) readTables() error {
	used := map[int]bool{}
	for i, s := range e.sheets {
		if s.part == nil || s.root.IsZero() {
			continue
		}
		rels, err := s.part.Relationships()
		if err != nil {
			return err
		}
		for _, n := range children(child(s.root, "tableParts"), "tablePart") {
			rel, ok := rels.ByID(relID(n))
			if !ok || rels.Part(rel) == nil {
				e.lose("xls.table", s.name, "", "a table that cannot be found is not written")
				continue
			}
			root, err := e.parse(rels.Part(rel))
			if err != nil {
				return err
			}
			t := &outTable{sheet: i, root: root, name: attr(root, "displayName"),
				headerRows: min(max(attrInt(root, "headerRowCount", 1), 0), 1),
				totals:     min(max(attrInt(root, "totalsRowCount", 0), 0), 1)}
			for _, c := range children(child(root, "tableColumns"), "tableColumn") {
				t.columns = append(t.columns, unescape(attr(c, "name")))
			}
			at, ok := parseArea(attr(root, "ref"))
			switch {
			case !ok || at.r1 < 0 || at.c1 < 0 || at.r2 > maxRow || at.c2 > maxCol:
				e.lose("xls.table", s.name, "", "a table that reaches past the 65,536 rows or 256 columns of the format is written as its cells")
				continue
			case len(t.columns) != at.c2-at.c1+1 || t.name == "" || len(units(t.name, 256)) > 255:
				e.lose("xls.table", s.name, "", "a table without a name or with columns that do not fit its range is written as its cells")
				continue
			}
			t.at = at
			// An identifier is not zero and is given once.
			t.id = attrInt(root, "id", 0)
			for t.id <= 0 || t.id > 0x7FFFFFF || used[t.id] {
				t.id = len(used) + 1
				for used[t.id] {
					t.id++
				}
			}
			used[t.id] = true
			e.tables = append(e.tables, t)
		}
	}
	return nil
}

// tableNamed returns the table of a name; "" is the one that holds the cell
// whose formula is being encoded.
func (e *exporter) tableNamed(name string) *outTable {
	for _, t := range e.tables {
		if name == "" && !e.naming && t.sheet == e.current && t.at.holds(e.at[0], e.at[1]) ||
			name != "" && strings.EqualFold(t.name, name) {
			return t
		}
	}
	return nil
}

// IndexOfTable implements [tokens.Index].
func (e *exporter) IndexOfTable(name string) (int, []string, bool) {
	if t := e.tableNamed(name); t != nil {
		return t.id, t.columns, true
	}
	return 0, nil, false
}

// TableReference gives the cells a structured reference names, which is what
// a formula of this format holds instead: it has no token for the reference.
func (e *exporter) TableReference(n *calc.TableNode) (*calc.RefNode, bool) {
	t := e.tableNamed(n.Table)
	if t == nil {
		return nil, false
	}
	first, last := t.at.c1, t.at.c2
	if n.First != "" {
		column := func(name string) int {
			return slices.IndexFunc(t.columns, func(c string) bool { return strings.EqualFold(c, name) })
		}
		i := column(n.First)
		j := i
		if n.Last != "" {
			j = column(n.Last)
		}
		if i < 0 || j < 0 {
			return nil, false
		}
		first, last = t.at.c1+min(i, j), t.at.c1+max(i, j)
	}
	top, bottom := t.at.r1+t.headerRows, t.at.r2-t.totals
	thisRow := n.Items&calc.TableThisRow != 0
	switch {
	case n.Items&calc.TableAll != 0:
		top, bottom = t.at.r1, t.at.r2
	case thisRow:
		if e.naming || e.current != t.sheet || e.at[0] < top || e.at[0] > bottom {
			return nil, false
		}
		top, bottom = e.at[0], e.at[0]
	case n.Items != 0 && n.Items != calc.TableData:
		headers, totals := n.Items&calc.TableHeaders != 0, n.Items&calc.TableTotals != 0
		data := n.Items&calc.TableData != 0
		if headers && t.headerRows == 0 || totals && t.totals == 0 || headers && totals && !data {
			return nil, false
		}
		if !data {
			if headers {
				top, bottom = t.at.r1, t.at.r1
			} else {
				top, bottom = t.at.r2, t.at.r2
			}
		} else {
			if headers {
				top = t.at.r1
			}
			if totals {
				bottom = t.at.r2
			}
		}
	}
	if bottom < top {
		return nil, false
	}
	corner := func(row, col int) calc.CellRef {
		return calc.CellRef{Row: row + 1, Column: col + 1, AbsRow: !thisRow, AbsColumn: true}
	}
	ref := &calc.RefNode{Shape: calc.RefArea, From: corner(top, first), To: corner(bottom, last)}
	if top == bottom && first == last {
		ref.Shape, ref.To = calc.RefCell, calc.CellRef{}
	}
	if e.naming || e.current != t.sheet {
		ref.Sheet = calc.SheetSpec{First: e.sheets[t.sheet].name}
	}
	e.loss.Add("xls.table-reference", diag.Approximated, diag.Location{Sheet: e.sheets[t.sheet].name},
		"a structured reference is written as the cells it names")
	return ref, true
}

// tableRecords writes the tables of a sheet ([MS-XLS] 2.1.7.20.6, FEAT11).
func (e *exporter) tableRecords(r *records, sheet int) {
	var own []*outTable
	next := 1
	for _, t := range e.tables {
		next = max(next, t.id+1)
		if t.sheet == sheet {
			own = append(own, t)
		}
	}
	if len(own) == 0 {
		return
	}
	var head body
	future(&head, recFeatHdr11)
	head.u16(isfList)
	head.u8(1)
	head.u32(-1, -1, next)
	head.u16(0)
	r.put(recFeatHdr11, head)
	for _, t := range own {
		e.table(r, t)
	}
}

// future appends an FrtHeader ([MS-XLS] 2.5.135).
func future(b *body, typ int) {
	b.u16(typ, 0)
	b.zero(8)
}

// table writes the records of one table.
func (e *exporter) table(r *records, t *outTable) {
	sheet := e.sheets[t.sheet].name
	lose := func(what string) { e.lose("xls.table", sheet, "", what) }
	root := t.root
	if kind := attr(root, "tableType"); kind != "" && kind != "worksheet" {
		lose("the link of a table to its data source is not written")
	}
	for _, a := range [...]string{"headerRowDxfId", "dataDxfId", "totalsRowDxfId", "headerRowBorderDxfId",
		"tableBorderDxfId", "totalsRowBorderDxfId", "headerRowCellStyle", "dataCellStyle", "totalsRowCellStyle"} {
		if attr(root, a) != "" {
			lose("the formats a table holds for itself are not written; its cells keep theirs")
		}
	}
	filter := child(root, "autoFilter")
	filtered := t.headerRows == 1 && !filter.IsZero()
	if !child(root, "sortState").IsZero() || !child(filter, "sortState").IsZero() {
		lose("the sort order of a table is not written")
	}

	// The record that holds a totals label or formula, or a table without
	// headers, is Feature12 ([MS-XLS] 2.4.115).
	typ := recFeature11
	if t.headerRows == 0 {
		typ = recFeature12
	}
	criteria := map[int]body{}
	if filtered {
		for _, c := range e.filterColumns(filter, sheet) {
			if len(c) <= 2080 {
				criteria[int(le.Uint16(c))] = c
			} else {
				lose("filter criteria too long for a table are not written")
			}
		}
	}
	var fields body
	for i, c := range children(child(root, "tableColumns"), "tableColumn") {
		if attr(c, "dataDxfId") != "" || attr(c, "headerRowDxfId") != "" || attr(c, "totalsRowDxfId") != "" {
			lose("the formats a table holds for itself are not written; its cells keep theirs")
		}
		if !child(c, "calculatedColumnFormula").IsZero() {
			lose("the formula that fills new rows of a calculated column is not written; its cells keep theirs")
		}
		function := max(0, slices.Index(totalsFunctions, attr(c, "totalsRowFunction")))
		var formula body
		flags := 0
		if filtered {
			flags |= 1
		}
		if function == 9 {
			f := child(c, "totalsRowFormula")
			array := attrBool(f, "array", false)
			e.current = t.sheet
			rgce, extra, err := e.tokens(unescape(f.Text()), tokens.CellUse, t.at.r2, t.at.c1+i)
			if f.IsZero() || err != nil || len(extra) > 0 && !array {
				lose("a totals formula the format cannot express is not written; its cell keeps what was written for it")
				function = 0
			} else {
				flags |= 1 << 7
				formula.u16(len(rgce))
				formula.bytes(rgce)
				if array {
					flags |= 1 << 8
					formula.bytes(extra)
				}
				typ = recFeature12
			}
		}
		label := unescape(attr(c, "totalsRowLabel"))
		if function == 0 && label != "" {
			flags |= 1 << 10
			typ = recFeature12
		}
		caption := units(t.columns[i], 255)
		if len(caption) == 0 {
			caption = units("Column"+strconv.Itoa(i+1), 255)
		}
		fields.u32(i+1, 0, 0, function, 0, -1, flags, 0, -1)
		fields.long(strconv.Itoa(i + 1))
		fields.u16(len(caption))
		fields.flagged(caption)
		if filtered {
			fields.u32(len(criteria[i]))
			fields.u16(0)
			fields.bytes(criteria[i])
		}
		fields.bytes(formula)
		if flags&(1<<10) != 0 {
			u := units(label, 32767)
			fields.u16(len(u))
			fields.flagged(u)
		}
		if t.headerRows == 0 {
			fields.u32(0) // no format of its own for the header there is not
		}
	}

	ref := func(b *body) { b.u16(t.at.r1, t.at.r2, t.at.c1, t.at.c2) }
	var b body
	b.u16(typ, 1)
	ref(&b)
	b.u16(isfList)
	b.u8(0)
	b.u32(0)
	b.u16(1)
	b.u32(0)
	b.u16(0)
	ref(&b)
	// TableFeatureType ([MS-XLS] 2.5.266): the version of the application, the
	// identifier as text, and what the table has.
	flags := 0xB<<16 | 1<<20
	if filtered {
		flags |= 1<<1 | 1<<2 | 1<<11
	}
	if t.totals > 0 || attrBool(root, "totalsRowShown", true) {
		flags |= 1 << 6
	}
	b.u32(0, t.id, t.headerRows, t.totals, len(t.columns)+1, 64, 0, flags, 0, 0, 0, 0)
	b.zero(16)
	b.long(t.name)
	b.u16(len(t.columns))
	b.long(strconv.Itoa(t.id))
	b.bytes(fields)
	putFeature(r, uint16(typ), b)

	list := func(kind int, data func(*body)) {
		var b body
		future(&b, recList12)
		b.u16(kind)
		b.u32(t.id)
		data(&b)
		r.put(recList12, b)
	}
	// No block formats of its own, the style, and the comment.
	list(0, func(b *body) { b.u32(0, -1, 0, -1, 0, -1, 0, 0, 0) })
	if info := child(root, "tableStyleInfo"); attr(info, "name") != "" {
		if name := attr(info, "name"); !builtinTableStyle(name) {
			lose("a table style of the workbook's own is not written")
		} else {
			shown := 0
			for i, a := range [...]string{"showFirstColumn", "showLastColumn", "showRowStripes", "showColumnStripes"} {
				if attrBool(info, a, false) {
					shown |= 1 << i
				}
			}
			list(1, func(b *body) {
				b.u16(shown)
				b.long(name)
			})
		}
	}
	list(2, func(b *body) {
		b.long("")
		b.long(unescape(attr(root, "comment")))
	})
}

// putFeature writes a table's record, continued in ContinueFrt11 records
// ([MS-XLS] 2.4.61).
func putFeature(r *records, typ uint16, data []byte) {
	n := min(len(data), MaxRecordData)
	r.put(typ, data[:n])
	for data = data[n:]; len(data) > 0; data = data[n:] {
		n = min(len(data), continuedBytes)
		var b body
		future(&b, recContinueFrt11)
		b.bytes(data[:n])
		r.put(recContinueFrt11, b)
	}
}

// builtinTableStyle reports whether a name is that of a table style every
// workbook has (ECMA-376 Part 1, annex G).
func builtinTableStyle(name string) bool {
	for prefix, count := range map[string]int{"TableStyleLight": 21, "TableStyleMedium": 28, "TableStyleDark": 11} {
		if rest, ok := strings.CutPrefix(name, prefix); ok {
			n, err := strconv.Atoi(rest)
			return err == nil && n >= 1 && n <= count
		}
	}
	return false
}
