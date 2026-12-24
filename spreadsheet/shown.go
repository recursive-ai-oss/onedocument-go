package spreadsheet

import (
	"context"
	"slices"
	"time"

	"recursiveai.org/go/onedocument/diag"
)

// Many programs write formulas without the results, which Excel computes when
// it opens the file. What is shown of such a workbook is read from a copy that
// holds the results, so that the workbook itself stays as it was.

// SetDisplayCalculation says how formulas without a stored value are computed
// when the workbook is shown: laid out as pages (to PDF, images and SVG),
// written as HTML, Markdown or delimited text, and by [Workbook.WriteText].
// Each call replaces what the one before said.
//
// Without it such a formula shows its result as [Workbook.Recalculate] would
// give it with no options, computed anew for each output. A stored value
// stands, however old, also where a missing one depends on it, and an empty
// text that is stored is a value. The workbook is not changed: [Cell.Value]
// still reads nothing there, and saving writes the formulas without values.
// [StoredValuesOnly] leaves them blank. The other options are those of a
// calculation, of which [Full] has no effect here; a time given to the layout
// of pages takes the place of [WithClock].
//
// A formula that cannot be computed, for one over a limit, is left blank and
// listed by [Workbook.Defects]; one that gives an error shows the error.
//
// It must not be called while the workbook is being read.
func (w *Workbook) SetDisplayCalculation(opts ...CalcOption) {
	w.display = slices.Clone(opts)
}

// StoredValuesOnly shows formulas without a stored value as blank cells. It is
// for [Workbook.SetDisplayCalculation]; a calculation ignores it.
func StoredValuesOnly() CalcOption {
	return calcOption(func(c *calcConfig) { c.storedOnly = true })
}

// maxReported bounds the formulas left blank that are listed one by one.
const maxReported = 100

// uncalculated reports whether a formula of the loaded sheet has no value.
// Rows without formulas cost one test each.
func (s *Sheet) uncalculated() bool {
	for i := range s.data.rows {
		r := &s.data.rows[i]
		for j, id := range r.formulas {
			if id != 0 && r.cells[j].kind == kEmpty {
				return true
			}
		}
	}
	return false
}

// shown returns the workbook to read what the named sheets show: w itself, or
// a copy for reading only when a formula of one of them has no value. blank is
// the number of formulas of those sheets that stay without one. now, unless
// zero, is the time volatile functions see.
func (w *Workbook) shown(ctx context.Context, names []string, now time.Time) (*Workbook, int, error) {
	var missing []*Sheet
	for _, name := range names {
		if s := w.Sheet(name); s != nil && s.kind == Worksheet && s.ok() && s.uncalculated() {
			missing = append(missing, s)
		}
	}
	if len(missing) == 0 {
		return w, 0, nil
	}
	opts := w.display
	if !now.IsZero() {
		opts = append(slices.Clip(opts), WithClock(func() time.Time { return now }))
	}
	cfg := newCalcConfig(opts)
	if cfg.storedOnly {
		return w, 0, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}

	view := w.view()
	st := &calcState{count: 1}
	if err := view.buildGraph(ctx, st, cfg.registry); err != nil {
		return nil, 0, err
	}
	r := view.newRun(ctx, st, cfg)
	r.stored = w.sheets
	var queue []int32
	for i := range st.nodes {
		if r.wants(int32(i)) {
			queue = append(queue, int32(i))
		}
	}
	if err := r.solve(queue); err != nil {
		return nil, 0, err
	}
	// Data tables are computed from their inputs, after the formulas.
	if !r.noTables && len(st.dataTables) > 0 {
		cells, err := r.fillDataTables()
		if err != nil {
			return nil, 0, err
		}
		if len(cells) > 0 {
			again := slices.DeleteFunc(r.closure(cells, nil), func(n int32) bool { return !r.wants(n) })
			if err := r.solve(again); err != nil {
				return nil, 0, err
			}
		}
	}

	// What the calculation found is told once, however often the workbook is
	// shown.
	tell := func(d diag.Defect) {
		if _, seen := w.reported.LoadOrStore([3]string{d.Code, d.Location.Sheet, d.Location.Cell}, true); !seen {
			w.log.Add(d)
		}
	}
	for _, d := range view.log.Defects() {
		tell(d)
	}
	blank := 0
	for _, s := range missing {
		v := view.Sheet(s.name)
		for i := range v.data.rows {
			row := &v.data.rows[i]
			for j, id := range row.formulas {
				if id == 0 || row.cells[j].kind != kEmpty {
					continue
				}
				if blank++; blank <= maxReported {
					tell(diag.Defect{Code: "calc.formula-not-calculated", Severity: diag.Dropped,
						Message:  "a formula without a stored value could not be calculated and is shown blank",
						Location: diag.Location{Sheet: s.name, Cell: Ref{int(row.num), int(row.cells[j].col)}.String()}})
				}
			}
		}
	}
	// What is found wrong while the copy is read is found in the workbook.
	view.log = w.log
	return view, blank, nil
}

// hasValue reports whether the workbook whose values stand has one in a cell.
func (r *run) hasValue(sheet int32, at Ref) bool {
	x, _ := r.stored[sheet].data.lookup(at)
	return x != nil && x.kind != kEmpty
}

// wants reports whether the run computes the node: in a calculation every one,
// and for showing those whose first cell has no value.
func (r *run) wants(n int32) bool {
	if r.stored == nil {
		return true
	}
	nd := &r.st.nodes[n]
	return !r.hasValue(nd.sheet, Ref{int(nd.row), int(nd.col)})
}

// view is a copy of the workbook that results can be written to. It shares the
// package and everything read from it, copies the cells of the sheets that have
// formulas without a value, and must not be changed or saved.
func (w *Workbook) view() *Workbook {
	v := &Workbook{protection: w.protection, pkg: w.pkg, lim: w.lim, log: diag.NewLog(w.lim.MaxDefects),
		book: w.book, format: w.format, dates: w.dates, key: w.key, path: w.path, origin: w.origin}
	v.written = w.written
	sst, styles, theme := w.strings(), w.Styles(), w.themeColors()
	props, propsErr := w.Properties()
	v.sstOnce.Do(func() { v.sst, v.sstErr = sst, w.sstErr })
	v.stylesOnce.Do(func() { v.styles = styles })
	v.themeOnce.Do(func() { v.theme = theme })
	v.propsOnce.Do(func() { v.props, v.propsErr = props, propsErr })
	v.sheets = make([]*Sheet, len(w.sheets))
	for i, s := range w.sheets {
		c := &Sheet{wb: v, node: s.node, name: s.name, id: s.id, state: s.state, kind: s.kind,
			relID: s.relID, part: s.part, key: s.key}
		v.sheets[i] = c
		if s.kind != Worksheet || s.Load() != nil {
			continue
		}
		tables := s.Tables()
		notes, notesErr := s.comments()
		c.once.Do(func() {
			c.frame, c.data, c.anchors, c.cols = s.frame, s.data, s.anchors, s.cols
			if s.uncalculated() {
				c.data = s.data.clone()
			}
			// A result written to the copy must not reach the package.
			c.dirty = true
			c.loaded.Store(true)
		})
		// The workbook has said what is wrong with the file.
		c.badString.Do(func() {})
		c.badStyle.Do(func() {})
		c.tablesOnce.Do(func() { c.tables = tables })
		if notesErr == nil {
			c.notesOnce.Do(func() { c.notes = notes })
		}
	}
	return v
}
