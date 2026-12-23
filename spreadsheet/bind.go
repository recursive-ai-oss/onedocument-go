package spreadsheet

import (
	"context"
	"encoding"
	"io"
	"iter"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/internal/atomicfile"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/numfmt"
)

// BindError is a cell, column or value that could not be bound to a field.
type BindError struct {
	// Code is "binding.cell-unconvertible", "binding.cell-empty",
	// "binding.column-missing", "binding.header-duplicate",
	// "binding.sheet-not-found" or "binding.value-out-of-range".
	Code string
	// Sheet is "" for delimited text.
	Sheet string
	// Row and Column locate the cell, from 1; 0 when the error is not about one.
	Row, Column int
	// Name is the column's header.
	Name string
	// Text is what the cell held, or what was wrong.
	Text string
}

// Cell returns the address of the cell, such as "C2", or "".
func (e *BindError) Cell() string { return Ref{e.Row, e.Column}.String() }

// Error names the cell and says what was wrong.
func (e *BindError) Error() string {
	var b strings.Builder
	b.WriteString("spreadsheet: ")
	if e.Sheet != "" {
		b.WriteString(e.Sheet)
		if e.Row > 0 {
			b.WriteByte('!')
		} else {
			b.WriteString(": ")
		}
	}
	if c := e.Cell(); c != "" {
		b.WriteString(c + ": ")
	}
	if e.Name != "" {
		b.WriteString("column " + strconv.Quote(e.Name) + ": ")
	}
	b.WriteString(strings.TrimPrefix(e.Code, "binding."))
	if e.Text != "" {
		b.WriteString(": " + strconv.Quote(e.Text))
	}
	return b.String()
}

// Unwrap gives the category: [diag.ErrInvalid] for a value that cannot be
// written, [diag.ErrFormat] for everything read.
func (e *BindError) Unwrap() error {
	if e.Code == "binding.value-out-of-range" {
		return diag.ErrInvalid
	}
	return diag.ErrFormat
}

type bindConfig struct {
	sheet    string
	strict   bool
	noHeader bool
	lenient  func(*BindError)
}

// BindOption configures the reading and writing of typed rows.
type BindOption interface{ applyBind(*bindConfig) }

type bindOption func(*bindConfig)

func (o bindOption) applyBind(c *bindConfig) { o(c) }

// InSheet names the sheet. By default rows are read from the first visible
// worksheet and written to "Sheet1".
func InSheet(name string) BindOption { return bindOption(func(c *bindConfig) { c.sheet = name }) }

// Strict also refuses a missing column, and an empty cell for a field that is
// not a pointer. By default both leave the field zero.
func Strict() BindOption { return bindOption(func(c *bindConfig) { c.strict = true }) }

// Lenient passes a cell that cannot be converted to report and leaves the
// field zero, instead of failing. Missing and repeated columns are reported
// too. With [Strict] the errors stay errors.
func Lenient(report func(*BindError)) BindOption {
	return bindOption(func(c *bindConfig) { c.lenient = report })
}

// NoHeader reads and writes rows without a row of column names; columns are
// then found by position.
func NoHeader() BindOption { return bindOption(func(c *bindConfig) { c.noHeader = true }) }

type bindKind uint8

const (
	bindString bindKind = iota
	bindBool
	bindInt
	bindUint
	bindFloat
	bindTime
	bindDuration
	bindText
)

type boundColumn struct {
	name     string
	order    int // 0: none
	index    int // 0: by header
	format   string
	number   bool
	field    []int
	kind     bindKind
	pointer  bool
	typ      reflect.Type // without the pointer
	position int          // the column it is in; 0: not found
}

var (
	timeType      = reflect.TypeFor[time.Time]()
	durationType  = reflect.TypeFor[time.Duration]()
	unmarshalType = reflect.TypeFor[encoding.TextUnmarshaler]()
)

