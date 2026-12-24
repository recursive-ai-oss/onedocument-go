package spreadsheet

import (
	"math"
	"slices"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/pyscript"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/numfmt"
)

// ValueType is the type of a cell's value.
type ValueType uint8

// The value types. A date is a Number shown with a date format.
const (
	Empty ValueType = iota
	Number
	String
	Bool
	Error
)

var valueTypeNames = [...]string{"empty", "number", "string", "bool", "error"}

// String returns "empty", "number", "string", "bool" or "error".
func (t ValueType) String() string {
	if int(t) < len(valueTypeNames) {
		return valueTypeNames[t]
	}
	return "unknown"
}

// Value is the value of a cell. Only the field that goes with Type is set; the
// others are zero, so [Value.AsNumber], [Value.AsText] and [Value.AsBool] tell
// a zero from a value of another type.
//
// It is what a file stores in one cell, so it is a small struct that is read
// and written without allocating. [calc.Value] is what formulas compute with and
// what [Cell.Evaluate] returns: it can also be an array or a function, which no
// cell holds.
type Value struct {
	Type   ValueType
	Number float64
	// Text is the text of a String, or the code of an Error such as "#N/A".
	Text string
	Bool bool
}

// AsNumber returns the number, and false for a value that is not a Number.
func (v Value) AsNumber() (float64, bool) { return v.Number, v.Type == Number }

// AsText returns the text of a String, and false for any other value, error
// values included.
func (v Value) AsText() (string, bool) {
	if v.Type != String {
		return "", false
	}
	return v.Text, true
}

// AsBool returns the boolean, and false for ok when the value is not a Bool.
func (v Value) AsBool() (value, ok bool) { return v.Bool, v.Type == Bool }

// FormulaKind says how a formula is stored (ECMA-376 Part 1, 18.18.6).
type FormulaKind uint8

// The kinds of formula. A SharedFormula is one written once for a block of
// cells; an ArrayFormula computes a whole range from one cell.
const (
	NormalFormula FormulaKind = iota
	SharedFormula
	ArrayFormula
	DataTableFormula
)

// Formula is the formula of a cell.
type Formula struct {
	// Text is the formula without the leading "=", as a user reads it: the
	// prefixes a file stores newer functions with (_xlfn. and the like) are not
	// shown, and the functions that stand for @ and # are written so. For a
	// cell of a shared formula it is the text as it reads in this cell.
	Text string
	Kind FormulaKind
	// Range is the range an array or data table formula fills, or the block of
	// a shared formula on the cell that holds its text; else it is zero.
	Range Range
	// Spill reports an array formula that resizes with its result, a dynamic
	// array.
	Spill bool
	// RowInput and ColumnInput are the input cells of a data table formula,
	// which has no text; see [Cell.SetDataTableFormula]. The zero Ref is none.
	RowInput, ColumnInput Ref
}

// Cell is a place in a worksheet. It is a small value that can be copied; what
// it reads is always what the sheet holds now. The zero Cell reads as empty and
// refuses changes.
type Cell struct {
	s   *Sheet
	ref Ref
	// bad marks a cell asked for by an address that is none.
	bad bool
}

// missing says why a cell without a sheet cannot be used.
func (c Cell) missing() error {
	if c.bad {
		return invalid("xlsx.invalid-reference", "there is no cell at that address")
	}
	return noSheet()
}

// Ref returns the address of the cell.
func (c Cell) Ref() Ref { return c.ref }

// Address returns the address of the cell in A1 form.
func (c Cell) Address() string { return c.ref.String() }

// Sheet returns the sheet of the cell, or nil.
func (c Cell) Sheet() *Sheet { return c.s }

// get returns the stored cell and its formula id, or nil.
func (c Cell) get() (*cell, uint32) {
	if !c.s.ok() {
		return nil, 0
	}
	return c.s.data.lookup(c.ref)
}

