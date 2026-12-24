package odt

import (
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/odf"
)

func limitText(r *reader) error {
	return limits.Exceeded("MaxPartSize", r.lim.MaxPartSize, diag.Location{Part: odf.ContentPart})
}

// sections follows the master pages the body asks for (Part 3, 19.501): a
// paragraph or table whose style names one begins a new page with its layout.
type sections struct {
	ended   []section
	current section
}

type section struct {
	master string
	start  int // the page number to start at, 0 to go on
	last   *block
}

func (r *reader) newStory(p *part) *story { return &story{r: r, part: p} }

// begin starts a section before the next block of the body.
func (s *story) begin(master string, pageNumber int) {
	if s.sections == nil || master == "" {
		return
	}
	if len(s.blocks) == 0 {
		s.sections.current = section{master: master, start: pageNumber}
		return
	}
	if s.blocks[len(s.blocks)-1].table != "" {
		s.blocks = append(s.blocks, &block{})
	}
	done := s.sections.current
	done.last = s.blocks[len(s.blocks)-1]
	s.sections.ended = append(s.sections.ended, done)
	s.sections.current = section{master: master, start: pageNumber}
}

// styleAttr finds an attribute of style:style itself along a style and its
// parents.
func styleAttr(named []odf.Style, automatic *odf.Style, local string) string {
	if automatic != nil {
		if v := attr(automatic.Node, odf.NSStyle, local); v != "" {
			return v
		}
	}
	for _, s := range named {
		if v := attr(s.Node, odf.NSStyle, local); v != "" {
			return v
		}
	}
	return ""
}

// paragraphStyle is what a paragraph gets from the style it names.
type paragraphStyle struct {
	p          paraBlock
	st         runState // shared by the paragraphs, and not to be changed
	breakAfter bool
}

func (r *reader) paragraphStyle(name string, master bool) *paragraphStyle {
	key := styleRef{"paragraph", name, master}
	if known := r.paragraphStyles[key]; known != nil {
		return known
	}
	out := &paragraphStyle{}
	named, automatic := r.resolveStyle("paragraph", name, master)
	st := runState{base: props{}, direct: props{}}
	inherited := props{}
	if d, ok := r.styles.Default("paragraph"); ok {
		st.base.add(d.Child(odf.NSStyle, "text-properties"))
		inherited.add(d.Child(odf.NSStyle, "paragraph-properties"))
	}
	r.styleProps(named, st.base, inherited)
	if len(named) > 0 {
		out.p.style = r.ids[named[0].Node]
	}
	if automatic != nil {
		pp := automatic.Node.Child(odf.NSStyle, "paragraph-properties")
		direct := props{}
		direct.add(pp)
		tabs := readTabs(pp, nil)
		if _, ok := direct.side("fo:margin", "left"); !ok && len(tabs) > 0 {
			if v, ok := inherited.side("fo:margin", "left"); ok {
				direct["fo:margin-left"] = v
			}
		}
		out.p.before, out.p.after = paraProps(direct, tabs)
		st.add(automatic.Node.Child(odf.NSStyle, "text-properties"))
		if direct["fo:break-after"] == "page" {
			out.breakAfter = true
		}
	}
	st.memo = &runMemo{}
	out.st = st
	if r.paragraphStyles == nil {
		r.paragraphStyles = map[styleRef]*paragraphStyle{}
	}
	r.paragraphStyles[key] = out
	return out
}

// paragraphProps resolves the style of a paragraph into what Word says in its
// properties, and the formatting its text starts from.
func (s *story) paragraphProps(n markup.Node, at *listAt) (paraBlock, runState, error) {
	r := s.r
	name := attr(n, odf.NSText, "style-name")
	style := r.paragraphStyle(name, s.part.master)
	named, automatic := r.resolveStyle("paragraph", name, s.part.master)
	p, st := style.p, style.st
	if style.breakAfter {
		s.breakBefore = true
	}
	level := 0
	if n.Is(odf.NSText, "h") {
		level = 1
		if v, err := strconv.Atoi(attr(n, odf.NSText, "outline-level")); err == nil && v > 1 {
			level = min(v, 9)
		}
		p.after += element("w:outlineLvl", "w:val", strconv.Itoa(level-1))
	}
	numbered := func(num, ilvl int) {
		p.numPr = "<w:numPr>" + element("w:ilvl", "w:val", strconv.Itoa(ilvl)) + element("w:numId", "w:val", strconv.Itoa(num)) + "</w:numPr>"
	}
	switch {
	case at != nil && !at.item.done:
		at.item.done = true
		list := at.name
		if list == "" {
			list = styleAttr(named, automatic, "list-style-name")
		}
		if list != "" && at.level <= 9 {
			if num := r.instance(at, list, s.part.master); num != 0 {
				numbered(num, at.level-1)
			}
		}
	case at == nil && level > 0:
		if num := r.outline(level); num != 0 {
			numbered(num, level-1)
		}
	}
	return p, st, nil
}