// RowBinder converts between rows of cells and values of a struct type T. The
// functions that read and write typed rows use it; use it directly to bind
// rows from elsewhere. It holds where the columns are, so one binder serves one
// sheet at a time.
//
// The columns are the exported fields of T, those of embedded structs
// included. A field is a column named as the field unless its "col" tag says
// otherwise; tags of other keys are not read.
//
//	type Order struct {
//		ID    int       `col:"Order ID"`
//		Total float64   `col:",format=#,##0.00"`
//		Kind  State     `col:",number"`
//		Note  string    `col:",order=1"`
//		Code  string    `col:",index=6"`
//		Skip  string    `col:"-"`
//		cache string    // unexported fields are never columns
//	}
//
// The tag is the column's header, empty to keep the field's name, followed by
// options separated by commas:
//
//   - order=n puts the column before those without an order, ascending.
//   - index=n fixes its position, from 1, whatever the header says.
//   - number writes a type that marshals to text as the number it is.
//   - format=code is the number format it is written with. It comes last, as
//     the code may hold commas.
//
// Any other option is an error matching [diag.ErrInvalid].
//
// A field may be a string, a bool, an integer or floating-point number, a
// [time.Time], a [time.Duration] (a time of day), a type that implements
// [encoding.TextUnmarshaler] (an enumeration, a UUID), or a pointer to one of
// these, which is nil for an empty cell. Headers are matched ignoring case and
// surrounding space.
type RowBinder[T any] struct {
	cfg   bindConfig
	cols  []boundColumn
	sheet string
	dates numfmt.DateSystem
}

// NewRowBinder returns a binder of T, which must be a struct with at least one
// column, every column of a type that can be bound.
func NewRowBinder[T any](opts ...BindOption) (*RowBinder[T], error) {
	b := &RowBinder[T]{}
	for _, o := range opts {
		o.applyBind(&b.cfg)
	}
	t := reflect.TypeFor[T]()
	bad := func(msg string) error { return invalid("binding.type", "cannot bind "+t.String()+": "+msg) }
	if t.Kind() != reflect.Struct {
		return nil, bad("not a struct")
	}
	for _, f := range reflect.VisibleFields(t) {
		tag := f.Tag.Get("col")
		embedded := f.Type
		if embedded.Kind() == reflect.Pointer {
			embedded = embedded.Elem()
		}
		// The fields of an embedded struct are columns, not the struct itself.
		if !f.IsExported() || tag == "-" || f.Anonymous && embedded.Kind() == reflect.Struct && embedded != timeType {
			continue
		}
		c := boundColumn{name: f.Name, field: f.Index, typ: f.Type}
		name, rest, _ := strings.Cut(tag, ",")
		if name != "" {
			c.name = name
		}
		for rest != "" {
			var item string
			if strings.HasPrefix(rest, "format=") {
				item, rest = rest, ""
			} else {
				item, rest, _ = strings.Cut(rest, ",")
			}
			key, value, _ := strings.Cut(item, "=")
			n, err := strconv.Atoi(value)
			switch {
			case key == "format":
				c.format = value
			case key == "number" && value == "":
				c.number = true
			case key == "order" && err == nil && n > 0:
				c.order = n
			case key == "index" && err == nil && n > 0 && n <= MaxColumns:
				c.index = n
			default:
				return nil, bad("field " + f.Name + " has the unknown tag option " + strconv.Quote(item))
			}
		}
		if c.typ.Kind() == reflect.Pointer {
			c.pointer, c.typ = true, c.typ.Elem()
		}
		switch k := c.typ.Kind(); {
		case c.typ == timeType:
			c.kind = bindTime
		case c.typ == durationType:
			c.kind = bindDuration
		case reflect.PointerTo(c.typ).Implements(unmarshalType):
			c.kind = bindText
		case k == reflect.String:
			c.kind = bindString
		case k == reflect.Bool:
			c.kind = bindBool
		case k >= reflect.Int && k <= reflect.Int64:
			c.kind = bindInt
		case k >= reflect.Uint && k <= reflect.Uintptr:
			c.kind = bindUint
		case k == reflect.Float32 || k == reflect.Float64:
			c.kind = bindFloat
		default:
			return nil, bad("field " + f.Name + " has a type that is not a column; tag it col:\"-\"")
		}
		b.cols = append(b.cols, c)
	}
	if len(b.cols) == 0 {
		return nil, bad("no columns")
	}
	slices.SortStableFunc(b.cols, func(x, y boundColumn) int {
		switch {
		case x.order == y.order:
			return 0
		case x.order == 0:
			return 1
		case y.order == 0:
			return -1
		}
		return x.order - y.order
	})
	// Positions without a header, and for writing: the fixed ones, then the
	// rest in the places left.
	taken := map[int]bool{}
	for i := range b.cols {
		if n := b.cols[i].index; n > 0 {
			if taken[n] {
				return nil, bad("two columns have the index " + strconv.Itoa(n))
			}
			taken[n], b.cols[i].position = true, n
		}
	}
	next := 1
	for i := range b.cols {
		if b.cols[i].position != 0 {
			continue
		}
		for taken[next] {
			next++
		}
		b.cols[i].position = next
		next++
	}
	return b, nil
}