// Exists reports whether the cell is used: has a value, a formula or a style
// of its own.
func (c Cell) Exists() bool {
	x, _ := c.get()
	return x != nil
}

// Value returns the value of the cell; for a formula it is the value stored
// with it, which this package does not calculate.
func (c Cell) Value() Value {
	x, _ := c.get()
	if x == nil {
		return Value{}
	}
	return c.valueOf(x)
}

// valueOf is the value of the stored cell at c.
func (c Cell) valueOf(x *cell) Value {
	switch x.kind {
	case kNumber:
		return Value{Type: Number, Number: x.number()}
	case kBool:
		return Value{Type: Bool, Bool: x.bits != 0}
	case kError:
		return Value{Type: Error, Text: c.s.data.pool[x.bits].text}
	case kDate:
		text := c.s.data.pool[x.bits].text
		if serial, ok := isoSerial(text, c.s.wb.dates); ok {
			return Value{Type: Number, Number: serial}
		}
		return Value{Type: String, Text: text}
	case kShared, kStr, kInline:
		return Value{Type: String, Text: c.str(x).text}
	}
	return Value{}
}

func (c Cell) str(x *cell) pooled {
	switch x.kind {
	case kShared:
		ss := c.s.wb.strings()
		if x.bits >= uint64(len(ss.items)) {
			c.s.badString.Do(func() {
				c.s.defect("xlsx.shared-string-out-of-range", diag.Dropped, "a cell names a shared string that is not there", c.ref)
			})
		}
		return ss.get(x.bits)
	case kStr, kInline:
		return c.s.data.pool[x.bits]
	}
	return pooled{}
}

var isoLayouts = []string{"2006-01-02T15:04:05.999999999Z07:00", "2006-01-02T15:04:05.999999999", "2006-01-02", "15:04:05.999999999"}

// isoSerial converts the value of a t="d" cell (ISO 8601).
func isoSerial(s string, system numfmt.DateSystem) (float64, bool) {
	s = strings.TrimSpace(s)
	for i, layout := range isoLayouts {
		t, err := time.Parse(layout, s)
		if err != nil {
			continue
		}
		if i == 3 {
			return float64(t.Hour()*3600+t.Minute()*60+t.Second())/86400 + float64(t.Nanosecond())/86400e9, true
		}
		return system.FromTime(t)
	}
	return 0, false
}

// Type returns the type of the value.
func (c Cell) Type() ValueType { return c.Value().Type }

// Number returns the value of a numeric cell, and false for any other. For a
// text see [Value.AsText]: name, ok := c.Value().AsText().
func (c Cell) Number() (float64, bool) {
	v := c.Value()
	return v.Number, v.Type == Number
}

// Text returns the string of a string cell, or the code of an error cell, and
// "" for any other; see [Cell.DisplayText] for what Excel shows.
func (c Cell) Text() string { return c.Value().Text }

// Bool returns the value of a boolean cell.
func (c Cell) Bool() (value, ok bool) {
	v := c.Value()
	return v.Bool, v.Type == Bool
}

// Formula returns the formula of the cell, if it has one. Its text is as a
// user reads it and as [Cell.SetFormula] takes it.
func (c Cell) Formula() (Formula, bool) {
	x, fid := c.get()
	if x == nil || fid == 0 {
		return Formula{}, false
	}
	f := c.s.data.formula(fid)
	out := Formula{Text: f.text, Kind: f.kind}
	if f.ref != "" {
		out.Range, _ = ParseRange(f.ref)
	}
	if f.kind == SharedFormula && f.text == "" {
		if a, ok := c.s.anchors[f.si]; ok {
			out.Text, _ = shiftFormula(a.text, c.ref.Row-a.ref.Row, c.ref.Column-a.ref.Column)
		}
	}
	out.Text = shownText(out.Text)
	if f.kind == DataTableFormula {
		out.inputs(f.attrs)
	}
	if f.kind == ArrayFormula {
		r := c.s.data.row(c.ref.Row)
		if r != nil && r.ext != nil {
			rawAttrs([]byte("<c"+r.ext.cells[uint16(c.ref.Column)].attrs+">"), func(name, _, _ []byte) {
				out.Spill = out.Spill || string(name) == "cm"
			})
		}
	}
	return out, true
}

