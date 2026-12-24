package spreadsheet

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/depgraph"
	"recursiveai.org/go/onedocument/numfmt"
)

// run is one calculation.
type run struct {
	w        *Workbook
	ctx      context.Context
	st       *calcState
	cfg      calcConfig
	report   Recalculation
	sheets   []*Sheet
	byName   map[string]int32
	index    map[*Sheet]int32
	done     []bool
	settings Calculation
	noTables bool // the workbook leaves data tables alone
	links    *linkSet
	// reshaped is set when a spilled result changes its range.
	reshaped bool
	iterated map[int32]bool // formulas computed by iteration
	filled   int            // cells filled by arrays and spills
	held     atomic.Int64   // cells of the large results waiting to be stored
	formats  sync.Map       // of number format codes, for precision as displayed
	// kept holds, by cell, the service function for want of which the cell
	// kept its value.
	kept map[nodeKey]string
	// stored, when only formulas without a value are computed, is the workbook
	// whose values stand, sheet by sheet.
	stored []*Sheet
}

func (w *Workbook) newRun(ctx context.Context, st *calcState, cfg calcConfig) *run {
	r := &run{w: w, ctx: ctx, st: st, cfg: cfg, sheets: w.sheets, settings: w.Calculation(),
		byName: map[string]int32{}, index: map[*Sheet]int32{}, done: make([]bool, len(st.nodes))}
	for i, s := range w.sheets {
		r.byName[strings.ToLower(s.name)] = int32(i)
		r.index[s] = int32(i)
	}
	r.noTables = attr(w.book.root().Child(nsMain, "calcPr"), "calcMode") == "autoNoTable"
	r.links = w.openLinks(ctx, cfg)
	return r
}

// evaluation is what computing one formula gave.
type evaluation struct {
	value calc.Value
	// reads is what was read that the formula's text does not show; for
	// circles, everything that was read.
	reads []depgraph.Rect
	// every is all that was read, when the host noted all.
	every    []depgraph.Rect
	volatile bool
	// early is set when the formula read one not computed yet.
	early bool
	// unserved names a function called whose service was not provided.
	unserved string
	err      error
	// dropped is set when value was too large to keep until it is stored,
	// and is to be computed again then.
	dropped bool
	// refused is set when a spill is larger than what may still be filled.
	refused bool
}

// host is the workbook as one worker's formulas see it. It notes what they
// read.
type host struct {
	*Resolver
	r *run
	// all asks for every read to be noted, not only those the formula's text
	// does not show.
	all      bool
	covered  []depgraph.Rect
	reads    []depgraph.Rect
	volatile bool
	external []calc.Area
	unserved string // the first function the formula found no service for
	// overlay holds values that stand in for stored ones, in data tables and
	// Goal Seek.
	overlay map[nodeKey]calc.Value
	inputs  []nodeKey // the overlaid cells that may not be stored
}

var (
	_ calc.Observer         = (*host)(nil)
	_ calc.ServiceResolver  = (*host)(nil)
	_ calc.ExternalResolver = (*host)(nil)
)

// maxNoted is how many rectangles are noted before they are merged into one
// for each sheet.
const maxNoted = 256

// Read implements calc.Observer.
func (h *host) Read(_ calc.Cell, a calc.Area) {
	if a.Book != "" {
		h.external = append(h.external, a)
		return
	}
	sheet, ok := h.r.byName[strings.ToLower(a.Sheet)]
	if !ok {
		return
	}
	rect := depgraph.Rect{Sheet: sheet, Row1: int32(a.Row1), Row2: int32(a.Row2), Col1: uint16(a.Column1), Col2: uint16(a.Column2)}
	if !h.all {
		for _, c := range h.covered {
			if c.Contains(rect) {
				return
			}
		}
	}
	if n := len(h.reads); n > 0 && h.reads[n-1].Contains(rect) {
		return
	}
	h.reads = append(h.reads, rect)
	if len(h.reads) >= maxNoted {
		h.reads = boundingBoxes(h.reads)
	}
}

func boundingBoxes(list []depgraph.Rect) []depgraph.Rect {
	var out []depgraph.Rect
	for _, a := range list {
		i := slices.IndexFunc(out, func(b depgraph.Rect) bool { return b.Sheet == a.Sheet })
		if i < 0 {
			out = append(out, a)
			continue
		}
		b := &out[i]
		b.Row1, b.Row2 = min(b.Row1, a.Row1), max(b.Row2, a.Row2)
		b.Col1, b.Col2 = min(b.Col1, a.Col1), max(b.Col2, a.Col2)
	}
	return out
}

