package spreadsheet

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/depgraph"
)

// The formulas of a workbook as the calculation sees them. A formula cell is a
// node of 28 bytes; formulas that differ only in where they stand, as the
// cells of a shared formula do, have one template between them, and what a
// node reads is worked out from the template each time it is wanted.

type formulaClass uint8

const (
	plainFormula   formulaClass = iota // one value, ranges intersect
	arrayFormula                       // a legacy array formula over a range
	dynamicFormula                     // spills
)

type template struct {
	formula  *calc.Formula
	origin   Ref // the cell the formula is written in
	class    formulaClass
	reads    []pattern
	volatile bool
	external bool // reads another workbook
}

// pattern is a reference of a template.
type pattern struct {
	sheet    int32
	from, to calc.CellRef
	shape    calc.RefShape
	// named is a reference of a defined name, whose relative parts count from
	// A1 and go around the edges of the sheet.
	named bool
	table *calc.TableNode // a structured reference, worked out for each node
}

type node struct {
	sheet, row, rows int32
	tmpl             int32
	formula          uint32 // as the sheet stores it
	col, cols        uint16
}

type nodeKey struct {
	sheet, row int32
	col        uint16
}

func (n *node) key() nodeKey { return nodeKey{n.sheet, n.row, n.col} }

func (n *node) output() depgraph.Rect {
	return depgraph.Rect{Sheet: n.sheet, Row1: n.row, Row2: n.row + n.rows - 1, Col1: n.col, Col2: n.col + n.cols - 1}
}

type dataTable struct {
	sheet       int32
	at          Ref
	ref         Range
	r1, r2      Ref
	twoD, byRow bool
	deleted     bool // an input cell was deleted: the results are #REF!
}

type graph struct {
	nodes      []node // by sheet, row and column
	tmpls      []*template
	dataTables []dataTable
	// byText finds the template of a formula met before.
	byText map[templateKey]int32
	owners *depgraph.Owners
	// restless are the nodes whose template is volatile or reads another
	// workbook.
	restless  []int32
	readIndex *depgraph.Readers // built when first needed
}

func (g *graph) buildOwners(sheets int) {
	outputs := make([]depgraph.Output, len(g.nodes))
	for i := range g.nodes {
		outputs[i] = depgraph.Output{Node: int32(i), Rect: g.nodes[i].output()}
	}
	g.owners = depgraph.NewOwners(sheets, outputs)
	g.readIndex = nil
}

type builder struct {
	w        *Workbook
	g        *graph
	registry *calc.Registry
	sheets   []string
	old      []node // what was collected last time, from the node to look at next
	key      []byte // the buffer of template keys
}

type templateKey struct {
	sheet int32
	class formulaClass
	text  string // the same for copies of a formula: see appendTemplateKey
}

// buildGraph collects the formulas of every sheet.
func (w *Workbook) buildGraph(ctx context.Context, st *calcState, registry *calc.Registry) error {
	// When only formulas have come and gone, those that stayed keep their
	// templates and need not be read again.
	old := st.graph
	if st.reset {
		old = graph{}
	}
	if old.byText == nil {
		old.byText = map[templateKey]int32{}
	}
	st.graph = graph{tmpls: old.tmpls, byText: old.byText}
	b := &builder{w: w, g: &st.graph, registry: registry, sheets: w.order(), old: old.nodes}
	for i, s := range w.sheets {
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.kind != Worksheet || !s.ok() {
			continue
		}
		b.sheet(int32(i), s)
	}
	for i := range st.nodes {
		if t := st.tmpls[st.nodes[i].tmpl]; t.volatile || t.external {
			st.restless = append(st.restless, int32(i))
		}
	}
	st.buildOwners(len(w.sheets))
	return nil
}