// TextRun is a stretch of a cell's text with one font.
type TextRun struct {
	Text string
	// Font is nil for text in the cell's own font.
	Font *Font
}

// RichText returns the runs of a string cell; text with a single font is one
// run.
func (c Cell) RichText() []TextRun {
	x, _ := c.get()
	if x == nil {
		return nil
	}
	p := c.str(x)
	if p.rich == "" {
		if c.Type() != String {
			return nil
		}
		return []TextRun{{Text: p.text}}
	}
	return parseRuns(p, c.prefix(x), c.s.wb)
}

func parseRuns(p pooled, prefix string, w *Workbook) []TextRun {
	name, decl := "x", `xmlns="`+nsMain+`"`
	if prefix != "" {
		name, decl = prefix+":x", `xmlns:`+prefix+`="`+nsMain+`"`
	}
	doc, err := markup.Parse([]byte("<"+name+" "+decl+">"+p.rich+"</"+name+">"), markup.WithLimits(w.lim))
	if err != nil {
		return []TextRun{{Text: p.text}}
	}
	var runs []TextRun
	for n := range doc.Root().Elements() {
		switch {
		case n.Is(nsMain, "t"):
			runs = append(runs, TextRun{Text: decodeText(textOf(n))})
		case n.Is(nsMain, "r"):
			run := TextRun{Text: decodeText(textOf(n.Child(nsMain, "t")))}
			if pr := n.Child(nsMain, "rPr"); !pr.IsZero() {
				f := parseFont(pr)
				run.Font = &f
			}
			runs = append(runs, run)
		}
	}
	return runs
}

// ready prepares the cell to be changed: it returns the sheet's row and the
// cell's index in it, adding the cell if need be.
func (c Cell) ready() (*row, int, error) {
	if c.s == nil {
		return nil, 0, c.missing()
	}
	if err := c.s.Load(); err != nil {
		return nil, 0, err
	}
	for _, a := range c.s.data.arrays {
		if a.From != c.ref && a.Contains(c.ref) {
			// A value typed where a formula has spilled takes the cell; the
			// next calculation shows #SPILL! in the formula's cell.
			if f, ok := (Cell{s: c.s, ref: a.From}).Formula(); ok && f.Spill {
				c.s.unspill(a, c.ref)
				break
			}
			return nil, 0, invalid("xlsx.part-of-array", "cell "+c.Address()+" is part of the array formula in "+a.From.String())
		}
	}
	r, i := c.s.data.make(c.ref, c.inheritedStyle())
	return r, i, nil
}

// inheritedStyle is the cell format of a cell that is not yet used: that of
// its row, or else of its column.
func (c Cell) inheritedStyle() uint32 {
	if r := c.s.data.row(c.ref.Row); r != nil && r.ext != nil && r.ext.customFormat {
		return r.ext.style
	}
	return uint32(c.s.columnInfo(c.ref.Column).style)
}

// dropFormula removes the formula of the cell at index i of r, keeping the
// other cells of a shared or array formula whole. It changes nothing when it
// fails.
func (c Cell) dropFormula(r *row, i int) error {
	id := r.formulaAt(i)
	if id == 0 {
		return nil
	}
	s := c.s
	switch f := s.data.formula(id); f.kind {
	case SharedFormula:
		if a, ok := s.anchors[f.si]; ok && a.ref == c.ref {
			if err := s.unshare(map[int32]bool{f.si: true}); err != nil {
				return err
			}
		}
	case ArrayFormula, DataTableFormula:
		s.data.arrays = slices.DeleteFunc(s.data.arrays, func(g Range) bool { return g.From == c.ref })
	}
	r.setFormula(i, 0)
	s.wb.formulasChanged()
	s.wb.dropCalcChain()
	return nil
}