// Volatile implements calc.Observer.
func (h *host) Volatile(calc.Cell) { h.volatile = true }

// Service implements calc.ServiceResolver.
func (h *host) Service(at calc.Cell, name string, args []calc.Value) (calc.Value, bool) {
	if s := h.r.cfg.services; s != nil {
		if v, ok := s.Service(at, name, args); ok {
			return v, true
		}
	}
	if h.unserved == "" {
		h.unserved = name
	}
	return calc.Value{}, false
}

// External implements calc.ExternalResolver.
func (h *host) External(book string) (calc.Resolver, bool) { return h.r.links.resolver(book) }

// PivotData implements calc.PivotResolver. The formula depends on the whole
// of the pivot table it asks, not only on the cell it names.
func (h *host) PivotData(at calc.Cell, table calc.Area, field string, items []calc.PivotItem) (calc.Value, bool) {
	v, covered, ok := h.Resolver.pivotData(table, field, items)
	if covered.Sheet != "" {
		h.Read(at, covered)
	}
	return v, ok
}

// adjust gives the value a formula sees in a cell.
func (h *host) adjust(sheet int32, row, col int, v calc.Value) calc.Value {
	if h.overlay != nil {
		if o, ok := h.overlay[nodeKey{sheet, int32(row), uint16(col)}]; ok {
			return o
		}
	}
	if h.r.settings.PrecisionAsDisplayed && v.Kind() == calc.KindNumber {
		return calc.NumberValue(h.r.displayed(h.r.sheets[sheet], Ref{row, col}, v.Num()))
	}
	return v
}

func (h *host) plain() bool { return h.overlay == nil && !h.r.settings.PrecisionAsDisplayed }

// Cell implements calc.Resolver.
func (h *host) Cell(c calc.Cell) calc.Value {
	v := h.Resolver.Cell(c)
	if h.plain() {
		return v
	}
	sheet, ok := h.r.byName[strings.ToLower(c.Sheet)]
	if !ok {
		return v
	}
	return h.adjust(sheet, c.Row, c.Column, v)
}

// Cells implements calc.Resolver.
func (h *host) Cells(a calc.Area, visit func(row, col int, v calc.Value) bool) {
	sheet, ok := h.r.byName[strings.ToLower(a.Sheet)]
	if h.plain() || !ok {
		h.Resolver.Cells(a, visit)
		return
	}
	// Inputs tried in cells that are not stored come in their places.
	var added []nodeKey
	for _, k := range h.inputs {
		if k.sheet == sheet && a.Contains(int(k.row), int(k.col)) {
			if x, _ := h.r.sheets[sheet].data.lookup(Ref{int(k.row), int(k.col)}); x == nil || x.kind == kEmpty {
				added = append(added, k)
			}
		}
	}
	slices.SortFunc(added, func(a, b nodeKey) int { return cmp.Or(cmp.Compare(a.row, b.row), cmp.Compare(a.col, b.col)) })
	stopped := false
	emit := func(row, col int, v calc.Value) bool {
		stopped = !v.IsBlank() && !visit(row, col, v)
		return !stopped
	}
	before := func(row, col int) bool {
		for len(added) > 0 && (int(added[0].row) < row || int(added[0].row) == row && int(added[0].col) < col) {
			k := added[0]
			added = added[1:]
			if !emit(int(k.row), int(k.col), h.overlay[k]) {
				return false
			}
		}
		return true
	}
	h.Resolver.Cells(a, func(row, col int, v calc.Value) bool {
		return before(row, col) && emit(row, col, h.adjust(sheet, row, col, v))
	})
	if !stopped {
		before(MaxRows+1, 0)
	}
}

// LookupCache implements calc.LookupCacher. Indexes are not kept over values
// that are not the stored ones.
func (h *host) LookupCache() *calc.LookupCache {
	if h.plain() {
		return h.Resolver.LookupCache()
	}
	return nil
}

