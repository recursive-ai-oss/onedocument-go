package spreadsheet

import (
	"bytes"
	"io"
	"iter"
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/numfmt"
)

// StreamRow is a row as a [SheetReader] delivers it. The stream reuses it: it and
// everything it holds are valid only until the next row is read.
type StreamRow struct {
	Number int
	// Height is the height in points, meaningful when HasHeight is set.
	Height       float64
	HasHeight    bool
	Hidden       bool
	Collapsed    bool
	OutlineLevel int
	// Style is the cell format of the row, or -1 when it has none of its own.
	Style int
	// Cells are the cells of the row, in the order the file stores them.
	Cells []StreamCell
}

// StreamCell is a cell as a [SheetReader] delivers it.
type StreamCell struct {
	Row, Column int
	Type        ValueType
	// Number is the value of a number, and the serial number of a date.
	Number float64
	Bool   bool
	// Style is the index of the cell format.
	Style int
	// Date is the date and time a number shown as one stands for; it is zero
	// for every other cell.
	Date time.Time
	// Shared is the text of a shared or inline string, and Bytes that of any
	// other string or error cell; one of them is set. Use [StreamCell.Text] to
	// read either.
	Shared string
	Bytes  []byte
	// Formula is set when HasFormula is. The value of a formula cell is the
	// one stored with it.
	HasFormula bool
	Formula    StreamFormula
}

// StreamFormula is the formula of a [StreamCell].
type StreamFormula struct {
	Kind FormulaKind
	// Text is the formula without its "=". It is empty on the cells of a shared
	// formula other than the one that holds its text.
	Text []byte
	// Range is what an array formula, or the cell that holds the text of a
	// shared one, covers, as written.
	Range string
	// Shared is the group of a shared formula, or -1.
	Shared int
}

// Text returns the text of a string cell or the code of an error cell, and ""
// for any other. It allocates only for text that is not a shared string.
func (c *StreamCell) Text() string {
	if c.Type != String && c.Type != Error {
		return ""
	}
	if c.Shared != "" {
		return c.Shared
	}
	return string(c.Bytes)
}

// AppendText appends what [StreamCell.Text] returns to dst.
func (c *StreamCell) AppendText(dst []byte) []byte {
	if c.Type != String && c.Type != Error {
		return dst
	}
	return append(append(dst, c.Shared...), c.Bytes...)
}

// Ref returns where the cell is.
func (c *StreamCell) Ref() Ref { return Ref{c.Row, c.Column} }

// Value returns the value of the cell, as [Cell.Value] does.
func (c *StreamCell) Value() Value {
	switch c.Type {
	case Number:
		return Value{Type: Number, Number: c.Number}
	case Bool:
		return Value{Type: Bool, Bool: c.Bool}
	case String, Error:
		return Value{Type: c.Type, Text: c.Text()}
	}
	return Value{}
}

// ColumnRun is the settings of the columns Min to Max, from 1.
type ColumnRun struct {
	Min, Max int
	// WidthChars is the width in widths of the digit 0; 0 is the default.
	WidthChars   float64
	Hidden       bool
	OutlineLevel int
}

type streamConfig struct{ columns []int }

// StreamOption configures [Sheet.Stream].
type StreamOption interface{ applyStream(*streamConfig) }

type streamOption func(*streamConfig)

func (o streamOption) applyStream(c *streamConfig) { o(c) }

// SelectColumns delivers only the cells of the given columns, from 1. The other
// cells are skipped without being read.
func SelectColumns(columns ...int) StreamOption {
	return streamOption(func(c *streamConfig) { c.columns = append(c.columns, columns...) })
}

// SheetReader reads the rows of a worksheet front to back, without holding them.
type SheetReader struct {
	s       *Sheet
	rc      io.ReadCloser
	r       *markup.Reader
	cfg     streamConfig
	dim     Range
	hasDim  bool
	cols    []ColumnRun
	row     StreamRow
	arena   []byte
	scratch []byte
	isDate  []int8 // per cell format: 0 unknown, 1 date, -1 not
	last    int
	inData  bool
	err     error
}