// ownFormula is a formula a cell is to be given in place of its share of one.
type ownFormula struct {
	r *row
	i int
	f formula
}

// split works out the formulas the cells of the shared formula groups would
// have on their own. It fails, rather than lose one, when the text of a group
// cannot be read.
func (s *Sheet) split(groups map[int32]bool) ([]ownFormula, error) {
	var out []ownFormula
	if len(groups) == 0 {
		return nil, nil
	}
	for i := range s.data.rows {
		r := &s.data.rows[i]
		for j, id := range r.formulas {
			if id == 0 {
				continue
			}
			f := s.data.formula(id)
			if f.kind != SharedFormula || !groups[f.si] {
				continue
			}
			a, ok := s.anchors[f.si]
			if !ok {
				continue
			}
			text := f.text
			if text == "" {
				at := Ref{int(r.num), int(r.cells[j].col)}
				if text, ok = shiftFormula(a.text, at.Row-a.ref.Row, at.Column-a.ref.Column); !ok {
					return nil, diag.NewError(diag.ErrUnsupported, "xlsx.shared-formula-unreadable",
						diag.Location{Sheet: s.name, Cell: a.ref.String()},
						"the shared formula cannot be read, so its cells cannot be given their own")
				}
			}
			out = append(out, ownFormula{r, j, formula{text: text, si: -1, attrs: f.attrs}})
		}
	}
	return out, nil
}

// unshare gives every cell of the shared formula groups a formula of its own.
func (s *Sheet) unshare(groups map[int32]bool) error {
	if len(groups) == 0 {
		return nil
	}
	list, err := s.split(groups)
	if err != nil {
		return err
	}
	for _, o := range list {
		o.r.formulas[o.i] = s.data.intern(o.f)
	}
	for si := range groups {
		delete(s.anchors, si)
	}
	return nil
}

// put stores a value, replacing any formula.
func (c Cell) put(kind uint8, bits uint64) error {
	if c.s != nil && kind != kShared {
		if t, _ := c.s.headerAt(c.ref); t != nil {
			return invalid("xlsx.table-header", "a table header holds text")
		}
	}
	r, i, err := c.ready()
	if err != nil {
		return err
	}
	if err := c.dropFormula(r, i); err != nil {
		return err
	}
	c.setValue(r, i, kind, bits)
	return nil
}

func (c Cell) setValue(r *row, i int, kind uint8, bits uint64) {
	r.cells[i].kind, r.cells[i].bits = kind, bits
	c.s.valueChanged(c.ref)
	// Cell and value metadata describe the value that was replaced.
	if r.ext != nil {
		if x, ok := r.ext.cells[uint16(c.ref.Column)]; ok {
			x.attrs, x.children = dropAttrs(x.attrs, "cm", "vm"), ""
			if x == (cellExtra{}) {
				delete(r.ext.cells, uint16(c.ref.Column))
			} else {
				r.ext.cells[uint16(c.ref.Column)] = x
			}
		}
	}
	c.s.changed()
}

func dropAttrs(attrs string, names ...string) string {
	if attrs == "" {
		return ""
	}
	var out []byte
	rawAttrs([]byte("<c"+attrs+">"), func(name, _, whole []byte) {
		if !slices.Contains(names, string(name)) {
			out = append(out, whole...)
		}
	})
	return string(out)
}

// SetNumber sets a numeric value. Excel holds no infinities and no NaN, so
// they are refused.
func (c Cell) SetNumber(v float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return invalid("xlsx.invalid-number", "a cell cannot hold a number that is not finite")
	}
	return c.put(kNumber, float64bits(v))
}

// SetBool sets a boolean value.
func (c Cell) SetBool(v bool) error {
	var b uint64
	if v {
		b = 1
	}
	return c.put(kBool, b)
}

// SetString sets a text value of at most [MaxTextLength] characters.
func (c Cell) SetString(v string) error { return c.setString(pooled{text: v}) }

