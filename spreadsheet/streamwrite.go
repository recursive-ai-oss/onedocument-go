package spreadsheet

import (
	"context"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/internal/atomicfile"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/pyscript"
	"recursiveai.org/go/onedocument/internal/xmltok"
	"recursiveai.org/go/onedocument/internal/zipio"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/numfmt"
)

const (
	// DefaultMaxSharedStrings is how many distinct strings a [StreamWriter]
	// shares before it writes further new ones in their cells.
	DefaultMaxSharedStrings = 1 << 16
	// maxSharedBytes bounds the memory of the shared strings.
	maxSharedBytes = 16 << 20
	// streamLevel is the default compression of a streamed workbook. Sheet
	// XML is so repetitive that 4 gives a file only a tenth to a quarter larger
	// than 6 does, in well under half the time.
	streamLevel = 4
)

type writerConfig struct {
	level     int
	inline    bool
	maxShared int
	date1904  bool
	styles    []byte
}

// StreamWriterOption configures [NewStreamWriter].
type StreamWriterOption interface{ applyWriter(*writerConfig) }

type writerOption func(*writerConfig)

func (o writerOption) applyWriter(c *writerConfig) { o(c) }

// InlineStrings writes every string in its cell. By default strings are shared.
func InlineStrings() StreamWriterOption {
	return writerOption(func(c *writerConfig) { c.inline = true })
}

// MaxSharedStrings limits the distinct strings shared, which are held in
// memory until the workbook is closed; the default is
// [DefaultMaxSharedStrings].
func MaxSharedStrings(n int) StreamWriterOption {
	return writerOption(func(c *writerConfig) { c.maxShared = n })
}

// Date1904System writes the workbook in the 1904 date system.
func Date1904System() StreamWriterOption {
	return writerOption(func(c *writerConfig) { c.date1904 = true })
}

// StyleSheetXML uses the given style sheet part as it is. [OutCell.Style] then
// indexes its cell formats, and no format can be added: a date or a
// [OutCell.NumberFormat] then needs a Style that shows it.
func StyleSheetXML(styles []byte) StreamWriterOption {
	return writerOption(func(c *writerConfig) { c.styles = styles })
}

// WithCompressionLevel sets how hard the parts of the workbook are compressed:
// 0 stores them, 1 is fastest and 9 smallest, as in compress/flate. A level
// outside that, or none, is the default, 4: a streamed workbook is written for
// speed, and 6 makes it a tenth to a fifth smaller at more than twice the time.
func WithCompressionLevel(level int) StreamWriterOption {
	return writerOption(func(c *writerConfig) {
		if level >= 0 && level <= 9 {
			c.level = level
		}
	})
}

// StreamWriter writes a workbook sheet by sheet and row by row, holding only
// the shared strings and the styles. Sheets are written one after another;
// [StreamWriter.Close] completes the file. The same calls give the same bytes,
// and no clock is read.
//
// An argument that cannot be written is refused with an error matching
// [diag.ErrInvalid] and leaves the writer usable. An error of the underlying
// writer is kept and returned by every later call.
type StreamWriter struct {
	cfg    writerConfig
	zw     *zipio.Writer
	dates  numfmt.DateSystem
	hold   *Workbook // holds the styles
	sheet  *SheetWriter
	sheets []*SheetWriter
	err    error
	closed bool

	shared      map[string]int
	strings     []string
	sharedBytes int
	formats     map[string]int
	formulas    bool // a formula has been written
	tables      []tablePart
	tableNames  map[string]bool
}

type tablePart struct {
	sheet int
	xml   []byte
}

// NewStreamWriter returns a StreamWriter to w, which it does not close.
func NewStreamWriter(w io.Writer, opts ...StreamWriterOption) *StreamWriter {
	sw := &StreamWriter{cfg: writerConfig{level: streamLevel, maxShared: DefaultMaxSharedStrings},
		shared: map[string]int{}, formats: map[string]int{}, tableNames: map[string]bool{}}
	for _, o := range opts {
		o.applyWriter(&sw.cfg)
	}
	sw.zw = zipio.NewWriterLevel(w, sw.cfg.level)
	sw.hold = New()
	if sw.cfg.date1904 {
		sw.dates = numfmt.Date1904
	}
	return sw
}