// SetSource says which sheet rows come from or go to, for errors, and the date
// system of its serial numbers.
func (b *RowBinder[T]) SetSource(sheet string, dates numfmt.DateSystem) {
	b.sheet, b.dates = sheet, dates
}

// HasHeader reports whether the first row holds column names.
func (b *RowBinder[T]) HasHeader() bool { return !b.cfg.noHeader }

// problem reports e to the lenient reader, or returns it.
func (b *RowBinder[T]) problem(e *BindError) error {
	e.Sheet = b.sheet
	if b.cfg.lenient != nil && !b.cfg.strict {
		b.cfg.lenient(e)
		return nil
	}
	return e
}

// ReadHeader finds the columns in a header row, whose cell i is in column i+1.
// Names are compared ignoring case and surrounding space; other columns of the
// row are ignored.
func (b *RowBinder[T]) ReadHeader(cells []Value) error {
	found := map[string]int{}
	for i, v := range cells {
		name := strings.ToLower(strings.TrimSpace(plainText(v)))
		if name == "" {
			continue
		}
		if _, ok := found[name]; ok {
			// Repeats only matter for a column that is wanted.
			for _, c := range b.cols {
				if c.index == 0 && strings.EqualFold(c.name, name) && b.cfg.lenient != nil {
					b.cfg.lenient(&BindError{Code: "binding.header-duplicate", Sheet: b.sheet, Column: i + 1, Name: c.name})
				}
			}
			continue
		}
		found[name] = i + 1
	}
	for i := range b.cols {
		c := &b.cols[i]
		if c.index > 0 {
			continue
		}
		c.position = found[strings.ToLower(strings.TrimSpace(c.name))]
		if c.position == 0 && (b.cfg.strict || b.cfg.lenient != nil) {
			if err := b.problem(&BindError{Code: "binding.column-missing", Name: c.name}); err != nil {
				return err
			}
		}
	}
	return nil
}

// Read converts a row, whose cell i is in column i+1. It reports false for a
// row in which no column holds a value, which is to be skipped. row is its
// number, for errors.
func (b *RowBinder[T]) Read(row int, cells []Value) (v T, ok bool, err error) {
	at := func(c *boundColumn) Value {
		if c.position < 1 || c.position > len(cells) {
			return Value{}
		}
		x := cells[c.position-1]
		if x.Type == String && x.Text == "" {
			return Value{}
		}
		return x
	}
	if !slices.ContainsFunc(b.cols, func(c boundColumn) bool { return at(&c).Type != Empty }) {
		return v, false, nil
	}
	out := reflect.ValueOf(&v).Elem()
	for i := range b.cols {
		c := &b.cols[i]
		if c.position == 0 {
			continue
		}
		x := at(c)
		if x.Type == Empty {
			if b.cfg.strict && !c.pointer {
				return v, false, b.problem(&BindError{Code: "binding.cell-empty", Row: row, Column: c.position, Name: c.name})
			}
			continue
		}
		value := reflect.New(c.typ).Elem()
		if !b.convert(c, x, value) {
			e := &BindError{Code: "binding.cell-unconvertible", Row: row, Column: c.position, Name: c.name, Text: plainText(x)}
			if err := b.problem(e); err != nil {
				return v, false, err
			}
			continue
		}
		// An embedded pointer on the way to the field is made as needed.
		field := out
		for n, index := range c.field {
			if n > 0 && field.Kind() == reflect.Pointer {
				if field.IsNil() {
					field.Set(reflect.New(field.Type().Elem()))
				}
				field = field.Elem()
			}
			field = field.Field(index)
		}
		if c.pointer {
			p := reflect.New(c.typ)
			p.Elem().Set(value)
			value = p
		}
		field.Set(value)
	}
	return v, true, nil
}