// displayed rounds a number to what its cell's format shows (ECMA-376 Part 1,
// 18.2.2, fullPrecision).
func (r *run) displayed(s *Sheet, at Ref, v float64) float64 {
	c := Cell{s: s, ref: at}
	var index uint32
	if x, _ := s.data.lookup(at); x != nil {
		index = x.style
	} else {
		index = c.inheritedStyle()
	}
	code := r.w.Styles().Style(int(index)).NumberFormat
	if code == "" {
		return v
	}
	cached, ok := r.formats.Load(code)
	if !ok {
		f, err := numfmt.Parse(code)
		if err == nil {
			switch f.Category() {
			case numfmt.CategoryGeneral, numfmt.CategoryDate, numfmt.CategoryTime, numfmt.CategoryDateTime,
				numfmt.CategoryText, numfmt.CategoryFraction:
				f = nil
			}
		}
		cached, _ = r.formats.LoadOrStore(code, f)
	}
	f, _ := cached.(*numfmt.Format)
	if f == nil {
		return v
	}
	text, _ := f.FormatNumber(v, numfmt.Options{})
	if n, ok := calc.ParseNumber(strings.TrimSpace(text), calc.NumberContext{Now: r.cfg.clock()}); ok {
		return n
	}
	return v
}

// worker computes formulas; each goroutine has its own.
type worker struct {
	r              *run
	host           *host
	plain, arrayed *calc.Evaluator
}

func (r *run) worker() *worker {
	h := &host{Resolver: r.w.Resolver(), r: r}
	opts := []calc.EvalOption{calc.WithClock(r.cfg.clock), calc.WithRandomSeed(r.cfg.seed ^ (r.st.count * 0x9e3779b97f4a7c15))}
	if r.cfg.registry != nil {
		opts = append(opts, calc.WithFunctions(r.cfg.registry))
	}
	if r.cfg.locale != nil {
		opts = append(opts, calc.WithLocale(r.cfg.locale))
	}
	opts = append(opts, calc.WithMaxRecursion(r.w.lim.Recursion(calc.DefaultMaxRecursion)))
	if r.w.dates == numfmt.Date1904 {
		opts = append(opts, calc.WithDate1904())
	}
	return &worker{r: r, host: h, arrayed: calc.NewEvaluator(h, opts...),
		plain: calc.NewEvaluator(h, append(opts, calc.WithImplicitIntersection())...)}
}

// merge takes over what a worker noted for the run as a whole.
func (r *run) merge(w *worker) error {
	r.links.note(w.host.external)
	w.host.external = nil
	return r.ctx.Err()
}

// eval computes the node's formula without storing anything.
func (w *worker) eval(n int32) evaluation {
	r := w.r
	nd := &r.st.nodes[n]
	t := r.st.tmpls[nd.tmpl]
	at := calc.Cell{Sheet: r.sheets[nd.sheet].name, Row: int(nd.row), Column: int(nd.col)}
	h := w.host
	h.reads, h.volatile, h.covered = nil, false, h.covered[:0]
	h.unserved = ""
	if !h.all {
		r.static(nd, func(rect depgraph.Rect) { h.covered = append(h.covered, rect) })
	}
	ev := w.arrayed
	if t.class == plainFormula {
		ev = w.plain
	}
	v, err := ev.EvalShifted(r.ctx, t.formula, at, int(nd.row)-t.origin.Row, int(nd.col)-t.origin.Column)
	res := evaluation{value: v, reads: h.reads, volatile: h.volatile, unserved: h.unserved, err: err}
	// The formulas of a group wait for one another before their results are
	// stored, so many large arrays would be held at once. Past a bound they
	// are computed a second time instead, one by one, as they are stored.
	if a := v.Array(); a != nil {
		if t.class == plainFormula {
			res.value = a.At(0, 0)
		} else if cells := a.Rows() * a.Columns(); t.class == dynamicFormula && cells > max(1, maxFilled-r.filled) {
			// It will have no room whatever else is stored first, so its
			// values are not needed.
			res.value, res.refused = calc.Value{}, true
		} else if cells > largeResult && r.held.Add(int64(cells)) > maxHeld {
			res.value, res.dropped = calc.Value{}, true
		}
	}
	if h.all && len(r.st.nodes) > 0 {
		r.static(nd, func(rect depgraph.Rect) { h.covered = append(h.covered, rect) })
		res.every, res.reads = h.reads, nil
		for _, rect := range h.reads {
			if !slices.ContainsFunc(h.covered, func(c depgraph.Rect) bool { return c.Contains(rect) }) {
				res.reads = append(res.reads, rect)
			}
		}
	}
	return res
}

