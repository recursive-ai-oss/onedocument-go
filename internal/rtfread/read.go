package rtfread

import (
	"bytes"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/rtftext"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/rtf"
)

// Bounds of one file beyond those of the input itself.
const (
	maxTableDepth = 16
	maxCells      = 1024 // of one row
	maxEntries    = 20_000
)

// Options bound a reading.
type Options struct {
	Limits diag.Limits
	// MaxPicture and MaxPictures bound one picture and all of them together,
	// in bytes. Zero means MaxPartSize and MaxTotalSize of the limits.
	MaxPicture, MaxPictures int64
	Stop                    *stop.Check // nil where nothing ends the work
}

// state is what a group inherits and restores.
type state struct {
	char   CharProps
	para   ParaProps
	tab    Tab
	uc     int
	border borderTarget
}

type borderTarget uint8

const (
	noBorder borderTarget = iota
	paraTop
	paraLeft
	paraBottom
	paraRight
	paraBetween
	paraBox
	cellTop
	cellLeft
	cellBottom
	cellRight
	rowTop
	rowLeft
	rowBottom
	rowRight
	rowInsideH
	rowInsideV
	charBorder
	otherBorder
)

var borderWords = map[string]borderTarget{"brdrt": paraTop, "brdrl": paraLeft, "brdrb": paraBottom, "brdrr": paraRight,
	"brdrbtw": paraBetween, "box": paraBox, "brdrbar": otherBorder, "clbrdrt": cellTop, "clbrdrl": cellLeft,
	"clbrdrb": cellBottom, "clbrdrr": cellRight, "cldglu": otherBorder, "cldgll": otherBorder, "trbrdrt": rowTop,
	"trbrdrl": rowLeft, "trbrdrb": rowBottom, "trbrdrr": rowRight, "trbrdrh": rowInsideH, "trbrdrv": rowInsideV,
	"chbrdr": charBorder}

// level is a table being collected.
type level struct {
	table Table
	cells [][]Block // of the row not yet ended
	cur   []Block   // of the cell not yet ended
}

// flow is one story being collected.
type flow struct {
	blocks  []Block
	inlines []Inline
	tables  []*level
	// boxed holds the paragraphs of text boxes, which follow the paragraph
	// they are anchored in.
	boxed []Block
}

type reader struct {
	doc  *Document
	o    Options
	buf  rtftext.Buffer
	ansi int

	flow    *flow
	section *Section
	row     RowDef // the definition being read
	cell    CellDef

	inNote         bool
	cellsLimited   bool
	pictureBytes   int64
	atnID, atnName string
	fontPages      map[int]int
	commentsByRef  map[string]int
	defects        []diag.Defect
	pictureLimited bool
}

// Read reads an RTF file. The errors are those of [rtf.Parse].
func Read(data []byte, o Options) (*Document, error) {
	o.Limits = o.Limits.WithDefaults()
	if o.MaxPicture <= 0 {
		o.MaxPicture = o.Limits.MaxPartSize
	}
	if o.MaxPictures <= 0 {
		o.MaxPictures = o.Limits.MaxTotalSize
	}
	file, err := rtf.Parse(data, rtf.WithLimits(o.Limits))
	if err != nil {
		return nil, err
	}
	r := &reader{
		doc: &Document{FontByID: map[int]*Font{}, Overrides: map[int]*Override{}, DefaultTab: 720,
			Losses: &diag.LossReport{}},
		o: o, ansi: 1252, flow: &flow{}, fontPages: map[int]int{}, commentsByRef: map[string]int{},
	}
	r.section = &Section{Props: defaultSection()}
	st := state{char: defaultChar(), para: defaultPara(), uc: 1}
	root := file.Root()
	r.walk(root, &st)
	r.finish(&st)
	r.doc.Defects = append(file.Defects(), r.defects...)
	return r.doc, nil
}

func defaultSection() SectionProps {
	return SectionProps{Columns: 1, ColumnSpace: 720, Header: 720, Footer: 720}
}

// finish ends what the file left open.
func (r *reader) finish(st *state) {
	r.text(st)
	if len(r.flow.inlines) > 0 || len(r.flow.boxed) > 0 {
		r.paragraph(st)
	}
	r.closeTables(0)
	if len(r.flow.blocks) == 0 {
		r.flow.blocks = []Block{{Para: &Paragraph{Props: st.para, Mark: st.char}}}
	}
	r.section.Blocks = r.flow.blocks
	r.doc.Sections = append(r.doc.Sections, r.section)
}

