package spreadsheet

import (
	"context"
	"math"
	"runtime"
	"slices"
	"time"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/depgraph"
	"recursiveai.org/go/onedocument/numfmt"
)

// Recalculation says what one [Workbook.Recalculate] did.
type Recalculation struct {
	// Formulas is the number of formulas in the workbook. An array formula
	// counts once and data tables are not counted.
	Formulas int
	// Evaluated is how many of them were computed this time.
	Evaluated int
	// Full reports that every formula was computed, whatever had changed.
	Full bool
	// Circular lists the circular references met: the cells of each, by
	// sheet and address, such as "Sheet1!A1". Without iterative calculation
	// they keep the values they have; one without a value gets 0.
	Circular [][]string
	// Unsettled reports that iterative calculation ran out of iterations, or
	// that spilled results kept moving.
	Unsettled bool
	// SpillErrors is how many of the formulas computed had no room to spill
	// and show #SPILL!.
	SpillErrors int
	// DataTableCells is the number of data table results computed.
	DataTableCells int
	// IteratedCells is the number of formulas on circular references computed
	// by iteration, and IterationRounds the most rounds one circle took.
	IteratedCells, IterationRounds int
	// ExternalResolved counts the linked workbooks read from those
	// [WithExternalWorkbooks] supplied, and ExternalMissing those for which
	// the values stored in the file were used.
	ExternalResolved, ExternalMissing int
	// Kept lists, in the order of sheets, rows and columns, the cells computed
	// this time that kept the values they held, because their formulas call a
	// function whose service was not provided; see [WithServices].
	Kept []KeptResult
}

// KeptResult is one cell of [Recalculation.Kept].
type KeptResult struct {
	// Cell is the sheet and address, such as "Sheet1!A1". An array or dynamic
	// array formula is listed once, by its first cell, and keeps its whole
	// range.
	Cell string
	// Function is the first function met that nothing answered, such as
	// "WEBSERVICE".
	Function string
}

type calcConfig struct {
	locale   *numfmt.Locale
	full     bool
	workers  int
	registry *calc.Registry
	services calc.ServiceResolver
	external func(context.Context, string) (*Workbook, error)
	clock    func() time.Time
	seed     uint64
	// storedOnly is [StoredValuesOnly].
	storedOnly bool
}

// CalcOption changes how formulas are calculated by
// [Workbook.Recalculate], [Cell.Evaluate], [Workbook.GoalSeek] and
// [Workbook.SetDisplayCalculation].
type CalcOption interface{ applyCalc(*calcConfig) }

type calcOption func(*calcConfig)

func (o calcOption) applyCalc(c *calcConfig) { o(c) }

// Full computes every formula, not only those that depend on what changed.
func Full() CalcOption { return calcOption(func(c *calcConfig) { c.full = true }) }

// WithWorkers sets the most goroutines that compute formulas at once. The default,
// and any number below 1, is [runtime.GOMAXPROCS]. The number never changes a
// result.
func WithWorkers(n int) CalcOption { return calcOption(func(c *calcConfig) { c.workers = n }) }

// WithFunctions uses the functions of r, which may add to the built-in ones.
// Functions are called from several goroutines unless [WithWorkers] is 1.
func WithFunctions(r *calc.Registry) CalcOption {
	return calcOption(func(c *calcConfig) { c.registry = r })
}

// WithServices answers the functions that need a service, such as WEBSERVICE
// and RTD; nothing is ever fetched by this package. The functions are those of
// [calc.ServiceResolver]. It is called from several goroutines unless
// [WithWorkers] is 1.
//
// Where a service is not provided, because this option is not given or s
// declines, a formula that calls for it keeps the value its cell holds, from
// the file or from an earlier calculation, so that saving does not lose it.
// Formulas that read the cell compute from that value, and the cell is listed
// in [Recalculation.Kept]. A cell without a value gets the function's offline
// result, an error value.
func WithServices(s calc.ServiceResolver) CalcOption {
	return calcOption(func(c *calcConfig) { c.services = s })
}

// WithExternalWorkbooks supplies the workbooks that external references name.
// open is called once for each linked workbook, with the target the file
// records, before formulas are computed. It returns nil and no error to
// decline; the values stored in the file are then used, as they are without
// this option. An error is recorded as a defect and treated the same way.
// Values read from a workbook that was supplied replace the stored ones.
func WithExternalWorkbooks(open func(ctx context.Context, target string) (*Workbook, error)) CalcOption {
	return calcOption(func(c *calcConfig) { c.external = open })
}