// Stream reads the rows of a worksheet as they are stored, holding one row at
// a time, so that memory does not grow with the sheet. The shared strings and
// the styles of the workbook are loaded when a cell first needs them. It reads
// what the workbook holds for the sheet, without loading it: changes made in
// memory are included, and a changed sheet is rendered whole to be read.
//
// Rows and cells come in the order the file stores them; where that is not
// ascending a defect says so, whereas [Sheet.Cells] sorts them. The stream
// must be closed. It is for one goroutine at a time: Close must not run while
// Next does. Separate streams may be read side by side.
func (s *Sheet) Stream(opts ...StreamOption) (*SheetReader, error) {
	if s == nil {
		return nil, noSheet()
	}
	if s.kind != Worksheet || s.part == nil {
		return nil, diag.NewError(diag.ErrUnsupported, "xlsx.not-a-worksheet", diag.Location{Sheet: s.name},
			"the sheet is not a worksheet")
	}
	rs := &SheetReader{s: s}
	for _, o := range opts {
		o.applyStream(&rs.cfg)
	}
	rc, err := s.part.Open()
	if err != nil {
		return nil, err
	}
	rs.rc = rc
	rs.r = markup.NewReader(rc, markup.WithLimits(s.wb.lim), markup.WithPart(s.part.Name()))
	if err := rs.head(); err != nil {
		rc.Close()
		return nil, err
	}
	return rs, nil
}

// head reads up to the start of the rows.
func (rs *SheetReader) head() error {
	r := rs.r
	inCols := false
	for {
		ev, err := r.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if ev == markup.EndElement && r.Depth() == 2 {
			inCols = false
		}
		if ev != markup.StartElement {
			continue
		}
		switch d := r.Depth(); {
		case d == 1 && !r.Is(nsMain, "worksheet"):
			return diag.NewError(diag.ErrFormat, "xlsx.sheet-wrong-root",
				diag.Location{Part: rs.s.part.Name(), Sheet: rs.s.name}, "the part is not a worksheet")
		case d == 2 && r.Is(nsMain, "sheetData"):
			rs.inData = true
			return nil
		case d == 2 && r.Is(nsMain, "dimension"):
			if v, ok := r.Attr("", "ref"); ok {
				g, err := ParseRange(string(v))
				rs.dim, rs.hasDim = g, err == nil
			}
		case d == 2:
			inCols = r.Is(nsMain, "cols")
		case d == 3 && inCols && r.Is(nsMain, "col"):
			var c ColumnRun
			rawAttrs(r.Raw(), func(name, value, _ []byte) {
				switch string(name) {
				case "min":
					c.Min, _ = parseUint(value)
				case "max":
					c.Max, _ = parseUint(value)
				case "width":
					c.WidthChars, _ = strconv.ParseFloat(string(value), 64)
				case "hidden":
					c.Hidden = isTrue(string(value))
				case "outlineLevel":
					c.OutlineLevel, _ = parseUint(value)
				}
			})
			if c.Min >= 1 && c.Max >= c.Min && c.Max <= MaxColumns && len(rs.cols) < MaxColumns {
				rs.cols = append(rs.cols, c)
			}
		}
	}
}

// Close releases the stream.
func (rs *SheetReader) Close() error {
	rs.inData = false
	if rs.rc == nil {
		return nil
	}
	err := rs.rc.Close()
	rs.rc = nil
	return err
}

// Dimension returns the used range the sheet declares, which a file may leave
// out or state wrongly.
func (rs *SheetReader) Dimension() (Range, bool) { return rs.dim, rs.hasDim }

// Columns returns the column settings of the sheet.
func (rs *SheetReader) Columns() []ColumnRun { return slices.Clone(rs.cols) }

// NumberFormat returns the number format of a cell format: its identifier and
// its code.
func (rs *SheetReader) NumberFormat(style int) (id int, code string) {
	st := rs.s.wb.Styles()
	if style >= 0 && style < len(st.xfs) {
		id = st.xfs[style].numFmt
	}
	return id, st.code(id)
}

// Next returns the next row, or io.EOF after the last. The row is overwritten
// by the following call.
func (rs *SheetReader) Next() (*StreamRow, error) {
	if rs.err != nil {
		return nil, rs.err
	}
	if rs.rc == nil {
		return nil, diag.NewError(diag.ErrInvalid, "xlsx.stream-closed", diag.Location{}, "the stream is closed")
	}
	row, err := rs.next()
	if err != nil {
		rs.err = err
		return nil, err
	}
	return row, nil
}