// plainText is a cell as text, a number the way it is stored.
func plainText(v Value) string {
	switch v.Type {
	case Number:
		return string(appendNumber(nil, v.Number))
	case Bool:
		return strings.ToUpper(strconv.FormatBool(v.Bool))
	}
	return v.Text
}

var isoInput = []string{"2006-01-02T15:04:05.999999999Z07:00", "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05", "2006-01-02"}

// numberOf reads a cell as a number, as a formula would.
func (b *RowBinder[T]) numberOf(v Value) (float64, bool) {
	switch v.Type {
	case Number:
		return v.Number, true
	case Bool:
		if v.Bool {
			return 1, true
		}
		return 0, true
	case String:
		// A fixed year: a date without one must not depend on the clock.
		return calc.ParseNumber(v.Text, calc.NumberContext{Now: time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC),
			Date1904: b.dates == numfmt.Date1904})
	}
	return 0, false
}

// convert stores x in to, a value of the column's type.
func (b *RowBinder[T]) convert(c *boundColumn, x Value, to reflect.Value) bool {
	if x.Type == Error {
		return false
	}
	text := strings.TrimSpace(plainText(x))
	switch c.kind {
	case bindString:
		to.SetString(plainText(x))
	case bindBool:
		switch {
		case x.Type == Bool:
			to.SetBool(x.Bool)
		case x.Type == Number:
			to.SetBool(x.Number != 0)
		case strings.EqualFold(text, "true"):
			to.SetBool(true)
		case strings.EqualFold(text, "false"):
			to.SetBool(false)
		default:
			return false
		}
	case bindInt, bindUint:
		// Digits are taken exactly; anything else goes through a number.
		if x.Type == String {
			if c.kind == bindInt {
				if n, err := strconv.ParseInt(text, 10, 64); err == nil {
					to.SetInt(n)
					return !to.OverflowInt(n)
				}
			} else if n, err := strconv.ParseUint(text, 10, 64); err == nil {
				to.SetUint(n)
				return !to.OverflowUint(n)
			}
		}
		f, ok := b.numberOf(x)
		if !ok || f != math.Trunc(f) {
			return false
		}
		if c.kind == bindInt {
			if !(f >= math.MinInt64 && f < math.MaxInt64) || to.OverflowInt(int64(f)) {
				return false
			}
			to.SetInt(int64(f))
		} else {
			if !(f >= 0 && f < math.MaxUint64) || to.OverflowUint(uint64(f)) {
				return false
			}
			to.SetUint(uint64(f))
		}
	case bindFloat:
		f, ok := b.numberOf(x)
		if !ok || to.OverflowFloat(f) {
			return false
		}
		to.SetFloat(f)
	case bindTime:
		if x.Type == Bool {
			return false
		}
		if x.Type == String {
			for _, layout := range isoInput {
				if t, err := time.Parse(layout, text); err == nil {
					to.Set(reflect.ValueOf(t))
					return true
				}
			}
		}
		f, ok := b.numberOf(x)
		if !ok {
			return false
		}
		t, ok := b.dates.Time(f)
		if !ok {
			return false
		}
		to.Set(reflect.ValueOf(t))
	case bindDuration:
		f, ok := b.numberOf(x)
		if !ok || x.Type == Bool || !(f >= 0 && f < 3e6) {
			return false
		}
		ms := math.Round((f - math.Floor(f)) * 86400000)
		to.SetInt(int64(ms) * int64(time.Millisecond))
	case bindText:
		// A number names a value of an enumeration that is one.
		if x.Type == Number && to.CanInt() {
			if x.Number != math.Trunc(x.Number) || math.Abs(x.Number) > 1<<52 || to.OverflowInt(int64(x.Number)) {
				return false
			}
			to.SetInt(int64(x.Number))
			if m, ok := to.Interface().(encoding.TextMarshaler); ok {
				_, err := m.MarshalText()
				return err == nil
			}
			return true
		}
		return to.Addr().Interface().(encoding.TextUnmarshaler).UnmarshalText([]byte(text)) == nil
	}
	return true
}

