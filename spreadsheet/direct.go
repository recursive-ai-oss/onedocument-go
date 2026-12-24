package spreadsheet

import (
	"bytes"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/internal/partsource"
	"recursiveai.org/go/onedocument/internal/xmltok"
	"recursiveai.org/go/onedocument/opc"
)

// What follows hands the cells of a sheet to a writer of another format as
// [sheetWriter] would spell them and an XML reader would give them back. What
// is changed there is to be changed here.

func init() {
	bridge.Rows = func(v any, part *opc.Part, lim diag.Limits) (*bridge.SheetRows, bool) {
		source, ok := partsource.Of(part).(sheetWriter)
		if !ok || source.s.wb != v.(*Workbook) {
			return nil, false
		}
		return source.s.sheetRows(lim)
	}
}

// The most an XML reader is asked for by the elements the cells are written
// as: how deep they go, the attributes of one and the length of a name. The
// nodes and bytes are those a row and a cell take at most, besides their text.
const (
	rowDepth      = 6
	rowAttributes = 16
	rowNameLength = 32
	rowNodes      = 1
	cellNodes     = 8
	rowBytes      = 256
	cellBytes     = 192
)

func (s *Sheet) sheetRows(lim diag.Limits) (*bridge.SheetRows, bool) {
	d := &s.data
	if d.tail != "" || lim.MaxXMLDepth < rowDepth || lim.MaxXMLAttributes < rowAttributes || lim.MaxXMLNameLength < rowNameLength {
		return nil, false
	}
	frame := s.frame.Bytes()
	at := bytes.Index(frame, []byte(rowsMarker))
	if at < 0 {
		return nil, false
	}
	prefix := len(s.frame.Root().Prefix())
	// Each "<" of the frame starts at most a node and the text after it.
	nodes := 2*bytes.Count(frame, []byte("<")) + 8
	size := int64(len(frame))
	cells, last := 0, 0
	for i := range d.rows {
		r := &d.rows[i]
		num := int(r.num)
		if num <= last || num > MaxRows {
			return nil, false
		}
		last = num
		if e := r.ext; e != nil {
			if e.attrs != "" || e.children != "" || e.before != "" {
				return nil, false
			}
			for _, x := range e.cells {
				if x != (cellExtra{}) {
					return nil, false
				}
			}
		}
		cells += len(r.cells)
		nodes += rowNodes + cellNodes*len(r.cells)
		size += int64(rowBytes+2*prefix) + int64(cellBytes+10*prefix)*int64(len(r.cells))
		column := 0
		for j := range r.cells {
			c := &r.cells[j]
			if int(c.col) <= column || int(c.col) > MaxColumns {
				return nil, false
			}
			column = int(c.col)
			if fid := r.formulaAt(j); fid != 0 {
				f := &d.formulas[fid-1]
				// An array formula and a data table cover cells that need
				// records of their own, and attributes other than ca are not
				// carried.
				if f.kind != NormalFormula && f.kind != SharedFormula ||
					f.attrs != "" && strings.TrimSpace(f.attrs) != `ca="1"` ||
					!xmltok.ValidString(f.text) || !xmltok.ValidString(f.ref) {
					return nil, false
				}
				// Escaping makes a byte six at most.
				size += 6 * int64(len(f.text)+len(f.ref))
			}
			var text string
			switch c.kind {
			case kStr:
				text = encodeText(d.pool[c.bits].text)
			case kInline:
				if d.pool[c.bits].rich != "" {
					return nil, false
				}
				text = encodeText(d.pool[c.bits].text)
			case kError, kDate:
				text = d.pool[c.bits].text
			}
			if !xmltok.ValidString(text) {
				return nil, false
			}
			size += 6 * int64(len(text))
		}
		// Checked row by row, before the sums can grow past what they hold.
		if nodes > lim.MaxXMLNodes || size > lim.MaxPartSize || size >= 1<<31 {
			return nil, false
		}
	}
	bare := append(append(make([]byte, 0, len(frame)), frame[:at]...), frame[at+len(rowsMarker):]...)
	return &bridge.SheetRows{
		Frame:  bare,
		Rows:   len(d.rows),
		Cells:  cells,
		Column: func(i, j int) int { return int(d.rows[i].cells[j].col) },
		Row: func(i int) bridge.SheetRow {
			r := &d.rows[i]
			out := bridge.SheetRow{Num: int(r.num), Cells: len(r.cells)}
			if e := r.ext; e != nil {
				out.Style, out.Outline = e.style, int(e.outline)
				out.Height, out.HasHeight = e.height, e.hasHeight
				out.CustomHeight, out.CustomFormat = e.customHeight, e.customFormat
				out.Hidden, out.Collapsed = e.hidden, e.collapsed
				out.ThickTop, out.ThickBot, out.Phonetic = e.thickTop, e.thickBot, e.phonetic
			}
			return out
		},
		Cell: func(i, j int, out *bridge.SheetCell) {
			r := &d.rows[i]
			c := &r.cells[j]
			*out = bridge.SheetCell{Column: int(c.col), Style: c.style, Type: cellType(c.kind),
				HasValue: c.kind != kEmpty && c.kind != kInline, SharedIndex: -1}
			switch c.kind {
			case kNumber:
				out.Number = c.number()
			case kShared, kBool:
				out.Index = c.bits
			case kStr, kInline:
				out.Text = encodeText(d.pool[c.bits].text)
			case kError, kDate:
				out.Text = d.pool[c.bits].text
			}
			if fid := r.formulaAt(j); fid != 0 {
				f := &d.formulas[fid-1]
				out.HasFormula, out.Shared, out.Always = true, f.kind == SharedFormula, f.attrs != ""
				out.Formula, out.FormulaRange = f.text, f.ref
				if f.si >= 0 {
					out.SharedIndex = int(f.si)
				}
			}
		},
	}, true
}