// Rows iterates over the remaining rows. An error is yielded once, with a nil
// row, and ends the iteration.
func (rs *SheetReader) Rows() iter.Seq2[*StreamRow, error] {
	return func(yield func(*StreamRow, error) bool) {
		for {
			row, err := rs.Next()
			if err == io.EOF {
				return
			}
			if !yield(row, err) || err != nil {
				return
			}
		}
	}
}

func (rs *SheetReader) next() (*StreamRow, error) {
	r := rs.r
	for rs.inData {
		ev, err := r.Next()
		if err != nil {
			return nil, unexpected(err)
		}
		if ev == markup.EndElement {
			rs.inData = false
			break
		}
		if ev != markup.StartElement {
			continue
		}
		if !r.Is(nsMain, "row") {
			if unexpectedInRows(r) {
				rs.s.defect("xlsx.sheet-data-element", diag.Dropped, "the sheet data holds an element that is not a row", Ref{})
			}
			if err := r.Skip(); err != nil {
				return nil, unexpected(err)
			}
			continue
		}
		ok, err := rs.readRow()
		if err != nil {
			return nil, unexpected(err)
		}
		if ok {
			return &rs.row, nil
		}
	}
	// What follows the rows must still be well formed.
	for {
		if _, err := r.Next(); err != nil {
			return nil, err
		}
	}
}

// unexpected turns an end of input inside the rows into an error.
func unexpected(err error) error {
	if err == io.EOF {
		return diag.NewError(diag.ErrFormat, "xml.truncated", diag.Location{}, "the part ends early")
	}
	return err
}

func (rs *SheetReader) readRow() (bool, error) {
	r, s := rs.r, rs.s
	row := &rs.row
	*row = StreamRow{Number: rs.last + 1, Style: -1, Cells: row.Cells[:0]}
	rs.arena = rs.arena[:0]
	bad, custom, style := false, false, 0
	rawAttrs(r.Raw(), func(name, value, _ []byte) {
		switch string(name) {
		case "r":
			n, ok := parseUint(value)
			bad = !ok || n < 1 || n > MaxRows
			if !bad {
				row.Number = n
			}
		case "s":
			style, _ = parseUint(value)
		case "customFormat":
			custom = isTrue(string(value))
		case "ht":
			if h, err := strconv.ParseFloat(string(value), 64); err == nil {
				row.Height, row.HasHeight = h, true
			}
		case "hidden":
			row.Hidden = isTrue(string(value))
		case "collapsed":
			row.Collapsed = isTrue(string(value))
		case "outlineLevel":
			if n, ok := parseUint(value); ok && n < 256 {
				row.OutlineLevel = n
			}
		}
	})
	if row.Number > MaxRows {
		s.defect("xlsx.row-outside-sheet", diag.Dropped, "a row is outside the sheet", Ref{})
		return false, r.Skip()
	}
	if bad {
		s.defect("xlsx.row-index", diag.Repaired, "a row has no usable number and follows the one before it", Ref{Row: row.Number, Column: 1})
	}
	if custom {
		row.Style = style
	}
	if row.Number <= rs.last {
		s.defect("xlsx.stream-row-order", diag.Repaired, "rows are not in ascending order", Ref{Row: row.Number, Column: 1})
	}
	rs.last = row.Number
	col, ordered := 0, true
	for {
		ev, err := r.Next()
		if err != nil {
			return false, err
		}
		if ev == markup.EndElement {
			return true, nil
		}
		if ev != markup.StartElement {
			continue
		}
		if !r.Is(nsMain, "c") {
			if err := r.Skip(); err != nil {
				return false, err
			}
			continue
		}
		at, err := rs.readCell(col + 1)
		if err != nil {
			return false, err
		}
		if at == 0 {
			continue
		}
		if at <= col && ordered {
			ordered = false
			s.defect("xlsx.stream-cell-order", diag.Repaired, "cells are not in ascending order", Ref{row.Number, at})
		}
		col = at
	}
}