func (s *story) paragraph(n markup.Node, at *listAt) error {
	r := s.r
	if err := r.stop.Step(); err != nil {
		return err
	}
	if s.sections != nil {
		named, automatic := r.resolveStyle("paragraph", attr(n, odf.NSText, "style-name"), false)
		if master := styleAttr(named, automatic, "master-page-name"); master != "" {
			start := 0
			if automatic != nil {
				start, _ = strconv.Atoi(attr(automatic.Node.Child(odf.NSStyle, "paragraph-properties"), odf.NSStyle, "page-number"))
			}
			s.begin(master, max(0, start))
		}
	}
	breakBefore := s.breakBefore
	s.breakBefore = false
	p, st, err := s.paragraphProps(n, at)
	if err != nil {
		return err
	}
	if breakBefore {
		p.before += "<w:pageBreakBefore/>"
	}
	w := s.newInline(p)
	defer w.release()
	w.mark = r.runProps(st)
	if _, automatic := r.resolveStyle("paragraph", attr(n, odf.NSText, "style-name"), s.part.master); automatic != nil &&
		attr(automatic.Node.Child(odf.NSStyle, "paragraph-properties"), odf.NSFO, "break-before") == "column" {
		w.child(st, `<w:br w:type="column"/>`)
		w.started = false
	}
	if err := w.walk(n, st, 0); err != nil {
		return err
	}
	// A space that ends a paragraph is dropped (Part 3, 6.1.2), but LibreOffice
	// and its relatives write one that is meant as it is.
	if r.keepsLastSpace {
		w.flushSpace()
	}
	w.space = false
	if ins := s.inserting; len(ins) > 0 {
		x := xw{}
		x.tag("w:ins", r.stamp(r.changes[ins[len(ins)-1]])...)
		w.mark = x.String() + w.mark
	}
	b := w.emit()
	return r.grow(len(b.content) + 64)
}

// maxDepth bounds the nesting of lists, sections and tables, which the XML
// reader's own limit may have been raised above.
const maxDepth = 200