func (r *reader) defect(code string, at int, message string) {
	if len(r.defects) < r.o.Limits.MaxDefects {
		r.defects = append(r.defects, diag.Defect{Code: code, Severity: diag.Dropped, Message: message,
			Location: diag.At("", int64(at))})
	}
}

func (r *reader) lose(code string, at int, message string) {
	r.doc.Losses.Add(code, diag.Omitted, diag.At("", int64(at)), message)
}

// codePage is that of the text of the current font.
func (r *reader) codePage(st *state) int {
	f := st.char.Font
	if f < 0 {
		f = r.doc.DefaultFont
	}
	if p, ok := r.fontPages[f]; ok {
		return p
	}
	return r.ansi
}

// add appends to the current paragraph.
func (r *reader) add(st *state, in Inline) {
	r.text(st)
	in.Props = st.char
	r.flow.inlines = append(r.flow.inlines, in)
}

// text moves the decoded text into the paragraph, in the formatting that has
// applied since it was last moved.
func (r *reader) text(st *state) {
	if r.buf.Len() == 0 {
		return
	}
	s := r.buf.Take()
	if s == "" {
		return
	}
	if f := r.doc.FontByID[st.char.Font]; f != nil && f.Charset == 2 {
		// A symbol font's characters are the private-use ones at U+F000.
		s = string(bytes.Map(func(c rune) rune {
			if c >= 0x20 && c < 0x100 {
				return 0xF000 + c
			}
			return c
		}, []byte(s)))
	}
	r.flow.inlines = append(r.flow.inlines, Inline{Kind: Text, Text: s, Props: st.char})
}

// depth is how deep in tables a paragraph of this formatting stands.
func depth(p ParaProps) int {
	switch {
	case p.Itap > 1:
		return p.Itap
	case p.InTable:
		return 1
	}
	return 0
}

// paragraph ends the current paragraph.
func (r *reader) paragraph(st *state) {
	r.text(st)
	r.put(st, depth(st.para))
}

func (r *reader) put(st *state, d int) {
	f := r.flow
	p := &Paragraph{Props: st.para, Mark: st.char, Inlines: f.inlines}
	if p.Props.List > 0 && r.doc.Overrides[p.Props.List] != nil {
		// The label written out for readers that know no lists.
		kept := p.Inlines[:0]
		for _, in := range p.Inlines {
			if in.Kind != ListText {
				kept = append(kept, in)
			}
		}
		p.Inlines = kept
	}
	f.inlines = nil
	r.closeTables(d)
	for len(f.tables) < d {
		f.tables = append(f.tables, &level{})
	}
	blocks := append([]Block{{Para: p}}, f.boxed...)
	f.boxed = nil
	if d == 0 {
		f.blocks = append(f.blocks, blocks...)
	} else {
		l := f.tables[d-1]
		l.cur = append(l.cur, blocks...)
	}
}

// closeTables ends the tables deeper than d.
func (r *reader) closeTables(d int) {
	f := r.flow
	for len(f.tables) > d {
		l := f.tables[len(f.tables)-1]
		f.tables = f.tables[:len(f.tables)-1]
		if len(l.cur) > 0 {
			l.cells = append(l.cells, l.cur)
		}
		if len(l.cells) > 0 {
			r.defect("rtf.unclosed-row", 0, "a table row is not ended")
			l.table.Rows = append(l.table.Rows, Row{Def: r.row, Cells: l.cells})
		}
		if len(l.table.Rows) == 0 {
			continue
		}
		b := Block{Table: &l.table}
		if n := len(f.tables); n > 0 {
			f.tables[n-1].cur = append(f.tables[n-1].cur, b)
		} else {
			f.blocks = append(f.blocks, b)
		}
	}
}

func (r *reader) endCell(st *state, d int) {
	r.text(st)
	r.put(st, d)
	l := r.flow.tables[d-1]
	if len(l.cells) < maxCells {
		l.cells = append(l.cells, l.cur)
	} else {
		r.defect("rtf.content-limit", 0, "a row has too many cells")
	}
	l.cur = nil
}

func (r *reader) endRow(st *state, d int) {
	r.text(st)
	if len(r.flow.inlines) > 0 {
		r.endCell(st, d)
	}
	r.closeTables(d)
	if len(r.flow.tables) < d {
		return
	}
	l := r.flow.tables[d-1]
	if len(l.cur) > 0 {
		l.cells = append(l.cells, l.cur)
		l.cur = nil
	}
	if len(l.cells) > 0 {
		l.table.Rows = append(l.table.Rows, Row{Def: r.row, Cells: l.cells})
		l.cells = nil
	}
}