// WriteStreamFile writes a workbook to a file with the calls write makes,
// through a temporary file that is renamed over path once it is complete.
func WriteStreamFile(path string, write func(*StreamWriter) error, opts ...StreamWriterOption) error {
	return WriteStreamFileContext(context.Background(), path, write, opts...)
}

// WriteStreamFileContext is [WriteStreamFile], abandoned when ctx is
// done: the next of write's calls that reaches the file fails with it. An
// existing file is then left as it was, and no temporary file remains.
func WriteStreamFileContext(ctx context.Context, path string, write func(*StreamWriter) error, opts ...StreamWriterOption) error {
	return atomicfile.Write(ctx, path, nil, func(f io.Writer) error {
		sw := NewStreamWriter(f, opts...)
		if err := write(sw); err != nil {
			return err
		}
		return sw.Close()
	})
}

func (sw *StreamWriter) usable() error {
	if sw.err != nil {
		return sw.err
	}
	if sw.closed {
		return invalid("xlsx.stream-closed", "the workbook has been closed")
	}
	return nil
}

// Style adds a cell format, or finds an equal one, and returns its index for
// [OutCell.Style]. A font that names no typeface takes the typeface and, unless
// it has one, the size of the default font.
func (sw *StreamWriter) Style(st Style) (int, error) {
	if err := sw.usable(); err != nil {
		return 0, err
	}
	if sw.cfg.styles != nil {
		return 0, invalid("xlsx.styles-given", "no format can be added to a given style sheet")
	}
	if st.Font != (Font{}) && st.Font.Name == "" {
		base := sw.hold.Styles().Style(0).Font
		st.Font.Name, st.Font.Family, st.Font.Scheme = base.Name, base.Family, base.Scheme
		if st.Font.SizePoints == 0 {
			st.Font.SizePoints = base.SizePoints
		}
	}
	return sw.hold.Styles().Add(st)
}

// numberStyle returns the format that only sets a number format.
func (sw *StreamWriter) numberStyle(code string) (int, error) {
	if i, ok := sw.formats[code]; ok {
		return i, nil
	}
	if sw.cfg.styles != nil {
		return 0, nil
	}
	i, err := sw.hold.Styles().Add(Style{NumberFormat: code})
	if err == nil {
		sw.formats[code] = i
	}
	return i, err
}

// SheetOptions says how a streamed worksheet looks.
type SheetOptions struct {
	Columns []ColumnRun
	// FreezeRows and FreezeColumns are the rows and columns that stay in place.
	FreezeRows, FreezeColumns int
	HideGridLines             bool
	Visibility                Visibility
}

