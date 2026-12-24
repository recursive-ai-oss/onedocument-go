package calc

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"recursiveai.org/go/onedocument/internal/funcclass"
	"recursiveai.org/go/onedocument/numfmt"
)

// Default limits of an [Evaluator].
const (
	// DefaultMaxSteps bounds the work of one evaluation: nodes visited, cells
	// read and array elements produced.
	DefaultMaxSteps = 50_000_000
	// DefaultMaxArrayCells bounds the size of one array.
	DefaultMaxArrayCells = 4 << 20
	// DefaultMaxRecursion bounds the nesting of lambda calls and defined
	// names. Going deeper gives #NUM!.
	DefaultMaxRecursion = 1024
	// maxEvalDepth bounds the nesting of the expression being evaluated,
	// across lambdas and names, which protects the goroutine stack.
	maxEvalDepth = 1 << 16
)

// Evaluator computes formulas over the data of a resolver. It holds only
// settings, so one Evaluator may be used by many goroutines at once.
type Evaluator struct {
	res       Resolver
	functions *Registry
	maxSteps  int
	spent     *int // see WithStepCounter
	maxCells  int
	maxRecur  int
	clock     func() time.Time
	date1904  bool
	legacy    bool
	seed      uint64 // of the random functions
	locale    *numfmt.Locale

	sheets   SheetResolver
	extent   ExtentResolver
	names    NameResolver
	tables   TableResolver
	spills   SpillResolver
	paths    PathResolver
	external ExternalResolver
	observer Observer
}

// EvalOption changes the settings of an [Evaluator].
type EvalOption interface{ applyEval(*Evaluator) }

type evalOption func(*Evaluator)

func (o evalOption) applyEval(e *Evaluator) { o(e) }

// WithFunctions uses the functions of r. The default is the built-in set.
func WithFunctions(r *Registry) EvalOption {
	return evalOption(func(e *Evaluator) { e.functions = r })
}

// WithMaxSteps changes the bound on the work of one evaluation.
func WithMaxSteps(n int) EvalOption { return evalOption(func(e *Evaluator) { e.maxSteps = n }) }

// WithStepCounter adds to *total the work of each evaluation, counted as
// [WithMaxSteps] counts it, so that a caller who evaluates many formulas can
// bound them together. It is added also when an evaluation is stopped. An
// evaluator with a counter must not be used by several goroutines at once. The
// default, nil, counts nothing.
func WithStepCounter(total *int) EvalOption {
	return evalOption(func(e *Evaluator) { e.spent = total })
}

// WithMaxArrayCells changes the bound on the size of one array.
func WithMaxArrayCells(n int) EvalOption { return evalOption(func(e *Evaluator) { e.maxCells = n }) }

// WithMaxRecursion changes the bound on nested lambda calls and defined names.
func WithMaxRecursion(n int) EvalOption { return evalOption(func(e *Evaluator) { e.maxRecur = n }) }

// WithClock sets the time that TODAY, NOW and dates written without a year see.
// The default is time.Now.
func WithClock(now func() time.Time) EvalOption {
	return evalOption(func(e *Evaluator) { e.clock = now })
}

// WithLocale reads and writes numbers in text by the decimal and thousands
// separators of l: "2,5"*2 is 5 under a comma decimal, and 5/2&"" is "2,5".
// TEXT, FIXED, DOLLAR and the defaults of NUMBERVALUE use them too. Formulas
// are unaffected: they are always written with a point, as are the format codes
// of TEXT. Nil, the default, is US English. l must not be changed while the
// evaluator is in use.
func WithLocale(l *numfmt.Locale) EvalOption {
	return evalOption(func(e *Evaluator) { e.locale = l })
}

// WithDate1904 selects the 1904 date system, in which day 0 is 1 January 1904.
func WithDate1904() EvalOption { return evalOption(func(e *Evaluator) { e.date1904 = true }) }

// WithImplicitIntersection evaluates formulas as Excel did before dynamic
// arrays: where one value is wanted, a range gives the cell in the formula's
// own row or column instead of an array, and a result of several values is its
// first. It is for formulas of old files that are not array formulas. Inside an argument that takes an array, as those of
// SUMPRODUCT and the lookup range of LOOKUP, ranges stay whole, and so do those
// of defined names. Some parameters take one value even there, as every
// argument of IF does, and the functions that were once an add-in, such as
// DEC2BIN, give #VALUE! for a range.
func WithImplicitIntersection() EvalOption { return evalOption(func(e *Evaluator) { e.legacy = true }) }

