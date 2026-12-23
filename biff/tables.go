package biff

import (
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/calc/tokens"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// readTable is a table of a sheet ([MS-XLS] 2.5.266).
type readTable struct {
	id                 int
	at                 area
	name               string
	headerRows, totals int
	totalsShown        bool
	filtered           bool
	columns            []readColumn
	style              string
	shown              int // the List12 flags of the style
	comment            string
}

type readColumn struct {
	name, label, formula, filter string
	function                     int
	array                        bool
}

// feature gathers the data of a table's record, which ContinueFrt11 records
// may go on with.
func (sb *sheetBuilder) feature(typ uint16, f *fields) {
	switch typ {
	case recFeature11, recFeature12:
		sb.endFeature()
		sb.pending = slices.Clone(f.rest())
	case recContinueFrt11:
		f.skip(featureHead)
		if sb.pending != nil {
			sb.pending = append(sb.pending, f.rest()...)
		}
	case recList12:
		sb.endFeature()
		f.skip(featureHead)
		kind, id := f.u16(), f.u32()
		i := slices.IndexFunc(sb.s.tables, func(t *readTable) bool { return t.id == id })
		if i < 0 {
			return
		}
		switch t := sb.s.tables[i]; kind {
		case 1:
			shown := f.u16()
			if name := f.noCch(f.u16()); !f.bad {
				t.shown, t.style = shown, name
			}
		case 2:
			name := f.noCch(f.u16())
			comment := f.noCch(f.u16())
			if !f.bad {
				if name != "" {
					t.name = name
				}
				t.comment = comment
			}
		}
	}
}

// endFeature reads the table whose record has been gathered.
func (sb *sheetBuilder) endFeature() {
	data := sb.pending
	if data == nil {
		return
	}
	sb.pending = nil
	b := sb.b
	bad := func() { b.defect("xls.table-invalid", "a table that cannot be read is left as its cells") }
	f := &fields{b: data}
	f.skip(featureHead)
	if f.u16() != isfList {
		return
	}
	f.skip(5)
	refs := f.u16()
	f.skip(6)
	if refs < 1 {
		bad()
		return
	}
	t := &readTable{}
	t.at.r1, t.at.r2, t.at.c1, t.at.c2 = f.u16(), f.u16(), f.u16(), f.u16()
	f.skip(8 * (refs - 1))
	source := f.u32()
	t.id = f.u32()
	header, totals := f.u32(), f.u32()
	f.skip(12)
	flags := f.u32()
	f.skip(32)
	if source != 0 {
		b.lose("xls.table-source", "a table linked to a data source is left as its cells")
		return
	}
	t.headerRows, t.totals = min(header, 1), min(totals, 1)
	t.totalsShown, t.filtered = flags&(1<<6) != 0, flags&(1<<1) != 0
	t.name = f.noCch(f.u16())
	count := f.u16()
	if flags&(1<<14) != 0 {
		f.noCch(f.u16())
	}
	if flags&(1<<20) != 0 {
		f.noCch(f.u16())
	}
	if f.bad || count < 1 || count > maxCol+1 || t.at.r2 < t.at.r1 || t.at.c2 > maxCol || count != t.at.c2-t.at.c1+1 {
		bad()
		return
	}
	for i := range count {
		f.skip(12) // the identifier and the types of a data source
		c := readColumn{function: f.u32()}
		aggregate := f.u32()
		f.skip(4)
		options := f.u32()
		insert := f.u32()
		f.skip(4)
		f.noCch(f.u16()) // the name in the data source
		c.name = f.noCch(f.u16())
		f.skip(aggregate)
		f.skip(insert)
		if t.filtered {
			size := f.u32()
			f.skip(2)
			if size > 0 && size <= f.left() {
				c.filter = b.filterColumn(&fields{b: f.take(size)})
			} else {
				f.skip(size)
			}
		}
		// Mappings, formulas and links of a data source have no place in a
		// table of cells.
		if options&(1<<2|1<<3) != 0 {
			bad()
			return
		}
		if options&(1<<7) != 0 {
			rgce := f.take(f.u16())
			c.array = options&(1<<8) != 0
			text, err := b.text(rgce, nil, tokens.CellUse, calc.Cell{Row: t.at.r2 + 1, Column: t.at.c1 + i + 1})
			if err != nil {
				bad()
				return
			}
			c.formula = text
		}
		if options&(1<<10) != 0 {
			c.label = f.noCch(f.u16())
		}
		if header == 0 {
			f.skip(f.u32())
			if options&(1<<9) != 0 {
				f.noCch(f.u16())
			}
		}
		if f.bad {
			bad()
			return
		}
		t.columns = append(t.columns, c)
	}
	sb.s.tables = append(sb.s.tables, t)
}

// tableParts writes the parts of the tables of a sheet. taken holds the names
// that are in use, in lower case, and next the last identifier given.
func (b *book) tableParts(s *sheet, taken map[string]bool, next *int) [][]byte {
	var out [][]byte
	var held []area
	for _, t := range s.tables {
		key := strings.ToLower(t.name)
		overlap := slices.ContainsFunc(held, func(a area) bool {
			return a.r1 <= t.at.r2 && t.at.r1 <= a.r2 && a.c1 <= t.at.c2 && t.at.c1 <= a.c2
		})
		if !validName(t.name) || taken[key] || overlap {
			b.defect("xls.table-invalid", "a table that cannot be read is left as its cells")
			continue
		}
		taken[key], held = true, append(held, t.at)
		*next++
		ref := func(r2 int) string {
			return spreadsheet.Cells(spreadsheet.Ref{Row: t.at.r1 + 1, Column: t.at.c1 + 1}, spreadsheet.Ref{Row: r2 + 1, Column: t.at.c2 + 1}).String()
		}
		header, totals, shown := "", "", ""
		if t.headerRows == 0 {
			header = "0"
		}
		if t.totals == 1 {
			totals = "1"
		} else if !t.totalsShown {
			shown = "0"
		}
		w := newXML("table", "id", itoa(*next), "name", t.name, "displayName", t.name, "comment", t.comment,
			"ref", ref(t.at.r2), "headerRowCount", header, "totalsRowCount", totals, "totalsRowShown", shown)
		if t.filtered && t.headerRows == 1 && t.at.r2-t.totals >= t.at.r1 {
			w.open("autoFilter", "ref", ref(t.at.r2-t.totals))
			for _, c := range t.columns {
				w.b = append(w.b, c.filter...)
			}
			w.close("autoFilter")
		}
		w.open("tableColumns", "count", itoa(len(t.columns)))
		names := map[string]bool{}
		for i, c := range t.columns {
			name := c.name
			for n := i + 1; name == "" || names[strings.ToLower(name)]; n++ {
				name = "Column" + itoa(n)
			}
			names[strings.ToLower(name)] = true
			function := ""
			if c.function > 0 && c.function < len(totalsFunctions) {
				function = totalsFunctions[c.function]
			}
			if c.formula != "" {
				function = "custom"
			} else if function == "custom" {
				function = ""
			}
			attrs := []string{"id", itoa(i + 1), "name", name, "totalsRowFunction", function, "totalsRowLabel", c.label}
			if c.formula == "" {
				w.empty("tableColumn", attrs...)
				continue
			}
			w.open("tableColumn", attrs...)
			w.elem("totalsRowFormula", c.formula, "array", flag(c.array))
			w.close("tableColumn")
		}
		w.close("tableColumns")
		if t.style != "" {
			bit := func(i int) string {
				if t.shown&(1<<i) != 0 {
					return "1"
				}
				return "0"
			}
			w.empty("tableStyleInfo", "name", t.style, "showFirstColumn", bit(0), "showLastColumn", bit(1),
				"showRowStripes", bit(2), "showColumnStripes", bit(3))
		}
		w.close("table")
		out = append(out, w.b)
	}
	return out
}