func (c Cell) setString(p pooled) error {
	if textTooLong(p.text) {
		return &diag.LimitError{Limit: "MaxTextLength", Max: MaxTextLength, Location: c.location()}
	}
	if c.s == nil {
		return c.missing()
	}
	if err := c.s.Load(); err != nil {
		return err
	}
	// The text of a table's header cell is the name of its column.
	t, column := c.s.headerAt(c.ref)
	if t != nil {
		if err := t.checkHeader(column, p.text); err != nil {
			return err
		}
	}
	id, err := c.s.wb.addShared(p)
	if err != nil {
		return err
	}
	if err := c.put(kShared, id); err != nil {
		return err
	}
	if t != nil {
		t.renameColumn(column, p.text)
	}
	return nil
}

func (c Cell) location() diag.Location {
	l := diag.Location{Cell: c.Address()}
	if c.s != nil {
		l.Sheet = c.s.name
	}
	return l
}

// SetRichText sets a text value made of runs with their own fonts.
func (c Cell) SetRichText(runs []TextRun) error {
	if c.s == nil {
		return c.missing()
	}
	ss := c.s.wb.strings()
	prefix := ""
	if ss.base != nil {
		_, _, _, prefix, _ = findRoot(ss.base)
	} else if ss.part != nil {
		data, err := ss.part.Data()
		if err != nil {
			return err
		}
		_, _, _, prefix, _ = findRoot(toUTF8(data))
	}
	var text strings.Builder
	var rich []byte
	for _, run := range runs {
		if run.Text == "" {
			continue
		}
		text.WriteString(run.Text)
		r := el("r")
		if run.Font != nil {
			r.add(fontElem(*run.Font, "rPr", "rFont"))
		}
		r.add(textElem("t", encodeText(run.Text)))
		rich = r.render(rich, prefix)
	}
	if len(rich) == 0 {
		return c.SetString("")
	}
	return c.setString(pooled{text: text.String(), rich: string(rich)})
}

// The error values a cell can be given (ECMA-376 Part 1, 18.17.3).
var errorCodes = []string{"#NULL!", "#DIV/0!", "#VALUE!", "#REF!", "#NAME?", "#NUM!", "#N/A", "#GETTING_DATA"}

// SetError sets an error value: "#NULL!", "#DIV/0!", "#VALUE!", "#REF!",
// "#NAME?", "#NUM!", "#N/A" or "#GETTING_DATA".
func (c Cell) SetError(code string) error {
	if c.s == nil {
		return c.missing()
	}
	if !slices.Contains(errorCodes, code) {
		return invalid("xlsx.invalid-error-value", "not an error value: "+code)
	}
	if err := c.s.Load(); err != nil {
		return err
	}
	return c.put(kError, c.s.data.addString(pooled{text: code}))
}

// SetDate sets the date and clock reading of t, in t's own location, as a
// serial number. A cell whose format does not show dates is given Excel's
// short date format, with the time if t has one. Dates before the workbook's
// first are refused.
func (c Cell) SetDate(t time.Time) error {
	if c.s == nil {
		return c.missing()
	}
	if err := c.s.Load(); err != nil {
		return err
	}
	serial, ok := c.s.wb.dates.FromTime(t)
	if !ok {
		return invalid("xlsx.invalid-date", "the date cannot be stored in this workbook: "+t.String())
	}
	if err := c.SetNumber(serial); err != nil {
		return err
	}
	if c.IsDate() {
		return nil
	}
	id := 14
	if serial != math.Floor(serial) {
		id = 22
	}
	st := c.Style()
	st.NumberFormat, _ = numfmt.BuiltInCode(id, nil)
	return c.SetStyle(st)
}