// NewEvaluator returns an evaluator over r. A nil resolver has no cells.
func NewEvaluator(r Resolver, opts ...EvalOption) *Evaluator {
	if r == nil {
		r = noCells{}
	}
	e := &Evaluator{res: r, maxSteps: DefaultMaxSteps, maxCells: DefaultMaxArrayCells, maxRecur: DefaultMaxRecursion, clock: time.Now}
	e.sheets, _ = r.(SheetResolver)
	e.extent, _ = r.(ExtentResolver)
	e.names, _ = r.(NameResolver)
	e.tables, _ = r.(TableResolver)
	e.spills, _ = r.(SpillResolver)
	e.paths, _ = r.(PathResolver)
	e.external, _ = r.(ExternalResolver)
	e.observer, _ = r.(Observer)
	for _, o := range opts {
		o.applyEval(e)
	}
	return e
}

// Eval computes the formula as it stands in the cell at. The result is a
// scalar or an array: a reference is read, and blank results are 0 as they
// are on a sheet. An array result is what would spill from the cell.
//
// Formula errors such as #DIV/0! are values. The error is non-nil only when
// ctx ends or a limit is exceeded (a *[LimitError]).
func (e *Evaluator) Eval(ctx context.Context, f *Formula, at Cell) (result Value, err error) {
	return e.EvalShifted(ctx, f, at, 0, 0)
}

// EvalShifted computes f.Shift(dRow, dColumn) as it stands in the cell at,
// without making that copy of the formula: the way to evaluate a formula that
// is shared by, or was filled into, many cells. The result and the error are
// those of [Evaluator.Eval]. A [Function.Lazy] added by the caller is given
// the shifted arguments, so it sees the references of the cell.
func (e *Evaluator) EvalShifted(ctx context.Context, f *Formula, at Cell, dRow, dColumn int) (result Value, err error) {
	if err := ctx.Err(); err != nil {
		return Value{}, err
	}
	at.Row, at.Column = max(at.Row, 1), max(at.Column, 1)
	c := calls.Get().(*Call)
	*c = Call{e: e, ctx: ctx, at: at, stack: c.stack[:0], visited: c.visited, spare: c.spare, array: f.Array, entered: f.Array, shift: copyOffset{rows: dRow, columns: dColumn}}
	defer func() {
		if r := recover(); r != nil {
			a, ok := r.(abort)
			if !ok {
				panic(r)
			}
			result, err = Value{}, a.err
		}
		if e.spent != nil {
			*e.spent += c.steps
		}
		clear(c.stack[:cap(c.stack)])
		*c = Call{stack: c.stack[:0], visited: c.visited, spare: c.spare}
		calls.Put(c)
	}()
	var v Value
	// Only an outermost + or - rounds a near-zero result to zero.
	if b, ok := f.Root.(*BinaryNode); ok && (b.Op == OpAdd || b.Op == OpSub) {
		c.step(1)
		v = c.arithmetic(b.Op, c.eval(b.X), c.eval(b.Y), true)
	} else {
		v = c.eval(f.Root)
	}
	return c.result(v), nil
}

var calls = sync.Pool{New: func() any { return &Call{stack: make([]Value, 0, 16)} }}

// abort unwinds an evaluation that cannot continue.
type abort struct{ err error }

// scope is one name bound by LET or a lambda parameter.
type scope struct {
	name   string
	value  Value
	parent *scope
}

func (s *scope) lookup(name string) (Value, bool) {
	for ; s != nil; s = s.parent {
		if strings.EqualFold(s.name, name) {
			return s.value, true
		}
	}
	return Value{}, false
}

// copyOffset is how far the formula being evaluated was copied from where its
// tree was written: relative references move by it as they are read.
type copyOffset struct {
	rows, columns int
	around        bool // a reference pushed off the sheet comes back at the other edge
}

// none reports that nothing moves.
func (o copyOffset) none() bool { return o.rows == 0 && o.columns == 0 }

// move returns the reference as the copy reads, as [shifter] would rewrite it.
// ok is false when it is pushed off the sheet.
func (o copyOffset) move(n *RefNode) (from, to CellRef, ok bool) {
	from, to, ok = n.From, n.To, true
	if o.none() {
		return
	}
	if n.Shape == RefCell {
		to = from
	}
	for _, c := range [...]*CellRef{&from, &to} {
		if n.Shape != RefColumns && !c.AbsRow {
			c.Row += o.rows
			if o.around {
				c.Row = wrap(c.Row, MaxRows)
			}
			ok = ok && c.Row >= 1 && c.Row <= MaxRows
		}
		if n.Shape != RefRows && !c.AbsColumn {
			c.Column += o.columns
			if o.around {
				c.Column = wrap(c.Column, MaxColumns)
			}
			ok = ok && c.Column >= 1 && c.Column <= MaxColumns
		}
	}
	return
}