// endSection ends the current section, as \sect does.
func (r *reader) endSection(st *state) {
	r.text(st)
	if len(r.flow.inlines) > 0 || len(r.flow.boxed) > 0 {
		r.paragraph(st)
	}
	r.closeTables(0)
	if len(r.flow.blocks) == 0 {
		r.paragraph(st)
	}
	if len(r.doc.Sections) >= maxEntries {
		r.defect("rtf.content-limit", 0, "too many sections")
		return
	}
	r.section.Blocks, r.flow.blocks = r.flow.blocks, nil
	r.doc.Sections = append(r.doc.Sections, r.section)
	// The formatting carries on until \sectd; headers and footers that are
	// not restated are inherited from the section before.
	r.section = &Section{Props: r.section.Props}
}

// story reads the content of a destination that is a story of its own.
func (r *reader) story(g *rtf.Group, st state, fresh bool) []Block {
	outer, row, cell := r.flow, r.row, r.cell
	r.flow = &flow{}
	if fresh {
		st.char, st.para = defaultChar(), defaultPara()
	}
	r.walkNodes(g.Nodes, &st, afterName(g))
	r.text(&st)
	if len(r.flow.inlines) > 0 || len(r.flow.boxed) > 0 {
		r.paragraph(&st)
	}
	r.closeTables(0)
	blocks := r.flow.blocks
	r.flow, r.row, r.cell = outer, row, cell
	return blocks
}

// afterName is where the content of a destination group starts.
func afterName(g *rtf.Group) int {
	for i, n := range g.Nodes {
		if n.Group == nil && n.Token.Kind == rtf.ControlWord {
			return i + 1
		}
	}
	return len(g.Nodes)
}

// walk reads a group that is part of the current story.
func (r *reader) walk(g *rtf.Group, st *state) { r.walkNodes(g.Nodes, st, 0) }

func (r *reader) walkNodes(nodes []rtf.Node, st *state, from int) {
	for i := from; i < len(nodes); i++ {
		if r.o.Stop.Stopped() {
			return
		}
		if g := nodes[i].Group; g != nil {
			r.text(st)
			r.buf.Boundary()
			r.group(g, st)
			r.buf.Boundary()
			continue
		}
		t := &nodes[i].Token
		switch t.Kind {
		case rtf.Text:
			for line := range bytes.SplitSeq(t.Data, []byte{'\n'}) {
				if line = bytes.Trim(line, "\r\x00"); len(line) > 0 {
					r.buf.Bytes(r.codePage(st), line)
				}
			}
		case rtf.HexByte:
			r.buf.Bytes(r.codePage(st), []byte{byte(t.Param)})
		case rtf.Binary:
			r.buf.Skip()
		case rtf.ControlSymbol:
			if r.buf.Skip() {
				continue
			}
			if s, ok := rtftext.Symbols[t.Name]; ok {
				switch t.Name {
				case "-":
					r.add(st, Inline{Kind: SoftHyphen})
				case "_":
					r.add(st, Inline{Kind: NoBreakHyphen})
				default:
					r.buf.String(s)
				}
			} else if t.Name == "\r" || t.Name == "\n" {
				r.paragraph(st)
			}
		case rtf.ControlWord:
			if r.buf.SkipWord(t.Name) {
				continue
			}
			r.word(st, t)
		}
	}
	r.text(st)
}

var specials = map[string]Kind{"tab": TabChar, "line": LineBreak, "softline": LineBreak, "lbr": LineBreak,
	"page": PageBreak, "column": ColumnBreak, "objattph": Placeholder}

func (r *reader) word(st *state, t *rtf.Token) {
	name, has, n := t.Name, t.HasParam, int(t.Param)
	if name == "u" {
		if has {
			r.buf.Unicode(n, st.uc)
		}
		return
	}
	// What follows changes the formatting or adds something else, so the
	// text so far is complete.
	r.text(st)
	if k, ok := specials[name]; ok {
		r.add(st, Inline{Kind: k})
		return
	}
	if s, ok := rtftext.Words[name]; ok {
		r.buf.String(s)
		return
	}
	if char(&st.char, name, has, n) || para(&st.para, &st.tab, name, has, n) {
		if name == "pard" {
			st.border = noBorder
		}
		return
	}
	if b, ok := borderWords[name]; ok {
		st.border = b
		return
	}
	if r.borderWord(st, name, n) || r.tableWord(st, name, has, n) || r.sectionWord(name, has, n) {
		return
	}
	switch name {
	case "uc":
		if has && n >= 0 {
			st.uc = n
		}
	case "par":
		r.paragraph(st)
	case "sect":
		r.endSection(st)
	case "chftn":
		// In the text the note group that follows stands for the mark.
		if r.inNote {
			r.add(st, Inline{Kind: NoteMark})
		}
	case "sectd":
		r.section.Props = defaultSection()
	case "chpgn":
		r.field(st, "PAGE")
	case "chdate", "chdpl", "chdpa":
		r.field(st, "DATE")
	case "chtime":
		r.field(st, "TIME")
	case "ansicpg":
		r.ansi = n
	case "mac":
		r.ansi = 10000
	case "pc":
		r.ansi = 437
	case "pca":
		r.ansi = 850
	case "deff":
		r.doc.DefaultFont = n
	case "deflang":
		r.doc.Lang = n
	case "deftab":
		r.doc.DefaultTab = clamp(n, 0, 31680)
	case "facingp":
		r.doc.FacingPages = true
	case "margmirror":
		r.doc.MirrorMargins = true
	case "revisions":
		r.doc.TrackRevisions = true
	case "widowctrl":
		r.doc.WidowControl = true
	case "absw", "posx", "posy", "dropcapli", "posxc", "posyc":
		r.lose("rtf.frame", t.Offset, "a positioned paragraph is read as an ordinary one")
	}
}

