package docbin

import (
	"iter"
	"slices"

	"recursiveai.org/go/onedocument/diag"
)

// Sprm is a single property modifier ([MS-DOC] 2.6): its code and the bytes of
// its operand, size bytes included.
type Sprm struct {
	Code    uint16
	Operand []byte
}

// Kinds of property a modifier changes, from its sgc bits.
const (
	sgcParagraph = 1
	sgcCharacter = 2
	sgcPicture   = 3
	sgcSection   = 4
	sgcTable     = 5
)

func (s Sprm) kind() int { return int(s.Code>>10) & 7 }

func (s Sprm) u8() int {
	if len(s.Operand) < 1 {
		return 0
	}
	return int(s.Operand[0])
}

func (s Sprm) u16() int {
	if len(s.Operand) < 2 {
		return s.u8()
	}
	return int(le.Uint16(s.Operand))
}

func (s Sprm) i16() int { return int(int16(s.u16())) }

func (s Sprm) u32() uint32 {
	if len(s.Operand) < 4 {
		return uint32(s.u16())
	}
	return le.Uint32(s.Operand)
}

// body is the operand of a variable length modifier without its size byte.
func (s Sprm) body() []byte {
	if len(s.Operand) < 1 {
		return nil
	}
	return s.Operand[1:]
}

// parseSprms reads a list of modifiers. ok is false when the list ends inside
// one; those before it are returned.
func parseSprms(b []byte) (list []Sprm, ok bool) {
	// A modifier takes at least three bytes.
	if n := len(b) / 3; n > 0 {
		list = make([]Sprm, 0, min(n, 64))
	}
	for len(b) >= 2 {
		code := le.Uint16(b)
		b = b[2:]
		var n int
		switch code >> 13 {
		case 0, 1:
			n = 1
		case 2, 4, 5:
			n = 2
		case 3:
			n = 4
		case 7:
			n = 3
		case 6:
			switch {
			case code == 0xD608 || code == 0xD606:
				// TDefTableOperand counts its own second byte (2.9.321).
				if len(b) < 2 {
					return list, false
				}
				n = int(le.Uint16(b)) + 1
			case code == 0xC615 && len(b) > 0 && b[0] == 255:
				// PChgTabsOperand (2.9.182) beyond what a byte can count.
				if len(b) < 2 {
					return list, false
				}
				n = 2 + 4*int(b[1])
				if n >= len(b) {
					return list, false
				}
				n += 1 + 3*int(b[n])
			default:
				if len(b) < 1 {
					return list, false
				}
				n = int(b[0]) + 1
			}
		}
		if n > len(b) {
			return list, false
		}
		list = append(list, Sprm{Code: code, Operand: b[:n:n]})
		b = b[n:]
	}
	// An odd byte of padding may follow.
	return list, len(b) == 0 || b[0] == 0
}

// prm0 lists the modifiers a Prm0 can name ([MS-DOC] 2.9.214).
var prm0 = map[int]uint16{
	0x00: 0x2879, 0x04: 0x2602, 0x05: 0x2403, 0x07: 0x2405, 0x08: 0x2406, 0x09: 0x2407, 0x0C: 0x260A,
	0x0D: 0x2470, 0x0E: 0x240C, 0x0F: 0x2471, 0x18: 0x2416, 0x19: 0x2417, 0x1D: 0x261B, 0x25: 0x2423,
	0x2C: 0x242A, 0x32: 0x2430, 0x33: 0x2431, 0x35: 0x2433, 0x36: 0x2434, 0x37: 0x2435, 0x38: 0x2436,
	0x39: 0x2437, 0x3A: 0x2438, 0x41: 0x0800, 0x42: 0x0801, 0x43: 0x0802, 0x47: 0x0806, 0x4B: 0x080A,
	0x4D: 0x2A0C, 0x4E: 0x0858, 0x4F: 0x2859, 0x50: 0x0811, 0x51: 0x0818, 0x53: 0x2A33, 0x55: 0x0835,
	0x56: 0x0836, 0x57: 0x0837, 0x58: 0x0838, 0x59: 0x0839, 0x5A: 0x083A, 0x5B: 0x083B, 0x5C: 0x083C,
	0x5E: 0x2A3E, 0x62: 0x2A42, 0x68: 0x2A48, 0x73: 0x2A53, 0x74: 0x0854, 0x75: 0x0855, 0x76: 0x0856,
	0x78: 0x2640,
}