// Lambda is a function value made by LAMBDA, or a built-in function used by
// name, as in MAP(x, ABS).
type Lambda struct {
	params   []string
	optional int // trailing optional parameters
	body     Node
	shift    copyOffset // that of the formula the body is written in
	env      *scope
	builtin  *Function
	// set makes the value a list of functions, as HSTACK(SUM, COUNT) does for
	// GROUPBY. It can't be called itself.
	set    []*Lambda
	across bool // the list was joined side by side
}

// Call is the state of an evaluation that a function sees. It is only valid
// during the function's call.
type Call struct {
	e         *Evaluator
	ctx       context.Context
	at        Cell
	env       *scope
	stack     []Value // arguments of the calls in progress
	steps     int
	nextCheck int
	depth     int
	recursion int
	array     bool         // ranges are whole here, also under implicit intersection
	entered   bool         // the formula is an array formula
	lookups   *LookupCache // indexes built by this evaluation's lookups
	draws     uint64       // random numbers taken so far
	shift     copyOffset   // of the tree being evaluated

	// Empty buffers of visitRange and of conditions, kept from range to range
	// and from evaluation to evaluation.
	visited, spare []placedValue
}

// At returns the cell the formula is evaluated at.
func (c *Call) At() Cell { return c.at }

// Context returns the context given to [Evaluator.Eval].
func (c *Call) Context() context.Context { return c.ctx }

// Resolver returns the evaluator's resolver, for functions that need an
// optional interface of their own.
func (c *Call) Resolver() Resolver { return c.e.res }

// Now returns the evaluator's time.
func (c *Call) Now() time.Time { return c.e.clock() }

// Date1904 reports whether the 1904 date system is in use.
func (c *Call) Date1904() bool { return c.e.date1904 }

// NumberContext returns what [ParseNumber] needs.
func (c *Call) NumberContext() NumberContext {
	return NumberContext{Now: c.e.clock(), Date1904: c.e.date1904, Locale: c.e.locale}
}

// Text converts a scalar to text as the & operator does in this evaluation:
// as [ToText], with the decimal separator of [WithLocale].
func (c *Call) Text(v Value) (string, ErrorCode) {
	s, code := ToText(v)
	if v.kind == KindNumber && c.e.locale != nil && c.e.locale.Decimal != "." {
		s = strings.Replace(s, ".", c.e.locale.Decimal, 1)
	}
	return s, code
}

// Step counts n units of work against the evaluation's limit and stops the
// evaluation when it is exceeded or the context has ended. A function that
// loops on its own, rather than over values it was given, must call it.
func (c *Call) Step(n int) { c.step(n) }

func (c *Call) step(n int) {
	c.count(n)
	if c.steps >= c.nextCheck {
		c.check()
	}
}

func (c *Call) count(n int) {
	if n < 0 || n > c.e.maxSteps {
		n = c.e.maxSteps + 1
	}
	c.steps += n
}

func (c *Call) check() {
	if c.steps > c.e.maxSteps {
		panic(abort{&LimitError{"evaluation steps", c.e.maxSteps}})
	}
	if err := c.ctx.Err(); err != nil {
		panic(abort{err})
	}
	c.nextCheck = min(c.steps+1024, c.e.maxSteps+1)
}

// NewArray returns an array of blanks for a result, or nil when a size is
// less than 1. The evaluation stops with a limit error when the array is
// larger than allowed.
func (c *Call) NewArray(rows, cols int) *Array {
	if rows < 1 || cols < 1 {
		return nil
	}
	if rows > c.e.maxCells/cols {
		panic(abort{&LimitError{"cells in an array", c.e.maxCells}})
	}
	c.step(rows * cols)
	return &Array{rows: rows, cols: cols, data: make([]Value, rows*cols)}
}

// Eval evaluates an argument of a lazy function. The result may be a
// reference, which [Call.Value] reads.
func (c *Call) Eval(n Node) Value { return c.eval(n) }

func (c *Call) eval(n Node) Value {
	c.step(1)
	if c.depth >= maxEvalDepth {
		panic(abort{&LimitError{"expression depth", maxEvalDepth}})
	}
	c.depth++
	v := c.node(n)
	c.depth--
	return v
}

