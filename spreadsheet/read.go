package spreadsheet

import (
	"bytes"
	"cmp"
	"io"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/markup"
)

// rowsMarker stands in the frame of a sheet where the rows are written.
const rowsMarker = "<?od-rows?>"

type sheetReader struct {
	s       *Sheet
	r       *markup.Reader
	scratch []byte
	text    []byte
	cells   []cell
	forms   []uint32
	// orphans are the first cells of shared formula groups that have been
	// seen without their text.
	orphans map[int32]Ref
}

func (s *Sheet) defect(code string, sev diag.Severity, msg string, ref Ref) {
	s.wb.log.Add(diag.Defect{Code: code, Severity: sev, Message: msg,
		Location: diag.Location{Part: s.part.Name(), Sheet: s.name, Cell: ref.String()}})
}

// read streams the sheet part: the rows go to the store, and everything around
// them to the frame, a small tree.
func (s *Sheet) read() error {
	rc, ready, err := s.openRows()
	if err != nil {
		return err
	}
	defer rc.Close()
	opts := []markup.Option{markup.WithLimits(s.wb.lim), markup.WithPart(s.part.Name())}
	rd := &sheetReader{s: s, r: markup.NewReader(rc, opts...)}
	r := rd.r
	var frame []byte
	sheetData := false
	for {
		ev, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if ev == markup.StartElement {
			switch {
			case r.Depth() == 1 && !r.Is(nsMain, "worksheet"):
				return diag.NewError(diag.ErrFormat, "xlsx.sheet-wrong-root",
					diag.Location{Part: s.part.Name(), Sheet: s.name}, "the part is not a worksheet")
			case r.Depth() == 2 && !sheetData && r.Is(nsMain, "sheetData"):
				sheetData = true
				if frame, err = rd.sheetData(frame); err != nil {
					return err
				}
				continue
			}
		}
		// The end of an empty element repeats its tag.
		if ev == markup.EndElement && bytes.HasSuffix(r.Raw(), []byte("/>")) {
			continue
		}
		if int64(len(frame)+len(r.Raw())) > s.wb.lim.MaxPartSize {
			return limits.Exceeded("MaxPartSize", s.wb.lim.MaxPartSize, diag.Location{Part: s.part.Name()})
		}
		frame = append(frame, r.Raw()...)
	}
	doc, err := markup.Parse(fixEncoding(frame), opts...)
	if err != nil {
		return err
	}
	s.frame = doc
	s.cols = s.readColumns(doc.Root())
	if !sheetData {
		n, err := insert(doc.Root(), worksheetOrder, el("sheetData"))
		if err != nil {
			return err
		}
		if _, err := n.AppendXML(rowsMarker); err != nil {
			return err
		}
	}
	if ready != nil {
		s.data, s.anchors = ready.data, ready.anchors
	}
	rd.lostFormulas()
	s.checkRanges()
	s.data.slab = nil
	s.data.rows = slices.Clip(s.data.rows)
	return nil
}

// sheetData reads the rows and appends a placeholder for them to the frame.
func (rd *sheetReader) sheetData(frame []byte) ([]byte, error) {
	r, s := rd.r, rd.s
	tag := r.Raw()
	empty := bytes.HasSuffix(tag, []byte("/>"))
	name := elementName(tag)
	if empty {
		tag = tag[:len(tag)-2]
	} else {
		tag = tag[:len(tag)-1]
	}
	frame = append(append(append(frame, tag...), '>'), rowsMarker...)
	frame = append(append(append(frame, '<', '/'), name...), '>')
	if empty {
		_, err := r.Next()
		return frame, err
	}
	var pending []byte
	last, ordered := 0, true
	for {
		ev, err := r.Next()
		if err != nil {
			return nil, err
		}
		if ev == markup.EndElement {
			break
		}
		if ev != markup.StartElement {
			continue
		}
		if !r.Is(nsMain, "row") {
			if unexpectedInRows(r) {
				s.defect("xlsx.sheet-data-element", diag.Dropped, "the sheet data holds an element that is not a row", Ref{})
				if err := r.Skip(); err != nil {
					return nil, err
				}
				continue
			}
			n, err := r.Element()
			if err != nil {
				return nil, err
			}
			pending = n.AppendTo(pending)
			continue
		}
		n, err := rd.row(last)
		if err != nil {
			return nil, err
		}
		if n.num == 0 {
			continue
		}
		if len(pending) > 0 {
			n.extra().before = string(pending)
			pending = pending[:0]
		}
		if int(n.num) <= last {
			ordered = false
		}
		last = int(n.num)
		s.data.rows = append(s.data.rows, n)
	}
	s.data.tail = string(pending)
	if !ordered {
		rd.sortRows()
	}
	return frame, nil
}

