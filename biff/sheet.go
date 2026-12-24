package biff

import (
	"cmp"
	"math"
	"slices"

	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/opc"
)

const (
	kindWorksheet = iota
	kindChart
	kindMacro
	kindDialog
)

const maxCol, maxRow = 255, 65535 // the last column and row of the format, from 0

type sheet struct {
	name                  string
	position, state, kind int
	module                bool // a VBA module, which is no sheet
	codeName              string

	cells  []cell
	rows   []rowInfo
	cols   []colInfo
	merges []string
	shared map[pos]*group // shared and array formulas and data tables, by first cell

	// The part made of the sheet, where its rows are in it, and the cells
	// they say, for the workbook to take without reading the part.
	part             *opc.Part
	ahead            bridge.Preload
	rowsFrom, rowsTo int
	saidRow          bridge.SheetRow
	saidCell         bridge.SheetCell

	format   []string // attributes of sheetFormatPr
	view     view
	tabColor int
	fit      bool // fit to page

	protected, objects, scenarios bool
	hash, allowed                 int
	enhanced                      bool

	setup   setup
	filters []string // filterColumn elements
	tables  []*readTable
	parts   [][]byte // the tables written
	filter  int      // the number of columns of the automatic filter

	conditional []conditional
	validations []string
	links       []link

	notes   []note
	shapes  []object
	drawing []byte

	anchors    []byte // the DrawingML of the pictures
	pictures   []int  // the pictures it shows
	shapeLinks []link
}

type pos struct{ row, col int }

const (
	cellBlank = iota
	cellNumber
	cellShared // a string of the shared table
	cellBool
	cellError
	cellText // the string result of a formula
)

type cell struct {
	row, col, xf int
	kind         int
	num          float64
	str          int
	text         string
	formula      *formula
}

type formula struct {
	rgce, extra []byte
	flags       int
}

const (
	groupShared = iota
	groupArray
	groupTable
)

// group is what a PtgExp or PtgTbl token points at.
type group struct {
	kind           int
	r1, r2, c1, c2 int
	rgce, extra    []byte
	flags          int
	row1, col1     int // the input cells of a data table
	row2, col2     int
	index          int // the number of a shared formula
	used, failed   bool
}

func (g *group) contains(row, col int) bool {
	return row >= g.r1 && row <= g.r2 && col >= g.c1 && col <= g.c2
}

type rowInfo struct {
	row, height, flags, xf int
}

type colInfo struct {
	first, last, width, xf, flags int
}

type view struct {
	set                  bool
	flags, top, left     int
	zoom, x, y           int
	paneTop, paneLeft    int
	pane, activePane     int
	activeRow, activeCol int
}

// sheetBuilder reads the records of one sheet.
type sheetBuilder struct {
	b        *book
	s        *sheet
	last     pos // of the last formula, whose string result follows
	ixfe     int
	want     int // the cell, plus one, whose text result a String record gives
	rules    int
	priority int
	groups   int
	pending  []byte // the record of a table, as far as it is read
}

// readSheet reads a sheet substream after its BOF. starts holds the positions
// of the sheets, so that a sheet without an end does not run into the next.
func (b *book) readSheet(s *sheet, c *cursor, starts map[int]bool) error {
	s.shared = map[pos]*group{}
	s.view.zoom = 100
	sb := &sheetBuilder{b: b, s: s}
	if s.kind == kindChart {
		b.lose("xls.chart", "charts are left out")
	}
	depth := 0
	for {
		r, ok := c.next()
		if !ok {
			b.defect("xls.missing-eof", "a sheet is cut short")
			break
		}
		if _, substream, ok := bof(r.typ, r.data); ok {
			if starts[r.offset] {
				b.defect("xls.missing-eof", "a sheet runs into the next")
				break
			}
			if substream == 0x0020 && depth == 0 && s.kind != kindChart {
				b.lose("xls.chart", "charts are left out")
			}
			depth++
			continue
		}
		if r.typ == recEOF {
			if depth == 0 {
				break
			}
			depth--
			continue
		}
		if depth > 0 || s.kind == kindChart {
			if r.typ == recSheetExt && depth == 0 {
				f := r.fields()
				sb.sheetExt(&f)
			}
			continue
		}
		if r.typ == recDimensions || r.typ == recDimensions2 {
			b.reserve(s, r)
		}
		f := r.fields()
		if err := sb.record(r, &f); err != nil {
			return err
		}
		if f.bad {
			b.defect("xls.record-short", "a record of a sheet is shorter than it says")
		}
	}
	sb.endFeature()
	return nil
}