func (c *Call) node(n Node) Value {
	switch n := n.(type) {
	case *NumberLit:
		return NumberValue(n.Value)
	case *TextLit:
		return TextValue(n.Value)
	case *BoolLit:
		return BoolValue(n.Value)
	case *ErrorLit:
		return ErrorValue(n.Code)
	case *MissingNode:
		return missingValue
	case *ParenNode:
		return c.eval(n.X)
	case *RefNode:
		return c.reference(n)
	case *UnaryNode:
		return c.unary(n)
	case *BinaryNode:
		return c.binary(n)
	case *CallNode:
		return c.call(n)
	case *NameNode:
		return c.name(n)
	case *ArrayLit:
		a := c.NewArray(n.Rows, n.Columns)
		if a == nil || len(n.Elems) != len(a.data) {
			return ErrorValue(ErrorValueError)
		}
		for i, e := range n.Elems {
			a.data[i] = c.eval(e)
		}
		return ArrayValue(a)
	case *InvokeNode:
		fn := c.Value(c.eval(n.Fn))
		if fn.kind == KindError {
			return fn
		}
		if fn.kind != KindLambda {
			return ErrorValue(ErrorValueError)
		}
		return c.invokeNodes(fn.Lambda(), n.Args)
	case *TableNode:
		return c.table(n)
	case *PathNode:
		if c.e.paths != nil {
			if v, ok := c.e.paths.Path(c.at, n.Parts); ok {
				return c.supplied(v)
			}
		}
	}
	return ErrorValue(ErrorName)
}

// supplied charges for an array a resolver handed over.
func (c *Call) supplied(v Value) Value {
	if a := v.Array(); a != nil {
		if len(a.data) > c.e.maxCells {
			panic(abort{&LimitError{"cells in an array", c.e.maxCells}})
		}
		c.step(len(a.data))
	}
	return v
}

// result turns the value of the root expression into what Eval returns.
func (c *Call) result(v Value) Value {
	// A block that would run off the sheet cannot spill.
	if a := v.Areas(); len(a) == 1 && !c.fits(a[0].Rows(), a[0].Columns()) {
		return ErrorValue(ErrorSpill)
	}
	// Before dynamic arrays a formula that names a range showed one cell of
	// it.
	if v.kind == KindReference && c.e.legacy && !c.entered {
		v = c.intersect(v)
	}
	v = c.Value(v)
	// Nothing spilled then either: a cell showed the first of several values.
	if a := v.Array(); a != nil && c.e.legacy && !c.entered {
		v = a.data[0]
	}
	if a := v.Array(); a != nil && !c.fits(a.rows, a.cols) {
		return ErrorValue(ErrorSpill)
	}
	switch v.kind {
	case KindBlank:
		return NumberValue(0)
	case KindLambda:
		return ErrorValue(ErrorCalc)
	case KindArray:
		a := v.Array()
		if slices.ContainsFunc(a.data, Value.IsBlank) {
			out := c.NewArray(a.rows, a.cols)
			for i, x := range a.data {
				if x.kind == KindBlank {
					x = NumberValue(0)
				}
				out.data[i] = x
			}
			return ArrayValue(out)
		}
	}
	return v
}

func (c *Call) fits(rows, cols int) bool {
	return rows <= MaxRows-c.at.Row+1 && cols <= MaxColumns-c.at.Column+1
}

// sheetExists reports whether a sheet name can be referred to.
func (c *Call) sheetExists(name string) bool {
	if c.e.sheets == nil || name == c.at.Sheet {
		return true
	}
	return slices.ContainsFunc(c.e.sheets.Sheets(), func(s string) bool { return strings.EqualFold(s, name) })
}

func (c *Call) reference(n *RefNode) Value {
	from, to, ok := c.shift.move(n)
	if !ok {
		return ErrorValue(ErrorRef)
	}
	a := Area{Sheet: n.Sheet.First, Row1: from.Row, Column1: from.Column, Row2: from.Row, Column2: from.Column}
	if n.Shape != RefCell {
		a.Row2, a.Column2 = to.Row, to.Column
	}
	if a.Row1 > a.Row2 {
		a.Row1, a.Row2 = a.Row2, a.Row1
	}
	if a.Column1 > a.Column2 {
		a.Column1, a.Column2 = a.Column2, a.Column1
	}
	switch n.Shape {
	case RefRows:
		a.Column1, a.Column2 = 1, MaxColumns
	case RefColumns:
		a.Row1, a.Row2 = 1, MaxRows
	}
	if a.Row1 < 1 || a.Column1 < 1 || a.Row2 > MaxRows || a.Column2 > MaxColumns {
		return ErrorValue(ErrorRef)
	}
	a.Book = n.Sheet.Path + n.Sheet.Book
	if a.Sheet == "" {
		a.Sheet = c.at.Sheet
	}
	if a.Book == "" && !c.sheetExists(a.Sheet) {
		return ErrorValue(ErrorRef)
	}
	if last := n.Sheet.Last; last != "" {
		return c.threeD(a, last)
	}
	if n.Trim != TrimNone {
		return c.trim(a, n.Trim)
	}
	return ReferenceValue(a)
}

