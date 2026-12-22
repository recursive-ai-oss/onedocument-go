package docbin

import "slices"

// cellProps is the formatting of one cell of a row.
type cellProps struct {
	merge, vmerge int // as in TC80: horizontal 0 none, 1 continued, 2 or 3 first; vertical 0, 1 continued, 3 first
	valign, flow  int
	fit, noWrap   bool
	hideMark      bool
	borders       [6]*border // top, left, bottom, right, tl2br, tr2bl
	shade         *xel
	width         *xel
	margins       xset
}

// rowProps is what the mark that ends a row says of the row and its table.
type rowProps struct {
	edges   []int // one more than there are cells
	cells   []cellProps
	gapHalf int

	table     xset // the table's properties
	row       xset // the row's
	position  xset // the single element tblpPr
	borders   [6]*border
	padding   [4]*int // default cell margins: top, left, bottom, right
	hasStyle  bool
	styleRef  int
	autofit   bool
	changed   bool
	changeBy  int
	changedAt uint32
}

func newRowProps() *rowProps { return &rowProps{styleRef: NoStyle} }

// maxCells is the most cells a row can have (2.9.321).
const maxCells = 63

var tableBorderNames = [6]string{"top", "left", "bottom", "right", "insideH", "insideV"}

var cellBorderNames = [6]string{"top", "left", "bottom", "right", "tl2br", "tr2bl"}

var tableOrder = order(`tblStyle tblpPr tblOverlap bidiVisual tblW jc tblCellSpacing tblInd tblBorders shd tblLayout
	tblCellMar tblLook`)

var rowOrder = order(`gridBefore gridAfter wBefore wAfter cantSplit trHeight tblHeader tblCellSpacing jc hidden`)

var cellOrder = order(`cnfStyle tcW gridSpan vMerge tcBorders shd noWrap tcMar textDirection tcFitText vAlign hideMark`)

// measure is a table width: ftsWidth and wWidth (2.9.100).
func measure(fts, w int) *xel {
	e := &xel{}
	switch fts {
	case 1:
		return e.attr("w", "0").attr("type", "auto")
	case 2:
		return e.attr("w", itoa(w)).attr("type", "pct")
	case 3:
		return e.attr("w", itoa(w)).attr("type", "dxa")
	}
	return e.attr("w", "0").attr("type", "nil")
}

// cellRange calls f for the cells from the first to before the limit.
func (r *rowProps) cellRange(b []byte, f func(c *cellProps)) {
	if len(b) < 2 {
		return
	}
	for i := int(b[0]); i < int(b[1]) && i < len(r.cells); i++ {
		f(&r.cells[i])
	}
}

func (r *rowProps) define(b []byte) {
	// TDefTableOperand (2.9.321), after its count of bytes.
	if len(b) < 1 {
		return
	}
	n := min(int(b[0]), maxCells)
	b = b[1:]
	if 2*(n+1) > len(b) {
		return
	}
	r.edges = make([]int, n+1)
	for i := range r.edges {
		r.edges[i] = int(int16(le.Uint16(b[2*i:])))
	}
	b = b[2*(n+1):]
	r.cells = make([]cellProps, n)
	for i := range r.cells {
		if len(b) < 20 {
			break
		}
		c := &r.cells[i]
		flags := int(le.Uint16(b))
		c.merge, c.flow, c.vmerge, c.valign = flags&3, flags>>2&7, flags>>5&3, flags>>7&3
		c.fit, c.noWrap, c.hideMark = flags&0x1000 != 0, flags&0x2000 != 0, flags&0x4000 != 0
		if fts := flags >> 9 & 7; fts == 2 || fts == 3 {
			c.width = measure(fts, max(int(int16(le.Uint16(b[2:]))), 0))
		}
		for j := range 4 {
			if x, ok := brc80(b[4+4*j:]); ok && x.kind != 0 {
				c.borders[j] = &x
			}
		}
		b = b[20:]
	}
}

var tableFlow = map[int]string{1: "tbRl", 3: "btLr", 4: "lrTbV", 5: "tbRlV"}