func (b *builder) sheet(index int32, s *Sheet) {
	type sharedUse struct {
		tmpl int32
		ok   bool
	}
	shared := map[int32]sharedUse{}
	// A formula stored once and without relative parts has one template.
	fixed := map[uint32]int32{}
	for ri := range s.data.rows {
		row := &s.data.rows[ri]
		for i, id := range row.formulas {
			if id == 0 {
				continue
			}
			at := Ref{int(row.num), int(row.cells[i].col)}
			f := s.data.formula(id)
			n := node{sheet: index, row: int32(at.Row), col: uint16(at.Column), rows: 1, cols: 1, formula: id}
			class := plainFormula
			switch f.kind {
			case DataTableFormula:
				b.dataTable(index, at, f)
				continue
			case ArrayFormula:
				class = arrayFormula
				if row.ext != nil && hasAttr(row.ext.cells[uint16(at.Column)].attrs, "cm") {
					class = dynamicFormula
				}
				g, err := ParseRange(f.ref)
				if err == nil && g.From == at && (g.To.Row-g.From.Row+1) <= calc.DefaultMaxArrayCells/(g.To.Column-g.From.Column+1) {
					n.rows, n.cols = int32(g.To.Row-g.From.Row+1), uint16(g.To.Column-g.From.Column+1)
				}
			}
			t, ok := b.kept(&n, class)
			if ok {
			} else if f.kind == SharedFormula && f.text == "" {
				use, seen := shared[f.si]
				if !seen {
					if a, found := s.anchors[f.si]; found {
						use.tmpl, use.ok = b.template(index, a.ref, a.text, plainFormula)
					}
					shared[f.si] = use
				}
				t, ok = use.tmpl, use.ok
			} else if t, ok = fixed[id]; !ok || class != plainFormula {
				t, ok = b.template(index, at, f.text, class)
				if ok && class == plainFormula && !relative(b.g.tmpls[t].formula) {
					fixed[id] = t
				}
			}
			if !ok {
				b.w.log.Add(diag.Defect{Code: "calc.formula-unreadable", Severity: diag.Dropped,
					Message:  "a formula cannot be read, so its stored value stands",
					Location: diag.Location{Sheet: s.name, Cell: at.String()}})
				continue
			}
			n.tmpl = t
			b.g.nodes = append(b.g.nodes, n)
		}
	}
}

// kept returns the template the formula of the node had, if it is the one it
// had before.
func (b *builder) kept(n *node, class formulaClass) (int32, bool) {
	for len(b.old) > 0 {
		o := &b.old[0]
		switch c := cmp.Or(cmp.Compare(o.sheet, n.sheet), cmp.Compare(o.row, n.row), cmp.Compare(o.col, n.col)); {
		case c < 0:
			b.old = b.old[1:]
			continue
		case c == 0 && o.formula == n.formula && b.g.tmpls[o.tmpl].class == class:
			return o.tmpl, true
		}
		break
	}
	return 0, false
}

// relative reports whether the formula has a reference that moves with it.
func relative(f *calc.Formula) bool {
	found := false
	calc.Walk(f.Root, func(n calc.Node) bool {
		if r, ok := n.(*calc.RefNode); ok {
			from, to := r.From, r.To
			if r.Shape == calc.RefCell {
				to = from
			}
			found = found || !from.AbsRow && r.Shape != calc.RefColumns || !from.AbsColumn && r.Shape != calc.RefRows ||
				!to.AbsRow && r.Shape != calc.RefColumns || !to.AbsColumn && r.Shape != calc.RefRows
		}
		return !found
	})
	return found
}

func hasAttr(attrs, name string) bool {
	found := false
	if attrs != "" {
		rawAttrs([]byte("<c"+attrs+">"), func(n, _, _ []byte) { found = found || string(n) == name })
	}
	return found
}

// template returns the template of the formula written in the cell at.
func (b *builder) template(sheet int32, at Ref, text string, class formulaClass) (int32, bool) {
	// A key from the text alone (marked by a first byte no R1C1 form has) finds the template of a copy without parsing
	// it. Where it cannot tell, the R1C1 form of the parsed formula is the key.
	buf, scanned := appendTemplateKey(append(b.key[:0], 1), text, at)
	b.key = buf
	if scanned {
		if t, ok := b.g.byText[templateKey{sheet, class, string(buf)}]; ok {
			return t, true
		}
	}
	f, err := calc.Parse(text, calc.WithMaxDepth(b.w.lim.MaxFormulaDepth))
	if err != nil {
		return 0, false
	}
	if class == arrayFormula {
		f.Array = true
	}
	var key templateKey
	if scanned {
		key = templateKey{sheet, class, string(buf)}
	} else {
		key = templateKey{sheet, class, f.Format(calc.R1C1(calc.Cell{Row: at.Row, Column: at.Column}), calc.Stored())}
		if t, ok := b.g.byText[key]; ok {
			return t, true
		}
	}
	t := &template{formula: f, origin: at, class: class, volatile: b.registry.IsVolatile(f)}
	b.collect(t, calc.Cell{Sheet: b.sheets[sheet], Row: at.Row, Column: at.Column}, sheet, f.Root, false, map[string]bool{})
	b.g.tmpls = append(b.g.tmpls, t)
	b.g.byText[key] = int32(len(b.g.tmpls) - 1)
	return b.g.byText[key], true
}