// threeD expands Sheet1:Sheet3!A1 into one area per sheet.
func (c *Call) threeD(a Area, last string) Value {
	if a.Book != "" || c.e.sheets == nil {
		return ErrorValue(ErrorRef)
	}
	sheets := c.e.sheets.Sheets()
	index := func(name string) int {
		return slices.IndexFunc(sheets, func(s string) bool { return strings.EqualFold(s, name) })
	}
	i, j := index(a.Sheet), index(last)
	if i < 0 || j < 0 {
		return ErrorValue(ErrorRef)
	}
	if i > j {
		i, j = j, i
	}
	areas := make([]Area, 0, j-i+1)
	for _, s := range sheets[i : j+1] {
		a.Sheet = s
		areas = append(areas, a)
	}
	c.step(len(areas))
	return ReferenceValue(areas...)
}

// trim drops the blank rows and columns at the edges an operator asks for.
func (c *Call) trim(a Area, mode TrimMode) Value {
	r1, c1, r2, c2 := a.Row2+1, a.Column2+1, a.Row1-1, a.Column1-1
	c.scan(a, func(row, col int, _ Value) bool {
		r1, c1, r2, c2 = min(r1, row), min(c1, col), max(r2, row), max(c2, col)
		return true
	})
	if r2 < a.Row1 {
		return ErrorValue(ErrorRef)
	}
	if mode&TrimLeading != 0 {
		a.Row1, a.Column1 = r1, c1
	}
	if mode&TrimTrailing != 0 {
		a.Row2, a.Column2 = r2, c2
	}
	return ReferenceValue(a)
}

func (c *Call) resolverFor(a Area) (Resolver, bool) {
	if a.Book == "" {
		return c.e.res, true
	}
	if c.e.external == nil {
		return nil, false
	}
	return c.e.external.External(a.Book)
}

func (c *Call) cell(a Area) Value {
	r, ok := c.resolverFor(a)
	if !ok {
		return ErrorValue(ErrorRef)
	}
	if c.e.observer != nil {
		c.e.observer.Read(c.at, a)
	}
	c.step(1)
	return r.Cell(Cell{Sheet: a.Sheet, Row: a.Row1, Column: a.Column1})
}

// scan visits the non-blank cells of an area, counting each as a step.
func (c *Call) scan(a Area, visit func(row, col int, v Value) bool) {
	r, ok := c.resolverFor(a)
	if !ok {
		visit(a.Row1, a.Column1, ErrorValue(ErrorRef))
		return
	}
	if c.e.observer != nil {
		c.e.observer.Read(c.at, a)
	}
	c.step(1)
	stopped := false
	r.Cells(a, func(row, col int, v Value) bool {
		// A limit is raised after the resolver returns, not through it.
		c.count(1)
		if c.steps >= c.nextCheck {
			if c.steps > c.e.maxSteps || c.ctx.Err() != nil {
				stopped = true
				return false
			}
			c.nextCheck = min(c.steps+1024, c.e.maxSteps+1)
		}
		return visit(row, col, v)
	})
	if stopped {
		c.check()
	}
}

// Each calls visit for the values that v stands for, until visit returns
// false: the non-blank cells of a reference area by area, row by row; the
// elements of an array; or v itself for a scalar. No array is built for a
// reference.
func (c *Call) Each(v Value, visit func(Value) bool) {
	switch v.kind {
	case KindReference:
		more := true
		for _, a := range v.Areas() {
			c.scan(a, func(_, _ int, x Value) bool {
				more = visit(x)
				return more
			})
			if !more {
				return
			}
		}
	case KindArray:
		for _, x := range v.Array().data {
			c.step(1)
			if !visit(x) {
				return
			}
		}
	default:
		visit(v)
	}
}