// apply applies a modifier to the properties of a row. It reports false for a
// modifier it has no counterpart for. lost names what a table loses.
func (r *rowProps) apply(s Sprm) bool {
	body := s.body()
	switch s.Code {
	case 0xD608:
		// The count of bytes takes two bytes here.
		if len(s.Operand) > 2 {
			r.define(s.Operand[2:])
		}
	case 0x9602: // sprmTDxaGapHalf
		v := s.i16()
		if len(r.edges) > 0 {
			r.edges[0] += r.gapHalf - v
		}
		r.gapHalf = v
	case 0x9601: // sprmTDxaLeft
		if len(r.edges) > 0 {
			d := s.i16() - r.gapHalf - r.edges[0]
			for i := range r.edges {
				r.edges[i] += d
			}
		}
	case 0x7621: // sprmTInsert
		if len(s.Operand) >= 4 && len(r.edges) > 0 {
			at, n, w := min(int(s.Operand[0]), len(r.cells)), int(s.Operand[1]), int(int16(le.Uint16(s.Operand[2:])))
			n = max(min(n, maxCells-len(r.cells)), 0)
			edges := slices.Clone(r.edges[:at+1])
			for range n {
				edges = append(edges, edges[len(edges)-1]+w)
			}
			for _, e := range r.edges[at+1:] {
				edges = append(edges, e+n*w)
			}
			r.edges = edges
			r.cells = slices.Insert(r.cells, at, make([]cellProps, n)...)
		}
	case 0x5622: // sprmTDelete
		if len(s.Operand) >= 2 {
			from, to := min(int(s.Operand[0]), len(r.cells)), min(int(s.Operand[1]), len(r.cells))
			if from < to {
				d := r.edges[to] - r.edges[from]
				r.cells = slices.Delete(r.cells, from, to)
				r.edges = slices.Delete(r.edges, from, to)
				for i := from; i < len(r.edges); i++ {
					r.edges[i] -= d
				}
			}
		}
	case 0x7623: // sprmTDxaCol
		if len(s.Operand) >= 4 {
			w := int(int16(le.Uint16(s.Operand[2:])))
			for i := int(s.Operand[0]); i < int(s.Operand[1]) && i < len(r.cells); i++ {
				d := w - (r.edges[i+1] - r.edges[i])
				for j := i + 1; j < len(r.edges); j++ {
					r.edges[j] += d
				}
			}
		}
	case 0x5624: // sprmTMerge
		first := true
		r.cellRange(s.Operand, func(c *cellProps) {
			c.merge = 1
			if first {
				c.merge, first = 2, false
			}
		})
	case 0x5625: // sprmTSplit
		r.cellRange(s.Operand, func(c *cellProps) { c.merge = 0 })
	case 0xD62B: // sprmTVertMerge
		if len(body) >= 2 && int(body[0]) < len(r.cells) {
			r.cells[body[0]].vmerge = int(body[1] & 3)
		}
	case 0xD62C: // sprmTVertAlign
		if len(body) >= 3 {
			r.cellRange(body, func(c *cellProps) { c.valign = int(body[2]) })
		}
	case 0x7629: // sprmTTextFlow
		if len(s.Operand) >= 4 {
			r.cellRange(s.Operand, func(c *cellProps) { c.flow = int(le.Uint16(s.Operand[2:])) })
		}
	case 0xF636:
		r.cellRange(s.Operand, func(c *cellProps) { c.fit = len(s.Operand) > 2 && s.Operand[2] != 0 })
	case 0xD639:
		if len(body) >= 3 {
			r.cellRange(body, func(c *cellProps) { c.noWrap = body[2] != 0 })
		}
	case 0xD642:
		if len(body) >= 3 {
			r.cellRange(body, func(c *cellProps) { c.hideMark = body[2] != 0 })
		}
	case 0xD635: // sprmTCellWidth
		if len(body) >= 5 {
			r.cellRange(body, func(c *cellProps) { c.width = measure(int(body[2]), max(int(int16(le.Uint16(body[3:]))), 0)) })
		}
	case 0x3466, 0x3403:
		r.row.onOff("cantSplit", s.u8() != 0)
	case 0x3404:
		r.row.onOff("tblHeader", s.u8() != 0)
	case 0x9407: // sprmTDyaRowHeight
		switch v := s.i16(); {
		case v > 0:
			r.row.reset("trHeight").attr("val", itoa(v)).attr("hRule", "atLeast")
		case v < 0:
			r.row.reset("trHeight").attr("val", itoa(-v)).attr("hRule", "exact")
		}
	case 0x548A, 0x5400: // sprmTJc, sprmTJc90
		if v := s.u16(); v <= 2 {
			r.table.val("jc", []string{"left", "center", "right"}[v])
		}
	case 0xD613: // sprmTTableBorders
		for i := range r.borders {
			if 8*(i+1) <= len(body) {
				if x, ok := brc(body[8*i:]); ok {
					r.borders[i] = &x
				}
			}
		}
	case 0xD605: // sprmTTableBorders80
		for i := range r.borders {
			if 4*(i+1) <= len(body) {
				if x, ok := brc80(body[4*i:]); ok {
					r.borders[i] = &x
				}
			}
		}
	case 0xD612, 0xD616, 0xD60C, 0xD670, 0xD671, 0xD672: // sprmTDefTableShd and its kin
		first := map[uint16]int{0xD612: 0, 0xD616: 22, 0xD60C: 44, 0xD670: 0, 0xD671: 22, 0xD672: 44}[s.Code]
		for i := 0; 10*(i+1) <= len(body) && first+i < len(r.cells); i++ {
			r.cells[first+i].shade = shd(body[10*i:])
		}
	case 0xD609: // sprmTDefTableShd80
		for i := 0; 2*(i+1) <= len(body) && i < len(r.cells); i++ {
			r.cells[i].shade = shd80(int(le.Uint16(body[2*i:])))
		}
	case 0xD61A, 0xD61B, 0xD61C, 0xD61D: // the colors of the cells' borders
		side := int(s.Code - 0xD61A)
		for i := 0; 4*(i+1) <= len(body) && i < len(r.cells); i++ {
			if b := r.cells[i].borders[side]; b != nil && le.Uint32(body[4*i:]) != 0xFFFFFFFF {
				c := *b
				c.color = colorRef(le.Uint32(body[4*i:]))
				r.cells[i].borders[side] = &c
			}
		}
	case 0xD62F, 0xD620: // sprmTSetBrc, sprmTSetBrc80
		if len(body) >= 3 {
			var x border
			var ok bool
			if s.Code == 0xD62F {
				x, ok = brc(body[3:])
			} else {
				x, ok = brc80(body[3:])
			}
			r.cellRange(body, func(c *cellProps) {
				for i, bit := range []byte{1, 2, 4, 8, 0x10, 0x20} {
					if body[2]&bit != 0 {
						c.borders[i] = nil
						if ok {
							c.borders[i] = &x
						}
					}
				}
			})
		}
	case 0xD632, 0xD633, 0xD634: // cell margins and spacing
		if len(body) < 6 {
			break
		}
		sides, w := body[2], max(int(int16(le.Uint16(body[4:]))), 0)
		switch s.Code {
		case 0xD633:
			if body[3] == 3 {
				*r.table.reset("tblCellSpacing") = *measure(3, w)
				*r.row.reset("tblCellSpacing") = *measure(3, w)
			}
		case 0xD634:
			for i, bit := range []byte{1, 2, 4, 8} {
				if sides&bit != 0 {
					r.padding[i] = &w
				}
			}
		default:
			r.cellRange(body, func(c *cellProps) {
				for i, bit := range []byte{1, 2, 4, 8} {
					if sides&bit != 0 {
						*c.margins.reset(tableBorderNames[i]) = *measure(int(body[3]), w)
					}
				}
			})
		}
	case 0xF614: // sprmTTableWidth
		if len(s.Operand) >= 3 {
			*r.table.reset("tblW") = *measure(int(s.Operand[0]), int(int16(le.Uint16(s.Operand[1:]))))
		}
	case 0x3615:
		r.autofit = s.u8() != 0
	case 0x563A: // sprmTIstd
		r.styleRef, r.hasStyle = s.u16(), true
	case 0x740A: // sprmTTlp, a TLP (2.9.325)
		if len(s.Operand) >= 4 {
			g := le.Uint16(s.Operand[2:])
			on := func(bit int) string {
				if g&(1<<bit) != 0 {
					return "1"
				}
				return "0"
			}
			r.table.reset("tblLook").attr("firstRow", on(5)).attr("lastRow", on(6)).attr("firstColumn", on(7)).
				attr("lastColumn", on(8)).attr("noHBand", on(9)).attr("noVBand", on(10))
		}
	case 0x560B, 0x5664:
		if s.u16() != 0 {
			r.table.reset("bidiVisual")
		}
	case 0x360D: // sprmTPc
		v := s.u8()
		r.position.el("tblpPr").attr("vertAnchor", []string{"margin", "page", "text", "text"}[v>>4&3]).
			attr("horzAnchor", []string{"text", "margin", "page", "text"}[v>>6&3])
	case 0x940E:
		if n, ok := map[int]string{-4: "center", -8: "right", -12: "inside", -16: "outside"}[s.i16()]; ok {
			r.position.el("tblpPr").attr("tblpXSpec", n)
		} else {
			r.position.el("tblpPr").attr("tblpX", itoa(s.i16()))
		}
	case 0x940F:
		if n, ok := map[int]string{-4: "top", -8: "center", -12: "bottom", -16: "inside", -20: "outside"}[s.i16()]; ok {
			r.position.el("tblpPr").attr("tblpYSpec", n)
		} else {
			r.position.el("tblpPr").attr("tblpY", itoa(s.i16()))
		}
	case 0x9410:
		r.position.el("tblpPr").attr("leftFromText", itoa(max(s.i16(), 0)))
	case 0x9411:
		r.position.el("tblpPr").attr("topFromText", itoa(max(s.i16(), 0)))
	case 0x941E:
		r.position.el("tblpPr").attr("rightFromText", itoa(max(s.i16(), 0)))
	case 0x941F:
		r.position.el("tblpPr").attr("bottomFromText", itoa(max(s.i16(), 0)))
	case 0x3465:
		if s.u8() != 0 {
			r.table.val("tblOverlap", "never")
		}
	case 0xD667: // sprmTPropRMark
		if len(s.Operand) >= 8 && s.Operand[1] != 0 {
			r.changed, r.changeBy, r.changedAt = true, int(int16(le.Uint16(s.Operand[2:]))), le.Uint32(s.Operand[4:])
		}
	case 0xF617, 0xF618: // the space before and after a row, which the edges say
	case 0xF661, 0x3668, 0x3619, 0x7479, 0xD66A, 0xD662, 0xD663, 0xD664, 0xD665:
		// indent already in the edges, revision marks of the table's own, caches
	default:
		return ignored[s.Code]
	}
	return true
}