// Header returns the names of the columns by position: element i names column
// i+1, "" where there is none. It is what a writer puts in the header row.
func (b *RowBinder[T]) Header() []string {
	var out []string
	for _, c := range b.cols {
		for len(out) < c.position {
			out = append(out, "")
		}
		if c.position > 0 {
			out[c.position-1] = c.name
		}
	}
	return out
}

// Append appends to dst the cells of v, in column order. Text is as long as the
// field is; an empty string, a nil pointer, a zero time and a NaN or infinite
// number give no cell. row is its number, for errors.
func (b *RowBinder[T]) Append(dst []OutCell, row int, v *T) ([]OutCell, error) {
	start := len(dst)
	in := reflect.ValueOf(v).Elem()
	for i := range b.cols {
		c := &b.cols[i]
		if c.position == 0 {
			continue
		}
		field, err := in.FieldByIndexErr(c.field)
		if err != nil {
			continue // behind a nil embedded pointer
		}
		if c.pointer {
			if field.IsNil() {
				continue
			}
			field = field.Elem()
		}
		out := OutCell{Column: c.position, NumberFormat: c.format}
		switch c.kind {
		case bindString:
			out.Value = Value{Type: String, Text: field.String()}
		case bindBool:
			out.Value = Value{Type: Bool, Bool: field.Bool()}
		case bindInt:
			out.Value = integer(field.Int())
		case bindUint:
			out.Value = unsigned(field.Uint())
		case bindFloat:
			if f := field.Float(); !math.IsNaN(f) && !math.IsInf(f, 0) {
				out.Value = Value{Type: Number, Number: f}
				if field.Kind() == reflect.Float32 {
					out.Value.Number, _ = strconv.ParseFloat(strconv.FormatFloat(f, 'g', -1, 32), 64)
				}
			}
		case bindTime:
			t := field.Interface().(time.Time)
			if t.IsZero() {
				continue
			}
			if _, ok := b.dates.FromTime(t); !ok {
				return dst, &BindError{Code: "binding.value-out-of-range", Sheet: b.sheet, Row: row, Column: c.position,
					Name: c.name, Text: t.Format(time.DateOnly)}
			}
			out.Time = t
		case bindDuration:
			d := time.Duration(field.Int())
			if d < 0 {
				return dst, &BindError{Code: "binding.value-out-of-range", Sheet: b.sheet, Row: row, Column: c.position,
					Name: c.name, Text: d.String()}
			}
			out.Value = Value{Type: Number, Number: d.Hours() / 24}
			if out.NumberFormat == "" {
				out.NumberFormat = "hh:mm:ss"
			}
		case bindText:
			if c.number && field.CanInt() {
				out.Value = integer(field.Int())
				break
			}
			// The method may be on the value or on the pointer.
			p := reflect.New(c.typ)
			p.Elem().Set(field)
			m, ok := p.Interface().(encoding.TextMarshaler)
			if !ok {
				if field.Kind() == reflect.String {
					out.Value = Value{Type: String, Text: field.String()}
					break
				}
				return dst, invalid("binding.type", c.typ.String()+" reads text but does not write it")
			}
			text, err := m.MarshalText()
			if err != nil {
				return dst, &BindError{Code: "binding.value-out-of-range", Sheet: b.sheet, Row: row, Column: c.position,
					Name: c.name, Text: err.Error()}
			}
			out.Value = Value{Type: String, Text: string(text)}
		}
		if out.Value.Type == String && out.Value.Text == "" {
			continue
		}
		if out.Value.Type == Empty && out.Time.IsZero() {
			continue
		}
		dst = append(dst, out)
	}
	slices.SortFunc(dst[start:], func(x, y OutCell) int { return x.Column - y.Column })
	return dst, nil
}

// RowsOf reads the rows of a sheet as values of T, one at a time: the sheet is
// streamed, so memory does not grow with it. The first row that holds a value
// is the header. An error is yielded once, with the zero value, and ends the
// iteration.
func RowsOf[T any](w *Workbook, opts ...BindOption) iter.Seq2[T, error] {
	return rowsOf[T](w, nil, opts)
}