// Value reads a reference: one cell gives a scalar and a larger area an
// array. A union of several areas gives #VALUE!. Other values are returned
// unchanged.
func (c *Call) Value(v Value) Value {
	if v.kind != KindReference {
		return v
	}
	areas := v.Areas()
	if len(areas) != 1 {
		return ErrorValue(ErrorValueError)
	}
	a := areas[0]
	if a.Row1 == a.Row2 && a.Column1 == a.Column2 {
		return c.cell(a)
	}
	rows, cols := a.Rows(), a.Columns()
	if c.e.extent != nil && a.Book == "" && (rows == MaxRows || cols == MaxColumns) {
		lastRow, lastCol := c.e.extent.Extent(a.Sheet)
		if rows == MaxRows {
			rows = max(min(lastRow, MaxRows), 1)
		}
		if cols == MaxColumns {
			cols = max(min(lastCol, MaxColumns), 1)
		}
	}
	out := c.NewArray(rows, cols)
	c.scan(a, func(row, col int, x Value) bool {
		if r, k := row-a.Row1, col-a.Column1; r >= 0 && r < rows && k >= 0 && k < cols {
			out.data[r*cols+k] = x
		}
		return true
	})
	return ArrayValue(out)
}

// intersect is implicit intersection, the @ operator: the one cell of a range
// in the formula's row or column, or the first element of an array.
func (c *Call) intersect(v Value) Value {
	switch v.kind {
	case KindArray:
		return v.Array().data[0]
	case KindReference:
		areas := v.Areas()
		if len(areas) != 1 {
			return ErrorValue(ErrorValueError)
		}
		a := areas[0]
		switch {
		case a.Row1 == a.Row2 && a.Column1 == a.Column2:
			return v
		case a.Column1 == a.Column2 && c.at.Row >= a.Row1 && c.at.Row <= a.Row2:
			a.Row1, a.Row2 = c.at.Row, c.at.Row
		case a.Row1 == a.Row2 && c.at.Column >= a.Column1 && c.at.Column <= a.Column2:
			a.Column1, a.Column2 = c.at.Column, c.at.Column
		default:
			return ErrorValue(ErrorValueError)
		}
		return ReferenceValue(a)
	}
	return v
}

// operand reads the argument of an operator or of a parameter that takes one
// value. The result is a scalar, an array to lift over, or a lambda.
func (c *Call) operand(v Value) Value {
	if v.kind == KindReference {
		if c.e.legacy && !c.array {
			v = c.intersect(v)
		}
		v = c.Value(v)
	}
	if v.kind == KindArray {
		if a := v.Array(); len(a.data) == 1 {
			return a.data[0]
		}
	}
	return v
}

func (c *Call) name(n *NameNode) Value {
	if n.Sheet.IsZero() {
		if v, ok := c.env.lookup(n.Name); ok {
			return v
		}
	}
	if v, ok := c.definedName(n.Sheet, n.Name); ok {
		return v
	}
	// The name of a table stands for its rows of data.
	if n.Sheet.IsZero() && c.e.tables != nil {
		if _, ok := c.e.tables.Table(c.at, n.Name); ok {
			return c.table(&TableNode{Table: n.Name})
		}
	}
	if f, ok := c.e.functions.Lookup(n.Name); ok && n.Sheet.IsZero() {
		return lambdaValue(&Lambda{builtin: f})
	}
	return ErrorValue(ErrorName)
}

func (c *Call) definedName(sheet SheetSpec, name string) (Value, bool) {
	if c.e.names == nil || sheet.Book != "" {
		return Value{}, false
	}
	d, ok := c.e.names.Name(c.at, sheet.First, name)
	if !ok {
		return Value{}, false
	}
	if d.Formula == nil {
		return c.supplied(d.Value), true
	}
	if c.recursion >= c.e.maxRecur {
		return ErrorValue(ErrorNum), true
	}
	// A defined name is written as it reads in A1, and its relative references
	// go around the edges of the sheet.
	offset := copyOffset{rows: c.at.Row - 1, columns: c.at.Column - 1, around: true}
	env := c.env
	c.env = nil
	c.recursion++
	// Excel works a defined name out as an array formula.
	array, entered := c.array, c.entered
	c.array, c.entered = true, true
	v := c.evalAt(d.Formula.Root, offset)
	c.array, c.entered = array, entered
	c.recursion--
	c.env = env
	return v, true
}