// pieceSprms are the modifiers a piece adds to everything it holds.
func (f *File) pieceSprms(prm uint16) []Sprm {
	if prm&1 != 0 { // Prm1
		if i := int(prm >> 1); i < len(f.prcs) {
			list, _ := parseSprms(f.prcs[i])
			return list
		}
		return nil
	}
	isprm, val := int(prm>>1)&0x7F, byte(prm>>8)
	code, ok := prm0[isprm]
	if !ok || isprm == 0 && val == 0 {
		return nil
	}
	return []Sprm{{Code: code, Operand: []byte{val}}}
}

// charRun is a run of characters with the same direct formatting.
type charRun struct {
	start, end int
	grpprl     []byte
	prm        uint16
	offset     int // of the formatting in the WordDocument stream
}

// paraRun is a paragraph with its direct formatting.
type paraRun struct {
	start, end int // end is past the mark
	mark       rune
	istd       int
	grpprl     []byte
	prm        uint16
}

// Run is a run of characters and the modifiers applied to it directly, those of
// its piece last.
type Run struct {
	Start, End int
	Modifiers  []Sprm
}

// Paragraph is a paragraph of the file, which its mark, cell mark or section
// mark ends. Modifiers are those applied to it directly, those of its piece
// last.
type Paragraph struct {
	Start, End int
	// Style is the index of the paragraph style.
	Style int
	// TableDepth is 0 outside tables and 1 in the cells of an outer table.
	TableDepth                  int
	CellEnd, RowEnd, SectionEnd bool
	Modifiers                   []Sprm
}

// Runs iterates over the runs of all the text in order.
func (f *File) Runs() iter.Seq[Run] {
	return func(yield func(Run) bool) {
		for _, r := range f.chars {
			if !yield(Run{Start: r.start, End: r.end, Modifiers: f.runSprms(&r)}) {
				return
			}
		}
	}
}

func (f *File) runSprms(r *charRun) []Sprm {
	list, _ := parseSprms(r.grpprl)
	for _, s := range f.pieceSprms(r.prm) {
		if s.kind() == sgcCharacter {
			list = append(list, s)
		}
	}
	return list
}

func (f *File) paraSprms(p *paraRun) []Sprm {
	list, _ := parseSprms(p.grpprl)
	for i := range list {
		// sprmPHugePapx and sprmPTableProps: the list is in the Data stream
		// (PrcData, 2.9.201).
		if c := list[i].Code; c == 0x6646 || c == 0x646B {
			at := int(list[i].u32())
			more := f.dataSprms(at)
			// What is read in place may not point on to further lists.
			more = slices.DeleteFunc(more, func(s Sprm) bool { return s.Code == 0x6646 || s.Code == 0x646B })
			list = slices.Concat(list[:i:i], more, list[i+1:])
			break
		}
	}
	for _, s := range f.pieceSprms(p.prm) {
		if k := s.kind(); k == sgcParagraph || k == sgcTable {
			list = append(list, s)
		}
	}
	return list
}

// dataSprms reads a property list kept in the Data stream, and nothing where
// there is none.
func (f *File) dataSprms(at int) []Sprm {
	if at < 0 || at > len(f.data)-2 {
		return nil
	}
	n := int(le.Uint16(f.data[at:]))
	if n > len(f.data)-at-2 {
		return nil
	}
	list, _ := parseSprms(f.data[at+2 : at+2+n])
	return list
}

// checkDataSprms reports the lists that paragraphs keep in the Data stream and
// that cannot be read.
func (f *File) checkDataSprms(grpprl []byte) {
	list, _ := parseSprms(grpprl)
	for _, s := range list {
		if at := int(s.u32()); (s.Code == 0x6646 || s.Code == 0x646B) && f.dataSprms(at) == nil {
			f.defect("doc.huge-properties", diag.Dropped, "Data", at, "properties of a paragraph kept in the Data stream cannot be read")
		}
	}
}

// spend counts the modifiers applied, which a file can multiply by naming one
// long list from many places. Each costs what it takes to keep, and its
// operand what writing it out may.
func (f *File) spend(work *int64, list []Sprm) error {
	for _, s := range list {
		*work += int64(16 + 2*len(s.Operand))
	}
	limit := max(64<<20, 16*int64(len(f.word)))
	if *work > limit {
		return &diag.LimitError{Limit: "MaxPartSize", Max: limit}
	}
	return nil
}