// WithClock sets the time that TODAY, NOW and dates written without a year
// see. The default is time.Now, read once for each calculation.
func WithClock(now func() time.Time) CalcOption {
	return calcOption(func(c *calcConfig) { c.clock = now })
}

// WithLocale reads and writes numbers in text by the separators of l while
// computing, as [calc.WithLocale] does. The formulas stored in the file do not
// depend on it.
func WithLocale(l *numfmt.Locale) CalcOption {
	return calcOption(func(c *calcConfig) { c.locale = l })
}

// WithRandomSeed chooses the numbers of RAND, RANDBETWEEN and the other random
// functions. They depend on the seed, on the cell and on how many times the
// workbook has been recalculated, so each recalculation gives new ones and the
// same calls on the same file give the same ones. The default seed is 0.
func WithRandomSeed(seed uint64) CalcOption {
	return calcOption(func(c *calcConfig) { c.seed = seed })
}

func newCalcConfig(opts []CalcOption) calcConfig {
	var c calcConfig
	for _, o := range opts {
		o.applyCalc(&c)
	}
	if c.workers < 1 {
		c.workers = runtime.GOMAXPROCS(0)
	}
	if c.clock == nil {
		c.clock = time.Now
	}
	now := c.clock()
	c.clock = func() time.Time { return now }
	return c
}

// calcState is what a workbook keeps from one calculation to the next.
type calcState struct {
	graph
	// reset asks for everything to be built and computed again, after a
	// change that is not one of values or formulas of single cells.
	reset bool
	// rebuild asks for the formulas to be collected again.
	rebuild bool
	// running is set while results are written, which are not edits.
	running bool
	// changed holds the cells edited since the last calculation.
	changed map[sheetCell]struct{}
	// extras holds, by formula cell, what its last computation read that the
	// formula's text does not show, as with INDIRECT.
	extras   map[nodeKey][]depgraph.Rect
	volatile map[nodeKey]bool
	// blocked holds the spilling formulas that had no room.
	blocked map[nodeKey]bool
	count   uint64
}

type sheetCell struct {
	s  *Sheet
	at Ref
}

// Recalculate computes formulas and stores their results as the cells' values.
//
// The first call computes every formula. Later calls compute those that depend
// on cells changed since, and the volatile ones such as NOW and RAND; the
// result is the same as computing everything. After a change of rows, columns,
// sheets, names or tables, everything is computed again. Changes made through
// [Sheet.Node] need [Sheet.Touch] to be seen.
//
// Array formulas fill their ranges and dynamic array formulas spill, giving
// #SPILL! where there is no room. Data tables are filled. Circular references
// are reported in the result and keep their values, or 0 where they have
// none, unless the workbook allows iterative calculation; see [Workbook.Calculation]. A formula that cannot be read keeps
// its stored value and is recorded in [Workbook.Defects].
//
// It changes the workbook: nothing else may use it meanwhile. Opening a
// workbook never calculates it.
func (w *Workbook) Recalculate(opts ...CalcOption) (Recalculation, error) {
	return w.RecalculateContext(context.Background(), opts...)
}

// RecalculateContext is [Workbook.Recalculate], abandoned when ctx is done,
// with the context's error. Some formulas then have new values and some do
// not; the next call computes all of them.
func (w *Workbook) RecalculateContext(ctx context.Context, opts ...CalcOption) (Recalculation, error) {
	cfg := newCalcConfig(opts)
	if err := ctx.Err(); err != nil {
		return Recalculation{}, err
	}
	st := w.calc
	if st == nil {
		st = &calcState{reset: true}
		w.calc = st
	}
	// A change of format can change any value when formulas see numbers as
	// they are shown.
	full := cfg.full || st.reset || w.Calculation().PrecisionAsDisplayed
	if st.reset {
		st.extras, st.volatile, st.blocked, st.changed = nil, nil, nil, nil
	}
	if st.reset || st.rebuild {
		if err := w.buildGraph(ctx, st, cfg.registry); err != nil {
			st.reset = true
			return Recalculation{}, err
		}
	}
	st.count++
	r := w.newRun(ctx, st, cfg)
	r.report = Recalculation{Formulas: len(st.nodes), Full: full}
	st.running = true
	defer func() { st.running = false }()
	st.reset = true // until the calculation is through
	if err := r.all(full); err != nil {
		return r.report, err
	}
	st.reset, st.rebuild, st.changed = false, false, nil
	for i, done := range r.done {
		if done {
			r.report.Evaluated++
			if st.blocked[st.nodes[i].key()] {
				r.report.SpillErrors++
			}
		}
	}
	r.report.IteratedCells = len(r.iterated)
	for _, l := range r.links.links {
		switch {
		case l.Target == "":
		case l.live != nil:
			r.report.ExternalResolved++
		default:
			r.report.ExternalMissing++
		}
	}
	r.writeLinkCaches()
	r.report.Kept = r.keptResults()
	w.clearRecalculationMark()
	return r.report, nil
}