func (c *Call) call(n *CallNode) Value {
	// A name bound by LET or a lambda parameter hides a function.
	if c.env != nil {
		if v, ok := c.env.lookup(n.Name); ok {
			return c.invokeValue(v, n.Args)
		}
	}
	f, ok := c.e.functions.Lookup(n.Name)
	if !ok {
		if v, ok := c.definedName(SheetSpec{}, n.Name); ok {
			return c.invokeValue(v, n.Args)
		}
		return ErrorValue(ErrorName)
	}
	if !f.accepts(len(n.Args)) {
		return ErrorValue(ErrorValueError)
	}
	c.volatile(f)
	if f.Lazy != nil {
		return c.lazy(f, n.Args)
	}
	mark := len(c.stack)
	for i, a := range n.Args {
		outside := c.enter(f, i, true)
		v := c.eval(a)
		c.array = outside
		c.stack = append(c.stack, v)
	}
	v := c.apply(f, c.stack[mark:])
	c.stack = c.stack[:mark]
	return v
}

// written is what a range written as an argument of that kind gives, in a
// formula with implicit intersection.
func (c *Call) written(v Value, kind byte) Value {
	switch kind {
	case funcclass.Single, funcclass.Intersected:
		return c.intersect(v)
	case funcclass.Cell:
		if !c.array {
			return c.intersect(v)
		}
	case funcclass.NoRange:
		if a := v.Areas(); len(a) == 1 && (a[0].Rows() > 1 || a[0].Columns() > 1) {
			return ErrorValue(ErrorValueError)
		}
	}
	return v
}

// enter moves into argument i of f, to work out what is written there or,
// when written is false, to read what it gave. It returns what c.array was, to
// be put back after it.
func (c *Call) enter(f *Function, i int, written bool) (outside bool) {
	outside = c.array
	// Only a plain formula under implicit intersection asks.
	if !c.e.legacy || c.entered {
		return outside
	}
	switch f.params.Kind(i) {
	case funcclass.Whole:
		c.array = true
	case funcclass.Single, funcclass.Reset:
		c.array = c.entered
	case funcclass.Expression:
		if written {
			c.array = c.entered
		}
	}
	return outside
}

// oneCell evaluates an argument that takes one value whatever surrounds the
// call, as the test of IF does: under implicit intersection a range there
// gives one cell even inside SUMPRODUCT.
func (c *Call) oneCell(n Node) Value {
	outside := c.array
	c.array = c.entered
	v := c.eval(n)
	if v.kind == KindReference && c.e.legacy && !c.array {
		v = c.intersect(v)
	}
	c.array = outside
	return v
}

// lazy calls a function that evaluates its own arguments. The package's own
// reach them through Eval, which reads them shifted. One added by the caller
// may look at the nodes themselves, so it gets a shifted copy.
func (c *Call) lazy(f *Function, args []Node) Value {
	outside := c.enter(f, 0, true)
	defer func() { c.array = outside }()
	if c.shift.none() || builtins[f.Name] == f {
		return f.Lazy(c, args)
	}
	saved := c.shift
	move := shifter(saved.rows, saved.columns, saved.around)
	moved := make([]Node, len(args))
	for i, a := range args {
		moved[i] = rewrite(a, move)
	}
	c.shift = copyOffset{}
	v := f.Lazy(c, moved)
	c.shift = saved
	return v
}

// evalAt evaluates a tree that was not copied as far as the current one.
func (c *Call) evalAt(n Node, o copyOffset) Value {
	saved := c.shift
	c.shift = o
	v := c.eval(n)
	c.shift = saved
	return v
}

func (c *Call) volatile(f *Function) {
	if f.Volatile && c.e.observer != nil {
		c.e.observer.Volatile(c.at)
	}
}

func (c *Call) invokeValue(fn Value, args []Node) Value {
	switch fn.kind {
	case KindLambda:
		return c.invokeNodes(fn.Lambda(), args)
	case KindError:
		return fn
	}
	return ErrorValue(ErrorValueError)
}

func (c *Call) invokeNodes(l *Lambda, args []Node) Value {
	mark := len(c.stack)
	for _, a := range args {
		v := c.eval(a)
		c.stack = append(c.stack, v)
	}
	v := c.Invoke(l, c.stack[mark:]...)
	c.stack = c.stack[:mark]
	return v
}