func (b *builder) sheetIndex(name string) int32 {
	return int32(slices.IndexFunc(b.sheets, func(s string) bool { return strings.EqualFold(s, name) }))
}

// collect adds the references under root to the template's, following defined
// names.
func (b *builder) collect(t *template, at calc.Cell, host int32, root calc.Node, named bool, inside map[string]bool) {
	name := func(spec calc.SheetSpec, name string) {
		if spec.Book != "" || spec.Path != "" {
			t.external = true
			return
		}
		key := strings.ToLower(spec.First + "!" + name)
		if inside[key] || len(inside) > 64 {
			return
		}
		d, ok := b.w.Resolver().Name(at, spec.First, name)
		if !ok {
			// The name of a table stands for its rows of data.
			if _, table := b.w.Resolver().Table(at, name); table && spec.IsZero() {
				t.reads = append(t.reads, pattern{table: &calc.TableNode{Table: name}})
			}
			return
		}
		if d.Formula == nil {
			return
		}
		t.volatile = t.volatile || b.registry.IsVolatile(d.Formula)
		inside[key] = true
		b.collect(t, at, host, d.Formula.Root, true, inside)
		delete(inside, key)
	}
	calc.Walk(root, func(n calc.Node) bool {
		switch n := n.(type) {
		case *calc.RefNode:
			if n.Sheet.Book != "" || n.Sheet.Path != "" {
				t.external = true
				break
			}
			first := host
			if n.Sheet.First != "" {
				first = b.sheetIndex(n.Sheet.First)
			}
			last := first
			if n.Sheet.Last != "" {
				last = b.sheetIndex(n.Sheet.Last)
			}
			if first < 0 || last < 0 {
				break
			}
			for s := min(first, last); s <= max(first, last); s++ {
				p := pattern{sheet: s, from: n.From, to: n.To, shape: n.Shape, named: named}
				if n.Shape == calc.RefCell {
					p.to = n.From
				}
				t.reads = append(t.reads, p)
			}
		case *calc.TableNode:
			if n.Sheet.Book == "" {
				t.reads = append(t.reads, pattern{table: n})
			}
		case *calc.NameNode:
			name(n.Sheet, n.Name)
		case *calc.CallNode:
			if _, ok := b.registry.Lookup(n.Name); !ok {
				name(calc.SheetSpec{}, n.Name)
			}
		}
		return true
	})
}

// reads calls yield for every rectangle the node is known to read.
func (r *run) reads(n int32, yield func(depgraph.Rect)) {
	st := r.st
	nd := &st.nodes[n]
	r.static(nd, yield)
	for _, rect := range st.extras[nd.key()] {
		yield(rect)
	}
}

// static calls yield for what the node's formula refers to.
func (r *run) static(nd *node, yield func(depgraph.Rect)) {
	t := r.st.tmpls[nd.tmpl]
	for i := range t.reads {
		p := &t.reads[i]
		if p.table != nil {
			if rect, ok := r.tableRect(nd, p.table); ok {
				yield(rect)
			}
			continue
		}
		at := func(v, origin, limit int, abs bool, own int32) (int, bool) {
			switch {
			case abs:
			case p.named:
				v = (v-1+int(own)-1)%limit + 1
			default:
				v += int(own) - origin
			}
			return v, v >= 1 && v <= limit
		}
		r1, ok1 := at(p.from.Row, t.origin.Row, MaxRows, p.from.AbsRow, nd.row)
		r2, ok2 := at(p.to.Row, t.origin.Row, MaxRows, p.to.AbsRow, nd.row)
		c1, ok3 := at(p.from.Column, t.origin.Column, MaxColumns, p.from.AbsColumn, int32(nd.col))
		c2, ok4 := at(p.to.Column, t.origin.Column, MaxColumns, p.to.AbsColumn, int32(nd.col))
		switch p.shape {
		case calc.RefRows:
			c1, c2, ok3, ok4 = 1, MaxColumns, true, true
		case calc.RefColumns:
			r1, r2, ok1, ok2 = 1, MaxRows, true, true
		}
		if ok1 && ok2 && ok3 && ok4 {
			yield(depgraph.Rect{Sheet: p.sheet, Row1: int32(min(r1, r2)), Row2: int32(max(r1, r2)),
				Col1: uint16(min(c1, c2)), Col2: uint16(max(c1, c2))})
		}
	}
}