// field adds a field that a single word stands for.
func (r *reader) field(st *state, instr string) {
	r.add(st, Inline{Kind: FieldBegin, Dirty: true})
	r.add(st, Inline{Kind: InstrText, Text: " " + instr + " "})
	r.add(st, Inline{Kind: FieldEnd})
}

func (r *reader) borderWord(st *state, name string, n int) bool {
	var targets []*Border
	switch st.border {
	case paraTop:
		targets = []*Border{&st.para.Borders.Top}
	case paraLeft:
		targets = []*Border{&st.para.Borders.Left}
	case paraBottom:
		targets = []*Border{&st.para.Borders.Bottom}
	case paraRight:
		targets = []*Border{&st.para.Borders.Right}
	case paraBetween:
		targets = []*Border{&st.para.Borders.Between}
	case paraBox:
		b := &st.para.Borders
		targets = []*Border{&b.Top, &b.Left, &b.Bottom, &b.Right}
	case cellTop:
		targets = []*Border{&r.cell.Borders.Top}
	case cellLeft:
		targets = []*Border{&r.cell.Borders.Left}
	case cellBottom:
		targets = []*Border{&r.cell.Borders.Bottom}
	case cellRight:
		targets = []*Border{&r.cell.Borders.Right}
	case rowTop:
		targets = []*Border{&r.row.Borders.Top}
	case rowLeft:
		targets = []*Border{&r.row.Borders.Left}
	case rowBottom:
		targets = []*Border{&r.row.Borders.Bottom}
	case rowRight:
		targets = []*Border{&r.row.Borders.Right}
	case rowInsideH:
		targets = []*Border{&r.row.Borders.InsideH}
	case rowInsideV:
		targets = []*Border{&r.row.Borders.InsideV}
	case charBorder:
		targets = []*Border{&st.char.Border}
	case otherBorder:
		targets = []*Border{new(Border)}
	default:
		return false
	}
	ok := false
	for _, b := range targets {
		ok = border(b, name, n)
	}
	return ok
}

func (r *reader) tableWord(st *state, name string, has bool, n int) bool {
	switch name {
	case "trowd":
		r.row, r.cell = RowDef{}, CellDef{}
	case "trleft":
		r.row.Left = twips(n)
	case "trgaph":
		r.row.Gap = twips(n)
	case "trql":
		r.row.Align = ""
	case "trqc":
		r.row.Align = "center"
	case "trqr":
		r.row.Align = "right"
	case "trhdr":
		r.row.Header = true
	case "trkeep":
		r.row.CantSplit = true
	case "trrh":
		r.row.Height = twips(n)
	case "rtlrow", "taprtl":
		r.row.RTL = true
	case "ltrrow":
		r.row.RTL = false
	case "cellx":
		if len(r.row.Cells) >= maxCells {
			if !r.cellsLimited {
				r.cellsLimited = true
				r.defect("rtf.content-limit", 0, "a row has too many cells")
			}
		} else {
			r.cell.Right = twips(n)
			r.row.Cells = append(r.row.Cells, r.cell)
		}
		r.cell, st.border = CellDef{}, noBorder
	case "clmgf":
		r.cell.MergeFirst = true
	case "clmrg":
		r.cell.Merge = true
	case "clvmgf":
		r.cell.VFirst = true
	case "clvmrg":
		r.cell.VMerge = true
	case "clvertalt":
		r.cell.VAlign = ""
	case "clvertalc":
		r.cell.VAlign = "center"
	case "clvertalb":
		r.cell.VAlign = "bottom"
	case "clcbpat":
		r.cell.Fill = n
	case "cell":
		r.endCell(st, 1)
	case "row":
		r.endRow(st, 1)
	case "nestcell":
		r.endCell(st, max(st.para.Itap, 2))
	case "nestrow":
		r.endRow(st, max(st.para.Itap, 2))
	default:
		return false
	}
	return true
}