// Invoke calls a lambda with the given arguments. A wrong number of
// arguments is #VALUE!, and recursion deeper than allowed is #NUM!.
func (c *Call) Invoke(l *Lambda, args ...Value) Value {
	c.step(1)
	if l == nil || l.set != nil {
		return ErrorValue(ErrorValueError)
	}
	if f := l.builtin; f != nil {
		if !f.accepts(len(args)) {
			return ErrorValue(ErrorValueError)
		}
		c.volatile(f)
		if f.Lazy != nil {
			// A lazy function used by name gets its values through
			// parameters bound to them.
			env := c.env
			nodes := make([]Node, len(args))
			for i, a := range args {
				name := " " + ColumnName(i+1) // no formula can write this name
				c.env = &scope{name: name, value: a, parent: c.env}
				nodes[i] = &NameNode{Name: name}
			}
			v := f.Lazy(c, nodes)
			c.env = env
			return v
		}
		// apply replaces references in place; keep the caller's slice.
		return c.apply(f, slices.Clone(args))
	}
	if len(args) > len(l.params) || len(args) < len(l.params)-l.optional {
		return ErrorValue(ErrorValueError)
	}
	if c.recursion >= c.e.maxRecur {
		return ErrorValue(ErrorNum)
	}
	env := l.env
	for i, p := range l.params {
		v := missingValue
		if i < len(args) {
			v = args[i]
		}
		env = &scope{name: p, value: v, parent: env}
	}
	saved := c.env
	c.env = env
	c.recursion++
	v := c.evalAt(l.body, l.shift)
	c.recursion--
	c.env = saved
	return v
}

// apply prepares the arguments of a function as its parameters ask, then
// calls it, once or once per element.
func (c *Call) apply(f *Function, args []Value) Value {
	var failed Value
	lambda := false
	rows, cols := 0, 0
	for i, v := range args {
		kind := f.kind(i)
		if v.kind == KindReference && c.e.legacy && !c.entered {
			v = c.written(v, f.params.Kind(i))
			args[i] = v
		}
		if kind == ArgAny {
			continue
		}
		missing := v.missing
		if kind == ArgScalar {
			outside := c.enter(f, i, false)
			v = c.operand(v)
			c.array = outside
		} else {
			v = c.Value(v)
		}
		v.missing = missing
		args[i] = v
		switch {
		case v.kind == KindArray && kind == ArgScalar:
			a := v.Array()
			rows, cols = max(rows, a.rows), max(cols, a.cols)
		case v.kind == KindError && !f.HandlesErrors && failed.kind == KindBlank:
			failed = v
		case v.kind == KindLambda:
			if failed.kind == KindBlank {
				failed, lambda = ErrorValue(ErrorValueError), true
			}
		}
	}
	// With an array to lift over, each element finds its own errors, so that
	// an error given for one argument fills the whole result.
	if failed.kind != KindBlank && (rows == 0 || lambda) {
		return failed
	}
	if rows == 0 {
		return f.Eval(c, args)
	}
	out := c.NewArray(rows, cols)
	one := slices.Clone(args)
	for r := range rows {
		for k := range cols {
			failed = Value{}
			for i, v := range args {
				if f.kind(i) == ArgScalar && v.kind == KindArray {
					one[i] = v.Array().broadcast(r, k)
				}
				if one[i].kind == KindError && f.kind(i) != ArgAny && !f.HandlesErrors && failed.kind == KindBlank {
					failed = one[i]
				}
			}
			if failed.kind == KindBlank {
				failed = c.element(f.Eval(c, one))
			}
			out.data[r*cols+k] = failed
		}
	}
	return ArrayValue(out)
}

// element reduces a result to what one element of an array can hold.
func (c *Call) element(v Value) Value {
	v = c.Value(v)
	switch v.kind {
	case KindArray:
		return v.Array().data[0]
	case KindLambda:
		return ErrorValue(ErrorCalc)
	}
	return v
}

// Lift applies fn element by element over scalar and array arguments, the way
// an operator does: arrays of different sizes are matched by repeating a
// single row or column, and positions outside a shorter array are #N/A.
// References are read first. Without any array, fn is called once.
func (c *Call) Lift(fn func(args []Value) Value, args ...Value) Value {
	args = slices.Clone(args)
	rows, cols := 0, 0
	for i := range args {
		args[i] = c.operand(args[i])
		if a := args[i].Array(); a != nil {
			rows, cols = max(rows, a.rows), max(cols, a.cols)
		}
	}
	if rows == 0 {
		return fn(args)
	}
	out := c.NewArray(rows, cols)
	one := make([]Value, len(args))
	for r := range rows {
		for k := range cols {
			for i, v := range args {
				if a := v.Array(); a != nil {
					v = a.broadcast(r, k)
				}
				one[i] = v
			}
			out.data[r*cols+k] = c.element(fn(one))
		}
	}
	return ArrayValue(out)
}
