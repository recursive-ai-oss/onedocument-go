package spreadsheet

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/depgraph"
)

// Computing formulas with other values in some cells, without storing
// anything: Evaluate, data tables and Goal Seek.

// Evaluate computes a formula as if it stood in the cell, and returns its
// value without storing anything. The formula is written as for
// [Cell.SetFormula]; ranges do not intersect, so a result may be an array. It
// reads the values the cells hold: call [Workbook.Recalculate] first if they
// may be out of date.
func (c Cell) Evaluate(formula string, opts ...CalcOption) (calc.Value, error) {
	return c.EvaluateContext(context.Background(), formula, opts...)
}

// EvaluateContext is [Cell.Evaluate], abandoned when ctx is done.
func (c Cell) EvaluateContext(ctx context.Context, formula string, opts ...CalcOption) (calc.Value, error) {
	if c.s == nil {
		return calc.Value{}, invalid("xlsx.invalid-reference", "there is no such cell")
	}
	if err := c.s.Load(); err != nil {
		return calc.Value{}, err
	}
	f, err := calc.Parse(strings.TrimPrefix(formula, "="))
	if err != nil {
		return calc.Value{}, diag.NewError(diag.ErrInvalid, "xlsx.invalid-formula", c.location(), "not a formula: "+strconv.Quote(formula))
	}
	st := c.s.wb.calc
	if st == nil {
		st = &calcState{}
	}
	r := c.s.wb.newRun(ctx, st, newCalcConfig(opts))
	w := r.worker()
	w.host.all = true
	v, err := w.arrayed.Eval(ctx, f, calc.Cell{Sheet: c.s.name, Row: c.ref.Row, Column: c.ref.Column})
	return v, err
}

// scenario computes what depends on a few input cells, for values tried in
// them.
type scenario struct {
	r      *run
	w      *worker
	inputs []nodeKey
	order  []int32
}

func (r *run) scenario(inputs ...nodeKey) *scenario {
	st := r.st
	order := r.closure(inputs, nil)
	// A formula in an input cell is replaced by the values tried.
	order = slices.DeleteFunc(order, func(n int32) bool {
		o := st.nodes[n].output()
		return slices.ContainsFunc(inputs, func(k nodeKey) bool {
			return k.sheet == o.Sheet && k.row >= o.Row1 && k.row <= o.Row2 && k.col >= o.Col1 && k.col <= o.Col2
		})
	})
	level := st.owners.Levels(len(st.nodes), order, func(n int32) depgraph.Rect { return st.nodes[n].output() }, r.reads)
	slices.SortFunc(order, func(a, b int32) int {
		return cmp.Or(cmp.Compare(uint32(level[a]), uint32(level[b])), cmp.Compare(a, b))
	})
	return &scenario{r: r, w: r.worker(), inputs: inputs, order: order}
}

// value returns what the cell at holds when the inputs hold the values.
// unserved names the function for want of whose service that cannot be told,
// and is empty otherwise.
func (s *scenario) value(at nodeKey, values ...calc.Value) (result calc.Value, unserved string) {
	r := s.r
	h := s.w.host
	h.overlay, h.inputs = map[nodeKey]calc.Value{}, s.inputs
	for i, k := range s.inputs {
		h.overlay[k] = values[i]
	}
	// The outputs of the formulas that could not be computed, for want of a
	// service or because they read one of those.
	type missed struct {
		out      depgraph.Rect
		function string
	}
	var misses []missed
	for _, n := range s.order {
		res := s.w.eval(n)
		if res.err != nil {
			continue
		}
		nd := &r.st.nodes[n]
		function := res.unserved
		if len(misses) > 0 && function == "" {
			r.reads(n, func(read depgraph.Rect) {
				for _, m := range misses {
					if function == "" && read.Sheet == m.out.Sheet && read.Row1 <= m.out.Row2 && m.out.Row1 <= read.Row2 && read.Col1 <= m.out.Col2 && m.out.Col1 <= read.Col2 {
						function = m.function
					}
				}
			})
		}
		if function != "" {
			misses = append(misses, missed{nd.output(), function})
		}
		// As in a calculation, the value a cell holds stands in.
		if res.unserved != "" && r.holds(n) {
			continue
		}
		v := res.value
		put := func(i, j int, v calc.Value) {
			h.overlay[nodeKey{nd.sheet, nd.row + int32(i), nd.col + uint16(j)}] = v
		}
		a := v.Array()
		switch r.st.tmpls[nd.tmpl].class {
		case plainFormula:
			if a != nil {
				v = a.At(0, 0)
			}
			put(0, 0, v)
		case arrayFormula:
			for i := range int(nd.rows) {
				for j := range int(nd.cols) {
					put(i, j, element(v, i, j))
				}
			}
		case dynamicFormula:
			if a == nil {
				put(0, 0, v)
				break
			}
			for i := range a.Rows() {
				for j := range a.Columns() {
					put(i, j, a.At(i, j))
				}
			}
		}
	}
	for _, m := range misses {
		if m.out.Sheet == at.sheet && at.row >= m.out.Row1 && at.row <= m.out.Row2 && at.col >= m.out.Col1 && at.col <= m.out.Col2 {
			unserved = m.function
		}
	}
	return h.Cell(calc.Cell{Sheet: r.sheets[at.sheet].name, Row: int(at.row), Column: int(at.col)}), unserved
}