// content appends the character data of the element just started to the
// arena, leaving out any elements inside it, and returns it.
func (rs *SheetReader) content() ([]byte, error) {
	r := rs.r
	from := len(rs.arena)
	depth := r.Depth()
	for {
		ev, err := r.Next()
		if err != nil {
			return nil, err
		}
		switch {
		case ev == markup.CharData && r.Depth() == depth:
			text := r.Text()
			if int64(len(rs.arena)+len(text)) > rs.s.wb.lim.MaxPartSize {
				return nil, limits.Exceeded("MaxPartSize", rs.s.wb.lim.MaxPartSize, diag.Location{Part: rs.s.part.Name()})
			}
			rs.arena = append(rs.arena, text...)
		case ev == markup.EndElement && r.Depth() == depth:
			// Capped, so that later text cannot reach into it.
			return rs.arena[from:len(rs.arena):len(rs.arena)], nil
		}
	}
}

// readCell reads a c element and returns its column, or 0 for a cell outside
// the sheet. A cell that was not selected is skipped.
func (rs *SheetReader) readCell(col int) (int, error) {
	r, s := rs.r, rs.s
	const (
		tNumber = iota
		tShared
		tString
		tInline
		tBool
		tError
		tDate
		tUnknown
	)
	typ, style, bad := tNumber, 0, false
	badStyle, otherRow := false, false
	rawAttrs(r.Raw(), func(name, value, _ []byte) {
		switch string(name) {
		case "r":
			c, named, rest := parseAddress(value)
			if c <= 0 || len(rest) != 0 {
				bad = true
				return
			}
			col = c
			otherRow = named != rs.row.Number
		case "s":
			n, ok := parseUint(value)
			style, badStyle = n, !ok
			if !ok {
				style = 0
			}
		case "t":
			switch string(value) {
			case "n":
				typ = tNumber
			case "s":
				typ = tShared
			case "str":
				typ = tString
			case "inlineStr":
				typ = tInline
			case "b":
				typ = tBool
			case "e":
				typ = tError
			case "d":
				typ = tDate
			default:
				typ = tUnknown
			}
		}
	})
	if bad || col > MaxColumns {
		s.defect("xlsx.cell-outside-sheet", diag.Dropped, "a cell is outside the sheet", Ref{Row: rs.row.Number, Column: 1})
		return 0, r.Skip()
	}
	if otherRow {
		s.defect("xlsx.cell-row-mismatch", diag.Repaired, "a cell names another row than the one it is in", Ref{rs.row.Number, col})
	}
	if badStyle {
		s.defect("xlsx.attribute-value", diag.Repaired, "a cell format that is not a number is ignored", Ref{rs.row.Number, col})
	}
	if rs.cfg.columns != nil && !slices.Contains(rs.cfg.columns, col) {
		return col, r.Skip()
	}
	if len(rs.row.Cells) >= MaxColumns {
		return 0, limits.Exceeded("MaxCells", MaxColumns, diag.Location{Part: s.part.Name(), Sheet: s.name})
	}
	rs.row.Cells = append(rs.row.Cells, StreamCell{Row: rs.row.Number, Column: col, Style: style})
	c := &rs.row.Cells[len(rs.row.Cells)-1]
	var value []byte
	var inline pooled
	hasValue, hasInline := false, false
	for {
		ev, err := r.Next()
		if err != nil {
			return 0, err
		}
		if ev == markup.EndElement {
			break
		}
		if ev != markup.StartElement {
			continue
		}
		switch {
		case r.Is(nsMain, "v"):
			if value, err = rs.content(); err != nil {
				return 0, err
			}
			hasValue = true
		case r.Is(nsMain, "f"):
			if err := rs.formula(c); err != nil {
				return 0, err
			}
		case r.Is(nsMain, "is"):
			if inline, rs.scratch, err = readString(r, rs.scratch); err != nil {
				return 0, err
			}
			hasInline = true
		default:
			if err := r.Skip(); err != nil {
				return 0, err
			}
		}
	}
	if typ == tInline && hasInline {
		c.Type, c.Shared = String, inline.text
		return col, nil
	}
	if !hasValue {
		return col, nil
	}
	switch typ {
	case tShared:
		n, ok := parseUint(bytes.TrimSpace(value))
		if !ok {
			s.defect("xlsx.cell-value", diag.Dropped, "a shared string index is not a number", c.Ref())
			return col, nil
		}
		ss := s.wb.strings()
		if n >= len(ss.items) {
			s.badString.Do(func() {
				s.defect("xlsx.shared-string-missing", diag.Dropped, "a cell names a shared string that is not there", c.Ref())
			})
		}
		c.Type, c.Shared = String, ss.get(uint64(n)).text
	case tBool:
		v := string(bytes.TrimSpace(value))
		c.Type, c.Bool = Bool, isTrue(v)
		if !c.Bool && !isFalse(v) {
			s.defect("xlsx.cell-value", diag.Repaired, "a logical cell holds something else and reads as FALSE", c.Ref())
		}
	case tError:
		c.Type, c.Bytes = Error, value
	case tDate:
		if serial, ok := isoSerial(string(value), s.wb.dates); ok {
			c.Type, c.Number = Number, serial
			c.Date, _ = s.wb.dates.Time(serial)
		} else {
			s.defect("xlsx.cell-value", diag.Repaired, "a date cell holds something else and reads as text", c.Ref())
			c.Type, c.Bytes = String, value
		}
	case tNumber:
		if f, ok := parseNumber(value); ok {
			c.Type, c.Number = Number, f
			if rs.dated(style) {
				c.Date, _ = s.wb.dates.Time(f)
			}
		} else if len(bytes.TrimSpace(value)) > 0 {
			s.defect("xlsx.cell-value", diag.Repaired, "a number cell holds text", c.Ref())
			c.Type, c.Bytes = String, unescapeText(value)
		}
	default:
		if typ == tUnknown {
			s.defect("xlsx.cell-type", diag.Repaired, "unknown cell type read by its value", c.Ref())
			if f, ok := parseNumber(value); ok {
				c.Type, c.Number = Number, f
				return col, nil
			}
		}
		c.Type, c.Bytes = String, unescapeText(value)
	}
	return col, nil
}

