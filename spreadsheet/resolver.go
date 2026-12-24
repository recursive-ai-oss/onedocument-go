package spreadsheet

import (
	"math"
	"path/filepath"
	"strings"
	"sync"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/markup"
)

// Resolver gives formulas the workbook they are evaluated in: it is a
// [calc.Resolver] and implements its optional interfaces for sheets, extents,
// names, tables, spills, formulas, cell styles, the file name, phonetic guides,
// subtotals, lookup caching and pivot tables. It has no external workbooks or
// services, so formulas that need them give their error values.
//
// It reads the cached values the cells hold; it calculates nothing. It is safe
// for concurrent use while the workbook is not being changed, and follows
// changes made between uses.
type Resolver struct {
	w       *Workbook
	lookups calc.LookupCache

	mu      sync.Mutex
	extents map[*Sheet]Ref
	names   map[nameKey]string
	parsed  map[string]*calc.Formula
	tables  []calc.Table
	indexed bool // tables has been built

	pivotMu sync.Mutex
	pivots  map[*Sheet][]*pvShown
}

type nameKey struct{ name, scope string }

var (
	_ calc.Resolver          = (*Resolver)(nil)
	_ calc.SheetResolver     = (*Resolver)(nil)
	_ calc.ExtentResolver    = (*Resolver)(nil)
	_ calc.NameResolver      = (*Resolver)(nil)
	_ calc.TableResolver     = (*Resolver)(nil)
	_ calc.SpillResolver     = (*Resolver)(nil)
	_ calc.FormulaResolver   = (*Resolver)(nil)
	_ calc.CellStyleResolver = (*Resolver)(nil)
	_ calc.FileResolver      = (*Resolver)(nil)
	_ calc.PhoneticResolver  = (*Resolver)(nil)
	_ calc.SubtotalResolver  = (*Resolver)(nil)
	_ calc.LookupCacher      = (*Resolver)(nil)
	_ calc.PivotResolver     = (*Resolver)(nil)
)

// Resolver returns the workbook's resolver. It is the same one every time, so
// that what it caches between evaluations is kept.
func (w *Workbook) Resolver() *Resolver {
	w.resOnce.Do(func() { w.resolver = &Resolver{w: w} })
	return w.resolver
}

// stale drops everything the resolver has cached, after a change of more than
// one value.
func (w *Workbook) stale() {
	if w.calc != nil && !w.calc.running {
		w.calc.reset = true
	}
	r := w.resolver
	if r == nil {
		return
	}
	r.lookups.Reset()
	r.pivotMu.Lock()
	r.pivots = nil
	r.pivotMu.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.extents, r.names, r.parsed, r.tables, r.indexed = nil, nil, nil, nil, false
}

// valueChanged drops what was cached about one cell.
func (s *Sheet) valueChanged(at Ref) {
	if c := s.wb.calc; c != nil && !c.running && !c.reset {
		if c.changed == nil {
			c.changed = map[sheetCell]struct{}{}
		}
		c.changed[sheetCell{s, at}] = struct{}{}
	}
	r := s.wb.resolver
	if r == nil {
		return
	}
	r.lookups.Invalidate(calc.Cell{Sheet: s.name, Row: at.Row, Column: at.Column})
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.extents, s)
}

// sheet returns a worksheet that can be read, or nil.
func (r *Resolver) sheet(name string) *Sheet {
	if s := r.w.Sheet(name); s.ok() {
		return s
	}
	return nil
}

func (r *Resolver) cell(c calc.Cell) (Cell, bool) {
	s := r.sheet(c.Sheet)
	at := Ref{c.Row, c.Column}
	if s == nil || !at.Valid() {
		return Cell{}, false
	}
	return Cell{s: s, ref: at}, true
}

var calcErrors = func() map[string]calc.ErrorCode {
	m := map[string]calc.ErrorCode{}
	for c := calc.ErrorNull; c <= calc.ErrorExternal; c++ {
		m[c.String()] = c
	}
	return m
}()

// calcValue is the value of a stored cell as formulas see it.
func calcValue(v Value) calc.Value {
	switch v.Type {
	case Number:
		return calc.NumberValue(v.Number)
	case String:
		return calc.TextValue(v.Text)
	case Bool:
		return calc.BoolValue(v.Bool)
	case Error:
		if code, ok := calcErrors[v.Text]; ok {
			return calc.ErrorValue(code)
		}
		return calc.ErrorValue(calc.ErrorValueError)
	}
	return calc.Value{}
}

// stored is the value of a stored cell of s as formulas see it.
func stored(s *Sheet, at Ref, x *cell) calc.Value {
	// Most cells read hold numbers or text, which need no other form on the
	// way.
	switch x.kind {
	case kNumber:
		return calc.NumberValue(x.number())
	case kShared, kStr, kInline:
		return calc.TextValue(Cell{s: s, ref: at}.str(x).text)
	}
	return calcValue(Cell{s: s, ref: at}.valueOf(x))
}