// rowsOf is RowsOf that ends with the error of check's context once it is done.
func rowsOf[T any](w *Workbook, check *stop.Check, opts []BindOption) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		var zero T
		b, err := NewRowBinder[T](opts...)
		if err != nil {
			yield(zero, err)
			return
		}
		var sheet *Sheet
		if b.cfg.sheet != "" {
			sheet = w.Sheet(b.cfg.sheet)
		} else {
			for _, s := range w.sheets {
				if s.kind == Worksheet && s.state == Visible {
					sheet = s
					break
				}
			}
		}
		if sheet == nil {
			yield(zero, &BindError{Code: "binding.sheet-not-found", Sheet: b.cfg.sheet})
			return
		}
		b.SetSource(sheet.name, w.dates)
		rs, err := sheet.Stream()
		if err != nil {
			yield(zero, err)
			return
		}
		defer rs.Close()
		var cells []Value
		header := b.HasHeader()
		for row, err := range rs.Rows() {
			if err != nil {
				yield(zero, err)
				return
			}
			if err := check.Step(); err != nil {
				yield(zero, err)
				return
			}
			clear(cells)
			cells = cells[:0]
			filled := false
			for i := range row.Cells {
				c := &row.Cells[i]
				for len(cells) < c.Column {
					cells = append(cells, Value{})
				}
				cells[c.Column-1] = c.Value()
				filled = filled || c.Type != Empty
			}
			if header {
				if !filled {
					continue
				}
				header = false
				if err := b.ReadHeader(cells); err != nil {
					yield(zero, err)
					return
				}
				continue
			}
			v, ok, err := b.Read(row.Number, cells)
			if err != nil {
				yield(zero, err)
				return
			}
			if ok && !yield(v, nil) {
				return
			}
		}
	}
}

// ReadFile reads the rows of a workbook file as values of T, which must be a
// struct. The first row that holds a value names the columns, and each exported
// field takes the column of its name, or of the name in its tag:
//
//	type Order struct {
//		ID    int     `col:"Order ID"`
//		Total float64 `col:",format=#,##0.00"`
//	}
//
// [RowBinder] describes the tag and the types a field may have. A column the
// file lacks, and an empty cell, leave the field zero; see [Strict] and
// [Lenient]. For delimited text use package csv.
//
//	orders, err := spreadsheet.ReadFile[Order]("orders.xlsx")
func ReadFile[T any](path string, opts ...BindOption) ([]T, error) {
	return ReadFileContext[T](context.Background(), path, opts...)
}