// fillDataTables computes the data tables (ECMA-376 Part 1, 18.3.1.40) and
// returns the cells whose values changed.
func (r *run) fillDataTables() (changed []nodeKey, err error) {
	r.report.DataTableCells = 0
	for _, t := range r.st.dataTables {
		s := r.sheets[t.sheet]
		key := func(row, col int) nodeKey { return nodeKey{t.sheet, int32(row), uint16(col)} }
		inputs := []nodeKey{key(t.r1.Row, t.r1.Column)}
		if t.twoD {
			inputs = append(inputs, key(t.r2.Row, t.r2.Column))
		}
		if t.deleted {
			inputs = nil
		}
		sc := r.scenario(inputs...)
		top, left := t.ref.From.Row-1, t.ref.From.Column-1
		held := func(row, col int) calc.Value { return calcValue(Cell{s, Ref{row, col}}.Value()) }
		for row := t.ref.From.Row; row <= t.ref.To.Row; row++ {
			for col := t.ref.From.Column; col <= t.ref.To.Column; col++ {
				if err := r.ctx.Err(); err != nil {
					return nil, err
				}
				var v calc.Value
				var unserved string
				switch {
				case t.deleted:
					v, unserved = calc.ErrorValue(calc.ErrorRef), ""
				case t.twoD:
					v, unserved = sc.value(key(top, left), held(top, col), held(row, left))
				case t.byRow:
					v, unserved = sc.value(key(row, left), held(top, col))
				default:
					v, unserved = sc.value(key(top, col), held(row, left))
				}
				if v.IsBlank() {
					v = calc.NumberValue(0)
				}
				if unserved != "" && held(row, col).Kind() != calc.KindBlank {
					r.keep(key(row, col), unserved)
					continue
				}
				delete(r.kept, key(row, col))
				r.report.DataTableCells++
				if r.write(s, Ref{row, col}, v) {
					changed = append(changed, key(row, col))
				}
			}
		}
	}
	return changed, nil
}

// The reasons [Workbook.GoalSeek] refuses its cells. Each is also
// [diag.ErrInvalid].
var (
	// ErrGoalTarget: the cell to bring to the value has no formula.
	ErrGoalTarget = errors.New("onedocument: the target cell of a goal seek needs a formula")
	// ErrGoalInput: the cell to change holds a formula.
	ErrGoalInput = errors.New("onedocument: the changing cell of a goal seek must not hold a formula")
	// ErrGoalNotNumber: the target cell's formula does not give a number.
	ErrGoalNotNumber = errors.New("onedocument: the target cell of a goal seek must give a number")
)

func goalError(reason error, c Cell) error {
	message := strings.TrimPrefix(reason.Error(), "onedocument: ")
	return &goalFailure{diag.NewError(diag.ErrInvalid, "calc.goal-seek", c.location(), message), reason}
}

// goalFailure is the located error of a goal seek that cannot start. It matches
// its reason without saying it twice.
type goalFailure struct {
	located *diag.Error
	reason  error
}

func (e *goalFailure) Error() string   { return e.located.Error() }
func (e *goalFailure) Unwrap() []error { return []error{e.located, e.reason} }

// GoalSeekOptions say when [Workbook.GoalSeek] is content.
type GoalSeekOptions struct {
	// MaxChange is how far from the value the result may stay; 0 means 0.001.
	MaxChange float64
	// MaxIterations bounds the values tried; 0 means 100.
	MaxIterations int
	// ReportOnly leaves the changing cell as it was.
	ReportOnly bool
}