// IsDate reports whether the cell holds a number shown as a date or time.
func (c Cell) IsDate() bool {
	x, _ := c.get()
	if x == nil {
		return false
	}
	if x.kind == kDate {
		return c.Value().Type == Number
	}
	if x.kind != kNumber {
		return false
	}
	switch c.format().Category() {
	case numfmt.CategoryDate, numfmt.CategoryTime, numfmt.CategoryDateTime:
		return true
	}
	return false
}

// Date returns the date and time of a date cell as a UTC time. It reports
// false for a cell that [Cell.IsDate] does not report, and for serial numbers
// that are not real dates.
func (c Cell) Date() (time.Time, bool) {
	if !c.IsDate() {
		return time.Time{}, false
	}
	n, ok := c.Number()
	if !ok {
		return time.Time{}, false
	}
	return c.s.wb.dates.Time(n)
}

// SetFormula sets a formula as typed in en-US Excel, with or without its
// leading "="; one that does not parse is refused. The cell has no value until
// the workbook is calculated; Excel is asked to calculate it on opening. The
// text is stored as given, except where the file format spells it differently,
// as with the functions added after 2007 (_xlfn.XLOOKUP).
//
// A formula that calls PY is refused unless the workbook was opened with the
// scripts it numbers: Excel does not open a file that calls a script it lacks.
func (c Cell) SetFormula(text string) error {
	return c.setFormula(formula{text: text, si: -1}, c.ref)
}

// SetArrayFormula sets one formula that fills the range, whose top left corner
// must be the cell.
func (c Cell) SetArrayFormula(fill Range, text string) error {
	if c.s == nil {
		return c.missing()
	}
	if !fill.Valid() || fill.From != c.ref {
		return invalid("xlsx.array-range", "the array range must start at the cell")
	}
	return c.setFormula(formula{text: text, si: -1, kind: ArrayFormula, ref: fill.stored()}, c.ref)
}

// MaxFormulaLength is the longest formula text that can be set, as in Excel.
const MaxFormulaLength = 8192

func (c Cell) setFormula(f formula, anchor Ref) error {
	if c.s == nil {
		return c.missing()
	}
	f.text = strings.TrimPrefix(f.text, "=")
	if f.text == "" && f.kind != DataTableFormula {
		return invalid("xlsx.empty-formula", "a formula needs text")
	}
	if len(f.text) > MaxFormulaLength {
		return &diag.LimitError{Limit: "MaxFormulaLength", Max: MaxFormulaLength, Location: c.location()}
	}
	if pyscript.Called(f.text) && !pyscript.Present(c.s.wb.pkg) {
		return errNoScripts()
	}
	if f.text != "" {
		stored, err := storedFormula(f.text, c.s.tableNameAt(c.ref))
		if err != nil {
			return err
		}
		f.text = stored
	}
	if t, _ := c.s.headerAt(c.ref); t != nil {
		return invalid("xlsx.table-header", "a table header cannot hold a formula")
	}
	fill := Range{anchor, anchor}
	if f.kind == ArrayFormula || f.kind == DataTableFormula {
		fill, _ = ParseRange(f.ref)
		if err := c.s.Load(); err != nil {
			return err
		}
		for _, a := range c.s.data.arrays {
			if a.From != c.ref && a.Overlaps(fill) {
				return invalid("xlsx.part-of-array", "the range overlaps the array formula in "+a.From.String())
			}
		}
	}
	// Every shared formula that starts in the range must be splittable before
	// anything changes.
	groups := map[int32]bool{}
	for si, a := range c.s.anchors {
		if fill.Contains(a.ref) {
			groups[si] = true
		}
	}
	if _, err := c.s.split(groups); err != nil {
		return err
	}
	r, i, err := c.ready()
	if err != nil {
		return err
	}
	if err := c.dropFormula(r, i); err != nil {
		return err
	}
	c.setValue(r, i, kEmpty, 0)
	r.setFormula(i, c.s.data.intern(f))
	c.s.wb.formulasChanged()
	if f.kind == ArrayFormula || f.kind == DataTableFormula {
		c.s.data.arrays = append(c.s.data.arrays, fill)
		// The other cells of the range hold results only.
		for row := fill.From.Row; row <= fill.To.Row; row++ {
			for col := fill.From.Column; col <= fill.To.Column; col++ {
				other := Cell{s: c.s, ref: Ref{row, col}}
				if x, id := other.get(); other.ref != c.ref && x != nil {
					ro, j := c.s.data.make(other.ref, 0)
					if id != 0 {
						if err := other.dropFormula(ro, j); err != nil {
							return err
						}
					}
					other.setValue(ro, j, kEmpty, 0)
				}
			}
		}
	}
	c.s.wb.recalculateOnOpen()
	return nil
}