// dimensions reads the rows and columns a sheet says it uses, both counted
// from 0 and ending before r2 and c2.
func (b *book) dimensions(r rec) (r1, r2, c1, c2 int, ok bool) {
	f := r.fields()
	if r.typ == recDimensions && b.version >= 8 {
		r1, r2 = f.u32(), f.u32()
	} else {
		r1, r2 = f.u16(), f.u16()
	}
	c1, c2 = f.u16(), f.u16()
	return r1, r2, c1, c2, !f.bad && r1 < r2 && c1 < c2 && r2 <= maxRow+1 && c2 <= maxCol+1
}

// reserve makes room for the cells a sheet says it has, so that a large one
// is not copied as it grows. The file is not taken at its word: all sheets
// together reserve no more than one cell for every six bytes of the stream.
func (b *book) reserve(s *sheet, r rec) {
	r1, r2, c1, c2, ok := b.dimensions(r)
	if !ok || len(s.cells) > 0 {
		return
	}
	if n := min((r2-r1)*(c2-c1), len(b.src.stream)/6-b.reserved, b.lim.MaxCells-b.cells); n > 0 {
		b.reserved += n
		s.cells = make([]cell, 0, n)
	}
}

// add puts a cell on the sheet.
func (sb *sheetBuilder) add(c cell) error {
	if c.col > maxCol || c.row > maxRow {
		sb.b.defect("xls.cell-outside-sheet", "a cell lies outside the sheet")
		return nil
	}
	if err := sb.b.count(1); err != nil {
		return err
	}
	// Grow by doubling: append's smaller steps copy a large sheet's cells
	// several times over.
	if n := len(sb.s.cells); n == cap(sb.s.cells) && n >= 1024 {
		sb.s.cells = slices.Grow(sb.s.cells, n)
	}
	sb.s.cells = append(sb.s.cells, c)
	return nil
}

// head reads the position and format that begin a cell record.
func (sb *sheetBuilder) head(f *fields, early bool) cell {
	c := cell{row: f.u16(), col: f.u16()}
	if !early {
		c.xf = f.u16()
		return c
	}
	// BIFF2 gives three bytes of attributes, or the number of an XF record.
	a := f.fixed(3)
	b := sb.b
	if b.explicitXF() {
		c.xf = int(a[0] & 0x3F)
		if c.xf == 63 {
			c.xf = sb.ixfe
		}
		return c
	}
	c.xf = b.attributeXF(a)
	return c
}

// explicitXF reports whether a BIFF2 file has XF records.
func (b *book) explicitXF() bool { return len(b.xfs) > 0 && b.madeXF == nil }

// attributeXF is the cell format that stands for the attributes of a BIFF2
// cell.
func (b *book) attributeXF(a []byte) int {
	key := [3]byte{a[0], a[1], a[2]}
	if b.madeXF == nil {
		b.madeXF = map[[3]byte]int{{}: 0}
		b.xfs = append(b.xfs[:0], xfRecord{locked: true, vertical: 2, fore: noColor, back: noColor})
		for i := range b.xfs[0].border {
			b.xfs[0].border[i].color = noColor
		}
	}
	if i, ok := b.madeXF[key]; ok {
		return i
	}
	x := b.xfs[0]
	x.font = int(a[1] >> 6)
	b.attributes2(&x, int(a[1]&0x3F)|int(a[0]&0x40)|int(a[0]&0x80), int(a[2]))
	x.locked, x.hidden = a[0]&0x40 != 0, a[0]&0x80 != 0
	x.format = b.formatMap[x.format]
	if key == [3]byte{0x40} || len(b.xfs) >= maxXFs {
		return 0
	}
	b.madeXF[key] = len(b.xfs)
	b.xfs = append(b.xfs, x)
	return len(b.xfs) - 1
}

// rk decodes a number packed into four bytes ([MS-XLS] 2.5.217).
func rk(v uint32) float64 {
	var n float64
	if v&2 != 0 {
		n = float64(int32(v) >> 2)
	} else {
		n = math.Float64frombits(uint64(v&^3) << 32)
	}
	if v&1 != 0 {
		n /= 100
	}
	return n
}