// all computes what needs it.
func (r *run) all(full bool) error {
	st := r.st
	var dirty []int32
	if full {
		dirty = make([]int32, len(st.nodes))
		for i := range dirty {
			dirty[i] = int32(i)
		}
	} else {
		var nodes []int32
		var cells []nodeKey
		for c := range st.changed {
			if i, ok := r.index[c.s]; ok {
				cells = append(cells, nodeKey{i, int32(c.at.Row), uint16(c.at.Column)})
			}
		}
		for _, i := range st.restless {
			if t := st.tmpls[st.nodes[i].tmpl]; t.volatile || t.external && r.cfg.external != nil {
				nodes = append(nodes, i)
			}
		}
		// Found volatile or blocked by a calculation before.
		if len(st.volatile) > 0 || len(st.blocked) > 0 {
			for i := range st.nodes {
				if k := st.nodes[i].key(); st.volatile[k] || st.blocked[k] {
					nodes = append(nodes, int32(i))
				}
			}
		}
		dirty = r.closure(cells, nodes)
	}
	changed := full || len(dirty) > 0 || len(st.changed) > 0
	if err := r.solve(dirty); err != nil {
		return err
	}
	// Data tables follow every calculation that could have touched them, and
	// what reads them follows them.
	for pass := 0; changed && pass < 3 && len(st.dataTables) > 0; pass++ {
		if r.noTables && !full {
			break
		}
		cells, err := r.fillDataTables()
		if err != nil {
			return err
		}
		if len(cells) == 0 {
			break
		}
		if err := r.solve(slices.DeleteFunc(r.closure(cells, nil), func(n int32) bool { return !r.wants(n) })); err != nil {
			return err
		}
	}
	return nil
}