// NewSheet ends the sheet being written, if any, and starts the next.
func (sw *StreamWriter) NewSheet(name string, o SheetOptions) (*SheetWriter, error) {
	if err := sw.usable(); err != nil {
		return nil, err
	}
	// The same rules as for a sheet of a workbook.
	n := 0
	for _, r := range name {
		n++
		if r > 0xFFFF {
			n++
		}
	}
	if n == 0 || n > 31 || !utf8.ValidString(name) || strings.ContainsAny(name, `[]:*?/\`) ||
		strings.HasPrefix(name, "'") || strings.HasSuffix(name, "'") || strings.EqualFold(name, "History") {
		return nil, invalid("xlsx.sheet-name", "not a name for a sheet: "+strconv.Quote(name))
	}
	for _, s := range sw.sheets {
		if strings.EqualFold(s.name, name) {
			return nil, invalid("xlsx.sheet-name", "there is already a sheet named "+strconv.Quote(name))
		}
	}
	if o.FreezeRows < 0 || o.FreezeRows >= MaxRows || o.FreezeColumns < 0 || o.FreezeColumns >= MaxColumns {
		return nil, invalid("xlsx.freeze", "the frozen rows and columns are outside the sheet")
	}
	cols := slices.Clone(o.Columns)
	slices.SortFunc(cols, func(a, b ColumnRun) int { return a.Min - b.Min })
	last := 0
	for _, c := range cols {
		if c.Min <= last || c.Max < c.Min || c.Max > MaxColumns || !(c.WidthChars >= 0 && c.WidthChars <= 255) ||
			c.OutlineLevel < 0 || c.OutlineLevel > 7 {
			return nil, invalid("xlsx.columns", "column settings are outside the sheet or overlap")
		}
		last = c.Max
	}
	if err := sw.endSheet(); err != nil {
		return nil, err
	}
	sh := &SheetWriter{sw: sw, name: name, state: o.Visibility, index: len(sw.sheets)}
	selected := o.Visibility == Visible && !slices.ContainsFunc(sw.sheets, func(s *SheetWriter) bool { return s.state == Visible })
	out, err := sw.zw.Create(zipio.Header{Name: "xl/worksheets/sheet" + strconv.Itoa(sh.index+1) + ".xml", Method: zipio.Deflate})
	if err != nil {
		sw.err = err
		return nil, err
	}
	sh.out = out
	b := append(sh.buf, xmlHead+`<worksheet xmlns="`+nsMain+`" xmlns:r="`+nsRel+`"><sheetViews><sheetView workbookViewId="0"`...)
	if o.HideGridLines {
		b = append(b, ` showGridLines="0"`...)
	}
	if selected {
		b = append(b, ` tabSelected="1"`...)
	}
	b = append(b, '>')
	if o.FreezeRows > 0 || o.FreezeColumns > 0 {
		b = append(b, "<pane"...)
		pane := "bottomRight"
		if o.FreezeColumns > 0 {
			b = append(b, ` xSplit="`+strconv.Itoa(o.FreezeColumns)+`"`...)
		} else {
			pane = "bottomLeft"
		}
		if o.FreezeRows > 0 {
			b = append(b, ` ySplit="`+strconv.Itoa(o.FreezeRows)+`"`...)
		} else {
			pane = "topRight"
		}
		at := Ref{o.FreezeRows + 1, o.FreezeColumns + 1}
		b = append(b, ` topLeftCell="`+at.String()+`" activePane="`+pane+`" state="frozen"/><selection pane="`+pane+`"/>`...)
	}
	b = append(b, `</sheetView></sheetViews><sheetFormatPr defaultRowHeight="15"/>`...)
	if len(cols) > 0 {
		b = append(b, "<cols>"...)
		for _, c := range cols {
			width := c.WidthChars
			if width == 0 {
				width = defaultColumnWidth
			}
			b = append(b, `<col min="`+strconv.Itoa(c.Min)+`" max="`+strconv.Itoa(c.Max)+`" width="`...)
			b = appendNumber(b, width)
			b = append(b, '"')
			if c.WidthChars != 0 {
				b = append(b, ` customWidth="1"`...)
			}
			if c.Hidden {
				b = append(b, ` hidden="1"`...)
			}
			if c.OutlineLevel > 0 {
				b = append(b, ` outlineLevel="`+strconv.Itoa(c.OutlineLevel)+`"`...)
			}
			b = append(b, "/>"...)
		}
		b = append(b, "</cols>"...)
	}
	sh.buf = append(b, "<sheetData>"...)
	sw.sheet = sh
	sw.sheets = append(sw.sheets, sh)
	return sh, nil
}

const xmlHead = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\r\n"

// SheetWriter writes the rows of one sheet, from the top, and the cells of a
// row from the left.
type SheetWriter struct {
	sw    *StreamWriter
	out   io.WriteCloser
	buf   []byte
	name  string
	state Visibility
	index int
	// values is where WriteRow gathers a row, kept from one row to the next.
	values []OutCell

	row, col int
	rowOpen  bool
	done     bool
	merges   []Range
	tables   []int // indexes into sw.tables
	table    *openTable
}

type openTable struct {
	StreamTable
	row int // of the header
}

func (sh *SheetWriter) usable() error {
	if err := sh.sw.usable(); err != nil {
		return err
	}
	if sh.done {
		return invalid("xlsx.sheet-ended", "the sheet "+sh.name+" has been ended")
	}
	return nil
}

func (sh *SheetWriter) flush(limit int) error {
	if len(sh.buf) < limit {
		return nil
	}
	if _, err := sh.out.Write(sh.buf); err != nil {
		sh.sw.err = err
		return err
	}
	sh.buf = sh.buf[:0]
	return nil
}