// sortRows puts rows that were out of order in order, and merges rows given
// twice, a later cell replacing an earlier one.
func (rd *sheetReader) sortRows() {
	d := &rd.s.data
	rd.s.defect("xlsx.rows-out-of-order", diag.Repaired, "rows are out of order or repeated", Ref{})
	slices.SortStableFunc(d.rows, func(a, b row) int { return cmp.Compare(a.num, b.num) })
	out := d.rows[:0]
	for _, r := range d.rows {
		if len(out) == 0 || out[len(out)-1].num != r.num {
			out = append(out, r)
			continue
		}
		t := &out[len(out)-1]
		for i, c := range r.cells {
			at, ok := t.find(int(c.col))
			if ok {
				rd.s.defect("xlsx.cell-duplicate", diag.Dropped, "a cell is given twice", Ref{int(t.num), int(c.col)})
				d.count--
			} else {
				t.cells = slices.Insert(t.cells, at, c)
				if t.formulas != nil {
					t.formulas = slices.Insert(t.formulas, at, 0)
				}
			}
			t.cells[at] = c
			t.setFormula(at, r.formulaAt(i))
			if r.ext != nil {
				if x, ok := r.ext.cells[c.col]; ok {
					e := t.extra()
					if e.cells == nil {
						e.cells = map[uint16]cellExtra{}
					}
					e.cells[c.col] = x
				}
			}
		}
	}
	clear(d.rows[len(out):])
	d.rows = out
}

func elementName(tag []byte) []byte {
	i := 1
	for i < len(tag) && !isSpace(tag[i]) && tag[i] != '/' && tag[i] != '>' {
		i++
	}
	return tag[1:i]
}

