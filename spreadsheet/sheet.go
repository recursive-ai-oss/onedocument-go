package spreadsheet

import (
	"iter"
	"sync"
	"sync/atomic"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// SheetKind says what a sheet holds.
type SheetKind uint8

// The kinds of sheet. Only a worksheet has cells here; the others are listed,
// and kept when the workbook is saved.
const (
	Worksheet SheetKind = iota
	ChartSheet
	DialogSheet
	MacroSheet
)

// Visibility says whether a sheet's tab is shown.
type Visibility uint8

// The visibilities. A very hidden sheet cannot be shown from Excel's menus.
const (
	Visible Visibility = iota
	Hidden
	VeryHidden
)

// Sheet is one sheet of a workbook. It is read the first time its content is
// used.
type Sheet struct {
	// priority is what the next conditional format rule takes, as of one
	// version of the sheet part; 0 before it is known.
	priority struct {
		next    int
		version uint64
	}
	wb    *Workbook
	node  markup.Node // its sheet element in the workbook part
	name  string
	id    int
	state Visibility
	kind  SheetKind
	relID string
	part  *opc.Part
	key   *passwordKey // the password as another format stored it

	once      sync.Once
	loaded    atomic.Bool // the sheet part has been read
	badString sync.Once
	badStyle  sync.Once
	err       error
	frame     *markup.Document // the part without its rows
	data      store
	anchors   map[int32]sharedAnchor
	// ready holds cells read ahead of the part, until the sheet is loaded.
	ready *preload
	cols  []colRun
	dirty bool

	tablesOnce sync.Once
	tables     []*Table
	notes      *notes
	notesOnce  sync.Once
}

// sharedAnchor is the cell of a shared formula that holds its text.
type sharedAnchor struct {
	ref  Ref
	text string
}

// Name returns the name on the sheet's tab.
func (s *Sheet) Name() string { return s.name }

// Kind returns what the sheet holds.
func (s *Sheet) Kind() SheetKind { return s.kind }

// Visibility returns whether the sheet's tab is shown.
func (s *Sheet) Visibility() Visibility { return s.state }

// Workbook returns the workbook the sheet is in.
func (s *Sheet) Workbook() *Workbook { return s.wb }

// SetVisibility shows or hides the sheet. A workbook keeps at least one
// visible sheet.
func (s *Sheet) SetVisibility(v Visibility) error {
	if s == nil {
		return noSheet()
	}
	if v != Visible && s.wb.visibleBesides(s) == 0 {
		return invalid("xlsx.no-visible-sheet", "a workbook needs a visible sheet")
	}
	switch v {
	case Visible:
		setAttr(s.node, "state", "")
	case Hidden:
		setAttr(s.node, "state", "hidden")
	case VeryHidden:
		setAttr(s.node, "state", "veryHidden")
	default:
		return invalid("xlsx.visibility", "not a visibility")
	}
	s.state = v
	s.wb.book.touch()
	return nil
}

func (w *Workbook) visibleBesides(s *Sheet) int {
	n := 0
	for _, o := range w.sheets {
		if o != s && o.state == Visible {
			n++
		}
	}
	return n
}

func invalid(code, msg string) error {
	return diag.NewError(diag.ErrInvalid, code, diag.Location{}, msg)
}

// noSheet is what every call on a sheet that is not there, and on its cells,
// fails with: [Workbook.Sheet] returns nil for a name the workbook does not
// have.
func noSheet() error {
	return invalid("xlsx.no-sheet", "the workbook has no sheet of that name")
}

// Load reads the sheet if it has not been read, and returns why it cannot be.
// There is no need to call it: every method that uses the content does.
func (s *Sheet) Load() error {
	if s == nil {
		return noSheet()
	}
	s.once.Do(func() {
		switch {
		case s.kind != Worksheet:
			s.err = diag.NewError(diag.ErrUnsupported, "xlsx.not-a-worksheet",
				diag.Location{Sheet: s.name}, "the sheet has no cells")
		case s.part == nil:
			s.err = diag.NewError(diag.ErrFormat, "xlsx.sheet-missing",
				diag.Location{Sheet: s.name}, "the sheet has no part")
		default:
			if s.err = s.read(); s.err != nil {
				s.data = store{}
				s.anchors = nil
				s.frame = nil
			}
			if s.err == nil {
				s.reportRefusedRules()
			}
			s.loaded.Store(s.err == nil)
		}
	})
	return s.err
}

// Err returns why the sheet cannot be read, or nil. A sheet that cannot be
// read looks empty and is saved as it was.
func (s *Sheet) Err() error { return s.Load() }

// ok loads the sheet and reports whether its content can be used.
func (s *Sheet) ok() bool { return s != nil && s.Load() == nil }

// changed makes the sheet be written from the store and the frame. The sheet
// must be loaded.
func (s *Sheet) changed() {
	if !s.dirty {
		s.dirty = true
		s.part.SetSource(sheetWriter{s})
	}
}

// root returns the root element of the sheet's frame, or the zero Node.
func (s *Sheet) root() markup.Node {
	if !s.ok() {
		return markup.Node{}
	}
	return s.frame.Root()
}

// Part returns the package part the sheet is stored in.
func (s *Sheet) Part() *opc.Part { return s.part }

// Node returns the root element of the worksheet, holding everything but the
// rows: its sheetData element is empty. It reads the sheet. After changing the
// tree, call [Sheet.Touch].
func (s *Sheet) Node() markup.Node { return s.root() }

// Touch makes the sheet be written again, after changes made through
// [Sheet.Node].
func (s *Sheet) Touch() {
	if s.ok() {
		s.changed()
		s.wb.stale()
	}
}

// updateDimension records the used range, where the part records one.
func (s *Sheet) updateDimension() error {
	d := s.frame.Root().Child(nsMain, "dimension")
	if d.IsZero() {
		return nil
	}
	g, ok := s.data.bounds()
	if !ok {
		g = Range{Ref{1, 1}, Ref{1, 1}}
	}
	// Writing counts as reading, so the tree is changed only where it must be.
	if ref := g.stored(); attr(d, "ref") != ref {
		return d.SetAttr("", "ref", ref)
	}
	return nil
}

// Dimension returns the smallest range that holds every used cell, one with a
// value, a formula or a style. It reports false for an empty sheet.
func (s *Sheet) Dimension() (Range, bool) {
	if !s.ok() {
		return Range{}, false
	}
	return s.data.bounds()
}

// NumCells returns the number of used cells.
func (s *Sheet) NumCells() int {
	if !s.ok() {
		return 0
	}
	return s.data.count
}

// Cell returns the cell at an address such as "B2". A bad address, or a nil
// Sheet, gives a Cell that reads as empty and refuses changes, with an error
// that says which of the two it was.
func (s *Sheet) Cell(address string) Cell {
	if s == nil {
		return Cell{}
	}
	r, err := ParseRef(address)
	if err != nil {
		return Cell{bad: true}
	}
	return Cell{s: s, ref: r}
}

// CellAt is [Sheet.Cell] by row and column, both from 1.
func (s *Sheet) CellAt(row, col int) Cell {
	r := Ref{row, col}
	if s == nil {
		return Cell{}
	}
	if !r.Valid() {
		return Cell{bad: true}
	}
	return Cell{s: s, ref: r}
}

// Cells iterates over the used cells, row by row and left to right. The sheet
// must not be changed during the iteration.
func (s *Sheet) Cells() iter.Seq[Cell] {
	return func(yield func(Cell) bool) {
		if !s.ok() {
			return
		}
		for i := range s.data.rows {
			r := &s.data.rows[i]
			for j := range r.cells {
				if !yield(Cell{s: s, ref: Ref{int(r.num), int(r.cells[j].col)}}) {
					return
				}
			}
		}
	}
}

// Rows iterates over the rows that hold cells or settings of their own, from
// the top. The sheet must not be changed during the iteration.
func (s *Sheet) Rows() iter.Seq[Row] {
	return func(yield func(Row) bool) {
		if !s.ok() {
			return
		}
		for i := range s.data.rows {
			if !yield(Row{s, int(s.data.rows[i].num)}) {
				return
			}
		}
	}
}