// compute evaluates formulas that do not read each other, on several
// goroutines when there are enough of them.
func (r *run) compute(group []int32) ([]evaluation, error) {
	results := make([]evaluation, len(group))
	workers := min(r.cfg.workers, len(group))
	// A few formulas are shared too when they read much, one at a time.
	few := len(group) < parallelFrom
	if workers <= 1 || few && !r.heavy(group) {
		w := r.worker()
		for i, n := range group {
			if r.ctx.Err() != nil {
				break
			}
			results[i] = w.eval(n)
		}
		return results, r.merge(w)
	}
	var (
		next    atomic.Int64
		wg      sync.WaitGroup
		panics  = make([]any, workers)
		members = make([]*worker, workers)
	)
	for i := range members {
		members[i] = r.worker()
		wg.Add(1)
		go func() {
			defer wg.Done()
			// A panic of a caller's function reaches the caller.
			defer func() { panics[i] = recover() }()
			chunk := 16
			if few {
				chunk = 1
			}
			for r.ctx.Err() == nil {
				end := int(next.Add(int64(chunk)))
				if end-chunk >= len(group) {
					return
				}
				for k := end - chunk; k < min(end, len(group)); k++ {
					results[k] = members[i].eval(group[k])
				}
			}
		}()
	}
	wg.Wait()
	for i, w := range members {
		if panics[i] != nil {
			panic(panics[i])
		}
		if err := r.merge(w); err != nil {
			return nil, err
		}
	}
	return results, nil
}

// heavy reports whether at least two formulas of a group each read many
// cells, so that they are worth computing side by side.
func (r *run) heavy(group []int32) bool {
	if len(group) < 2 {
		return false
	}
	large := 0
	for _, n := range group {
		cells := 0
		r.static(&r.st.nodes[n], func(rect depgraph.Rect) {
			cells += int(rect.Row2-rect.Row1+1) * (int(rect.Col2) - int(rect.Col1) + 1)
		})
		if cells >= heavyFrom {
			if large++; large == 2 {
				return true
			}
		}
	}
	return false
}

// remember keeps what a computation showed about the formula's reads.
func (r *run) remember(n int32, res *evaluation) {
	st := r.st
	k := st.nodes[n].key()
	if !slices.Equal(st.extras[k], res.reads) {
		if len(res.reads) == 0 {
			delete(st.extras, k)
		} else {
			if st.extras == nil {
				st.extras = map[nodeKey][]depgraph.Rect{}
			}
			st.extras[k] = res.reads
		}
		st.readIndex = nil
	}
	setFlag(&st.volatile, k, res.volatile)
}

func setFlag(m *map[nodeKey]bool, k nodeKey, on bool) {
	switch {
	case !on:
		delete(*m, k)
	case *m == nil:
		*m = map[nodeKey]bool{k: true}
	default:
		(*m)[k] = true
	}
}

func (r *run) defect(code string, n int32, msg string) {
	nd := &r.st.nodes[n]
	r.w.log.Add(diag.Defect{Code: code, Severity: diag.Repaired, Message: msg,
		Location: diag.Location{Sheet: r.sheets[nd.sheet].name, Cell: Ref{int(nd.row), int(nd.col)}.String()}})
}

// commit stores a result. It returns the cells a spilled result newly fills.
func (r *run) commit(n int32, res *evaluation) (moved []nodeKey) {
	r.done[n] = true
	nd := &r.st.nodes[n]
	if res.err != nil {
		var limit *calc.LimitError
		if errors.As(res.err, &limit) {
			r.defect("calc.limit", n, "a formula was not computed: "+limit.Error())
		}
		return nil
	}
	r.remember(n, res)
	s := r.sheets[nd.sheet]
	if res.unserved != "" && r.holds(n) {
		r.keep(nd.key(), res.unserved)
		return nil
	}
	delete(r.kept, nd.key())
	v := res.value
	switch r.st.tmpls[nd.tmpl].class {
	case plainFormula:
		if a := v.Array(); a != nil {
			v = a.At(0, 0)
		}
		r.write(s, Ref{int(nd.row), int(nd.col)}, v)
	case arrayFormula:
		if !r.room(int(nd.rows) * int(nd.cols)) {
			r.defect("calc.limit", n, "an array formula over too many cells was not filled")
			return nil
		}
		for i := range int(nd.rows) {
			for j := range int(nd.cols) {
				r.write(s, Ref{int(nd.row) + i, int(nd.col) + j}, element(v, i, j))
			}
		}
	case dynamicFormula:
		return r.spill(n, s, v, res.refused)
	}
	return nil
}