// Paragraphs iterates over the paragraphs of all the text in order.
func (f *File) Paragraphs() iter.Seq[Paragraph] {
	return func(yield func(Paragraph) bool) {
		sectionEnds := f.sectionEnds()
		for i := range f.paras {
			p := &f.paras[i]
			list := f.paraSprms(p)
			depth, cell, row := tableMarks(list, p.mark)
			if !yield(Paragraph{Start: p.start, End: p.end, Style: p.istd, TableDepth: depth, CellEnd: cell, RowEnd: row,
				SectionEnd: sectionEnds[p.end], Modifiers: list}) {
				return
			}
		}
	}
}

// maxTableDepth bounds how deep tables are nested in one another.
const maxTableDepth = 31

// tableMarks reads where a paragraph stands in tables ([MS-DOC] 2.4.3).
func tableMarks(list []Sprm, mark rune) (depth int, cellEnd, rowEnd bool) {
	var in, ttp, innerCell, innerTTP bool
	itap, has := 0, false
	for _, s := range list {
		switch s.Code {
		case 0x2416:
			in = s.u8() != 0
		case 0x2417:
			ttp = s.u8() != 0
		case 0x244B:
			innerCell = s.u8() != 0
		case 0x244C:
			innerTTP = s.u8() != 0
		case 0x6649:
			itap, has = int(int32(s.u32())), true
		case 0x664A:
			itap, has = itap+int(int32(s.u32())), true
		}
	}
	switch {
	case has:
		depth = min(max(itap, 0), maxTableDepth)
	case in:
		depth = 1
	}
	if depth == 1 && mark == 7 {
		return depth, !ttp, ttp
	}
	if depth > 1 {
		return depth, innerCell && !innerTTP, innerTTP
	}
	return depth, false, false
}

// formatted is a run of one formatted disk page.
type formatted struct {
	from, to uint32 // offsets in the WordDocument stream
	istd     int
	grpprl   []byte
	at       int
}