func (sb *sheetBuilder) record(r rec, f *fields) error {
	b, s := sb.b, sb.s
	switch r.typ {
	case recCodeName:
		s.codeName = b.str(f, 2)
	case recBlank, recBlank2:
		c := sb.head(f, r.typ == recBlank2)
		return sb.add(c)
	case recNumber, recNumber2:
		c := sb.head(f, r.typ == recNumber2)
		c.kind, c.num = cellNumber, f.f64()
		if !f.bad {
			return sb.add(c)
		}
	case recInteger2:
		c := sb.head(f, true)
		c.kind, c.num = cellNumber, float64(f.u16())
		if !f.bad {
			return sb.add(c)
		}
	case recRK:
		c := sb.head(f, false)
		c.kind, c.num = cellNumber, rk(uint32(f.u32()))
		if !f.bad {
			return sb.add(c)
		}
	case recMulRk:
		row, col := f.u16(), f.u16()
		for f.left() >= 8 {
			c := cell{row: row, col: col, xf: f.u16(), kind: cellNumber}
			c.num = rk(uint32(f.u32()))
			if err := sb.add(c); err != nil {
				return err
			}
			col++
		}
	case recMulBlank:
		row, col := f.u16(), f.u16()
		for f.left() >= 4 {
			if err := sb.add(cell{row: row, col: col, xf: f.u16()}); err != nil {
				return err
			}
			col++
		}
	case recLabelSST:
		c := sb.head(f, false)
		c.kind, c.str = cellShared, f.u32()
		if f.bad {
			return nil
		}
		if c.str < 0 || c.str >= len(b.sst) {
			b.defect("xls.shared-string-index", "a cell names a shared string that does not exist")
			c.kind = cellBlank
		}
		return sb.add(c)
	case recLabel, recLabel2, recRString:
		c := sb.head(f, r.typ == recLabel2)
		var text richString
		switch {
		case b.version >= 8:
			text = f.unicodeString()
			if r.typ == recRString {
				for n := f.u16(); n > 0 && f.left() >= 4; n-- {
					text.runs = append(text.runs, formatRun{f.u16(), f.u16()})
				}
			}
		default:
			size := 2
			if r.typ == recLabel2 {
				size = 1
			}
			text.text = utf16Of(b.str(f, size))
			if r.typ == recRString {
				for n := f.u8(); n > 0 && f.left() >= 2; n-- {
					text.runs = append(text.runs, formatRun{f.u8(), f.u8()})
				}
			}
		}
		if len(b.sst) >= b.lim.MaxCells {
			return b.count(b.lim.MaxCells)
		}
		c.kind, c.str = cellShared, len(b.sst)
		b.sst = append(b.sst, text)
		return sb.add(c)
	case recBoolErr, recBoolErr2:
		c := sb.head(f, r.typ == recBoolErr2)
		v, isError := f.u8(), f.u8()
		c.kind, c.num = cellBool, float64(v)
		if isError != 0 {
			c.kind = cellError
		}
		if !f.bad {
			return sb.add(c)
		}
	case recFormula, recFormula3, recFormula4:
		return sb.formula(f)
	case recString, recString2:
		if sb.want == 0 {
			b.defect("xls.string-without-formula", "a text result has no formula")
			return nil
		}
		size := 2
		if r.typ == recString2 {
			size = 1
		}
		s.cells[sb.want-1].text = b.str(f, size)
		sb.want = 0
	case recSharedFormula, recArray, recArray2, recTable, recTable2:
		sb.group(r.typ, f)
	case recIXFE:
		sb.ixfe = f.u16()
	case recRow, recRow2:
		info := rowInfo{row: f.u16()}
		f.skip(4)
		info.height = f.u16()
		if r.typ == recRow {
			f.skip(4)
			v := f.u32()
			info.flags, info.xf = v&0xFF, v>>16&0xFFF
		} else {
			info.flags = 0
		}
		if !f.bad && len(s.rows) <= maxRow {
			s.rows = append(s.rows, info)
		}
	case recColInfo:
		c := colInfo{first: f.u16(), last: f.u16(), width: f.u16(), xf: f.u16(), flags: f.u16()}
		if !f.bad {
			sb.column(c)
		}
	case recColWidth2:
		c := colInfo{first: f.u8(), last: f.u8(), width: f.u16(), xf: -1}
		if !f.bad {
			sb.column(c)
		}
	case recDefaultRowHeight:
		flags, height := f.u16(), f.u16()
		s.format = append(s.format, "defaultRowHeight", num(float64(height)/20), "customHeight", flag(flags&1 != 0),
			"zeroHeight", flag(flags&2 != 0))
	case recDefaultRowHeig2:
		s.format = append(s.format, "defaultRowHeight", num(float64(f.u16()&0x7FFF)/20))
	case recDefColWidth:
		if n := f.u16(); n != 8 {
			s.format = append(s.format, "baseColWidth", itoa(n))
		}
	case recStandardWidth:
		s.format = append(s.format, "defaultColWidth", num(float64(f.u16())/256))
	case recMergeCells:
		for n := f.u16(); n > 0 && f.left() >= 8 && len(s.merges) < maxRow; n-- {
			r1, r2, c1, c2 := f.u16(), f.u16(), f.u16(), f.u16()
			if r1 > r2 || c1 > c2 || c2 > maxCol {
				b.defect("xls.merge-invalid", "a merged range is not a range")
				continue
			}
			s.merges = append(s.merges, rangeName(r1, r2, c1, c2))
		}
	case recWindow2:
		s.view.set = true
		s.view.flags, s.view.top, s.view.left = f.u16(), f.u16(), f.u16()
		if f.left() >= 8 {
			f.skip(6)
			if z := f.u16(); z >= 10 && z <= 400 {
				s.view.zoom = z
			}
		}
	case recWindow2v2:
		s.view.set = true
		p := f.fixed(5)
		flags := 0
		for i, on := range p {
			if on != 0 {
				flags |= 1 << i
			}
		}
		s.view.flags = flags
		s.view.top, s.view.left = f.u16(), f.u16()
	case recScl:
		n, d := f.i16(), f.i16()
		if d > 0 && n > 0 {
			if z := n * 100 / d; z >= 10 && z <= 400 {
				s.view.zoom = z
			}
		}
	case recPane:
		s.view.x, s.view.y, s.view.paneTop, s.view.paneLeft, s.view.pane = f.u16(), f.u16(), f.u16(), f.u16(), 1
		s.view.activePane = f.u8()
	case recSelection:
		pane, row, col := f.u8(), f.u16(), f.u16()
		if pane == 3 || pane == s.view.activePane {
			s.view.activeRow, s.view.activeCol = row, min(col, maxCol)
		}
	case recSheetExt:
		sb.sheetExt(f)
	case recWsBool:
		v := f.u16()
		s.fit = v&0x100 != 0
		if v&0x10 != 0 && s.kind == kindWorksheet {
			s.kind = kindDialog
		}
	case recProtect:
		s.protected = f.u16() != 0
		if b.version <= 4 {
			return nil
		}
	case recPassword:
		s.hash = f.u16()
	case recObjProtect:
		s.objects = f.u16() != 0
	case recScenarioProtect:
		s.scenarios = f.u16() != 0
	case recFeatHdr:
		f.skip(12)
		if kind := f.u16(); kind == 2 && f.left() >= 9 {
			f.skip(1)
			if f.u32() != 0 {
				s.enhanced, s.allowed = true, f.u32()
			}
		}
	case recFeature11, recFeature12, recContinueFrt11, recList12:
		sb.feature(r.typ, f)
	case recCondFmt, recCondFmt12:
		sb.condFmt(r.typ, f)
	case recCF:
		sb.cf(f)
	case recCF12:
		sb.cf12(f)
	case recDVal:
	case recDv:
		sb.validation(f)
	case recHLink:
		sb.hyperlink(f)
	case recHLinkTooltip:
		sb.tooltip(f)
	case recAutoFilterInfo:
		s.filter = f.u16()
	case recAutoFilter:
		sb.autoFilter(f)
	case recNote:
		sb.note(f)
	case recObj:
		return sb.object(r, f)
	case recTxO:
		return sb.textObject(r)
	case recDrawing:
		return sb.drawingData(f.rest())
	case recSxView:
		b.lose("xls.pivot-table", "pivot tables are left out; their cells are kept")
	case recHeader, recFooter, recHCenter, recVCenter, recLeftMargin, recRightMargin, recTopMargin,
		recBottomMargin, recPrintRowCol, recPrintGrid, recSetup, recHBreaks, recVBreaks:
		sb.pageSetup(r.typ, f)
	default:
		if b.version <= 4 {
			return b.global(r, f)
		}
		b.calculation(r.typ, f)
	}
	return nil
}

func (sb *sheetBuilder) column(c colInfo) {
	if c.first > c.last || c.first > maxCol {
		sb.b.defect("xls.column-range-invalid", "a column range is not a range")
		return
	}
	c.last = min(c.last, maxCol)
	if len(sb.s.cols) <= maxCol {
		sb.s.cols = append(sb.s.cols, c)
	}
}

func (sb *sheetBuilder) sheetExt(f *fields) {
	f.skip(16)
	if c := f.u32() & 0x7F; !f.bad && c >= 8 && c < 64 {
		sb.s.tabColor = c
	}
}

// sortCells puts the cells in row and column order, the last one of a place
// standing.
func (s *sheet) sortCells() {
	order := func(a, b cell) int {
		return cmp.Or(cmp.Compare(a.row, b.row), cmp.Compare(a.col, b.col))
	}
	// A file that keeps its cells in order, as most do, is not sorted again.
	if !slices.IsSortedFunc(s.cells, order) {
		slices.SortStableFunc(s.cells, order)
	}
	out := s.cells[:0]
	for i, c := range s.cells {
		if i+1 < len(s.cells) && order(c, s.cells[i+1]) == 0 {
			continue
		}
		out = append(out, c)
	}
	s.cells = out
}