// RowFormat places a row and says how it looks. The zero value is the row
// after the last, of the default height.
type RowFormat struct {
	// Number is the row, from 1; 0 is the next.
	Number int
	// Height is the height in points; 0 is the default.
	Height       float64
	Hidden       bool
	OutlineLevel int
}

// BeginRow starts a row below the last one.
func (sh *SheetWriter) BeginRow(f RowFormat) error {
	if err := sh.usable(); err != nil {
		return err
	}
	n := f.Number
	if n == 0 {
		n = sh.row + 1
	}
	if n <= sh.row || n > MaxRows {
		return invalid("xlsx.row-order", "row "+strconv.Itoa(n)+" does not follow the last row inside the sheet")
	}
	if !(f.Height >= 0 && f.Height <= 409.5) || f.OutlineLevel < 0 || f.OutlineLevel > 7 {
		return invalid("xlsx.row-format", "a row height is at most 409.5 points and an outline level 0 to 7")
	}
	sh.endRow()
	b := append(sh.buf, `<row r="`...)
	b = strconv.AppendInt(b, int64(n), 10)
	b = append(b, '"')
	if f.Height > 0 {
		b = append(appendNumber(append(b, ` ht="`...), f.Height), `" customHeight="1"`...)
	}
	if f.Hidden {
		b = append(b, ` hidden="1"`...)
	}
	if f.OutlineLevel > 0 {
		b = append(strconv.AppendInt(append(b, ` outlineLevel="`...), int64(f.OutlineLevel), 10), '"')
	}
	sh.buf = append(b, '>')
	sh.row, sh.col, sh.rowOpen = n, 0, true
	return sh.flush(writeChunk)
}

func (sh *SheetWriter) endRow() {
	if sh.rowOpen {
		sh.buf = append(sh.buf, "</row>"...)
		sh.rowOpen = false
	}
}

// OutCell is a cell to write. The zero value writes nothing and leaves the
// column empty.
type OutCell struct {
	// Column is the column, from 1; 0 is the one after the last.
	Column int
	// Value is the value, or the value to store with Formula.
	Value Value
	// Time, when not zero, is written as a serial number with a date format
	// and Value is ignored. Its wall clock is taken; the location is dropped.
	Time time.Time
	// Formula is written as typed, with or without its "=".
	Formula string
	// Style is a cell format of [StreamWriter.Style].
	Style int
	// NumberFormat is used when Style is 0.
	NumberFormat string
}