// GoalSeekResult is what [Workbook.GoalSeek] found.
type GoalSeekResult struct {
	// Found reports whether an input was found. When it is false nothing was
	// changed and the other fields are zero.
	Found bool
	// Input is the value for the changing cell, and Result what the target
	// cell then gives.
	Input, Result float64
}

// GoalSeek looks for the number to put in the cell by so that the formula in
// target gives value. It recalculates the workbook first and, unless the
// options say otherwise, stores the number found and recalculates again.
func (w *Workbook) GoalSeek(target Cell, value float64, by Cell, o GoalSeekOptions, opts ...CalcOption) (GoalSeekResult, error) {
	return w.GoalSeekContext(context.Background(), target, value, by, o, opts...)
}

// GoalSeekContext is [Workbook.GoalSeek], abandoned when ctx is done.
func (w *Workbook) GoalSeekContext(ctx context.Context, target Cell, value float64, by Cell, o GoalSeekOptions, opts ...CalcOption) (GoalSeekResult, error) {
	var none GoalSeekResult
	if target.s == nil || by.s == nil || target.s.wb != w || by.s.wb != w {
		return none, invalid("xlsx.invalid-reference", "the cells of a goal seek are of this workbook")
	}
	if o.MaxChange <= 0 {
		o.MaxChange = 0.001
	}
	if o.MaxIterations <= 0 {
		o.MaxIterations = 100
	}
	if _, ok := target.Formula(); !ok {
		return none, goalError(ErrGoalTarget, target)
	}
	if _, ok := by.Formula(); ok {
		return none, goalError(ErrGoalInput, by)
	}
	if _, err := w.RecalculateContext(ctx, opts...); err != nil {
		return none, err
	}
	if _, ok := target.Number(); !ok {
		return none, goalError(ErrGoalNotNumber, target)
	}
	r := w.newRun(ctx, w.calc, newCalcConfig(opts))
	key := func(c Cell) nodeKey { return nodeKey{r.index[c.s], int32(c.ref.Row), uint16(c.ref.Column)} }
	sc := r.scenario(key(by))
	at := key(target)
	var result float64
	miss := func(x float64) float64 {
		v, _ := sc.value(at, calc.NumberValue(x))
		if v.Kind() != calc.KindNumber {
			return math.NaN()
		}
		result = v.Num()
		return result - value
	}
	start, _ := by.Number()
	x, found := seek(miss, start, o.MaxChange, o.MaxIterations, func() bool { return ctx.Err() == nil })
	if err := ctx.Err(); err != nil {
		return none, err
	}
	if !found {
		return none, nil
	}
	miss(x)
	out := GoalSeekResult{Found: true, Input: x, Result: result}
	if o.ReportOnly {
		return out, nil
	}
	if err := by.SetNumber(x); err != nil {
		return none, err
	}
	_, err := w.RecalculateContext(ctx, opts...)
	return out, err
}

// seek finds x near start with f(x) within tolerance of 0: by the secant
// method, and by halving once two values of opposite sign are known.
func seek(f func(float64) float64, start, tolerance float64, limit int, proceed func() bool) (float64, bool) {
	a, fa := start, f(start)
	if math.Abs(fa) <= tolerance {
		return a, true
	}
	step := max(math.Abs(start)*0.01, 0.01)
	b := start + step
	// lo and hi are values where f has opposite signs, once there are any.
	var lo, flo, hi float64
	bracket := false
	for i := 0; i < limit && proceed(); i++ {
		fb := f(b)
		if math.Abs(fb) <= tolerance {
			return b, true
		}
		if math.IsNaN(fb) || math.IsInf(fb, 0) {
			// Outside where the formula gives numbers: go back half way.
			b = a + (b-a)/2
			continue
		}
		switch {
		case bracket:
			if (fb < 0) == (flo < 0) {
				lo, flo = b, fb
			} else {
				hi = b
			}
		case !math.IsNaN(fa) && (fa < 0) != (fb < 0):
			lo, flo, hi, bracket = a, fa, b, true
		}
		next := b - fb*(b-a)/(fb-fa)
		switch {
		case bracket:
			// The secant may stall or leave the bracket.
			if !(next > min(lo, hi) && next < max(lo, hi)) || i%4 == 3 {
				next = lo + (hi-lo)/2
			}
		case math.IsNaN(next) || math.IsInf(next, 0) || next == b:
			// A flat stretch: look further, on alternate sides.
			step *= -2
			next = start + step
		}
		a, fa, b = b, fb, next
	}
	return 0, false
}