// ReadFileContext is [ReadFile] that ends with the error of ctx, and no rows,
// once ctx is done. ctx is looked at before the file is opened and as the rows
// are read; opening the workbook is not interrupted. What it returns does not
// otherwise depend on ctx.
func ReadFileContext[T any](ctx context.Context, path string, opts ...BindOption) ([]T, error) {
	check := stop.New(ctx)
	if err := check.Err(); err != nil {
		return nil, err
	}
	w, err := OpenFile(path)
	if err != nil {
		return nil, err
	}
	defer w.Close()
	var out []T
	for v, err := range rowsOf[T](w, check, opts) {
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if err := check.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// typedSheet writes a header row and typed rows: the header bold and frozen,
// columns wide enough for their header and type.
func typedSheet[T any](sw *StreamWriter, rows iter.Seq[T], opts []BindOption) error {
	b, err := NewRowBinder[T](opts...)
	if err != nil {
		return err
	}
	name := b.cfg.sheet
	if name == "" {
		name = "Sheet1"
	}
	b.SetSource(name, sw.dates)
	header := b.Header()
	var o SheetOptions
	if b.HasHeader() {
		o.FreezeRows = 1
	}
	for _, c := range b.cols {
		width := float64(len([]rune(c.name)) + 2)
		switch c.kind {
		case bindTime:
			width = max(width, 20)
		case bindString, bindText:
			width = max(width, 20)
		default:
			width = max(width, 12)
		}
		o.Columns = append(o.Columns, ColumnRun{Min: c.position, Max: c.position, WidthChars: min(width, 255)})
	}
	sh, err := sw.NewSheet(name, o)
	if err != nil {
		return err
	}
	row := 0
	if b.HasHeader() {
		bold, err := sw.Style(Style{Font: Font{Bold: true}})
		if err != nil {
			return err
		}
		if err := sh.BeginRow(RowFormat{}); err != nil {
			return err
		}
		row++
		for i, n := range header {
			if n == "" {
				continue
			}
			if err := sh.Cell(OutCell{Column: i + 1, Value: Value{Type: String, Text: n}, Style: bold}); err != nil {
				return err
			}
		}
	}
	var cells []OutCell
	for v := range rows {
		if row >= MaxRows {
			return &diag.LimitError{Limit: "MaxRows", Max: MaxRows}
		}
		row++
		if cells, err = b.Append(cells[:0], row, &v); err != nil {
			return err
		}
		if err := sh.BeginRow(RowFormat{}); err != nil {
			return err
		}
		for _, c := range cells {
			if err := sh.Cell(c); err != nil {
				return err
			}
		}
	}
	return nil
}

// Write writes rows as a workbook of one sheet with a header row.
func Write[T any](w io.Writer, rows []T, opts ...BindOption) error {
	return WriteContext(context.Background(), w, rows, opts...)
}

// WriteContext is [Write], abandoned with the error of ctx when ctx is
// done. What w has been given by then is incomplete.
func WriteContext[T any](ctx context.Context, w io.Writer, rows []T, opts ...BindOption) error {
	return WriteSeqContext(ctx, w, slices.Values(rows), opts...)
}

// WriteSeq is [Write] of a sequence, which is written as it is produced.
func WriteSeq[T any](w io.Writer, rows iter.Seq[T], opts ...BindOption) error {
	return WriteSeqContext(context.Background(), w, rows, opts...)
}

// WriteSeqContext is [WriteSeq], abandoned with the error of ctx when ctx is
// done. What w has been given by then is incomplete.
func WriteSeqContext[T any](ctx context.Context, w io.Writer, rows iter.Seq[T], opts ...BindOption) error {
	check := stop.New(ctx)
	sw := NewStreamWriter(atomicfile.Writer(ctx, w))
	err := typedSheet(sw, stop.Seq(check, rows), opts)
	if e := check.Err(); e != nil {
		return e
	}
	if err != nil {
		return err
	}
	return sw.Close()
}

// WriteFile is [Write] to a file, which is replaced only once the workbook is
// complete.
func WriteFile[T any](path string, rows []T, opts ...BindOption) error {
	return WriteFileContext(context.Background(), path, rows, opts...)
}

// WriteFileContext is [WriteFile], abandoned with the error of ctx when ctx is
// done. An existing file is then left as it was, and no temporary file
// remains.
func WriteFileContext[T any](ctx context.Context, path string, rows []T, opts ...BindOption) error {
	return atomicfile.Write(ctx, path, nil, func(w io.Writer) error { return WriteContext(ctx, w, rows, opts...) })
}

// AddRows adds a sheet of typed rows to a streamed workbook, as [Write] does.
func AddRows[T any](sw *StreamWriter, rows iter.Seq[T], opts ...BindOption) error {
	return typedSheet(sw, rows, opts)
}

// SQLRows is what rows of a database query offer; *sql.Rows of database/sql
// implements it.
type SQLRows interface {
	Columns() ([]string, error)
	Next() bool
	Scan(dest ...any) error
	Err() error
}

// WriteSQL writes a header row of the column names and then every row, from the
// next row of the sheet. NULL gives no cell, []byte is written as text, and a
// time as a date. It does not close rows.
func (sh *SheetWriter) WriteSQL(rows SQLRows) error {
	names, err := rows.Columns()
	if err != nil {
		return err
	}
	values := make([]any, len(names))
	for i, n := range names {
		values[i] = n
	}
	if err := sh.WriteRow(values...); err != nil {
		return err
	}
	dest := make([]any, len(names))
	for i := range dest {
		dest[i] = &values[i]
	}
	for rows.Next() {
		clear(values)
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		for i, v := range values {
			if b, ok := v.([]byte); ok {
				values[i] = string(b)
			}
		}
		if err := sh.WriteRow(values...); err != nil {
			return err
		}
	}
	return rows.Err()
}