// Cell writes a cell of the row begun last.
func (sh *SheetWriter) Cell(c OutCell) error {
	if err := sh.usable(); err != nil {
		return err
	}
	if !sh.rowOpen {
		return invalid("xlsx.no-row", "no row has been begun")
	}
	col := c.Column
	if col == 0 {
		col = sh.col + 1
	}
	if col <= sh.col || col > MaxColumns {
		return invalid("xlsx.cell-order", "column "+strconv.Itoa(col)+" does not follow the last cell inside the sheet")
	}
	// Everything that can be refused is checked before anything is written.
	v := c.Value
	style := c.Style
	code := c.NumberFormat
	if !c.Time.IsZero() {
		serial, ok := sh.sw.dates.FromTime(c.Time)
		if !ok {
			return invalid("xlsx.date", "the date is outside the date system")
		}
		v = Value{Type: Number, Number: serial}
		if code == "" {
			code = dateFormat(c.Time)
		}
	}
	switch v.Type {
	case Number:
		if math.IsNaN(v.Number) || math.IsInf(v.Number, 0) {
			return invalid("xlsx.number", "a cell holds a finite number")
		}
	case String:
		if textTooLong(v.Text) || !utf8.ValidString(v.Text) {
			return invalid("xlsx.text", "a cell holds at most 32,767 characters of valid text")
		}
	case Error:
		if !strings.HasPrefix(v.Text, "#") || len(v.Text) > 16 {
			return invalid("xlsx.error-value", "not an error code: "+strconv.Quote(v.Text))
		}
	}
	var formula string
	if c.Formula != "" {
		text := strings.TrimPrefix(c.Formula, "=")
		if text == "" || len(text) > MaxFormulaLength {
			return invalid("xlsx.invalid-formula", "a formula has 1 to 8,192 characters")
		}
		// A written stream holds no scripts.
		if pyscript.Called(text) {
			return errNoScripts()
		}
		var err error
		table := ""
		if sh.table != nil {
			table = sh.table.Name
		}
		if formula, err = storedFormula(text, table); err != nil {
			return err
		}
	}
	if style == 0 && code != "" {
		var err error
		if style, err = sh.sw.numberStyle(code); err != nil {
			return err
		}
	}
	if style < 0 || sh.sw.cfg.styles == nil && style > 0 && style >= len(sh.sw.hold.Styles().xfs) {
		return invalid("xlsx.invalid-style", "there is no cell format "+strconv.Itoa(style))
	}
	sh.col = col
	if v.Type == Empty && formula == "" && style == 0 {
		return nil
	}
	b := append(sh.buf, `<c r="`...)
	b = appendColumn(b, col)
	b = strconv.AppendInt(b, int64(sh.row), 10)
	b = append(b, '"')
	if style != 0 {
		b = append(strconv.AppendInt(append(b, ` s="`...), int64(style), 10), '"')
	}
	shared, inline := -1, false
	switch v.Type {
	case Bool:
		b = append(b, ` t="b"`...)
	case Error:
		b = append(b, ` t="e"`...)
	case String:
		switch {
		case formula != "":
			b = append(b, ` t="str"`...)
		default:
			if shared = sh.sw.share(v.Text); shared < 0 {
				inline = true
				b = append(b, ` t="inlineStr"`...)
			} else {
				b = append(b, ` t="s"`...)
			}
		}
	}
	if v.Type == Empty && formula == "" {
		sh.buf = append(b, "/>"...)
		return sh.flush(writeChunk)
	}
	b = append(b, '>')
	if formula != "" {
		sh.sw.formulas = true
		b = append(append(append(b, "<f>"...), markup.Escape(formula)...), "</f>"...)
	}
	switch {
	case v.Type == Empty:
	case inline:
		b = appendText(append(b, "<is>"...), v.Text)
		b = append(b, "</is>"...)
	default:
		b = append(b, "<v>"...)
		switch v.Type {
		case Number:
			b = appendNumber(b, v.Number)
		case Bool:
			if v.Bool {
				b = append(b, '1')
			} else {
				b = append(b, '0')
			}
		case Error:
			b = append(b, markup.Escape(v.Text)...)
		case String:
			if shared >= 0 {
				b = strconv.AppendInt(b, int64(shared), 10)
			} else {
				b = append(b, markup.Escape(encodeText(v.Text))...)
			}
		}
		b = append(b, "</v>"...)
	}
	sh.buf = append(b, "</c>"...)
	return sh.flush(writeChunk)
}

func appendText(b []byte, s string) []byte {
	b = append(b, "<t"...)
	if strings.TrimSpace(s) != s {
		b = append(b, ` xml:space="preserve"`...)
	}
	b = append(b, '>')
	b = xmltok.AppendEscaped(b, encodeText(s), true)
	return append(b, "</t>"...)
}

func dateFormat(t time.Time) string {
	if h, m, s := t.Clock(); h == 0 && m == 0 && s == 0 {
		return "yyyy-mm-dd"
	}
	return "yyyy-mm-dd hh:mm:ss"
}

// share returns the index of s among the shared strings, or -1 when it is to
// be written in its cell.
func (sw *StreamWriter) share(s string) int {
	if sw.cfg.inline {
		return -1
	}
	if i, ok := sw.shared[s]; ok {
		return i
	}
	if len(sw.strings) >= sw.cfg.maxShared || sw.sharedBytes+len(s) > maxSharedBytes {
		return -1
	}
	s = strings.Clone(s)
	sw.shared[s] = len(sw.strings)
	sw.strings = append(sw.strings, s)
	sw.sharedBytes += len(s)
	return len(sw.strings) - 1
}