// blocksOf writes the block content of an element.
func (s *story) blocksOf(container markup.Node, at *listAt, depth int) error {
	if depth > maxDepth {
		return limits.Exceeded("MaxXMLDepth", maxDepth, diag.Location{Part: odf.ContentPart})
	}
	r := s.r
	for n := range container.Elements() {
		var err error
		switch space, local := n.NamespaceURI(), n.LocalName(); {
		case space == odf.NSText && (local == "p" || local == "h"):
			err = s.paragraph(n, at)
		case space == odf.NSText && local == "list":
			err = s.list(n, at, depth+1)
		case space == odf.NSTable && local == "table":
			err = s.table(n, depth+1)
		case space == odf.NSText && local == "section":
			if style, ok := r.styles.Find("section", attr(n, odf.NSText, "style-name")); ok {
				cols := style.Node.Child(odf.NSStyle, "section-properties").Child(odf.NSStyle, "columns")
				if c, _ := strconv.Atoi(attr(cols, odf.NSFO, "column-count")); c > 1 {
					r.lose("section-columns", "the columns of a text section were left out")
				}
			}
			err = s.blocksOf(n, at, depth+1)
		case space == odf.NSText && !n.Child(odf.NSText, "index-body").IsZero():
			err = s.index(n, depth+1)
		case space == odf.NSText && local == "index-title":
			err = s.blocksOf(n, at, depth+1)
		case space == odf.NSText && local == "change":
			err = s.deletedBlocks(attr(n, odf.NSText, "change-id"))
		case space == odf.NSText && (local == "change-start" || local == "change-end"):
			w := s.newInline(paraBlock{})
			err = w.trackedMark(n, local)
		case space == odf.NSText && (local == "tracked-changes" || local == "soft-page-break" ||
			strings.HasSuffix(local, "-decls") || local == "alphabetical-index-auto-mark-file"),
			space == odf.NSDC, space == odf.NSMeta, space == odf.NSTable:
		case space == odf.NSOffice && local == "forms":
			if !n.FirstElement().IsZero() {
				r.lose("forms", "form controls were left out")
			}
		case space == odf.NSDraw:
			// A frame anchored to a page stands between paragraphs.
			w := s.newInline(paraBlock{})
			if err = w.drawing(n, runState{base: props{}, direct: props{}}, depth+1); err == nil {
				w.emit()
			}
		default:
			r.lose("unmapped-markup."+local, "an element with no counterpart was left out")
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *story) deletedBlocks(id string) error {
	r := s.r
	c := r.changes[id]
	if c == nil {
		r.defect("unknown-change", "a change mark names no tracked change")
		return nil
	}
	if !s.show(c) {
		return nil
	}
	paragraphs := r.paragraphs(c.content)
	// The last, empty paragraph only marks where the deletion ends.
	if n := len(paragraphs); n > 1 && paragraphs[n-1].FirstChild().IsZero() {
		paragraphs = paragraphs[:n-1]
	}
	for _, p := range paragraphs {
		para, st, err := s.paragraphProps(p, nil)
		if err != nil {
			return err
		}
		w := s.newInline(para)
		w.deleted = c
		if err := w.walk(p, st, 0); err != nil {
			return err
		}
		w.space = false
		w.mark = element("w:del", r.stamp(c)...)
		w.emit()
	}
	return nil
}

// index writes the entries of a table of contents or another index inside the
// field that would rebuild it.
func (s *story) index(n markup.Node, depth int) error {
	instr := ""
	switch n.LocalName() {
	case "table-of-content":
		instr = `TOC \o "1-9"`
	case "alphabetical-index":
		instr = "INDEX"
	default:
		s.r.approximate("index-fields", "an index is kept as text")
	}
	first := len(s.blocks)
	if err := s.blocksOf(n.Child(odf.NSText, "index-body"), nil, depth); err != nil {
		return err
	}
	last := len(s.blocks) - 1
	if instr == "" || last < first || s.blocks[first].table != "" || s.blocks[last].table != "" {
		return nil
	}
	s.blocks[first].content = `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> ` +
		markup.Escape(instr) + ` </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r>` + s.blocks[first].content
	s.blocks[last].content += `<w:r><w:fldChar w:fldCharType="end"/></w:r>`
	return nil
}

// column is the part of a table that one grid column describes.
type column struct{ width, relative int }

func (s *story) table(n markup.Node, depth int) error {
	r := s.r
	find := r.styles.Find
	if s.part.master {
		find = r.styles.FindMaster
	}
	properties := func(family, name, elem string) markup.Node {
		if name != "" {
			if st, ok := find(family, name); ok {
				return st.Node.Child(odf.NSStyle, elem)
			}
		}
		return markup.Node{}
	}
	styleName := attr(n, odf.NSTable, "style-name")
	if st, ok := find("table", styleName); ok && styleName != "" {
		if master := attr(st.Node, odf.NSStyle, "master-page-name"); master != "" {
			s.begin(master, 0)
		}
	}
	tp := properties("table", styleName, "table-properties")

	var columns []column
	type row struct {
		node   markup.Node
		header bool
		repeat int
	}
	var rows []row
	count := func(n markup.Node, local string) int {
		c := 1
		if v := attr(n, odf.NSTable, local); v != "" {
			c, _ = strconv.Atoi(v)
		}
		return max(1, min(c, maxTableCells+1))
	}
	var walk func(n markup.Node, header bool, depth int) error
	walk = func(n markup.Node, header bool, depth int) error {
		for c := range n.Elements() {
			if c.NamespaceURI() != odf.NSTable {
				continue
			}
			switch c.LocalName() {
			case "table-column":
				cp := properties("table-column", attr(c, odf.NSTable, "style-name"), "table-column-properties")
				var col column
				col.width, _ = twips(attr(cp, odf.NSStyle, "column-width"))
				col.relative, _ = strconv.Atoi(strings.TrimSuffix(attr(cp, odf.NSStyle, "rel-column-width"), "*"))
				col.relative = max(0, min(col.relative, 1<<20))
				repeat := count(c, "number-columns-repeated")
				if len(columns)+repeat > maxColumns {
					return limits.Exceeded("MaxCells", maxColumns, diag.Location{Part: odf.ContentPart})
				}
				for range repeat {
					columns = append(columns, col)
				}
			case "table-row":
				rows = append(rows, row{c, header, count(c, "number-rows-repeated")})
			case "table-columns", "table-header-columns", "table-column-group", "table-rows", "table-row-group", "table-header-rows":
				if depth < 16 {
					if err := walk(c, header || c.LocalName() == "table-header-rows", depth+1); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}
	if err := walk(n, false, 0); err != nil {
		return err
	}

	total, _ := twips(attr(tp, odf.NSStyle, "width"))
	if total <= 0 {
		total = 9360
	}
	fixed, shares, unsized := 0, 0, 0
	for _, c := range columns {
		switch {
		case c.width > 0:
			fixed += c.width
		case c.relative > 0:
			shares += c.relative
		default:
			unsized++
		}
	}
	for i := range columns {
		c := &columns[i]
		rest := max(total-fixed, 0)
		switch {
		case c.width > 0:
		case c.relative > 0:
			c.width = int(math.Round(float64(rest) * float64(c.relative) / float64(shares)))
		default:
			c.width = rest / max(unsized, 1)
		}
	}

	type merge struct{ rows, span int }
	merged := map[int]*merge{}
	var body strings.Builder
	grid := len(columns)
	for _, rw := range rows {
		var cells strings.Builder
		col, written := 0, 0
		var continued []*merge
		width := func(from, span int) string {
			w := 0
			for i := from; i < from+span && i < len(columns); i++ {
				w += columns[i].width
			}
			return element("w:tcW", "w:w", strconv.Itoa(w), "w:type", "dxa")
		}
		span := func(n int) string {
			if n > 1 {
				return element("w:gridSpan", "w:val", strconv.Itoa(n))
			}
			return ""
		}
		for c := range rw.node.Elements() {
			covered := c.Is(odf.NSTable, "covered-table-cell")
			if !covered && !c.Is(odf.NSTable, "table-cell") {
				continue
			}
			repeat := count(c, "number-columns-repeated")
			if col+repeat > maxColumns {
				return limits.Exceeded("MaxCells", maxColumns, diag.Location{Part: odf.ContentPart})
			}
			if covered {
				for range repeat {
					if m := merged[col]; m != nil && m.rows > 0 {
						cells.WriteString("<w:tc><w:tcPr>" + width(col, m.span) + span(m.span) + "<w:vMerge/></w:tcPr><w:p/></w:tc>")
						continued = append(continued, m)
						written++
					}
					col++
				}
				continue
			}
			across := min(count(c, "number-columns-spanned"), maxColumns)
			down := count(c, "number-rows-spanned")
			content := r.newStory(s.part)
			content.inserting, content.formatting = s.inserting, s.formatting
			if err := content.blocksOf(c, nil, depth+1); err != nil {
				return err
			}
			xml := content.ended()
			cp := properties("table-cell", attr(c, odf.NSTable, "style-name"), "table-cell-properties")
			look := cellLook(cp)
			if err := r.grow(repeat * (len(xml) + len(look) + 128)); err != nil {
				return err
			}
			for range repeat {
				merging := ""
				if down > 1 {
					merging = `<w:vMerge w:val="restart"/>`
					merged[col] = &merge{down - 1, across}
				} else {
					delete(merged, col)
				}
				cells.WriteString("<w:tc><w:tcPr>" + width(col, across) + span(across) + merging + look + "</w:tcPr>" + xml + "</w:tc>")
				written++
				col++
			}
		}
		for _, m := range continued {
			m.rows--
		}
		if written == 0 {
			cells.WriteString("<w:tc><w:p/></w:tc>")
			written = 1
		}
		grid = max(grid, col)

		var trPr string
		rp := properties("table-row", attr(rw.node, odf.NSTable, "style-name"), "table-row-properties")
		if attr(rp, odf.NSFO, "keep-together") == "always" {
			trPr += "<w:cantSplit/>"
		}
		if h, ok := twips(attr(rp, odf.NSStyle, "row-height")); ok {
			trPr += element("w:trHeight", "w:val", strconv.Itoa(h), "w:hRule", "exact")
		} else if h, ok := twips(attr(rp, odf.NSStyle, "min-row-height")); ok && h > 0 {
			trPr += element("w:trHeight", "w:val", strconv.Itoa(h), "w:hRule", "atLeast")
		}
		if rw.header {
			trPr += "<w:tblHeader/>"
		}
		if trPr != "" {
			trPr = "<w:trPr>" + trPr + "</w:trPr>"
		}
		xml := "<w:tr>" + trPr + cells.String() + "</w:tr>"
		// Each factor is bounded, so the product cannot overflow.
		if int64(r.cells)+int64(written)*int64(rw.repeat) > min(int64(r.lim.MaxCells), maxTableCells) {
			return limits.Exceeded("MaxCells", min(int64(r.lim.MaxCells), maxTableCells), diag.Location{Part: odf.ContentPart})
		}
		r.cells += written * rw.repeat
		if err := r.grow(rw.repeat * len(xml)); err != nil {
			return err
		}
		for range rw.repeat {
			body.WriteString(xml)
		}
		// Rows that repeat carry their merged cells further down.
		for _, m := range continued {
			m.rows -= min(m.rows, rw.repeat-1)
		}
	}
	if body.Len() == 0 {
		return nil
	}

	var w xw
	w.WriteString("<w:tbl><w:tblPr>")
	w.tag("w:tblW", "w:w", strconv.Itoa(total), "w:type", "dxa")
	if jc := map[string]string{"center": "center", "right": "right", "left": "left"}[attr(tp, odf.NSTable, "align")]; jc != "" {
		w.tag("w:jc", "w:val", jc)
	}
	if ind, ok := twips(attr(tp, odf.NSFO, "margin-left")); ok && ind != 0 {
		w.tag("w:tblInd", "w:w", strconv.Itoa(ind), "w:type", "dxa")
	}
	w.WriteString(`<w:tblLayout w:type="fixed"/></w:tblPr><w:tblGrid>`)
	for i := range grid {
		width := total / max(grid, 1)
		if i < len(columns) {
			width = columns[i].width
		}
		w.tag("w:gridCol", "w:w", strconv.Itoa(width))
	}
	w.WriteString("</w:tblGrid>")
	w.WriteString(body.String())
	w.WriteString("</w:tbl>")
	s.blocks = append(s.blocks, &block{table: w.String()})
	return nil
}

// cellLook is what a cell's properties add to w:tcPr after the merge.
func cellLook(n markup.Node) string {
	if n.IsZero() {
		return ""
	}
	p := props{}
	p.add(n)
	var borders, margins strings.Builder
	for _, side := range []string{"top", "left", "bottom", "right"} {
		if v, ok := p.side("fo:border", side); ok {
			borders.WriteString(border(side, v, ""))
		}
		if v, ok := p.side("fo:padding", side); ok {
			if t, ok := twips(v); ok {
				margins.WriteString(element("w:"+side, "w:w", strconv.Itoa(max(0, t)), "w:type", "dxa"))
			}
		}
	}
	out := ""
	if borders.Len() > 0 {
		out = "<w:tcBorders>" + borders.String() + "</w:tcBorders>"
	}
	if fill, ok := colour(p["fo:background-color"]); ok {
		out += element("w:shd", "w:val", "clear", "w:color", "auto", "w:fill", fill)
	}
	if margins.Len() > 0 {
		out += "<w:tcMar>" + margins.String() + "</w:tcMar>"
	}
	switch p["style:vertical-align"] {
	case "middle":
		out += `<w:vAlign w:val="center"/>`
	case "bottom":
		out += `<w:vAlign w:val="bottom"/>`
	}
	return out
}