// readPages reads the formatted disk pages behind a bin table ([MS-DOC]
// 2.8.6, 2.8.7, 2.9.23 and 2.9.183).
func (f *File) readPages(pair int, para bool) []formatted {
	name := "character"
	entry := 1
	if para {
		name, entry = "paragraph", 13
	}
	plc := f.region(pair, "the "+name+" bin table")
	n := (len(plc) - 4) / 8
	if len(plc) < 4 {
		n = 0
	}
	var out []formatted
	seen := map[uint32]bool{}
	for i := range max(n, 0) {
		pn := le.Uint32(plc[4*(n+1)+4*i:]) & 0x3FFFFF
		if seen[pn] {
			continue
		}
		seen[pn] = true
		at := int(pn) * 512
		if at+512 > len(f.word) {
			f.defect("doc.page-outside-stream", diag.Dropped, "WordDocument", at, "a page of "+name+" properties lies outside the stream")
			continue
		}
		page := f.word[at : at+512]
		count := int(page[511])
		if 4*(count+1)+entry*count > 511 {
			f.defect("doc.page", diag.Dropped, "WordDocument", at, "a page of "+name+" properties counts more runs than it can hold")
			continue
		}
		for j := range count {
			r := formatted{from: le.Uint32(page[4*j:]), to: le.Uint32(page[4*j+4:])}
			where := 2 * int(page[4*(count+1)+entry*j])
			if where != 0 {
				var ok bool
				if para {
					r.istd, r.grpprl, ok = papxInFkp(page, where)
				} else {
					ok = where+1+int(page[where]) <= 511
					if ok {
						r.grpprl = page[where+1 : where+1+int(page[where])]
					}
				}
				if !ok {
					f.defect("doc.page", diag.Dropped, "WordDocument", at+where, "properties run past their page")
				}
				r.at = at + where
			}
			if r.to > r.from {
				out = append(out, r)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b formatted) int { return int(a.from) - int(b.from) })
	return out
}

func papxInFkp(page []byte, at int) (istd int, grpprl []byte, ok bool) {
	// PapxInFkp (2.9.175): cb, and when it is 0 a second count of words.
	n := 2*int(page[at]) - 1
	at++
	if n < 0 {
		if at >= 511 {
			return 0, nil, false
		}
		n = 2 * int(page[at])
		at++
	}
	if n < 2 || at+n > 511 {
		return 0, nil, false
	}
	return int(le.Uint16(page[at:])), page[at+2 : at+n], true
}

// find returns the run that covers the offset.
func find(runs []formatted, at int) (int, bool) {
	i, found := slices.BinarySearchFunc(runs, at, func(r formatted, at int) int { return int(r.from) - at })
	if !found {
		i--
	}
	return i, i >= 0 && uint32(at) < runs[i].to
}

// readRuns cuts the text into runs and paragraphs.
func (f *File) readRuns() error {
	chpx := f.readPages(pairCharPages, false)
	papx := f.readPages(pairParaPages, true)
	// Each run of the pages can be met once in every piece that covers it.
	limit := 2*len(f.text) + len(chpx) + len(f.pieces)
	f.chars = slices.Grow(f.chars, min(len(chpx)+len(f.pieces), limit))
	for _, p := range f.pieces {
		w := p.width()
		cp := p.Start
		i, ok := find(chpx, p.Offset)
		if !ok {
			i++
		}
		for cp < p.End {
			at := p.Offset + (cp-p.Start)*w
			for i < len(chpx) && int(chpx[i].to) <= at {
				i++
			}
			r := charRun{start: cp, end: p.End, prm: p.prm}
			if i < len(chpx) {
				from, to := int(chpx[i].from), int(chpx[i].to)
				if from <= at {
					r.grpprl, r.offset = chpx[i].grpprl, chpx[i].at
					r.end = min(p.End, p.Start+(to-p.Offset+w-1)/w)
				} else {
					r.end = min(p.End, p.Start+(from-p.Offset+w-1)/w)
				}
			}
			r.end = max(r.end, cp+1)
			if len(f.chars) >= limit {
				return formatError("doc.runs", "WordDocument", at, "the formatting runs are inconsistent")
			}
			f.chars = append(f.chars, r)
			cp = r.end
		}
	}
	ends := f.sectionMarks()
	f.paras = slices.Grow(f.paras, len(papx))
	start := 0
	checked := make([]bool, len(papx))
	add := func(end int) {
		p := paraRun{start: start, end: end, mark: rune(f.text[end-1])}
		piece := f.pieces[f.piece(end-1)]
		p.prm = piece.prm
		if i, ok := find(papx, f.offset(end-1)); ok {
			p.istd, p.grpprl = papx[i].istd, papx[i].grpprl
			if !checked[i] {
				checked[i] = true
				f.checkDataSprms(p.grpprl)
			}
		}
		f.paras = append(f.paras, p)
		start = end
	}
	var storyEnds []int
	for _, s := range f.stories {
		if s.Length > 0 {
			storyEnds = append(storyEnds, s.End())
		}
	}
	slices.Sort(storyEnds)
	for cp, c := range f.text {
		if f.stop.Stopped() {
			return f.stop.Err()
		}
		for len(storyEnds) > 0 && storyEnds[0] <= cp {
			storyEnds = storyEnds[1:]
		}
		switch {
		case c == 0x0D, c == 0x07, c == 0x0C && ends[cp+1], len(storyEnds) > 0 && storyEnds[0] == cp+1:
			add(cp + 1)
		}
	}
	if start < len(f.text) {
		add(len(f.text))
	}
	return nil
}

// legacyParagraphs cuts the text of a Word 6 or 95 file, whose formatting is
// not read. A cell mark ends a cell, and a second one right after it the row.
func (f *File) legacyParagraphs() {
	start := 0
	cells := false
	inTable := []byte{0x16, 0x24, 1}
	rowEnd := []byte{0x16, 0x24, 1, 0x17, 0x24, 1}
	first := 0 // the first paragraph of the cells being read
	for cp, c := range f.text {
		if c != 0x0D && c != 0x07 && !f.storyEnd(cp+1) && cp+1 != len(f.text) {
			continue
		}
		p := paraRun{start: start, end: cp + 1, mark: rune(c)}
		if c == 0x07 {
			if cells && cp == start {
				p.grpprl, cells, first = rowEnd, false, len(f.paras)+1
			} else {
				for i := first; i < len(f.paras); i++ {
					f.paras[i].grpprl = inTable
				}
				p.grpprl, cells, first = inTable, true, len(f.paras)+1
			}
		}
		f.paras = append(f.paras, p)
		start = cp + 1
	}
	f.chars = []charRun{{end: len(f.text)}}
}