// WriteRow writes the next row from column A. Each value is nil (no cell), a
// bool, a string, an integer or floating-point number, a [time.Time], a
// [Value] or an [OutCell].
func (sh *SheetWriter) WriteRow(values ...any) error {
	if cap(sh.values) < len(values) {
		sh.values = make([]OutCell, len(values))
	}
	cells := sh.values[:len(values)]
	// Nothing the caller passed is held past the call.
	defer clear(cells)
	col := 0
	for i, v := range values {
		col++
		var c OutCell
		switch v := v.(type) {
		case nil:
		case bool:
			c.Value = Value{Type: Bool, Bool: v}
		case string:
			c.Value = Value{Type: String, Text: v}
		case int:
			c.Value = integer(int64(v))
		case int32:
			c.Value = integer(int64(v))
		case int64:
			c.Value = integer(v)
		case uint:
			c.Value = unsigned(uint64(v))
		case uint32:
			c.Value = unsigned(uint64(v))
		case uint64:
			c.Value = unsigned(v)
		case float32:
			c.Value = Value{Type: Number, Number: float64(v)}
		case float64:
			c.Value = Value{Type: Number, Number: v}
		case time.Time:
			c.Time = v
		case Value:
			c.Value = v
		case OutCell:
			c = v
		default:
			return invalid("xlsx.value", "a cell cannot hold this type of value")
		}
		if c.Column == 0 {
			c.Column = col
		}
		col = c.Column
		cells[i] = c
	}
	if err := sh.BeginRow(RowFormat{}); err != nil {
		return err
	}
	for _, c := range cells {
		if err := sh.Cell(c); err != nil {
			return err
		}
	}
	return nil
}

// A spreadsheet number holds every whole number up to 2^53; larger ones are
// written as text so that no digit is lost.
const maxExact = 1 << 53

func integer(v int64) Value {
	if v > maxExact || v < -maxExact {
		return Value{Type: String, Text: strconv.FormatInt(v, 10)}
	}
	return Value{Type: Number, Number: float64(v)}
}

func unsigned(v uint64) Value {
	if v > maxExact {
		return Value{Type: String, Text: strconv.FormatUint(v, 10)}
	}
	return Value{Type: Number, Number: float64(v)}
}

// Merge merges a range of two or more cells that overlaps no other merged
// range of the sheet.
func (sh *SheetWriter) Merge(g Range) error {
	if err := sh.usable(); err != nil {
		return err
	}
	if !g.Valid() || g.From == g.To {
		return invalid("xlsx.merge", "a merged range has two or more cells inside the sheet")
	}
	for _, m := range sh.merges {
		if m.Overlaps(g) {
			return invalid("xlsx.merge", "the range "+g.String()+" overlaps the merged range "+m.String())
		}
	}
	sh.merges = append(sh.merges, g)
	return nil
}

// StreamTable is a table of a streamed sheet.
type StreamTable struct {
	// Name is unique in the workbook: letters, digits, "_" and ".", not
	// starting with a digit and not a cell reference.
	Name string
	// Columns are the header texts, distinct ignoring case.
	Columns []string
	// Column is the column of the first of them; 0 is column A.
	Column int
	// Style is a table style; "" is "TableStyleMedium2".
	Style string
}

// BeginTable writes the header row of a table as the next row. The rows
// written after it belong to the table until [SheetWriter.EndTable] or the end
// of the sheet; a table without data rows gets one empty row.
func (sh *SheetWriter) BeginTable(t StreamTable) error {
	if err := sh.usable(); err != nil {
		return err
	}
	if sh.table != nil {
		return invalid("xlsx.table", "the sheet has a table that has not ended")
	}
	if t.Column == 0 {
		t.Column = 1
	}
	if t.Style == "" {
		t.Style = "TableStyleMedium2"
	}
	t.Columns = slices.Clone(t.Columns)
	seen := map[string]bool{}
	for _, c := range t.Columns {
		k := strings.ToLower(c)
		if c == "" || seen[k] || textTooLong(c) {
			return invalid("xlsx.table-column", "table columns have distinct names")
		}
		seen[k] = true
	}
	if len(t.Columns) == 0 || t.Column < 1 || t.Column+len(t.Columns)-1 > MaxColumns || sh.row+2 > MaxRows {
		return invalid("xlsx.table", "the table does not fit the sheet")
	}
	if !validName(t.Name) || sh.sw.tableNames[strings.ToLower(t.Name)] {
		return invalid("xlsx.table-name", "not a free name for a table: "+strconv.Quote(t.Name))
	}
	if err := sh.BeginRow(RowFormat{}); err != nil {
		return err
	}
	for i, name := range t.Columns {
		if err := sh.Cell(OutCell{Column: t.Column + i, Value: Value{Type: String, Text: name}}); err != nil {
			return err
		}
	}
	sh.sw.tableNames[strings.ToLower(t.Name)] = true
	sh.table = &openTable{t, sh.row}
	return nil
}

