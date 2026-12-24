package spreadsheet

import (
	"bytes"
	"io"
	"slices"

	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/opc"
)

// What follows takes the cells of a sheet from the reader of another format
// that writes the sheet part, so that the part need not be parsed back into
// them. The cells are what [sheetReader] would make of the rows written; what
// is changed there is to be changed here.

func init() {
	bridge.NewPreload = func() bridge.Preload { return &preload{} }
	bridge.SetPreload = func(v any, part *opc.Part, p bridge.Preload, from, to int) {
		for _, s := range v.(*Workbook).sheets {
			if s.part == part && s.kind == Worksheet {
				p.(*preload).hand(s, from, to)
			}
		}
	}
}

type preload struct {
	data    store
	anchors map[int32]sharedAnchor
	// The row being filled.
	row     row
	open    bool
	cells   []cell
	forms   []uint32
	hasForm bool
	longest int // of the formulas

	// The part as it was made, and the content of its sheetData element.
	part     []byte
	from, to int
}

func (p *preload) Row(r *bridge.SheetRow) {
	p.endRow()
	p.row, p.open = row{num: int32(r.Num)}, true
	ext := rowExt{style: r.Style, outline: uint8(r.Outline), height: r.Height, hasHeight: r.HasHeight,
		customHeight: r.CustomHeight, customFormat: r.CustomFormat, hidden: r.Hidden, collapsed: r.Collapsed,
		thickTop: r.ThickTop, thickBot: r.ThickBot, phonetic: r.Phonetic}
	if r.Style != 0 || r.Outline != 0 || r.HasHeight || r.CustomHeight || r.CustomFormat || r.Hidden ||
		r.Collapsed || r.ThickTop || r.ThickBot || r.Phonetic {
		e := ext
		p.row.ext = &e
	}
}

func (p *preload) Cell(in *bridge.SheetCell) {
	c := cell{col: uint16(in.Column), style: in.Style}
	var fid uint32
	if in.HasFormula {
		fid = p.formula(Ref{int(p.row.num), in.Column}, in)
		p.hasForm = true
	}
	if in.HasValue {
		switch in.Type {
		case "s":
			c.kind, c.bits = kShared, in.Index
		case "b":
			c.kind, c.bits = kBool, in.Index
		case "e":
			c.kind, c.bits = kError, p.data.addString(pooled{text: in.Text})
		case "str":
			c.kind, c.bits = kStr, p.data.addString(pooled{text: decodeText(in.Text)})
		default:
			c.kind, c.bits = kNumber, float64bits(in.Number)
		}
	}
	p.data.count++
	p.cells = append(p.cells, c)
	p.forms = append(p.forms, fid)
}

func (p *preload) formula(at Ref, in *bridge.SheetCell) uint32 {
	f := formula{text: in.Formula, ref: in.FormulaRange, si: -1}
	if in.Preserve {
		f.attrs = ` xml:space="preserve"`
	}
	p.longest = max(p.longest, len(f.text))
	switch {
	case in.Shared:
		f.kind, f.si = SharedFormula, int32(in.SharedIndex)
		if f.text != "" {
			if p.anchors == nil {
				p.anchors = map[int32]sharedAnchor{}
			}
			if _, ok := p.anchors[f.si]; !ok {
				p.anchors[f.si] = sharedAnchor{at, f.text}
			}
		}
	case in.Array:
		f.kind = ArrayFormula
		if g, err := ParseRange(f.ref); err == nil && g.From == at {
			p.data.arrays = append(p.data.arrays, g)
		}
	}
	return p.data.intern(f)
}

func (p *preload) endRow() {
	if !p.open {
		return
	}
	p.row.cells = p.data.load(p.cells)
	if p.hasForm {
		p.row.formulas = slices.Clone(p.forms)
	}
	p.data.rows = append(p.data.rows, p.row)
	p.cells, p.forms, p.hasForm, p.open = p.cells[:0], p.forms[:0], false, false
}

// hand gives the cells to a sheet, unless reading its part would not have come
// to them within the limits; the part is then read, and says why.
func (p *preload) hand(s *Sheet, from, to int) {
	p.endRow()
	lim := s.wb.lim
	if lim.MaxXMLDepth < rowDepth || lim.MaxXMLAttributes < rowAttributes || lim.MaxXMLNameLength < rowNameLength ||
		p.data.count > lim.MaxCells || p.longest > lim.MaxFormulaLength {
		return
	}
	data, err := s.part.Data()
	if err != nil || from < 0 || to < from || to > len(data) {
		return
	}
	p.part, p.from, p.to = data, from, to
	p.cells, p.forms = nil, nil
	s.ready = p
}

// openRows gives what [Sheet.read] is to parse: the whole part, or, when the
// cells are already there and the part is still the one they were written to,
// the part without its rows, and the cells.
func (s *Sheet) openRows() (io.ReadCloser, *preload, error) {
	if p := s.ready; p != nil {
		s.ready = nil
		data, err := s.part.Data()
		if err != nil {
			return nil, nil, err
		}
		if len(data) == len(p.part) && &data[0] == &p.part[0] {
			frame := slices.Concat(data[:p.from], data[p.to:])
			return io.NopCloser(bytes.NewReader(frame)), p, nil
		}
	}
	rc, err := s.part.Open()
	return rc, nil, err
}