// holds reports whether the cells the formula fills have a value.
func (r *run) holds(n int32) bool {
	nd := &r.st.nodes[n]
	rows, cols := 1, 1
	// Only an array formula has its range filled whatever it gives.
	if r.st.tmpls[nd.tmpl].class == arrayFormula {
		rows, cols = int(nd.rows), int(nd.cols)
	}
	for i := range rows {
		for j := range cols {
			if r.value(nd.sheet, Ref{int(nd.row) + i, int(nd.col) + j}).Type != Empty {
				return true
			}
		}
	}
	return false
}

func (r *run) keep(k nodeKey, function string) {
	if r.kept == nil {
		r.kept = map[nodeKey]string{}
	}
	r.kept[k] = function
}

func (r *run) keptResults() []KeptResult {
	keys := slices.SortedFunc(maps.Keys(r.kept), func(a, b nodeKey) int {
		return cmp.Or(cmp.Compare(a.sheet, b.sheet), cmp.Compare(a.row, b.row), cmp.Compare(a.col, b.col))
	})
	var out []KeptResult
	for _, k := range keys {
		out = append(out, KeptResult{quoteSheet(r.sheets[k.sheet].name) + "!" + Ref{int(k.row), int(k.col)}.String(), r.kept[k]})
	}
	return out
}

// room takes cells from what arrays may still fill.
func (r *run) room(cells int) bool {
	if cells > maxFilled-r.filled {
		return false
	}
	r.filled += cells
	return true
}

// element is what a legacy array formula puts i rows and j columns into its
// range: a single row or column is repeated, and past the end is #N/A
// (ECMA-376 Part 1, 18.17.2.7).
func element(v calc.Value, i, j int) calc.Value {
	a := v.Array()
	if a == nil {
		return v
	}
	if a.Rows() == 1 {
		i = 0
	}
	if a.Columns() == 1 {
		j = 0
	}
	if i >= a.Rows() || j >= a.Columns() {
		return calc.ErrorValue(calc.ErrorNA)
	}
	return a.At(i, j)
}

// spill stores the result of a dynamic array formula over as many cells as it
// has, or #SPILL! when they are not free.
func (r *run) spill(n int32, s *Sheet, v calc.Value, refused bool) (moved []nodeKey) {
	nd := &r.st.nodes[n]
	at := Ref{int(nd.row), int(nd.col)}
	old := Range{at, Ref{at.Row + int(nd.rows) - 1, at.Column + int(nd.cols) - 1}}
	rows, cols := 1, 1
	a := v.Array()
	if a != nil {
		rows, cols = a.Rows(), a.Columns()
	}
	fill := Range{at, Ref{at.Row + rows - 1, at.Column + cols - 1}}
	blocked := refused || rows*cols > 1 && (!s.free(fill, old) || !r.room(rows*cols))
	setFlag(&r.st.blocked, nd.key(), blocked)
	if blocked {
		v, a, rows, cols, fill = calc.ErrorValue(calc.ErrorSpill), nil, 1, 1, Range{at, at}
	}
	for i := range rows {
		for j := range cols {
			x := v
			if a != nil {
				x = a.At(i, j)
			}
			to := Ref{at.Row + i, at.Column + j}
			r.write(s, to, x)
			if !old.Contains(to) {
				moved = append(moved, nodeKey{nd.sheet, int32(to.Row), uint16(to.Column)})
			}
		}
	}
	if fill == old {
		return moved
	}
	for row := old.From.Row; row <= old.To.Row; row++ {
		for col := old.From.Column; col <= old.To.Column; col++ {
			if to := (Ref{row, col}); !fill.Contains(to) {
				r.write(s, to, calc.Value{})
			}
		}
	}
	s.setArrayRange(at, fill)
	nd.rows, nd.cols = int32(rows), uint16(cols)
	r.reshaped, r.st.readIndex = true, nil
	return moved
}