// tableRect is the block a structured reference of the node names.
func (r *run) tableRect(nd *node, n *calc.TableNode) (depgraph.Rect, bool) {
	at := calc.Cell{Sheet: r.sheets[nd.sheet].name, Row: int(nd.row), Column: int(nd.col)}
	t, ok := r.w.Resolver().Table(at, n.Table)
	sheet, known := r.byName[strings.ToLower(t.Range.Sheet)]
	if !ok || !known {
		return depgraph.Rect{}, false
	}
	a := t.Range
	data1, data2 := a.Row1+t.HeaderRows, a.Row2-t.TotalsRows
	items := n.Items
	if items == 0 {
		items = calc.TableData
	}
	first, last := MaxRows+1, 0
	add := func(want calc.TableItems, r1, r2 int) {
		if items&want != 0 && r1 <= r2 {
			first, last = min(first, r1), max(last, r2)
		}
	}
	add(calc.TableAll, a.Row1, a.Row2)
	add(calc.TableHeaders, a.Row1, data1-1)
	add(calc.TableData, data1, data2)
	add(calc.TableTotals, data2+1, a.Row2)
	add(calc.TableThisRow, int(nd.row), int(nd.row))
	c1, c2 := a.Column1, a.Column2
	if n.First != "" {
		column := func(name string) int {
			return a.Column1 + slices.IndexFunc(t.Columns, func(c string) bool { return strings.EqualFold(c, name) })
		}
		c1 = column(n.First)
		c2 = c1
		if n.Last != "" {
			c2 = column(n.Last)
		}
	}
	if last == 0 || min(c1, c2) < a.Column1 {
		return depgraph.Rect{}, false
	}
	return depgraph.Rect{Sheet: sheet, Row1: int32(first), Row2: int32(last), Col1: uint16(min(c1, c2)), Col2: uint16(max(c1, c2))}, true
}

// dataTable records an f element of type dataTable (ECMA-376 Part 1,
// 18.3.1.40).
func (b *builder) dataTable(sheet int32, at Ref, f formula) {
	g, err := ParseRange(f.ref)
	if err != nil || g.From != at || g.From.Row < 2 || g.From.Column < 2 {
		return
	}
	t := dataTable{sheet: sheet, at: at, ref: g}
	rawAttrs([]byte("<f"+f.attrs+">"), func(name, value, _ []byte) {
		v := string(value)
		switch string(name) {
		case "dt2D":
			t.twoD = isTrue(v)
		case "dtr":
			t.byRow = isTrue(v)
		case "r1":
			t.r1, _ = ParseRef(v)
		case "r2":
			t.r2, _ = ParseRef(v)
		}
	})
	t.deleted = hasTrue(f.attrs, "del1") || t.twoD && hasTrue(f.attrs, "del2")
	if !t.deleted && (!t.r1.Valid() || t.twoD && !t.r2.Valid()) {
		b.w.log.Add(diag.Defect{Code: "calc.data-table", Severity: diag.Dropped,
			Message:  "a data table without its input cell keeps its values",
			Location: diag.Location{Sheet: b.sheets[sheet], Cell: at.String()}})
		return
	}
	if cells := (g.To.Row - g.From.Row + 1) * (g.To.Column - g.From.Column + 1); cells > maxTableCells {
		b.w.log.Add(diag.Defect{Code: "calc.data-table", Severity: diag.Dropped,
			Message:  "a data table of " + strconv.Itoa(cells) + " cells is too large to fill",
			Location: diag.Location{Sheet: b.sheets[sheet], Cell: at.String()}})
		return
	}
	b.g.dataTables = append(b.g.dataTables, t)
}

const maxTableCells = 1 << 18
