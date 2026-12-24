package xlsb

import (
	"bytes"
	"errors"
	"io"
	"iter"
	"math"
	"os"
	"slices"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/calc/tokens"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// SheetInfo describes a sheet of a [Stream].
type SheetInfo struct {
	Name  string
	Kind  spreadsheet.SheetKind
	State spreadsheet.Visibility
}

// Stream is a binary workbook opened for reading rows front to back, without
// building a workbook. It may be used by one goroutine at a time, and so may
// each of its readers; readers share the strings, which are loaded by the
// first cell that needs one.
type Stream struct {
	im     *importer
	sheets []SheetInfo
	dates  numfmt.DateSystem
	file   io.Closer

	shared     []string
	sharedRead bool

	xfs   []int // the number format of each cell format
	codes map[int]string
	dated []bool
}

// OpenStream opens a binary workbook of the given size. r must stay usable
// while the Stream is.
func OpenStream(r io.ReaderAt, size int64, opts ...Option) (*Stream, error) {
	c := newConfig(opts)
	src, err := opc.Open(r, size, opc.WithLimits(c.lim))
	if err != nil {
		return nil, err
	}
	main := src.MainPart()
	if main == nil || main.ContentType() != ctBinary {
		return nil, notXLSB("the package holds no binary workbook")
	}
	im := &importer{src: src, lim: c.lim, loss: &diag.LossReport{}, tables: map[int]tableInfo{}, current: -1,
		origin: &origin{}}
	data, err := im.data(main)
	if err != nil {
		return nil, err
	}
	if err := im.workbook(main, data); err != nil {
		return nil, err
	}
	s := &Stream{im: im, codes: map[int]string{}}
	if err := im.records(main.Name(), data, func(typ int, f *fields) error {
		if typ == rtWbProp && f.u32()&1 != 0 {
			s.dates = numfmt.Date1904
		}
		return nil
	}); err != nil {
		return nil, err
	}
	rels, err := main.Relationships()
	if err != nil {
		return nil, err
	}
	if err := im.externals(rels); err != nil {
		return nil, err
	}
	for i := range im.sheets {
		x := &im.sheets[i]
		info := SheetInfo{Name: x.name}
		switch x.state {
		case 1:
			info.State = spreadsheet.Hidden
		case 2:
			info.State = spreadsheet.VeryHidden
		default:
			info.State = spreadsheet.Visible
		}
		info.Kind = spreadsheet.Worksheet
		if rel, ok := rels.ByID(x.rel); ok {
			x.part = rels.Part(rel)
			switch {
			case strings.HasSuffix(rel.Type, "/chartsheet"):
				info.Kind = spreadsheet.ChartSheet
			case strings.HasSuffix(rel.Type, "/dialogsheet"):
				info.Kind = spreadsheet.DialogSheet
			case strings.HasSuffix(rel.Type, "Macrosheet"):
				info.Kind = spreadsheet.MacroSheet
			}
		}
		if x.part != nil {
			if err := im.readTables(x.part); err != nil {
				return nil, err
			}
		}
		s.sheets = append(s.sheets, info)
	}
	if err := s.readFormats(rels); err != nil {
		return nil, err
	}
	return s, nil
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

// Sheets returns the sheets in tab order.
func (s *Stream) Sheets() []SheetInfo { return slices.Clone(s.sheets) }

// DateSystem returns the date system of the workbook.
func (s *Stream) DateSystem() numfmt.DateSystem { return s.dates }

// Defects returns what was found damaged so far.
func (s *Stream) Defects() []diag.Defect { return slices.Clone(s.im.defects) }

// NumberFormat returns the number format of a cell format: its identifier and
// its code.
func (s *Stream) NumberFormat(style int) (id int, code string) {
	if style >= 0 && style < len(s.xfs) {
		id = s.xfs[style]
	}
	if c, ok := s.codes[id]; ok {
		return id, c
	}
	if c, ok := numfmt.BuiltInCode(id, nil); ok {
		return id, c
	}
	return id, "General"
}

func (s *Stream) readFormats(rels *opc.Relationships) error {
	for rel := range rels.All() {
		p := rels.Part(rel)
		if p == nil || p.ContentType() != ms+"styles" {
			continue
		}
		data, err := s.im.data(p)
		if err != nil {
			return err
		}
		cells := false
		if err := s.im.records(p.Name(), data, func(typ int, f *fields) error {
			switch typ {
			case rtFmt:
				id := f.u16()
				s.codes[id] = f.wide()
			case rtBeginCellXFs:
				cells = true
			case rtEndCellXFs:
				cells = false
			case rtXF:
				if cells && len(s.xfs) < 1<<16 {
					f.u16()
					s.xfs = append(s.xfs, f.u16())
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	s.dated = make([]bool, len(s.xfs))
	for i := range s.xfs {
		_, code := s.NumberFormat(i)
		if f, err := numfmt.Parse(code); err == nil {
			switch f.Category() {
			case numfmt.CategoryDate, numfmt.CategoryTime, numfmt.CategoryDateTime:
				s.dated[i] = true
			}
		}
	}
	return nil
}

// strings loads the shared string table.
func (s *Stream) strings() ([]string, error) {
	if s.sharedRead {
		return s.shared, nil
	}
	for p := range s.im.src.Parts() {
		if p.ContentType() != ms+"sharedStrings" {
			continue
		}
		rc, err := p.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		r := NewReader(rc, WithLimits(s.im.lim))
		total := int64(0)
		var buf []byte
		// The strings are cut from blocks, one allocation for many.
		var block strings.Builder
		for {
			rec, err := r.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				s.im.defect("xlsb.record-truncated", p.Name(), "the shared strings are cut short")
				break
			}
			if rec.Type != rtSSTItem {
				continue
			}
			f := fields{b: rec.Data}
			f.u8()
			buf = appendUTF8(buf[:0], f.chars())
			if total += int64(len(buf)) + 16; total > s.im.lim.MaxPartSize {
				return nil, limits.Exceeded("MaxPartSize", s.im.lim.MaxPartSize, diag.Location{Part: p.Name()})
			}
			if block.Cap()-block.Len() < len(buf) {
				block = strings.Builder{}
				block.Grow(max(16<<10, len(buf)))
			}
			at := block.Len()
			block.Write(buf)
			s.shared = append(s.shared, block.String()[at:])
		}
		break
	}
	s.sharedRead = true
	return s.shared, nil
}

// RowReader reads the rows of one worksheet of a [Stream]. A row without
// formulas costs no allocation once the reader has grown to its size.
type RowReader struct {
	s    *Stream
	idx  int
	rc   io.ReadCloser
	r    *Reader
	part string

	dim    spreadsheet.Range
	hasDim bool
	cols   []spreadsheet.ColumnRun
	wanted []int

	row    spreadsheet.StreamRow
	arena  []byte
	next   fields // the header of the row to come
	head   []byte
	inData bool
	groups map[calc.Cell]int
	shared int
	cells  int
	last   int
	err    error
}

// Rows reads the worksheet at position sheet, from 0. With columns, numbered
// from 1, only the cells of those are delivered. The reader must be closed.
func (s *Stream) Rows(sheet int, columns ...int) (*RowReader, error) {
	if sheet < 0 || sheet >= len(s.sheets) {
		return nil, diag.NewError(diag.ErrInvalid, "xlsb.no-sheet", diag.Location{}, "there is no such sheet")
	}
	part := s.im.sheets[sheet].part
	if s.sheets[sheet].Kind != spreadsheet.Worksheet || part == nil {
		return nil, diag.NewError(diag.ErrUnsupported, "xlsb.not-a-worksheet", diag.Location{Sheet: s.sheets[sheet].Name},
			"the sheet is not a worksheet")
	}
	rc, err := part.Open()
	if err != nil {
		return nil, err
	}
	rr := &RowReader{s: s, idx: sheet, rc: rc, r: NewReader(rc, WithLimits(s.im.lim)), part: part.Name(), wanted: columns,
		groups: map[calc.Cell]int{}, last: -1}
	if err := rr.start(); err != nil {
		rc.Close()
		return nil, err
	}
	return rr, nil
}

// start reads up to the first row.
func (rr *RowReader) start() error {
	for {
		rec, err := rr.r.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		f := fields{b: rec.Data}
		switch rec.Type {
		case rtWsDim:
			if r := f.rfx(); !f.bad && r.valid() {
				rr.dim = spreadsheet.Range{From: spreadsheet.Ref{Row: r.r1 + 1, Column: r.c1 + 1},
					To: spreadsheet.Ref{Row: r.r2 + 1, Column: r.c2 + 1}}
				rr.hasDim = true
			}
		case rtColInfo:
			c1, c2, width, _, flags := f.u32(), f.u32(), f.u32(), f.u32(), f.u16()
			if !f.bad && c1 <= c2 && c2 <= maxCol && len(rr.cols) <= maxCol {
				rr.cols = append(rr.cols, spreadsheet.ColumnRun{Min: c1 + 1, Max: c2 + 1, WidthChars: float64(width) / 256,
					Hidden: flags&1 != 0, OutlineLevel: flags >> 8 & 7})
			}
		case rtBeginSheetData:
			rr.inData = true
		case rtRowHdr:
			if rr.inData {
				rr.keepHeader(rec.Data)
				return nil
			}
		case rtEndSheetData:
			rr.inData = false
			return nil
		}
	}
}

func (rr *RowReader) keepHeader(data []byte) {
	rr.head = append(rr.head[:0], data...)
	rr.next = fields{b: rr.head}
}

// Dimension returns the used range the sheet declares.
func (rr *RowReader) Dimension() (spreadsheet.Range, bool) { return rr.dim, rr.hasDim }

// Columns returns the column settings of the sheet.
func (rr *RowReader) Columns() []spreadsheet.ColumnRun { return slices.Clone(rr.cols) }

// NumberFormat is [Stream.NumberFormat] of the stream the rows come from.
func (rr *RowReader) NumberFormat(style int) (id int, code string) { return rr.s.NumberFormat(style) }

// Close releases the reader.
func (rr *RowReader) Close() error {
	if rr.rc == nil {
		return nil
	}
	err := rr.rc.Close()
	rr.rc, rr.inData = nil, false
	return err
}

// Next returns the next row, or io.EOF after the last. The row is overwritten
// by the following call.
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

func (rr *RowReader) defect(code, why string) { rr.s.im.defect(code, rr.part, why) }

func (rr *RowReader) read() (*spreadsheet.StreamRow, error) {
	for {
		if !rr.inData {
			return nil, io.EOF
		}
		ok := rr.header()
		if err := rr.body(ok); err != nil {
			return nil, err
		}
		if ok {
			return &rr.row, nil
		}
	}
}

func (rr *RowReader) header() bool {
	f := &rr.next
	row, style, height, flags := f.u32(), f.u32(), f.u16(), f.u16()
	if f.bad || row > maxRow || row <= rr.last {
		rr.defect("xlsb.row-invalid", "a row is out of order or outside the sheet")
		return false
	}
	rr.last = row
	cells := rr.row.Cells[:0]
	rr.row = spreadsheet.StreamRow{Number: row + 1, Style: -1, Cells: cells, Hidden: flags&0x1000 != 0,
		Collapsed: flags&0x800 != 0, OutlineLevel: flags >> 8 & 7}
	if flags&0x2000 != 0 {
		rr.row.Height, rr.row.HasHeight = float64(height)/20, true
	}
	if flags&0x4000 != 0 {
		rr.row.Style = style
	}
	return true
}

// body reads the cells of a row, up to the next row or the end of the data.
func (rr *RowReader) body(keep bool) error {
	rr.arena = rr.arena[:0]
	// Whether the last record was a cell that was delivered, which a shared or
	// array formula may follow.
	anchor := false
	for {
		rec, err := rr.r.Next()
		if err != nil {
			rr.inData = false
			if errors.Is(err, diag.ErrLimit) {
				return err
			}
			rr.defect("xlsb.record-truncated", "the worksheet is cut short")
			return nil
		}
		switch {
		case rec.Type == rtRowHdr:
			rr.keepHeader(rec.Data)
			return nil
		case rec.Type == rtEndSheetData:
			rr.inData = false
			return nil
		case rec.Type >= rtCellBlank && rec.Type <= rtFmlaError || rec.Type == rtCellRString:
			anchor = false
			if !keep {
				continue
			}
			if rr.cells++; rr.cells > rr.s.im.lim.MaxCells {
				return limits.Exceeded("MaxCells", int64(rr.s.im.lim.MaxCells), diag.Location{Part: rr.part})
			}
			if anchor, err = rr.cell(rec); err != nil {
				return err
			}
		case (rec.Type == rtShrFmla || rec.Type == rtArrFmla) && anchor:
			rr.group(rec)
			anchor = false
		}
	}
}

// The bytes of the error values, so that reading one allocates nothing.
var errorBytes = func() map[byte][]byte {
	m := map[byte][]byte{}
	for b := range 0x2C {
		if e, ok := tokens.ErrorOf(byte(b)); ok {
			m[byte(b)] = []byte(e.String())
		}
	}
	return m
}()

// keep copies the UTF-8 form of UTF-16 text into the row's memory.
func (rr *RowReader) keep(text []byte) []byte {
	at := len(rr.arena)
	rr.arena = appendUTF8(rr.arena, text)
	return rr.arena[at:len(rr.arena):len(rr.arena)]
}

// cell reads one cell record into the row. It reports whether the cell's
// formula points at itself, so that the next record holds it.
func (rr *RowReader) cell(rec Record) (bool, error) {
	f := fields{b: rec.Data}
	col, style := f.u32(), f.u32()&0xFFFFFF
	if f.bad || col > maxCol {
		rr.defect("xlsb.cell-column-invalid", "a cell is outside the sheet")
		return false, nil
	}
	if len(rr.wanted) > 0 && !slices.Contains(rr.wanted, col+1) {
		return false, nil
	}
	c := spreadsheet.StreamCell{Row: rr.row.Number, Column: col + 1, Style: style}
	c.Formula.Shared = -1
	number := func(v float64) {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			c.Type, c.Bytes = spreadsheet.Error, errorBytes[0x24]
			return
		}
		c.Type, c.Number = spreadsheet.Number, v
		if style < len(rr.s.dated) && rr.s.dated[style] {
			c.Date, _ = rr.s.dates.Time(v)
		} else {
			c.Date = time.Time{}
		}
	}
	errorValue := func(b int) {
		c.Type, c.Bytes = spreadsheet.Error, errorBytes[byte(b)]
		if c.Bytes == nil {
			c.Bytes = errorBytes[0x0F]
		}
	}
	switch rec.Type {
	case rtCellRk:
		number(rkNumber(uint32(f.u32())))
	case rtCellError, rtFmlaError:
		errorValue(f.u8())
	case rtCellBool, rtFmlaBool:
		c.Type, c.Bool = spreadsheet.Bool, f.u8() != 0
	case rtCellReal, rtFmlaNum:
		number(f.f64())
	case rtCellSt, rtFmlaString:
		c.Type, c.Bytes = spreadsheet.String, rr.keep(f.chars())
	case rtCellRString:
		f.u8()
		c.Type, c.Bytes = spreadsheet.String, rr.keep(f.chars())
	case rtCellIsst:
		i := f.u32()
		shared, err := rr.s.strings()
		if err != nil {
			return false, err
		}
		if i < len(shared) {
			c.Type, c.Shared = spreadsheet.String, shared[i]
			if c.Shared == "" {
				c.Bytes = []byte{}
			}
		} else {
			rr.defect("xlsb.shared-string-missing", "a cell names a shared string that does not exist")
		}
	}
	if f.bad {
		rr.defect("xlsb.record-short", "a cell record is shorter than its fields")
		return false, nil
	}
	anchor := false
	if rec.Type >= rtFmlaString && rec.Type <= rtFmlaError {
		flags := f.u16()
		rgce := f.take(f.u32())
		extra := f.take(f.u32())
		if rec.Type == rtFmlaString && len(c.Bytes) == 0 && flags&2 != 0 {
			c.Type, c.Bytes = spreadsheet.Empty, nil // not calculated yet
		}
		switch row, column, exp := tokens.ParseExp(tokens.XLSB, rgce, extra); {
		case f.bad:
			rr.defect("xlsb.formula-unreadable", "a formula is cut short")
		case exp:
			at := calc.Cell{Row: row, Column: column}
			if si, ok := rr.groups[at]; ok {
				if si >= 0 {
					c.HasFormula = true
					c.Formula.Kind, c.Formula.Shared = spreadsheet.SharedFormula, si
				}
			} else {
				anchor = row == c.Row && column == c.Column
			}
		default:
			text, err := rr.s.formula(rr.idx, rgce, extra, tokens.CellUse, c.Row, c.Column)
			if err != nil {
				rr.defect("xlsb.formula-unreadable", err.Error())
			} else {
				c.HasFormula, c.Formula.Text = true, []byte(text)
			}
		}
	}
	rr.row.Cells = append(rr.row.Cells, c)
	return anchor, nil
}

func (s *Stream) formula(sheet int, rgce, extra []byte, use tokens.Use, row, col int) (string, error) {
	s.im.current = sheet
	return s.im.formula(rgce, extra, use, calc.Cell{Row: row, Column: col})
}

// group reads the shared or array formula after the last cell.
func (rr *RowReader) group(rec Record) {
	if len(rr.row.Cells) == 0 {
		return
	}
	c := &rr.row.Cells[len(rr.row.Cells)-1]
	f := fields{b: rec.Data}
	r := f.rfx()
	use, kind, si := tokens.SharedUse, spreadsheet.SharedFormula, rr.shared
	if rec.Type == rtArrFmla {
		f.u8()
		use, kind, si = tokens.ArrayUse, spreadsheet.ArrayFormula, -1
	}
	rgce := f.take(f.u32())
	extra := f.take(f.u32())
	text, err := rr.s.formula(rr.idx, rgce, extra, use, c.Row, c.Column)
	if err != nil || f.bad || !r.valid() {
		rr.defect("xlsb.formula-unreadable", "a shared or array formula cannot be read")
		return
	}
	if len(rr.groups) >= rr.s.im.lim.MaxCells {
		return
	}
	rr.groups[calc.Cell{Row: c.Row, Column: c.Column}] = si
	if si >= 0 {
		rr.shared++
	}
	c.HasFormula = true
	c.Formula = spreadsheet.StreamFormula{Kind: kind, Text: []byte(text), Range: r.String(), Shared: si}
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
		b.SetSource(rr.s.sheets[rr.idx].Name, rr.s.dates)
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