// closure returns the formulas that hold or depend on the cells, and the nodes
// given with all that depends on them.
func (r *run) closure(cells []nodeKey, nodes []int32) []int32 {
	st := r.st
	readers := r.readers()
	seen := make([]bool, len(st.nodes))
	var out []int32
	add := func(n int32) {
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	for _, n := range nodes {
		add(n)
	}
	for _, c := range cells {
		if n, ok := st.owners.Owner(c.sheet, c.row, c.col); ok {
			add(n)
		}
		readers.Take(c.sheet, c.row, c.col, add)
	}
	for i := 0; i < len(out); i++ {
		o := st.nodes[out[i]].output()
		for row := o.Row1; row <= o.Row2; row++ {
			for col := int(o.Col1); col <= int(o.Col2); col++ {
				readers.Take(o.Sheet, row, uint16(col), add)
			}
		}
	}
	readers.Reset()
	slices.Sort(out)
	return out
}

func (r *run) readers() *depgraph.Readers {
	st := r.st
	if st.readIndex == nil {
		x := depgraph.NewReaders()
		for i := range st.nodes {
			r.reads(int32(i), func(rect depgraph.Rect) { x.Add(rect, int32(i)) })
		}
		x.Build()
		st.readIndex = x
	}
	return st.readIndex
}

const (
	// batch is the most formulas computed before their results are stored.
	// It does not depend on the number of workers, so nothing does.
	batch = 4096
	// parallelFrom is the fewest formulas worth sharing between goroutines.
	parallelFrom = 64
	// heavyFrom is the fewest cells the ranges of a smaller group hold that
	// make it worth sharing.
	heavyFrom = 4096
	// maxRounds bounds how often results may move what others read.
	maxRounds = 100
	// orderedRounds is after how many rounds the formulas left are computed
	// one at a time, each after what it turns out to read.
	orderedRounds = 8
	// maxFilled bounds the cells that array formulas and spilled results fill
	// in one calculation.
	maxFilled = 1 << 23
	// largeResult is the cells above which an array counts towards maxHeld,
	// the most cells of results that wait to be stored.
	largeResult = 1 << 12
	maxHeld     = 1 << 20
)

// solve computes the given formulas, in an order that computes what a formula
// reads before it.
func (r *run) solve(queue []int32) error {
	st := r.st
	output := func(n int32) depgraph.Rect { return st.nodes[n].output() }
	pending := st.owners.NewSet(len(st.nodes), queue, output)
	for round := 0; len(queue) > 0; round++ {
		if round == maxRounds {
			r.unsettled("the results of spilling formulas keep changing")
			break
		}
		// The queue is put in the order of the levels, or past those rounds
		// of the formulas' numbers, with no level.
		var level []int32
		if round < orderedRounds {
			level = st.owners.Levels(queue, output, r.reads)
		} else {
			slices.Sort(queue)
			level = slices.Repeat([]int32{-1}, len(queue))
		}
		var next []int32
		var moved []nodeKey
		var movers []int32
		i := 0
		for i < len(queue) && level[i] >= 0 {
			j := i + 1
			for j < len(queue) && j-i < batch && level[j] == level[i] {
				j++
			}
			group := queue[i:j]
			i = j
			r.held.Store(0)
			results, err := r.compute(group)
			if err != nil {
				return err
			}
			// Who read what is not yet computed is decided before any result
			// of the group is stored.
			// The order sees to what a formula's text refers to, unless a
			// formula it refers to has had to wait.
			late := len(next) > 0
			for k, n := range group {
				check := func(rect depgraph.Rect) {
					pending.Each(rect, func(m int32) {
						if m != n {
							results[k].early = true
						}
					})
				}
				for _, rect := range results[k].reads {
					check(rect)
				}
				if late {
					r.static(&st.nodes[n], check)
				}
			}
			for k, n := range group {
				res := &results[k]
				if res.early {
					r.remember(n, res)
					next = append(next, n)
					continue
				}
				pending.Remove(n, output(n))
				if res.dropped {
					if err := r.again(n, res); err != nil {
						return err
					}
				}
				cells := r.commit(n, res)
				res.value = calc.Value{}
				if len(cells) > 0 {
					moved = append(moved, cells...)
					movers = append(movers, n)
				}
			}
		}
		// What is left is on a circle of reads, or reads from one.
		if rest := queue[i:]; len(rest) > 0 {
			cells, by, err := r.circles(rest, pending)
			if err != nil {
				return err
			}
			moved, movers = append(moved, cells...), append(movers, by...)
			next = slices.DeleteFunc(next, func(n int32) bool { return !pending.Has(n) })
		}
		if r.reshaped {
			r.reshaped = false
			st.buildOwners(len(r.sheets))
			pending = st.owners.NewSet(len(st.nodes), next, output)
		}
		// Formulas that read a cell a result has spilled into, and were
		// computed before it, are computed again.
		if len(moved) > 0 {
			for _, n := range r.closure(moved, nil) {
				if !pending.Has(n) && !slices.Contains(movers, n) && r.wants(n) {
					pending.Add(n, output(n))
					next = append(next, n)
				}
			}
		}
		queue = next
	}
	return nil
}

// circles computes the formulas left over by solve: it finds, by what they
// read as they are computed, which are really circular (Tarjan's strongly
// connected components, without recursion).
func (r *run) circles(rest []int32, pending *depgraph.Set) (moved []nodeKey, movers []int32, err error) {
	st := r.st
	w := r.worker()
	w.host.all = true
	type frame struct {
		n        int32
		children []int32
		next     int
		self     bool
	}
	index := map[int32]int{}
	low := map[int32]int{}
	onStack := map[int32]bool{}
	var stack []int32
	var frames []*frame
	var result evaluation
	eval := func(f *frame) {
		result = w.eval(f.n)
		f.children, f.next = f.children[:0], 0
		for _, rect := range result.every {
			pending.Each(rect, func(m int32) {
				if m == f.n {
					f.self = true
				} else {
					f.children = append(f.children, m)
				}
			})
		}
		slices.Sort(f.children)
		f.children = slices.Compact(f.children)
	}
	enter := func(n int32) {
		index[n], low[n] = len(index), len(index)
		onStack[n] = true
		stack = append(stack, n)
		f := &frame{n: n}
		frames = append(frames, f)
		eval(f)
	}
	store := func(n int32, res *evaluation) {
		if cells := r.commit(n, res); len(cells) > 0 {
			moved, movers = append(moved, cells...), append(movers, n)
		}
	}
	for _, root := range rest {
		if _, seen := index[root]; seen || !pending.Has(root) {
			continue
		}
		enter(root)
	walk:
		for len(frames) > 0 {
			if err := r.ctx.Err(); err != nil {
				return nil, nil, err
			}
			f := frames[len(frames)-1]
			for f.next < len(f.children) {
				c := f.children[f.next]
				f.next++
				if _, seen := index[c]; !seen {
					if pending.Has(c) {
						enter(c)
						continue walk
					}
				} else if onStack[c] {
					low[f.n] = min(low[f.n], index[c])
				}
			}
			if low[f.n] == index[f.n] {
				if stack[len(stack)-1] == f.n && !f.self {
					// Not circular. What it reads now may differ from what it
					// read before those were computed.
					eval(f)
					if slices.ContainsFunc(f.children, pending.Has) || f.self {
						continue
					}
					pending.Remove(f.n, st.nodes[f.n].output())
					store(f.n, &result)
					onStack[f.n] = false
					stack = stack[:len(stack)-1]
				} else {
					at := slices.Index(stack, f.n)
					members := slices.Clone(stack[at:])
					stack = stack[:at]
					slices.Sort(members)
					for _, m := range members {
						onStack[m] = false
						pending.Remove(m, st.nodes[m].output())
					}
					if err := r.circle(w, members, store); err != nil {
						return nil, nil, err
					}
				}
			}
			frames = frames[:len(frames)-1]
			if len(frames) > 0 {
				p := frames[len(frames)-1]
				low[p.n] = min(low[p.n], low[f.n])
			}
		}
	}
	return moved, movers, r.merge(w)
}

// circle gives the formulas of one circular reference their values.
func (r *run) circle(w *worker, members []int32, store func(int32, *evaluation)) error {
	cells := make([]string, len(members))
	for i, m := range members {
		n := &r.st.nodes[m]
		cells[i] = quoteSheet(r.sheets[n.sheet].name) + "!" + Ref{int(n.row), int(n.col)}.String()
	}
	r.report.Circular = append(r.report.Circular, cells)
	if !r.settings.Iterative {
		r.defect("calc.circular", members[0], "a circular reference: "+cells[0])
		// As in Excel, the cells of a circular reference keep the values they
		// have, and one that has none yet shows 0.
		for _, m := range members {
			if n := &r.st.nodes[m]; r.value(n.sheet, Ref{int(n.row), int(n.col)}).Type == Empty {
				store(m, &evaluation{value: calc.NumberValue(0)})
			}
		}
		return nil
	}
	if r.iterated == nil {
		r.iterated = map[int32]bool{}
	}
	for _, m := range members {
		r.iterated[m] = true
	}
	for round := range r.settings.IterateCount {
		r.report.IterationRounds = max(r.report.IterationRounds, round+1)
		if err := r.ctx.Err(); err != nil {
			return err
		}
		largest := 0.0
		for _, m := range members {
			res := w.eval(m)
			old := r.st.nodes[m]
			before := r.value(old.sheet, Ref{int(old.row), int(old.col)})
			store(m, &res)
			after := r.value(old.sheet, Ref{int(old.row), int(old.col)})
			switch {
			case before.Type == Number && after.Type == Number:
				largest = max(largest, math.Abs(after.Number-before.Number))
			case before != after:
				largest = math.Inf(1)
			}
		}
		if largest <= r.settings.MaxChange {
			return nil
		}
	}
	r.unsettled("iterative calculation did not settle: " + cells[0])
	return nil
}

func (r *run) unsettled(msg string) {
	r.report.Unsettled = true
	r.w.log.Add(diag.Defect{Code: "calc.not-converged", Severity: diag.Repaired, Message: msg})
}

// again computes a formula whose result was not kept.
func (r *run) again(n int32, res *evaluation) error {
	r.held.Store(0)
	w := r.worker()
	*res = w.eval(n)
	return r.merge(w)
}