// unescapeText decodes the _xHHHH_ escapes of b, copying only if it has any.
func unescapeText(b []byte) []byte {
	if !bytes.Contains(b, []byte("_x")) {
		return b
	}
	return []byte(decodeText(string(b)))
}

// dated reports whether a cell format shows numbers as dates or times.
func (rs *SheetReader) dated(style int) bool {
	st := rs.s.wb.Styles()
	if style < 0 || style >= len(st.xfs) {
		style = 0
	}
	if rs.isDate == nil {
		rs.isDate = make([]int8, max(len(st.xfs), 1))
	}
	if rs.isDate[style] == 0 {
		rs.isDate[style] = -1
		switch st.format(style).Category() {
		case numfmt.CategoryDate, numfmt.CategoryTime, numfmt.CategoryDateTime:
			rs.isDate[style] = 1
		}
	}
	return rs.isDate[style] > 0
}

func (rs *SheetReader) formula(c *StreamCell) error {
	r := rs.r
	f := StreamFormula{Shared: -1}
	unknown := false
	rawAttrs(r.Raw(), func(name, value, _ []byte) {
		switch string(name) {
		case "t":
			switch string(value) {
			case "shared":
				f.Kind = SharedFormula
			case "array":
				f.Kind = ArrayFormula
			case "dataTable":
				f.Kind = DataTableFormula
			case "normal":
			default:
				unknown = true
			}
		case "ref":
			f.Range = strings.Clone(unescape(value))
		case "si":
			if n, ok := parseUint(value); ok {
				f.Shared = n
			}
		}
	})
	text, err := rs.content()
	if err != nil {
		return err
	}
	if len(text) > rs.s.wb.lim.MaxFormulaLength {
		return limits.Exceeded("MaxFormulaLength", int64(rs.s.wb.lim.MaxFormulaLength),
			diag.Location{Part: rs.s.part.Name(), Sheet: rs.s.name, Cell: c.Ref().String()})
	}
	if unknown {
		rs.s.defect("xlsx.formula-type", diag.Repaired, "a formula of an unknown type reads as an ordinary one", c.Ref())
	}
	f.Text = text
	c.HasFormula, c.Formula = true, f
	return nil
}