// EndTable ends the table at the last row written.
func (sh *SheetWriter) EndTable() error {
	if err := sh.usable(); err != nil {
		return err
	}
	t := sh.table
	if t == nil {
		return invalid("xlsx.table", "there is no table to end")
	}
	sh.table = nil
	if sh.row == t.row {
		sh.endRow()
		sh.row++
	}
	g := Range{Ref{t.row, t.Column}, Ref{sh.row, t.Column + len(t.Columns) - 1}}
	id := len(sh.sw.tables) + 1
	root := el("table").num("id", id).set("name", t.Name).set("displayName", t.Name).set("ref", g.stored()).set("totalsRowShown", "0")
	root.add(el("autoFilter", "ref", g.stored()))
	columns := el("tableColumns").num("count", len(t.Columns))
	for i, n := range t.Columns {
		columns.add(el("tableColumn").num("id", i+1).set("name", encodeText(n)))
	}
	root.add(columns, el("tableStyleInfo", "name", t.Style, "showFirstColumn", "0", "showLastColumn", "0",
		"showRowStripes", "1", "showColumnStripes", "0"))
	sh.tables = append(sh.tables, len(sh.sw.tables))
	sh.sw.tables = append(sh.sw.tables, tablePart{sh.index, root.document("", nsMain)})
	return nil
}

func (sw *StreamWriter) endSheet() error {
	sh := sw.sheet
	if sh == nil {
		return nil
	}
	if sh.table != nil {
		if err := sh.EndTable(); err != nil {
			return err
		}
	}
	sh.endRow()
	b := append(sh.buf, "</sheetData>"...)
	if len(sh.merges) > 0 {
		b = append(b, `<mergeCells count="`+strconv.Itoa(len(sh.merges))+`">`...)
		for _, g := range sh.merges {
			b = append(b, `<mergeCell ref="`+g.stored()+`"/>`...)
		}
		b = append(b, "</mergeCells>"...)
	}
	b = append(b, `<pageMargins left="0.7" right="0.7" top="0.75" bottom="0.75" header="0.3" footer="0.3"/>`...)
	if len(sh.tables) > 0 {
		b = append(b, `<tableParts count="`+strconv.Itoa(len(sh.tables))+`">`...)
		for i := range sh.tables {
			b = append(b, `<tablePart r:id="rId`+strconv.Itoa(i+1)+`"/>`...)
		}
		b = append(b, "</tableParts>"...)
	}
	sh.buf = append(b, "</worksheet>"...)
	if err := sh.flush(0); err != nil {
		return err
	}
	sh.done, sh.buf, sw.sheet = true, nil, nil
	if err := sh.out.Close(); err != nil {
		sw.err = err
		return err
	}
	return nil
}

// Close ends the last sheet and writes the rest of the workbook, which needs
// at least one visible sheet. It does not close the underlying writer.
func (sw *StreamWriter) Close() error {
	if err := sw.usable(); err != nil {
		return err
	}
	if !slices.ContainsFunc(sw.sheets, func(s *SheetWriter) bool { return s.state == Visible }) {
		return invalid("xlsx.no-visible-sheet", "a workbook needs a visible sheet")
	}
	if err := sw.endSheet(); err != nil {
		return err
	}
	if err := sw.finish(); err != nil {
		sw.err = err
		return err
	}
	sw.closed = true
	return nil
}