// Cell implements [calc.Resolver].
func (r *Resolver) Cell(c calc.Cell) calc.Value {
	at, ok := r.cell(c)
	if !ok {
		return calc.Value{}
	}
	x, _ := at.s.data.lookup(at.ref)
	if x == nil {
		return calc.Value{}
	}
	return stored(at.s, at.ref, x)
}

// Cells implements [calc.Resolver].
func (r *Resolver) Cells(a calc.Area, visit func(row, col int, v calc.Value) bool) {
	s := r.sheet(a.Sheet)
	if s == nil || a.Book != "" {
		return
	}
	first, _ := s.data.find(a.Row1)
	for k := first; k < len(s.data.rows) && int(s.data.rows[k].num) <= a.Row2; k++ {
		row := &s.data.rows[k]
		i, _ := row.find(a.Column1)
		for ; i < len(row.cells) && int(row.cells[i].col) <= a.Column2; i++ {
			x := &row.cells[i]
			if x.kind == kEmpty {
				continue
			}
			at := Ref{int(row.num), int(x.col)}
			if !visit(at.Row, at.Column, stored(s, at, x)) {
				return
			}
		}
	}
}

// Sheets implements [calc.SheetResolver].
func (r *Resolver) Sheets() []string { return r.w.order() }

// Extent implements [calc.ExtentResolver].
func (r *Resolver) Extent(sheet string) (rows, cols int) {
	s := r.sheet(sheet)
	if s == nil {
		return 0, 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	last, ok := r.extents[s]
	if !ok {
		g, _ := s.data.bounds()
		last = g.To
		if r.extents == nil {
			r.extents = map[*Sheet]Ref{}
		}
		r.extents[s] = last
	}
	return last.Row, last.Column
}

// definition returns the text of the name with exactly this scope.
func (r *Resolver) definition(name, scope string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.names == nil {
		r.names = map[nameKey]string{}
		for _, d := range r.w.Names() {
			r.names[nameKey{strings.ToLower(d.Name), strings.ToLower(d.Sheet)}] = d.Formula
		}
	}
	text, ok := r.names[nameKey{strings.ToLower(name), strings.ToLower(scope)}]
	return text, ok
}

func (r *Resolver) parse(text string) *calc.Formula {
	r.mu.Lock()
	defer r.mu.Unlock()
	f, ok := r.parsed[text]
	if !ok {
		f, _ = calc.Parse(text, calc.WithMaxDepth(r.w.lim.MaxFormulaDepth))
		if r.parsed == nil {
			r.parsed = map[string]*calc.Formula{}
		}
		r.parsed[text] = f
	}
	return f
}

// Name implements [calc.NameResolver]: the sheet's own name comes before the
// workbook's. A name whose formula cannot be read is #NAME?.
func (r *Resolver) Name(at calc.Cell, sheet, name string) (calc.Definition, bool) {
	scope := sheet
	if scope == "" {
		scope = at.Sheet
	}
	text, ok := r.definition(name, scope)
	if !ok {
		text, ok = r.definition(name, "")
	}
	if !ok {
		return calc.Definition{}, false
	}
	if f := r.parse(text); f != nil {
		return calc.Definition{Formula: f}, true
	}
	return calc.Definition{Value: calc.ErrorValue(calc.ErrorName)}, true
}

func (r *Resolver) allTables() []calc.Table {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.indexed {
		for _, s := range r.w.sheets {
			if s.kind != Worksheet {
				continue
			}
			for _, t := range s.Tables() {
				r.tables = append(r.tables, t.calcTable())
			}
		}
		r.indexed = true
	}
	return r.tables
}

// Table implements [calc.TableResolver].
func (r *Resolver) Table(at calc.Cell, name string) (calc.Table, bool) {
	for _, t := range r.allTables() {
		if name != "" && strings.EqualFold(t.Name, name) ||
			name == "" && strings.EqualFold(t.Range.Sheet, at.Sheet) && t.Range.Contains(at.Row, at.Column) {
			return t, true
		}
	}
	return calc.Table{}, false
}

// Spill implements [calc.SpillResolver].
func (r *Resolver) Spill(c calc.Cell) (calc.Area, bool) {
	at, ok := r.cell(c)
	if !ok {
		return calc.Area{}, false
	}
	f, ok := at.Formula()
	if !ok || !f.Spill {
		return calc.Area{}, false
	}
	g := f.Range
	return calc.Area{Sheet: at.s.name, Row1: g.From.Row, Column1: g.From.Column, Row2: g.To.Row, Column2: g.To.Column}, true
}

// Formula implements [calc.FormulaResolver]. Every cell of an array formula
// has the formula, in braces.
func (r *Resolver) Formula(c calc.Cell) (string, bool) {
	at, ok := r.cell(c)
	if !ok {
		return "", false
	}
	for _, g := range at.s.data.arrays {
		if !g.Contains(at.ref) {
			continue
		}
		f, ok := (Cell{s: at.s, ref: g.From}).Formula()
		if ok && f.Kind == ArrayFormula {
			if !f.Spill {
				return "{=" + f.Text + "}", true
			}
			if at.ref == g.From {
				return "=" + f.Text, true
			}
		}
		return "", false
	}
	f, ok := at.Formula()
	if !ok || f.Text == "" {
		return "", false
	}
	return "=" + f.Text, true
}

// CellStyle implements [calc.CellStyleResolver].
func (r *Resolver) CellStyle(c calc.Cell) calc.CellStyle {
	at, ok := r.cell(c)
	if !ok {
		return calc.CellStyle{}
	}
	index := int(at.inheritedStyle())
	if x, _ := at.get(); x != nil {
		index = int(x.style)
	}
	st := r.w.Styles().Style(index)
	out := calc.CellStyle{NumberFormat: st.NumberFormat, Unlocked: st.Unlocked}
	col := at.s.columnInfo(c.Column)
	width, has := col.width, col.hasWidth
	if !has {
		width = attrFloat(at.s.root().Child(nsMain, "sheetFormatPr"), "defaultColWidth", 0)
	}
	if width > 0 {
		// A stored width holds five pixels of padding over its characters of
		// seven pixels (ECMA-376 Part 1, 18.3.1.13).
		out.Width = math.Round((width-5.0/7)*100) / 100
	}
	out.CustomWidth = col.customWidth
	if _, formula := at.Formula(); !formula && at.Type() == String {
		switch st.Alignment.Horizontal {
		case "left":
			out.Prefix = "'"
		case "right":
			out.Prefix = `"`
		case "center":
			out.Prefix = "^"
		case "fill":
			out.Prefix = `\`
		}
	}
	return out
}

// FileName implements [calc.FileResolver] with the file the workbook was
// opened from or last saved to; both are "" for a workbook of no file.
func (r *Resolver) FileName() (dir, name string) {
	if r.w.path == "" {
		return "", ""
	}
	path, err := filepath.Abs(r.w.path)
	if err != nil {
		path = r.w.path
	}
	return filepath.Split(path)
}

// Phonetic implements [calc.PhoneticResolver] with the phonetic runs of the
// cell's text (ECMA-376 Part 1, 18.4.6).
func (r *Resolver) Phonetic(c calc.Cell) (string, bool) {
	at, ok := r.cell(c)
	if !ok {
		return "", false
	}
	x, _ := at.get()
	if x == nil {
		return "", false
	}
	p := at.str(x)
	if !strings.Contains(p.rich, "rPh") {
		return "", false
	}
	name, decl := "x", `xmlns="`+nsMain+`"`
	if prefix := at.prefix(x); prefix != "" {
		name, decl = prefix+":x", `xmlns:`+prefix+`="`+nsMain+`"`
	}
	doc, err := markup.Parse([]byte("<"+name+" "+decl+">"+p.rich+"</"+name+">"), markup.WithLimits(r.w.lim))
	if err != nil {
		return "", false
	}
	var b strings.Builder
	found := false
	for n := range doc.Root().Elements() {
		if n.Is(nsMain, "rPh") {
			b.WriteString(decodeText(textOf(n.Child(nsMain, "t"))))
			found = true
		}
	}
	return b.String(), found
}

// RowHidden implements [calc.SubtotalResolver]. A hidden row of the data of a
// filter that has criteria counts as hidden by the filter.
func (r *Resolver) RowHidden(sheet string, row int) (byHand, byFilter bool) {
	s := r.sheet(sheet)
	if s == nil || !s.Row(row).Hidden() {
		return false, false
	}
	filtered := func(filter markup.Node) bool {
		g, err := ParseRange(attr(filter, "ref"))
		return err == nil && row > g.From.Row && row <= g.To.Row && !filter.Child(nsMain, "filterColumn").IsZero()
	}
	if filtered(s.root().Child(nsMain, "autoFilter")) {
		return false, true
	}
	for _, t := range s.Tables() {
		if filtered(t.x.root().Child(nsMain, "autoFilter")) {
			return false, true
		}
	}
	return true, false
}

// IsSubtotal implements [calc.SubtotalResolver].
func (r *Resolver) IsSubtotal(c calc.Cell) bool {
	at, ok := r.cell(c)
	if !ok {
		return false
	}
	f, ok := at.Formula()
	if !ok {
		return false
	}
	upper := strings.ToUpper(f.Text)
	if !strings.Contains(upper, "SUBTOTAL(") && !strings.Contains(upper, "AGGREGATE(") {
		return false
	}
	parsed := r.parse(f.Text)
	if parsed == nil {
		return false
	}
	found := false
	calc.Walk(parsed.Root, func(n calc.Node) bool {
		if call, ok := n.(*calc.CallNode); ok {
			name := strings.ToUpper(call.Name)
			found = found || name == "SUBTOTAL" || name == "AGGREGATE"
		}
		return !found
	})
	return found
}

// LookupCache implements [calc.LookupCacher].
func (r *Resolver) LookupCache() *calc.LookupCache { return &r.lookups }