var pageFormats = map[string]string{"pgndec": "decimal", "pgnucrm": "upperRoman", "pgnlcrm": "lowerRoman",
	"pgnucltr": "upperLetter", "pgnlcltr": "lowerLetter"}

var breaks = map[string]string{"sbkpage": "", "sbknone": "continuous", "sbkcol": "nextColumn", "sbkeven": "evenPage",
	"sbkodd": "oddPage"}

// Page is the page the document words set, which sections that state none use.
type Page struct {
	Width, Height, Left, Right, Top, Bottom, Gutter int
	Landscape                                       bool
}

func (r *reader) sectionWord(name string, has bool, n int) bool {
	p := &r.section.Props
	if f, ok := pageFormats[name]; ok {
		p.PageFormat = f
		return true
	}
	if b, ok := breaks[name]; ok {
		p.Break = b
		return true
	}
	size := clamp(n, 0, 31680)
	switch name {
	case "paperw":
		r.doc.Page.Width = size
	case "paperh":
		r.doc.Page.Height = size
	case "margl":
		r.doc.Page.Left = twips(n)
	case "margr":
		r.doc.Page.Right = twips(n)
	case "margt":
		r.doc.Page.Top = twips(n)
	case "margb":
		r.doc.Page.Bottom = twips(n)
	case "gutter":
		r.doc.Page.Gutter = size
	case "landscape":
		r.doc.Page.Landscape = true
	case "pgwsxn":
		p.Width = size
	case "pghsxn":
		p.Height = size
	case "marglsxn":
		p.Left, p.has[0] = twips(n), true
	case "margrsxn":
		p.Right, p.has[1] = twips(n), true
	case "margtsxn":
		p.Top, p.has[2] = twips(n), true
	case "margbsxn":
		p.Bottom, p.has[3] = twips(n), true
	case "guttersxn":
		p.Gutter = size
	case "headery":
		p.Header = size
	case "footery":
		p.Footer = size
	case "lndscpsxn":
		p.Landscape = true
	case "titlepg":
		p.TitlePage = true
	case "rtlsect":
		p.RTL = true
	case "cols":
		p.Columns = clamp(n, 1, 45)
	case "colsx":
		p.ColumnSpace = size
	case "colno":
		if n >= 1 && n <= 45 {
			p.column = n
		}
	case "colw", "colsr":
		list := &p.ColumnWidths
		if name == "colsr" {
			list = &p.ColumnGaps
		}
		if p.column > 0 {
			grown := make([]int, max(len(*list), p.column))
			copy(grown, *list)
			grown[p.column-1] = size
			*list = grown
		}
	case "linebetcol":
		p.LineBetween = true
	case "pgnstarts":
		p.PageStart = n
	case "pgnrestart":
		p.Restart = true
	case "pgncont":
		p.Restart = false
	case "vertalt":
		p.VAlign = ""
	case "vertalc":
		p.VAlign = "center"
	case "vertalj":
		p.VAlign = "both"
	case "vertalb", "vertal":
		p.VAlign = "bottom"
	default:
		return false
	}
	return true
}

// Resolve returns the section's page, filling what it does not state from the
// document's and from the defaults of RTF: a US Letter page with margins of
// 1.25 inches at the sides and 1 inch at top and bottom.
func (d *Document) Resolve(p SectionProps) SectionProps {
	or := func(a, b, c int) int {
		if a != 0 {
			return a
		}
		if b != 0 {
			return b
		}
		return c
	}
	if !p.Landscape && p.Width == 0 {
		p.Landscape = d.Page.Landscape
	}
	p.Width = or(p.Width, d.Page.Width, 12240)
	p.Height = or(p.Height, d.Page.Height, 15840)
	side := func(i, own, doc, def int) int {
		if p.has[i] {
			return own
		}
		return or(doc, 0, def)
	}
	p.Left = side(0, p.Left, d.Page.Left, 1800)
	p.Right = side(1, p.Right, d.Page.Right, 1800)
	p.Top = side(2, p.Top, d.Page.Top, 1440)
	p.Bottom = side(3, p.Bottom, d.Page.Bottom, 1440)
	p.Gutter = or(p.Gutter, d.Page.Gutter, 0)
	return p
}
