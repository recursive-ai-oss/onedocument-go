package spreadsheet

// SetDataTableFormula makes fill the results of a what-if data table (ECMA-376
// Part 1, 18.3.1.40), as Excel's TABLE() does; the cell must be its top left
// corner and has to leave a row above and a column to the left for the
// formulas and the values tried.
//
// rowInput is the cell the values in the row above the table are put into, and
// columnInput the cell the values in the column to its left are put into. One
// of them may be the zero Ref, for a table of one variable. The results are
// computed by [Workbook.Recalculate], and by Excel when it opens the file.
func (c Cell) SetDataTableFormula(fill Range, rowInput, columnInput Ref) error {
	if c.s == nil {
		return c.missing()
	}
	bad := func(msg string) error { return invalid("xlsx.data-table", msg) }
	if !fill.Valid() || fill.From != c.ref || fill.From.Row < 2 || fill.From.Column < 2 {
		return bad("the table must start at the cell, below the first row and right of the first column")
	}
	if (fill.To.Row-fill.From.Row+1)*(fill.To.Column-fill.From.Column+1) > maxTableCells {
		return bad("the table has too many cells")
	}
	var inputs [2]Ref
	for i, in := range [2]Ref{rowInput, columnInput} {
		if in == (Ref{}) {
			continue
		}
		if !in.Valid() || fill.Contains(in) {
			return bad("an input cell must be a cell outside the table")
		}
		inputs[i] = in
	}
	row, column := inputs[0], inputs[1]
	var attrs string
	switch {
	case row != (Ref{}) && column != (Ref{}):
		attrs = ` dt2D="1" dtr="1" r1="` + row.String() + `" r2="` + column.String() + `"`
	case row != (Ref{}):
		attrs = ` dt2D="0" dtr="1" r1="` + row.String() + `"`
	case column != (Ref{}):
		attrs = ` dt2D="0" dtr="0" r1="` + column.String() + `"`
	default:
		return bad("a data table needs an input cell")
	}
	return c.setFormula(formula{si: -1, kind: DataTableFormula, ref: fill.stored(), attrs: attrs}, c.ref)
}

// inputs fills in the input cells of a data table from the attributes of its
// formula. A deleted or unreadable one stays zero.
func (f *Formula) inputs(attrs string) {
	var r1, r2 Ref
	var twoD, byRow bool
	rawAttrs([]byte("<f"+attrs+">"), func(name, value, _ []byte) {
		switch v := unescape(value); string(name) {
		case "dt2D":
			twoD = isTrue(v)
		case "dtr":
			byRow = isTrue(v)
		case "r1":
			r1, _ = ParseRef(v)
		case "r2":
			r2, _ = ParseRef(v)
		}
	})
	if hasTrue(attrs, "del1") {
		r1 = Ref{}
	}
	if hasTrue(attrs, "del2") {
		r2 = Ref{}
	}
	switch {
	case twoD:
		f.RowInput, f.ColumnInput = r1, r2
	case byRow:
		f.RowInput = r1
	default:
		f.ColumnInput = r1
	}
}
