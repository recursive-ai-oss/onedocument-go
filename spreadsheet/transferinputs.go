package spreadsheet

// The input cells of a data table are references of its formula (ECMA-376
// Part 1, 18.3.1.40, r1 and r2), written without a sheet name and relative. So
// they follow Excel's rule for references: a moved cell is still referred to
// where it went, a copied formula refers to cells as far away as it did, and a
// reference to a cell that is written over by a move is lost.

// input gives the input cell in of a data table of sheet host after the
// transfer: moving says that the table is among the cells taken. kept is false for an input that is lost, and apart
// says that the table and its input would end up on different sheets.
func (m *transfer) input(host *Sheet, moving bool, in Ref) (to Ref, kept, apart bool) {
	offset := Ref{in.Row + m.dRow, in.Column + m.dCol}
	if !m.cut {
		return offset, offset.Valid(), false
	}
	table := host
	if moving {
		table = m.dst
	}
	switch {
	case host == m.src && m.from.Contains(in):
		return offset, true, table != m.dst
	case host == m.dst && m.to.Contains(in):
		return Ref{}, false, false
	}
	return in, true, table != host
}

// dataTables calls visit for the data tables of the two sheets of the transfer
// that are not written over, with the formula of each and where it will be.
func (m *transfer) dataTables(visit func(s *Sheet, r *row, i int, f formula, moving bool, fill Range)) {
	sheets := []*Sheet{m.src}
	if !m.same() {
		sheets = append(sheets, m.dst)
	}
	for _, s := range sheets {
		for _, a := range s.data.arrays {
			r := s.data.row(a.From.Row)
			if r == nil {
				continue
			}
			i, ok := r.find(a.From.Column)
			if !ok || r.formulaAt(i) == 0 {
				continue
			}
			f := s.data.formula(r.formulaAt(i))
			if f.kind != DataTableFormula {
				continue
			}
			switch {
			case s == m.src && within(m.from, a):
				visit(s, r, i, f, true, m.offset(a))
			case s != m.dst || !m.to.Contains(a.From):
				visit(s, r, i, f, false, a)
			}
		}
	}
}

// checkDataTables refuses a transfer that a data table cannot follow.
func (m *transfer) checkDataTables() (err error) {
	m.dataTables(func(s *Sheet, _ *row, _ int, f formula, moving bool, fill Range) {
		if !moving && !m.cut {
			return
		}
		if moving && (fill.From.Row < 2 || fill.From.Column < 2) {
			err = invalid("xlsx.data-table-place", "a data table needs a row above it and a column to its left")
		}
		rewriteInputs(f.attrs, func(in Ref) (Ref, bool) {
			to, kept, apart := m.input(s, moving, in)
			if apart {
				err = invalid("xlsx.data-table-input", "a data table takes its input cells from its own sheet: move them together")
			}
			return to, kept
		})
	})
	return err
}

// followInputs points the data tables that stay where they are at the input
// cells that a move takes elsewhere or writes over.
func (m *transfer) followInputs() {
	m.dataTables(func(s *Sheet, r *row, i int, f formula, moving bool, _ Range) {
		if moving {
			return
		}
		attrs := rewriteInputs(f.attrs, func(in Ref) (Ref, bool) {
			to, kept, _ := m.input(s, false, in)
			return to, kept
		})
		if attrs != f.attrs {
			f.attrs = attrs
			r.setFormula(i, s.data.intern(f))
			s.changed()
		}
	})
}