// sectionProps is what a section's modifiers say.
type sectionProps struct {
	width, height, left, right, top, bottom, header, footer, gutter int

	breakKind, columns, space int
	even                      bool
	widths, gaps              map[int]int
	set                       xset
	borders                   xset
	page                      xset // pgNumType
	lines                     xset // lnNumType
	grid                      xset
	footnotes, endnotes       xset
	title, restart            bool
	pageStart                 uint32
	borderFlags               int
}

// newSectionProps holds the defaults of [MS-DOC] 2.6.4, and Word's margins for
// English where they depend on the system.
func newSectionProps() *sectionProps {
	return &sectionProps{width: 12240, height: 15840, left: 1800, right: 1800, top: 1440, bottom: 1440,
		header: 720, footer: 720, breakKind: 2, columns: 1, space: 720, even: true,
		widths: map[int]int{}, gaps: map[int]int{}}
}

var sectionBorders = map[uint16]string{0x702B: "top", 0x702C: "left", 0x702D: "bottom", 0x702E: "right",
	0xD234: "top", 0xD235: "left", 0xD236: "bottom", 0xD237: "right"}

func (p *sectionProps) apply(s Sprm) bool {
	if name, ok := sectionBorders[s.Code]; ok {
		var b border
		var set bool
		if s.Code>>13 == 3 {
			b, set = brc80(s.Operand)
		} else {
			b, set = brc(s.body())
		}
		if set {
			p.borders.border(name, b)
		}
		return true
	}
	restart := []string{"continuous", "eachSect", "eachPage"}
	switch s.Code {
	case 0xB01F:
		p.width = s.u16()
	case 0xB020:
		p.height = s.u16()
	case 0xB021:
		p.left = s.u16()
	case 0xB022:
		p.right = s.u16()
	case 0x9023:
		p.top = s.i16()
	case 0x9024:
		p.bottom = s.i16()
	case 0xB017:
		p.header = s.u16()
	case 0xB018:
		p.footer = s.u16()
	case 0xB025:
		p.gutter = s.u16()
	case 0x3009:
		p.breakKind = s.u8()
	case 0x500B:
		p.columns = min(s.u16()+1, 45)
	case 0x900C:
		p.space = s.i16()
	case 0x3005:
		p.even = s.u8() != 0
	case 0xF203, 0xF204:
		if len(s.Operand) >= 3 {
			m := p.widths
			if s.Code == 0xF204 {
				m = p.gaps
			}
			m[int(s.Operand[0])] = int(le.Uint16(s.Operand[1:]))
		}
	case 0x3019:
		if s.u8() != 0 {
			p.set.el("cols").attr("sep", "1")
		}
	case 0x301D:
		if s.u8() == 2 {
			p.set.el("pgSz").attr("orient", "landscape")
		}
	case 0x5026:
		if v := s.u16(); v != 0 {
			p.set.el("pgSz").attr("code", itoa(v))
		}
	case 0x5007:
		p.set.el("paperSrc").attr("first", itoa(s.u16()))
	case 0x5008:
		p.set.el("paperSrc").attr("other", itoa(s.u16()))
	case 0x300A:
		p.title = s.u8() != 0
	case 0x3011:
		p.restart = s.u8() != 0
	case 0x501C:
		p.pageStart = uint32(s.u16())
	case 0x7044:
		p.pageStart = s.u32()
	case 0x300E:
		p.page.el("pgNumType").attr("fmt", numberFormat(s.u8()))
	case 0x3001:
		p.page.el("pgNumType").attr("chapSep", []string{"hyphen", "period", "colon", "emDash", "enDash"}[min(s.u8(), 4)])
	case 0x3000, 0x3012: // the heading level of chapter numbers
		if v := s.u8(); v > 0 {
			p.page.el("pgNumType").attr("chapStyle", itoa(v))
		}
	case 0x301A:
		if v := s.u8(); v <= 3 {
			p.set.val("vAlign", []string{"top", "center", "both", "bottom"}[v])
		}
	case 0x5015:
		if v := s.u16(); v != 0 {
			p.lines.el("lnNumType").attr("countBy", itoa(v))
		}
	case 0x9016:
		if v := s.u16(); v != 0 {
			p.lines.el("lnNumType").attr("distance", itoa(v))
		}
	case 0x501B:
		if v := s.u16(); v != 0 {
			p.lines.el("lnNumType").attr("start", itoa(v))
		}
	case 0x3013:
		p.lines.el("lnNumType").attr("restart", []string{"newPage", "newSection", "continuous"}[min(s.u8(), 2)])
	case 0x522F: // sprmSPgbProp
		p.borderFlags = s.u16()
	case 0x5032:
		if v := s.u16(); v > 0 && v <= 3 {
			p.grid.el("docGrid").attr("type", []string{"", "linesAndChars", "lines", "snapToChars"}[v])
		}
	case 0x9031:
		p.grid.el("docGrid").attr("linePitch", itoa(s.i16()))
	case 0x7030:
		p.grid.el("docGrid").attr("charSpace", itoa(int(int32(s.u32()))))
	case 0x5033:
		if s.u16() == 1 {
			p.set.val("textDirection", "tbRl")
		}
	case 0x3228:
		p.set.onOff("bidi", s.u8() != 0)
	case 0x322A:
		p.set.onOff("rtlGutter", s.u8() != 0)
	case 0x3006: // sprmSFProtected is the inverse of the schema's formProt
		p.set.val("formProt", map[bool]string{false: "1", true: "0"}[s.u8() != 0])
	case 0x303B:
		if s.u8() == 2 {
			p.footnotes.val("pos", "beneathText")
		}
	case 0x303C:
		p.footnotes.val("numRestart", restart[min(s.u8(), 2)])
	case 0x303E:
		p.endnotes.val("numRestart", restart[min(s.u8(), 2)])
	case 0x503F:
		if v := s.u16(); v > 1 {
			p.footnotes.num("numStart", v)
		}
	case 0x5041:
		if v := s.u16(); v > 1 {
			p.endnotes.num("numStart", v)
		}
	case 0x5040:
		p.footnotes.val("numFmt", numberFormat(s.u16()))
	case 0x5042:
		p.endnotes.val("numFmt", numberFormat(s.u16()))
	case 0x303A, 0x3239, 0x703A, 0x3014, 0xD202, 0xD227, 0x3240:
		// balancing, facing columns, revision marks and identifiers
	default:
		return ignored[s.Code]
	}
	return true
}
