package biff

import (
	"bufio"
	"bytes"
	"io"
	"iter"
	"math"
	"os"
	"slices"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/calc/tokens"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/binarycrypt"
	"recursiveai.org/go/onedocument/internal/cfbio"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// SheetInfo describes a sheet of a [Stream].
type SheetInfo struct {
	Name  string
	Kind  spreadsheet.SheetKind
	State spreadsheet.Visibility
}

// Stream is a binary workbook opened for reading rows front to back, without
// building a workbook: the shared strings and the formats are held, the cells
// are not. A Stream and its readers may be used by one goroutine at a time.
type Stream struct {
	b       *book
	in      io.ReaderAt // the workbook stream
	size    int64
	cipher  binarycrypt.RecordCipher
	sheets  []SheetInfo
	from    []*sheet // the sheets of the file that the list shows
	strings []string
	dated   []int8 // by cell format: 1 shown as a date, -1 not
	file    io.Closer
	lim     diag.Limits
}

// OpenStream opens a binary workbook of BIFF2 to BIFF8 of the given size. r
// must stay usable while the Stream is. A BIFF4 workbook of several sheets
// cannot be streamed and is an error matching [diag.ErrUnsupported]; [Read]
// reads it. Errors are otherwise those of [Read].
func OpenStream(r io.ReaderAt, size int64, opts ...Option) (*Stream, error) {
	c := newConfig(opts)
	if size > c.lim.MaxTotalSize {
		return nil, limits.Exceeded("MaxTotalSize", c.lim.MaxTotalSize, diag.Location{})
	}
	s := &Stream{in: r, size: max(size, 0), lim: c.lim}
	src := &source{cfg: c}
	var head [8]byte
	if n, err := r.ReadAt(head[:], 0); n < len(head) && err != io.EOF {
		return nil, err
	}
	if bytes.Equal(head[:], compoundSignature) {
		f, err := cfbio.NewReader(r, size, c.lim)
		if err != nil {
			return nil, err
		}
		src.file, src.defects = f, f.Defects()
		name := ""
		for _, n := range []string{"Workbook", "Book"} {
			if e, ok := f.Stat(n); ok && !e.Storage {
				name = n
				break
			}
		}
		if name == "" {
			return nil, formatError("xls.no-workbook", "the compound file holds no workbook stream")
		}
		stream, err := f.Open(name)
		if err != nil {
			return nil, err
		}
		s.in, s.size = stream, stream.Size()
	}
	if s.size > c.lim.MaxPartSize {
		return nil, limits.Exceeded("MaxPartSize", c.lim.MaxPartSize, diag.Location{})
	}
	if err := s.open(src); err != nil {
		return nil, err
	}
	return s, nil
}

// open reads what stands before the sheets.
func (s *Stream) open(src *source) error {
	records := s.records(0)
	first, ok, err := records.next()
	if err != nil {
		return err
	}
	if ok {
		src.version, src.substream, ok = bof(first.typ, first.data)
	}
	if !ok {
		return formatError("xls.no-bof", "not a binary workbook")
	}
	for range 16 {
		r, ok, err := records.next()
		if err != nil {
			return err
		}
		if !ok || r.typ == recEOF {
			break
		}
		if r.typ == recFilePass {
			if s.cipher, err = binarycrypt.ParseFilePass(r.data, src.cfg.password); err != nil {
				return err
			}
			break
		}
	}
	b := newBook(src)
	s.b = b
	early := b.version <= 4
	if early && src.substream == 0x0100 {
		return diag.NewError(diag.ErrUnsupported, "xls.stream-biff4-workbook", diag.Location{},
			"a BIFF4 workbook cannot be streamed")
	}
	// The workbook part of the stream, or the one sheet of an early version,
	// whose records about the workbook stand among its cells.
	records = s.records(0)
	var globals []byte
	depth := 0
	for {
		r, ok, err := records.next()
		if err != nil {
			return err
		}
		if !ok {
			if !early {
				globals = nil
				b.defect("xls.missing-eof", "the workbook part of the stream is cut short")
			}
			break
		}
		if _, _, isBOF := bof(r.typ, r.data); isBOF {
			depth++
		}
		if early {
			if !cellRecord(r.typ) && depth == 1 {
				f := r.fields()
				if err := b.global(r, &f); err != nil {
					return err
				}
			}
		} else {
			for i, data := range append([][]byte{r.data}, r.continued...) {
				typ := r.typ
				if i > 0 {
					typ = recContinue
				}
				if globals, err = AppendRecord(globals, Record{typ, data}); err != nil {
					return err
				}
			}
		}
		if r.typ == recEOF {
			if depth--; depth <= 0 {
				break
			}
		}
	}
	if early {
		b.sheets = []*sheet{{name: "Sheet1", kind: sheetType(src.substream)}}
	} else {
		c := cursor{b: globals}
		if _, ok := c.next(); ok {
			if err := b.globals(&c); err != nil {
				return err
			}
		}
	}
	b.sheetNames()
	for _, x := range b.sheets {
		if x.module {
			continue
		}
		info := SheetInfo{Name: x.name, Kind: spreadsheet.Worksheet, State: spreadsheet.Visible}
		switch x.kind {
		case kindChart:
			info.Kind = spreadsheet.ChartSheet
		case kindMacro:
			info.Kind = spreadsheet.MacroSheet
		}
		switch x.state {
		case 1:
			info.State = spreadsheet.Hidden
		case 2:
			info.State = spreadsheet.VeryHidden
		}
		s.sheets, s.from = append(s.sheets, info), append(s.from, x)
	}
	if len(s.sheets) == 0 {
		return formatError("xls.no-sheet", "the workbook has no sheet")
	}
	s.strings = make([]string, len(b.sst))
	for i := range b.sst {
		s.strings[i] = string(utf16.Decode(b.sst[i].text))
		b.sst[i] = richString{}
	}
	return nil
}

// cellRecord reports the records a [RowReader] reads; every other record of a
// sheet is of no use to it.
func cellRecord(typ uint16) bool {
	switch typ {
	case recBlank, recBlank2, recNumber, recNumber2, recInteger2, recRK, recMulRk, recMulBlank, recLabelSST,
		recLabel, recLabel2, recRString, recBoolErr, recBoolErr2, recFormula, recFormula3, recFormula4, recString,
		recString2, recSharedFormula, recArray, recArray2, recTable, recTable2, recIXFE, recRow, recRow2,
		recColInfo, recColWidth2, recDimensions, recDimensions2:
		return true
	}
	return false
}

// OpenStreamBytes is [OpenStream] of a file held in memory.
func OpenStreamBytes(b []byte, opts ...Option) (*Stream, error) {
	return OpenStream(bytes.NewReader(b), int64(len(b)), opts...)
}

// OpenStreamFile is [OpenStream] of a file. Close releases it.
func OpenStreamFile(path string, opts ...Option) (*Stream, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	s, err := OpenStream(f, info.Size(), opts...)
	if err != nil {
		f.Close()
		return nil, err
	}
	s.file = f
	return s, nil
}

// Close releases the file of a Stream opened with [OpenStreamFile].
func (s *Stream) Close() error {
	if s.file == nil {
		return nil
	}
	err := s.file.Close()
	s.file = nil
	return err
}

// Sheets returns the sheets in tab order. A dialog sheet is listed as a
// worksheet, which it is told from only by reading it.
func (s *Stream) Sheets() []SheetInfo { return slices.Clone(s.sheets) }

// DateSystem returns the date system of the workbook.
func (s *Stream) DateSystem() numfmt.DateSystem {
	if s.b.date1904 {
		return numfmt.Date1904
	}
	return numfmt.Date1900
}

// Defects returns what was found damaged so far.
func (s *Stream) Defects() []diag.Defect { return slices.Clone(s.b.defects) }

// NumberFormat returns the number format of a cell format, which is numbered
// as the file numbers its XF records: its identifier and its code.
func (s *Stream) NumberFormat(style int) (id int, code string) {
	if style >= 0 && style < len(s.b.xfs) {
		id = s.b.xfs[style].format
	}
	if c, ok := s.b.formats[id]; ok {
		return id, c
	}
	if c, ok := numfmt.BuiltInCode(id, nil); ok {
		return id, c
	}
	return id, "General"
}

func (s *Stream) isDate(style int) bool {
	if style < 0 || style >= len(s.b.xfs) {
		return false
	}
	for len(s.dated) <= style {
		s.dated = append(s.dated, 0)
	}
	if s.dated[style] == 0 {
		s.dated[style] = -1
		_, code := s.NumberFormat(style)
		if f, err := numfmt.Parse(code); err == nil {
			switch f.Category() {
			case numfmt.CategoryDate, numfmt.CategoryTime, numfmt.CategoryDateTime:
				s.dated[style] = 1
			}
		}
	}
	return s.dated[style] > 0
}

// recordReader reads records, with their Continue records, from a position of
// the workbook stream, and decrypts them.
type recordReader struct {
	s    *Stream
	in   *bufio.Reader
	pos  int64
	data []byte
	n    int // records read
}

func (s *Stream) records(from int64) *recordReader {
	from = min(max(from, 0), s.size)
	return &recordReader{s: s, pos: from, in: bufio.NewReaderSize(io.NewSectionReader(s.in, from, s.size-from), 1<<15)}
}

// one reads the next record by itself into buf. It is false at the end of the
// stream and where the stream ends inside a record.
func (r *recordReader) one(buf []byte) (typ uint16, data []byte, ok bool, err error) {
	head, err := r.in.Peek(4)
	if err != nil {
		if err == io.EOF {
			return 0, nil, false, nil
		}
		return 0, nil, false, err
	}
	typ, n := le.Uint16(head), int(le.Uint16(head[2:]))
	if int64(n) > r.s.size-r.pos-4 {
		return 0, nil, false, nil
	}
	r.n++
	if err := recordLimit(r.s.lim, r.n, n); err != nil {
		return 0, nil, false, err
	}
	if _, err := r.in.Discard(4); err != nil {
		return 0, nil, false, err
	}
	data = slices.Grow(buf[:0], n)[:n]
	if _, err := io.ReadFull(r.in, data); err != nil {
		return 0, nil, false, err
	}
	if r.s.cipher != nil {
		r.s.cipher.DecryptRecord(typ, r.pos, data)
	}
	r.pos += 4 + int64(n)
	return typ, data, true, nil
}

// next returns the next record. Its data is overwritten by the following call.
func (r *recordReader) next() (rec, bool, error) {
	out := rec{offset: int(r.pos)}
	typ, data, ok, err := r.one(r.data)
	if !ok || err != nil {
		return out, false, err
	}
	r.data = data
	out.typ, out.data = typ, data
	for total := len(data); ; {
		head, err := r.in.Peek(2)
		if err != nil || le.Uint16(head) != recContinue {
			return out, true, nil
		}
		_, more, ok, err := r.one(nil)
		if !ok || err != nil {
			return out, true, err
		}
		if total += len(more) + 4; int64(total) > r.s.b.lim.MaxPartSize {
			return out, false, limits.Exceeded("MaxPartSize", r.s.b.lim.MaxPartSize, diag.Location{})
		}
		out.continued = append(out.continued, more)
	}
}

// RowReader reads the rows of one worksheet of a [Stream]. A row without
// formulas and without strings stored in their cells costs no allocation once
// the reader has grown to its size.
type RowReader struct {
	s       *Stream
	idx     int
	records *recordReader
	sb      sheetBuilder
	wanted  []int

	dim    spreadsheet.Range
	hasDim bool

	row   spreadsheet.StreamRow
	arena []byte
	rows  []rowInfo // row records, of which those from next on are to come
	next  int
	last  int // the row delivered last, from 0
	lastQ int // the row of the last row record
	ended bool
	depth int

	cells, formulaText int
	err                error
}

// Rows reads the worksheet at position index, from 0. With columns, numbered
// from 1, only the cells of those are delivered.
func (s *Stream) Rows(index int, columns ...int) (*RowReader, error) {
	if index < 0 || index >= len(s.sheets) {
		return nil, diag.NewError(diag.ErrInvalid, "xls.no-sheet", diag.Location{}, "there is no such sheet")
	}
	if s.sheets[index].Kind != spreadsheet.Worksheet {
		return nil, notWorksheet(s.sheets[index].Name)
	}
	x := s.from[index]
	rr := &RowReader{s: s, idx: slices.Index(s.b.sheets, x), records: s.records(int64(x.position)), wanted: columns,
		last: -1, lastQ: -1}
	rr.sb = sheetBuilder{b: s.b, s: &sheet{name: x.name, shared: map[pos]*group{}}}
	first, ok, err := rr.records.next()
	if err != nil {
		return nil, err
	}
	if ok {
		_, _, ok = bof(first.typ, first.data)
	}
	if !ok {
		rr.defect("xls.sheet-missing", "a sheet is not where the workbook says")
		rr.ended = true
		return rr, nil
	}
	// Up to the first row, for the dimension and the columns.
	for !rr.ended && len(rr.rows) == 0 && len(rr.sb.s.cells) == 0 {
		if err := rr.step(); err != nil {
			return nil, err
		}
	}
	return rr, nil
}

func notWorksheet(name string) error {
	return diag.NewError(diag.ErrUnsupported, "xls.not-a-worksheet", diag.Location{Sheet: name}, "the sheet is not a worksheet")
}

// Dimension returns the used range the sheet declares.
func (rr *RowReader) Dimension() (spreadsheet.Range, bool) { return rr.dim, rr.hasDim }

// Columns returns the column settings of the sheet.
func (rr *RowReader) Columns() []spreadsheet.ColumnRun {
	var out []spreadsheet.ColumnRun
	for _, c := range rr.sb.s.cols {
		out = append(out, spreadsheet.ColumnRun{Min: c.first + 1, Max: c.last + 1, WidthChars: float64(c.width) / 256,
			Hidden: c.flags&1 != 0, OutlineLevel: c.flags >> 8 & 7})
	}
	return out
}

// NumberFormat is [Stream.NumberFormat] of the stream the rows come from.
func (rr *RowReader) NumberFormat(style int) (id int, code string) { return rr.s.NumberFormat(style) }

// Close ends the reading; further calls of Next report [io.EOF].
func (rr *RowReader) Close() error {
	if rr.err == nil {
		rr.err = io.EOF
	}
	return nil
}

// Next returns the next row, or io.EOF after the last. The row is overwritten
// by the following call. Rows and cells come in the order the file stores
// them; ones that are out of order are recorded as defects of the stream.
func (rr *RowReader) Next() (*spreadsheet.StreamRow, error) {
	if rr.err != nil {
		return nil, rr.err
	}
	row, err := rr.read()
	rr.err = err
	return row, err
}

// Rows iterates over the rows that remain.
func (rr *RowReader) Rows() iter.Seq2[*spreadsheet.StreamRow, error] {
	return func(yield func(*spreadsheet.StreamRow, error) bool) {
		for {
			row, err := rr.Next()
			if err == io.EOF {
				return
			}
			if !yield(row, err) || err != nil {
				return
			}
		}
	}
}

func (rr *RowReader) defect(code, message string) {
	b := rr.s.b
	b.current = rr.idx
	b.defect(code, message)
	b.current = -1
}

// read collects cells until one of another row shows that a row is complete.
func (rr *RowReader) read() (*spreadsheet.StreamRow, error) {
	for {
		cells := rr.sb.s.cells
		if len(cells) > 0 {
			row := cells[0].row
			// A row record without cells before this row is a row of its own.
			if rr.next < len(rr.rows) && rr.rows[rr.next].row < row {
				return rr.emit(rr.rows[rr.next].row, 0)
			}
			// The cells of one record share a row, so the last one tells
			// whether another row has begun.
			if cells[len(cells)-1].row != row {
				n := 1
				for cells[n].row == row {
					n++
				}
				return rr.emit(row, n)
			}
			if rr.ended {
				return rr.emit(row, len(cells))
			}
		} else if rr.ended {
			if rr.next < len(rr.rows) {
				return rr.emit(rr.rows[rr.next].row, 0)
			}
			return nil, io.EOF
		}
		if err := rr.step(); err != nil {
			return nil, err
		}
	}
}

// step reads one record of the sheet.
func (rr *RowReader) step() error {
	r, ok, err := rr.records.next()
	if err != nil {
		return err
	}
	if !ok {
		rr.defect("xls.missing-eof", "a sheet is cut short")
		rr.ended = true
		return nil
	}
	if _, _, isBOF := bof(r.typ, r.data); isBOF {
		rr.depth++
		return nil
	}
	if r.typ == recEOF {
		if rr.depth == 0 {
			rr.ended = true
		} else {
			rr.depth--
		}
		return nil
	}
	if rr.depth > 0 || !cellRecord(r.typ) {
		return nil
	}
	b := rr.s.b
	switch r.typ {
	case recRow, recRow2:
		f := r.fields()
		info := rowInfo{row: f.u16()}
		f.skip(4)
		info.height = f.u16()
		if r.typ == recRow {
			f.skip(4)
			v := f.u32()
			info.flags, info.xf = v&0xFF, v>>16&0xFFF
		}
		if !f.bad && info.row <= maxRow && info.row > rr.lastQ && info.row > rr.last {
			rr.lastQ = info.row
			rr.rows = append(rr.rows, info)
		}
		return nil
	case recDimensions, recDimensions2:
		if r1, r2, c1, c2, ok := b.dimensions(r); ok {
			rr.dim = spreadsheet.Range{From: spreadsheet.Ref{Row: r1 + 1, Column: c1 + 1}, To: spreadsheet.Ref{Row: r2, Column: c2}}
			rr.hasDim = true
		}
		return nil
	case recFormula, recFormula3, recFormula4, recSharedFormula, recArray, recArray2, recTable, recTable2:
		// Cells and groups keep their tokens past this record.
		r.data = bytes.Clone(r.data)
	}
	// The limits of cells and of formula text are those of one reading of a
	// sheet, whatever else the Stream has read.
	b.current, b.cells, b.formulaText = rr.idx, rr.cells, rr.formulaText
	nsst, n := len(b.sst), len(rr.sb.s.cells)
	f := r.fields()
	err = rr.sb.record(r, &f)
	if f.bad {
		b.defect("xls.record-short", "a record of a sheet is shorter than it says")
	}
	rr.cells = b.cells
	b.current = -1
	// A string stored in its cell joins the shared ones when it is read;
	// here it stays with the cell.
	if len(b.sst) > nsst {
		for i := n; i < len(rr.sb.s.cells); i++ {
			if c := &rr.sb.s.cells[i]; c.kind == cellShared && c.str >= nsst {
				c.kind, c.text = cellText, string(utf16.Decode(b.sst[c.str].text))
			}
		}
		b.sst = b.sst[:nsst]
	}
	return err
}

// emit delivers the row at position row, from 0, made of the first n cells
// read.
func (rr *RowReader) emit(row, n int) (*spreadsheet.StreamRow, error) {
	if row <= rr.last {
		rr.defect("xls.stream-row-order", "rows are not in ascending order")
	}
	rr.last = row
	rr.arena = rr.arena[:0]
	out := &rr.row
	cells := out.Cells[:0]
	*out = spreadsheet.StreamRow{Number: row + 1, Style: -1}
	if rr.next < len(rr.rows) && rr.rows[rr.next].row == row {
		info := rr.rows[rr.next]
		// The room of the rows delivered is used again once all are.
		if rr.next++; rr.next == len(rr.rows) {
			rr.rows, rr.next = rr.rows[:0], 0
		}
		if info.flags&0x40 != 0 {
			out.Height, out.HasHeight = float64(info.height&0x7FFF)/20, true
		}
		if info.flags&0x80 != 0 {
			out.Style = info.xf
		}
		out.Hidden, out.Collapsed, out.OutlineLevel = info.flags&0x20 != 0, info.flags&0x10 != 0, info.flags&7
	}
	column, ordered := -1, true
	b := rr.s.b
	all := rr.sb.s.cells
	for i := range all[:n] {
		c := &all[i]
		if c.col <= column && ordered {
			ordered = false
			rr.defect("xls.stream-cell-order", "cells are not in ascending order")
		}
		column = c.col
		if len(rr.wanted) > 0 && !slices.Contains(rr.wanted, c.col+1) {
			continue
		}
		cells = append(cells, spreadsheet.StreamCell{})
		to := &cells[len(cells)-1]
		to.Row, to.Column, to.Style = row+1, c.col+1, c.xf
		to.Formula.Shared = -1
		if c.xf >= len(b.xfs) && len(b.xfs) > 0 {
			rr.defect("xls.cell-format", "a cell names a format that does not exist")
			to.Style = 0
		}
		if c.formula != nil {
			if err := rr.formula(c, to); err != nil {
				return nil, err
			}
		}
		rr.value(c, to)
	}
	out.Cells = cells
	// What is left moves to the front.
	rest := copy(all, all[n:])
	clear(all[rest:])
	rr.sb.s.cells = all[:rest]
	if rr.sb.want > n {
		rr.sb.want -= n
	} else {
		rr.sb.want = 0
	}
	return out, nil
}

// errorBytes holds the text of the error values, so that reading one
// allocates nothing.
var errorBytes = func() (m [256][]byte) {
	for i := range m {
		m[i] = []byte(errorText(byte(i)))
	}
	return m
}()

func (rr *RowReader) value(c *cell, to *spreadsheet.StreamCell) {
	switch c.kind {
	case cellNumber:
		if math.IsNaN(c.num) || math.IsInf(c.num, 0) {
			to.Type, to.Bytes = spreadsheet.Error, errorBytes[0x24]
			return
		}
		to.Type, to.Number = spreadsheet.Number, c.num
		if rr.s.isDate(to.Style) {
			to.Date, _ = rr.s.DateSystem().Time(c.num)
		} else {
			to.Date = time.Time{}
		}
	case cellShared:
		to.Type, to.Shared = spreadsheet.String, rr.s.strings[c.str]
		if to.Shared == "" {
			to.Bytes = []byte{}
		}
	case cellBool:
		to.Type, to.Bool = spreadsheet.Bool, c.num != 0
	case cellError:
		to.Type, to.Bytes = spreadsheet.Error, errorBytes[byte(c.num)]
	case cellText:
		at := len(rr.arena)
		for _, r := range c.text {
			rr.arena = utf8.AppendRune(rr.arena, r)
		}
		to.Type, to.Bytes = spreadsheet.String, rr.arena[at:len(rr.arena):len(rr.arena)]
		if to.Bytes == nil {
			to.Bytes = []byte{}
		}
	}
}

// formula sets the formula of a cell, as [Read] would store it.
func (rr *RowReader) formula(c *cell, to *spreadsheet.StreamCell) error {
	b, s := rr.s.b, rr.sb.s
	b.current, b.formulaText = rr.idx, rr.formulaText
	defer func() { rr.formulaText, b.current = b.formulaText, -1 }()
	rgce := c.formula.rgce
	origin := calc.Cell{Row: c.row + 1, Column: c.col + 1}
	set := func(kind spreadsheet.FormulaKind, text string) {
		to.HasFormula = true
		to.Formula.Kind, to.Formula.Text = kind, []byte(text)
	}
	if len(rgce) == 0 || rgce[0] != 0x01 && rgce[0] != 0x02 {
		text, err := b.text(rgce, c.formula.extra, tokens.CellUse, origin)
		if err != nil || text == "" {
			return err
		}
		set(spreadsheet.NormalFormula, text)
		return nil
	}
	var key pos
	switch {
	case len(rgce) >= 5:
		key = pos{int(le.Uint16(rgce[1:])), int(le.Uint16(rgce[3:]))}
	case len(rgce) == 4 && b.version == 2:
		key = pos{int(le.Uint16(rgce[1:])), int(rgce[3])}
	}
	g := s.shared[key]
	if g == nil || !g.contains(c.row, c.col) {
		b.defect("xls.formula-group-missing", "a formula names a shared formula that does not exist")
		return nil
	}
	ref := rangeName(g.r1, g.r2, min(g.c1, maxCol), min(g.c2, maxCol))
	first := c.row == g.r1 && c.col == g.c1
	switch g.kind {
	case groupShared:
		if g.used {
			set(spreadsheet.SharedFormula, "")
			to.Formula.Shared = g.index
			return nil
		}
		if g.failed {
			return nil
		}
		text, err := b.text(g.rgce, g.extra, tokens.SharedUse, origin)
		if err != nil || text == "" {
			g.failed = true
			return err
		}
		g.used = true
		set(spreadsheet.SharedFormula, text)
		to.Formula.Range, to.Formula.Shared = ref, g.index
	case groupArray:
		if !first {
			if c.kind == cellText && c.text == "" && c.formula.flags&1 != 0 {
				c.kind = cellBlank
			}
			return nil
		}
		text, err := b.text(g.rgce, g.extra, tokens.ArrayUse, origin)
		if err != nil || text == "" {
			return err
		}
		set(spreadsheet.ArrayFormula, text)
		to.Formula.Range = ref
	case groupTable:
		if first {
			set(spreadsheet.DataTableFormula, "")
			to.Formula.Range = ref
		}
	}
	return nil
}

var _ spreadsheet.RowReader = (*RowReader)(nil)

// RowsOf reads the rows that remain as values of T, a struct bound as
// [spreadsheet.RowsOf] binds it: by default the first row with content holds
// the column names.
func RowsOf[T any](rr *RowReader, opts ...spreadsheet.BindOption) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		var zero T
		b, err := spreadsheet.NewRowBinder[T](opts...)
		if err != nil {
			yield(zero, err)
			return
		}
		b.SetSource(rr.s.sheets[slices.Index(rr.s.from, rr.s.b.sheets[rr.idx])].Name, rr.s.DateSystem())
		var values []spreadsheet.Value
		header := b.HasHeader()
		for row, err := range rr.Rows() {
			if err != nil {
				yield(zero, err)
				return
			}
			clear(values)
			values = values[:0]
			filled := false
			for i := range row.Cells {
				c := &row.Cells[i]
				for len(values) < c.Column {
					values = append(values, spreadsheet.Value{})
				}
				values[c.Column-1] = c.Value()
				filled = filled || c.Type != spreadsheet.Empty
			}
			if header {
				if !filled {
					continue
				}
				header = false
				if err := b.ReadHeader(values); err != nil {
					yield(zero, err)
					return
				}
				continue
			}
			v, ok, err := b.Read(row.Number, values)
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