// SetSpillFormula sets a dynamic array formula in the cell, the top left
// corner of the range its result fills. Excel resizes the range when it
// calculates.
func (c Cell) SetSpillFormula(fill Range, text string) error {
	if c.s == nil {
		return c.missing()
	}
	if err := c.s.Load(); err != nil {
		return err
	}
	index, err := c.s.wb.dynamicMetadata()
	if err != nil {
		return err
	}
	if err := c.SetArrayFormula(fill, text); err != nil {
		return err
	}
	e := c.s.data.row(c.ref.Row).extra()
	if e.cells == nil {
		e.cells = map[uint16]cellExtra{}
	}
	x := e.cells[uint16(c.ref.Column)]
	x.attrs += ` cm="` + itoa(index) + `"`
	e.cells[uint16(c.ref.Column)] = x
	return nil
}

// Clear removes the value and formula of the cell, keeping its format.
func (c Cell) Clear() error {
	if c.s == nil {
		return c.missing()
	}
	if err := c.s.Load(); err != nil {
		return err
	}
	if x, _ := c.get(); x == nil {
		return nil
	}
	if t, i := c.s.headerAt(c.ref); t != nil {
		// A column keeps a name: it gets the next free default one.
		for n := 1; ; n++ {
			if name := "Column" + itoa(n); t.checkHeader(i, name) == nil {
				return c.SetString(name)
			}
		}
	}
	r, i, err := c.ready()
	if err != nil {
		return err
	}
	if err := c.dropFormula(r, i); err != nil {
		return err
	}
	c.setValue(r, i, kEmpty, 0)
	if r.cells[i].style == c.inheritedStyle() && (r.ext == nil || r.ext.cells[uint16(c.ref.Column)] == cellExtra{}) {
		c.s.data.remove(c.ref)
	}
	return nil
}

// prefix returns the namespace prefix of the markup a cell's text is kept in.
func (c Cell) prefix(x *cell) string {
	prefix := c.s.frame.Root().Prefix()
	if x.kind == kShared {
		prefix = ""
		if ss := c.s.wb.strings(); ss.base != nil {
			_, _, _, prefix, _ = findRoot(ss.base)
		} else if ss.part != nil {
			if data, err := ss.part.Data(); err == nil {
				_, _, _, prefix, _ = findRoot(toUTF8(data))
			}
		}
	}
	return prefix
}

// formulasChanged notes that a cell was given a formula or lost one.
func (w *Workbook) formulasChanged() {
	if w.calc != nil {
		w.calc.rebuild = true
	}
}

// unspill empties the cells a dynamic array formula has spilled into, but for
// keep, and gives the formula its own cell alone.
func (s *Sheet) unspill(g Range, keep Ref) {
	for row := g.From.Row; row <= g.To.Row; row++ {
		for col := g.From.Column; col <= g.To.Column; col++ {
			at := Ref{row, col}
			if at == g.From || at == keep {
				continue
			}
			if x, _ := s.data.lookup(at); x != nil {
				r, i := s.data.make(at, 0)
				(Cell{s: s, ref: at}).setValue(r, i, kEmpty, 0)
			}
		}
	}
	s.setArrayRange(g.From, Range{g.From, g.From})
	s.valueChanged(g.From) // the formula is to be computed again
	s.wb.formulasChanged()
}