func parseUint(b []byte) (int, bool) {
	n := 0
	for _, c := range b {
		if c < '0' || c > '9' || n > 1<<30 {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, len(b) > 0
}

// row reads one row element. A row that cannot be placed is returned with
// number 0.
func (rd *sheetReader) row(last int) (row, error) {
	r, s := rd.r, rd.s
	out := row{num: int32(last + 1)}
	var ext rowExt
	var extra []byte
	used, unnumbered, badValue := false, false, false
	rawAttrs(r.Raw(), func(name, value, whole []byte) {
		switch string(name) {
		case "r":
			n, ok := parseUint(value)
			if !ok || n < 1 || n > MaxRows {
				unnumbered = true
				return
			}
			out.num = int32(n)
		case "spans": // a hint that writers may leave out
		case "s":
			if n, ok := parseUint(value); ok {
				ext.style, used = uint32(n), used || n != 0
			} else {
				badValue = true
			}
		case "ht":
			if h, err := strconv.ParseFloat(string(value), 64); err == nil {
				ext.height, ext.hasHeight, used = h, true, true
			} else {
				badValue = true
			}
		case "outlineLevel":
			if n, ok := parseUint(value); ok && n < 256 {
				ext.outline, used = uint8(n), used || n != 0
			} else {
				badValue = true
			}
		case "customHeight", "customFormat", "hidden", "collapsed", "thickTop", "thickBot", "ph":
			on := isTrue(string(value))
			used = used || on
			switch string(name) {
			case "customHeight":
				ext.customHeight = on
			case "customFormat":
				ext.customFormat = on
			case "hidden":
				ext.hidden = on
			case "collapsed":
				ext.collapsed = on
			case "thickTop":
				ext.thickTop = on
			case "thickBot":
				ext.thickBot = on
			default:
				ext.phonetic = on
			}
		default:
			extra = append(extra, whole...)
		}
	})
	if int(out.num) > MaxRows {
		s.defect("xlsx.row-outside-sheet", diag.Dropped, "a row is outside the sheet", Ref{})
		out.num = 0
		return out, r.Skip()
	}
	if unnumbered {
		s.defect("xlsx.row-index", diag.Repaired, "a row has no usable number and follows the one before it", Ref{Row: int(out.num), Column: 1})
	}
	if badValue {
		s.defect("xlsx.attribute-value", diag.Repaired, "a row setting that is not a number is ignored", Ref{Row: int(out.num), Column: 1})
	}
	ext.attrs = string(extra)
	used = used || len(extra) > 0
	rd.cells, rd.forms = rd.cells[:0], rd.forms[:0]
	var children []byte
	hasFormula, ordered := false, true
	col := 0
	if !bytes.HasSuffix(r.Raw(), []byte("/>")) {
		for {
			ev, err := r.Next()
			if err != nil {
				return out, err
			}
			if ev == markup.EndElement {
				break
			}
			if ev != markup.StartElement {
				continue
			}
			if !r.Is(nsMain, "c") {
				n, err := r.Element()
				if err != nil {
					return out, err
				}
				children = n.AppendTo(children)
				continue
			}
			c, fid, x, err := rd.cell(int(out.num), col+1)
			if err != nil {
				return out, err
			}
			if c.col == 0 {
				continue
			}
			if int(c.col) <= col {
				if int(c.col) < col && ordered {
					s.defect("xlsx.cells-out-of-order", diag.Repaired, "cells are out of order", Ref{int(out.num), int(c.col)})
				}
				ordered = false
			}
			col = int(c.col)
			if s.data.count++; s.data.count > s.wb.lim.MaxCells {
				return out, limits.Exceeded("MaxCells", int64(s.wb.lim.MaxCells),
					diag.Location{Part: s.part.Name(), Sheet: s.name})
			}
			rd.cells = append(rd.cells, c)
			rd.forms = append(rd.forms, fid)
			hasFormula = hasFormula || fid != 0
			if x != (cellExtra{}) {
				if ext.cells == nil {
					ext.cells = map[uint16]cellExtra{}
				}
				ext.cells[c.col] = x
				used = true
			}
		}
	} else if _, err := r.Next(); err != nil {
		return out, err
	}
	if !ordered {
		rd.sortCells(int(out.num))
	}
	out.cells = s.data.load(rd.cells)
	if hasFormula {
		out.formulas = slices.Clone(rd.forms)
	}
	ext.children = string(children)
	if used || len(children) > 0 {
		e := ext
		out.ext = &e
	}
	return out, nil
}

func (rd *sheetReader) sortCells(rowNum int) {
	type both struct {
		c cell
		f uint32
	}
	list := make([]both, len(rd.cells))
	for i := range list {
		list[i] = both{rd.cells[i], rd.forms[i]}
	}
	slices.SortStableFunc(list, func(a, b both) int { return cmp.Compare(a.c.col, b.c.col) })
	rd.cells, rd.forms = rd.cells[:0], rd.forms[:0]
	for i, x := range list {
		if i+1 < len(list) && list[i+1].c.col == x.c.col {
			rd.s.defect("xlsx.cell-duplicate", diag.Dropped, "a cell is given twice", Ref{rowNum, int(x.c.col)})
			rd.s.data.count--
			continue
		}
		rd.cells = append(rd.cells, x.c)
		rd.forms = append(rd.forms, x.f)
	}
}

// content reads the character data of the element just started, leaving out
// any elements inside it. The result is valid until the next call.
func (rd *sheetReader) content() ([]byte, error) {
	r := rd.r
	rd.text = rd.text[:0]
	depth := r.Depth()
	if bytes.HasSuffix(r.Raw(), []byte("/>")) {
		_, err := r.Next()
		return rd.text, err
	}
	for {
		ev, err := r.Next()
		if err != nil {
			return nil, err
		}
		switch {
		case ev == markup.CharData && r.Depth() == depth:
			rd.text = append(rd.text, r.Text()...)
		case ev == markup.EndElement && r.Depth() == depth:
			return rd.text, nil
		}
	}
}

// cell reads one c element. A cell that cannot be placed is returned with
// column 0.
func (rd *sheetReader) cell(rowNum, col int) (c cell, fid uint32, x cellExtra, err error) {
	r, s := rd.r, rd.s
	var attrs []byte
	typ := ""
	bad, badStyle, otherRow := false, false, false
	rawAttrs(r.Raw(), func(name, value, whole []byte) {
		switch string(name) {
		case "r":
			cl, named, rest := parseAddress(value)
			if cl <= 0 || len(rest) != 0 {
				bad = true
				return
			}
			col = cl
			otherRow = named != rowNum
		case "s":
			if n, ok := parseUint(value); ok {
				c.style = uint32(n)
			} else {
				badStyle = true
			}
		case "t":
			switch string(value) {
			case "s":
				typ = "s"
			case "n":
				typ = ""
			case "str", "inlineStr", "b", "e", "d":
				typ = string(value)
			default:
				typ = unescape(value)
			}
		default:
			attrs = append(attrs, whole...)
		}
	})
	if bad || col > MaxColumns {
		s.defect("xlsx.cell-outside-sheet", diag.Dropped, "a cell is outside the sheet", Ref{Row: rowNum, Column: 1})
		return cell{}, 0, x, r.Skip()
	}
	c.col = uint16(col)
	at := Ref{rowNum, col}
	if otherRow {
		s.defect("xlsx.cell-row-mismatch", diag.Repaired, "a cell names another row than the one it is in", at)
	}
	if badStyle {
		s.defect("xlsx.attribute-value", diag.Repaired, "a cell format that is not a number is ignored", at)
	}
	var children []byte
	var value []byte
	hasValue := false
	var inline pooled
	hasInline := false
	if bytes.HasSuffix(r.Raw(), []byte("/>")) {
		if _, err = r.Next(); err != nil {
			return c, 0, x, err
		}
	} else {
		for {
			ev, err := r.Next()
			if err != nil {
				return c, 0, x, err
			}
			if ev == markup.EndElement {
				break
			}
			if ev != markup.StartElement {
				continue
			}
			switch {
			case r.Is(nsMain, "v"):
				v, err := rd.content()
				if err != nil {
					return c, 0, x, err
				}
				value, hasValue = append(rd.scratch[:0], v...), true
				rd.scratch = value
			case r.Is(nsMain, "f"):
				if fid, err = rd.formula(at); err != nil {
					return c, 0, x, err
				}
			case r.Is(nsMain, "is"):
				if inline, rd.text, err = readString(r, rd.text); err != nil {
					return c, 0, x, err
				}
				hasInline = true
			default:
				n, err := r.Element()
				if err != nil {
					return c, 0, x, err
				}
				children = n.AppendTo(children)
			}
		}
	}
	x = cellExtra{string(attrs), string(children)}
	if typ == "inlineStr" && hasInline {
		c.kind, c.bits = kInline, s.data.addString(inline)
		return c, fid, x, nil
	}
	if !hasValue {
		return c, fid, x, nil
	}
	switch typ {
	case "s":
		if n, ok := parseUint(bytes.TrimSpace(value)); ok {
			c.kind, c.bits = kShared, uint64(n)
			return c, fid, x, nil
		}
		s.defect("xlsx.cell-value", diag.Dropped, "a shared string index is not a number", at)
	case "b":
		c.kind = kBool
		if v := string(bytes.TrimSpace(value)); isTrue(v) {
			c.bits = 1
		} else if !isFalse(v) {
			s.defect("xlsx.cell-value", diag.Repaired, "a logical cell holds something else and reads as FALSE", at)
		}
	case "e":
		c.kind, c.bits = kError, s.data.addString(pooled{text: string(value)})
	case "d":
		if _, ok := isoSerial(string(value), s.wb.dates); !ok {
			s.defect("xlsx.cell-value", diag.Repaired, "a date cell holds something else and reads as text", at)
		}
		c.kind, c.bits = kDate, s.data.addString(pooled{text: string(value)})
	case "":
		if f, ok := parseNumber(value); ok {
			c.kind, c.bits = kNumber, float64bits(f)
			return c, fid, x, nil
		}
		if len(bytes.TrimSpace(value)) > 0 {
			s.defect("xlsx.cell-value", diag.Repaired, "a number cell holds text", at)
			c.kind, c.bits = kStr, s.data.addString(pooled{text: decodeText(string(value))})
		}
	default:
		if typ != "str" && typ != "inlineStr" {
			s.defect("xlsx.cell-type", diag.Repaired, "unknown cell type read by its value", at)
			if f, ok := parseNumber(value); ok {
				c.kind, c.bits = kNumber, float64bits(f)
				return c, fid, x, nil
			}
		}
		c.kind, c.bits = kStr, s.data.addString(pooled{text: decodeText(string(value))})
	}
	return c, fid, x, nil
}

func (rd *sheetReader) formula(at Ref) (uint32, error) {
	r, s := rd.r, rd.s
	f := formula{si: -1}
	var other []byte
	unknown := false
	rawAttrs(r.Raw(), func(name, value, whole []byte) {
		switch string(name) {
		case "t":
			switch string(value) {
			case "shared":
				f.kind = SharedFormula
			case "array":
				f.kind = ArrayFormula
			case "dataTable":
				f.kind = DataTableFormula
			case "normal":
			default:
				unknown = true
			}
		case "ref":
			f.ref = unescape(value)
		case "si":
			if n, ok := parseUint(value); ok {
				f.si = int32(n)
			}
		default:
			other = append(other, whole...)
		}
	})
	f.attrs = string(other)
	if unknown {
		s.defect("xlsx.formula-type", diag.Repaired, "a formula of an unknown type reads as an ordinary one", at)
	}
	text, err := rd.content()
	if err != nil {
		return 0, err
	}
	if len(text) > s.wb.lim.MaxFormulaLength {
		return 0, limits.Exceeded("MaxFormulaLength", int64(s.wb.lim.MaxFormulaLength),
			diag.Location{Part: s.part.Name(), Sheet: s.name, Cell: at.String()})
	}
	f.text = string(text)
	if f.kind == SharedFormula {
		if f.si < 0 {
			s.defect("xlsx.shared-formula", diag.Repaired, "a shared formula has no group", at)
			f.kind = NormalFormula
		} else if f.text != "" {
			if s.anchors == nil {
				s.anchors = map[int32]sharedAnchor{}
			}
			if _, ok := s.anchors[f.si]; !ok {
				s.anchors[f.si] = sharedAnchor{at, f.text}
			}
		} else if _, ok := s.anchors[f.si]; !ok {
			if rd.orphans == nil {
				rd.orphans = map[int32]Ref{}
			}
			if _, ok := rd.orphans[f.si]; !ok {
				rd.orphans[f.si] = at
			}
		}
	}
	if f.kind == ArrayFormula || f.kind == DataTableFormula {
		if g, err := ParseRange(f.ref); err == nil && g.From == at {
			s.data.arrays = append(s.data.arrays, g)
		}
	}
	return s.data.intern(f), nil
}

// unexpectedInRows reports whether the element just started inside sheetData,
// not a row, is one the markup of the format cannot hold there. Elements of
// other namespaces are extensions and are kept.
func unexpectedInRows(r *markup.Reader) bool {
	return r.Space() == "" || r.Is(nsMain, string(r.Local()))
}

func isFalse(s string) bool { return s == "0" || s == "false" }

// lostFormulas reports the shared formula groups none of whose cells holds the
// text.
func (rd *sheetReader) lostFormulas() {
	var lost []Ref
	for si, at := range rd.orphans {
		if _, ok := rd.s.anchors[si]; !ok {
			lost = append(lost, at)
		}
	}
	slices.SortFunc(lost, func(a, b Ref) int { return cmp.Or(cmp.Compare(a.Row, b.Row), cmp.Compare(a.Column, b.Column)) })
	for _, at := range lost {
		rd.s.defect("xlsx.shared-formula", diag.Dropped, "no cell holds the text of a shared formula", at)
	}
	if len(lost) == 0 {
		return
	}
	// The cells keep their values: a formula without text cannot be saved.
	d := &rd.s.data
	for _, r := range d.rows {
		for i, id := range r.formulas {
			if id == 0 {
				continue
			}
			if f := d.formulas[id-1]; f.kind == SharedFormula {
				if _, ok := rd.s.anchors[f.si]; !ok {
					r.formulas[i] = 0
				}
			}
		}
	}
}

// checkRanges reports the elements of a sheet whose ranges cannot be read.
// Merges and links without one are left out when the sheet is written again.
// It runs while the sheet is being read, so it works on the frame alone.
func (s *Sheet) checkRanges() {
	items := func(parent markup.Node, name string) (out []markup.Node) {
		for n := range parent.Elements() {
			if n.Is(nsMain, name) {
				out = append(out, n)
			}
		}
		return out
	}
	root := s.frame.Root()
	for _, list := range [...]struct{ list, item, code, msg string }{
		{"mergeCells", "mergeCell", "xlsx.merge-range", "a merged range is not a range of the sheet"},
		{"hyperlinks", "hyperlink", "xlsx.hyperlink-range", "a hyperlink has no range of the sheet"},
	} {
		for _, parent := range items(root, list.list) {
			for _, n := range items(parent, list.item) {
				if _, err := ParseRange(attr(n, "ref")); err != nil {
					s.defect(list.code, diag.Dropped, list.msg, Ref{})
					n.Remove()
					recount(parent)
				}
			}
		}
	}
	rules := items(root, "conditionalFormatting")
	for _, parent := range items(root, "dataValidations") {
		rules = append(rules, items(parent, "dataValidation")...)
	}
	for _, n := range rules {
		for f := range strings.FieldsSeq(attr(n, "sqref")) {
			if _, err := ParseRange(f); err != nil {
				s.defect("xlsx.range-list", diag.Dropped, "a list of ranges holds something that is not one", Ref{})
				break
			}
		}
	}
}