func (sw *StreamWriter) finish() error {
	const (
		relPackage = "http://schemas.openxmlformats.org/package/2006/relationships"
		ctTypes    = "http://schemas.openxmlformats.org/package/2006/content-types"
		ctRels     = "application/vnd.openxmlformats-package.relationships+xml"
	)
	add := func(name string, data []byte) error {
		return sw.zw.Add(zipio.Header{Name: name, Method: zipio.Deflate}, data)
	}
	override := func(types *elem, name, ct string) {
		types.add(el("Override", "PartName", name, "ContentType", ct))
	}
	relationship := func(rels *elem, typ, target string) string {
		id := "rId" + strconv.Itoa(len(rels.kids)+1)
		rels.add(el("Relationship", "Id", id, "Type", typ, "Target", target))
		return id
	}
	types := el("Types").add(el("Default", "Extension", "rels", "ContentType", ctRels),
		el("Default", "Extension", "xml", "ContentType", "application/xml"))
	root := el("Relationships")
	relationship(root, relOffice, "xl/workbook.xml")
	override(types, "/xl/workbook.xml", mainType(sw.hold.format))

	book := el("workbook")
	if sw.cfg.date1904 {
		book.add(el("workbookPr", "date1904", "1"))
	}
	first := slices.IndexFunc(sw.sheets, func(s *SheetWriter) bool { return s.state == Visible })
	view := el("workbookView")
	if first > 0 {
		view.num("firstSheet", first).num("activeTab", first)
	}
	sheets := el("sheets")
	book.add(el("bookViews").add(view), sheets)
	rels := el("Relationships")
	calc := el("calcPr", "calcId", "191029")
	if sw.formulas {
		calc.set("fullCalcOnLoad", "1")
	}
	book.add(calc)
	for i, s := range sw.sheets {
		name := "worksheets/sheet" + strconv.Itoa(i+1) + ".xml"
		id := relationship(rels, relWorksheet, name)
		e := el("sheet", "name", s.name).num("sheetId", i+1)
		switch s.state {
		case Hidden:
			e.set("state", "hidden")
		case VeryHidden:
			e.set("state", "veryHidden")
		}
		sheets.add(e.set("r:id", id))
		override(types, "/xl/"+name, ctWorksheet)
		if len(s.tables) == 0 {
			continue
		}
		own := el("Relationships")
		for _, t := range s.tables {
			relationship(own, relTable, "../tables/table"+strconv.Itoa(t+1)+".xml")
		}
		if err := add("xl/worksheets/_rels/sheet"+strconv.Itoa(i+1)+".xml.rels", own.document("", relPackage)); err != nil {
			return err
		}
	}
	for i, t := range sw.tables {
		name := "tables/table" + strconv.Itoa(i+1) + ".xml"
		override(types, "/xl/"+name, ctTable)
		if err := add("xl/"+name, t.xml); err != nil {
			return err
		}
	}

	styles := sw.cfg.styles
	if styles == nil {
		styles = sw.hold.Styles().x.doc.Bytes()
	}
	relationship(rels, relStyles, "styles.xml")
	override(types, "/xl/styles.xml", ctStyles)
	if err := add("xl/styles.xml", styles); err != nil {
		return err
	}
	relationship(rels, relTheme, "theme/theme1.xml")
	override(types, "/xl/theme/theme1.xml", drawing.ThemeContentType)
	if err := add("xl/theme/theme1.xml", drawing.DefaultTheme()); err != nil {
		return err
	}
	if len(sw.strings) > 0 {
		relationship(rels, relSharedStrings, "sharedStrings.xml")
		override(types, "/xl/sharedStrings.xml", ctSharedStrings)
		out, err := sw.zw.Create(zipio.Header{Name: "xl/sharedStrings.xml", Method: zipio.Deflate})
		if err != nil {
			return err
		}
		b := []byte(xmlHead + `<sst xmlns="` + nsMain + `" uniqueCount="` + strconv.Itoa(len(sw.strings)) + `">`)
		for _, s := range sw.strings {
			b = append(appendText(append(b, "<si>"...), s), "</si>"...)
			if len(b) >= writeChunk {
				if _, err := out.Write(b); err != nil {
					return err
				}
				b = b[:0]
			}
		}
		if _, err := out.Write(append(b, "</sst>"...)); err != nil {
			return err
		}
		if err := out.Close(); err != nil {
			return err
		}
	}
	if err := add("xl/workbook.xml", book.document("", nsMain, "r", nsRel)); err != nil {
		return err
	}
	if err := add("xl/_rels/workbook.xml.rels", rels.document("", relPackage)); err != nil {
		return err
	}
	if err := add("_rels/.rels", root.document("", relPackage)); err != nil {
		return err
	}
	if err := add("[Content_Types].xml", types.document("", ctTypes)); err != nil {
		return err
	}
	return sw.zw.Close()
}