// free reports whether a result can spill over fill from the formula that now
// fills old.
func (s *Sheet) free(fill, old Range) bool {
	if fill.To.Row > MaxRows || fill.To.Column > MaxColumns {
		return false
	}
	for _, m := range s.MergedCells() {
		if m.Overlaps(fill) {
			return false
		}
	}
	for _, t := range s.Tables() {
		if t.Range().Overlaps(fill) {
			return false
		}
	}
	for _, g := range s.data.arrays {
		if g.From != fill.From && g.Overlaps(fill) {
			return false
		}
	}
	first, _ := s.data.find(fill.From.Row)
	for k := first; k < len(s.data.rows) && int(s.data.rows[k].num) <= fill.To.Row; k++ {
		row := &s.data.rows[k]
		i, _ := row.find(fill.From.Column)
		for ; i < len(row.cells) && int(row.cells[i].col) <= fill.To.Column; i++ {
			at := Ref{int(row.num), int(row.cells[i].col)}
			if !old.Contains(at) && (row.cells[i].kind != kEmpty || row.formulaAt(i) != 0) {
				return false
			}
		}
	}
	return true
}

// setArrayRange changes the range of the array formula in the cell at.
func (s *Sheet) setArrayRange(at Ref, fill Range) {
	row := s.data.row(at.Row)
	i, ok := row.find(at.Column)
	if !ok || row.formulaAt(i) == 0 {
		return
	}
	f := s.data.formula(row.formulas[i])
	f.ref = fill.stored()
	row.formulas[i] = s.data.intern(f)
	for k := range s.data.arrays {
		if s.data.arrays[k].From == at {
			s.data.arrays[k] = fill
		}
	}
	s.changed()
}

// value is what is stored in a cell.
func (r *run) value(sheet int32, at Ref) Value { return Cell{s: r.sheets[sheet], ref: at}.Value() }

// write stores a computed value in a cell, leaving its formula. A cell that
// has the value already is not touched, and false is returned.
func (r *run) write(s *Sheet, at Ref, v calc.Value) bool {
	if r.stored != nil && r.hasValue(r.index[s], at) {
		return false
	}
	if r.settings.PrecisionAsDisplayed && v.Kind() == calc.KindNumber {
		v = calc.NumberValue(r.displayed(s, at, v.Num()))
	}
	c := Cell{s: s, ref: at}
	x, fid := s.data.lookup(at)
	kind, bits, text := kEmpty, uint64(0), ""
	switch v.Kind() {
	case calc.KindNumber:
		kind, bits = kNumber, float64bits(v.Num())
	case calc.KindBool:
		kind = kBool
		if v.Bool() {
			bits = 1
		}
	case calc.KindText:
		kind, text = kStr, v.Str()
	case calc.KindError:
		kind, text = kError, v.Err().String()
	}
	if x == nil {
		if kind == kEmpty {
			return false
		}
	} else {
		switch kind {
		case kEmpty:
			if x.kind == kEmpty {
				return false
			}
		case kNumber, kBool:
			if x.kind == kind && x.bits == bits {
				return false
			}
		default:
			cur := c.Value()
			if cur.Text == text && cur.Type == map[uint8]ValueType{kStr: String, kError: Error}[kind] {
				return false
			}
		}
	}
	if kind == kStr || kind == kError {
		bits = s.data.addString(pooled{text: text})
	}
	var style uint32
	if x == nil {
		style = c.inheritedStyle()
	}
	row, i := s.data.make(at, style)
	row.cells[i].kind, row.cells[i].bits = kind, bits
	// Value metadata describes the value that was replaced; the cell metadata
	// that marks a dynamic array stays with its formula.
	if row.ext != nil {
		if e, ok := row.ext.cells[uint16(at.Column)]; ok {
			if fid == 0 {
				e.attrs = dropAttrs(e.attrs, "cm", "vm")
			} else {
				e.attrs = dropAttrs(e.attrs, "vm")
			}
			e.children = ""
			if e == (cellExtra{}) {
				delete(row.ext.cells, uint16(at.Column))
			} else {
				row.ext.cells[uint16(at.Column)] = e
			}
		}
	}
	remove := kind == kEmpty && fid == 0 && row.cells[i].style == c.inheritedStyle() &&
		(row.ext == nil || row.ext.cells[uint16(at.Column)] == cellExtra{})
	if remove {
		s.data.remove(at)
	}
	if x == nil || remove {
		s.valueChanged(at)
	} else if res := s.wb.resolver; res != nil {
		res.lookups.Invalidate(calc.Cell{Sheet: s.name, Row: at.Row, Column: at.Column})
	}
	s.changed()
	return true
}
