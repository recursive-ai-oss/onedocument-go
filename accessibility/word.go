package accessibility

import (
	"context"
	"fmt"
	"iter"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

const (
	nsW   = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	nsR   = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	nsWP  = "http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"
	nsMC  = "http://schemas.openxmlformats.org/markup-compatibility/2006"
	nsWPS = "http://schemas.microsoft.com/office/word/2010/wordprocessingShape"
	nsVML = "urn:schemas-microsoft-com:vml"

	// No table that can be read has more columns than this; Word allows 63.
	maxColumns = 1024
	// Fewer words than this need no heading.
	headingWords = 500
)

var highlightColors = map[string]uint32{
	"black": 0x000000, "blue": 0x0000FF, "cyan": 0x00FFFF, "green": 0x00FF00, "magenta": 0xFF00FF,
	"red": 0xFF0000, "yellow": 0xFFFF00, "white": 0xFFFFFF, "darkBlue": 0x000080, "darkCyan": 0x008080,
	"darkGreen": 0x008000, "darkMagenta": 0x800080, "darkRed": 0x800000, "darkYellow": 0x808000,
	"darkGray": 0x808080, "lightGray": 0xC0C0C0,
}

// CheckDocument checks a word-processing document: the body, headers, footers,
// footnotes and endnotes, with their text boxes. Comments are not checked.
// It changes nothing.
func CheckDocument(d *document.Document, opts ...Option) (*Report, error) {
	return CheckDocumentContext(context.Background(), d, opts...)
}

// CheckDocumentContext is [CheckDocument], abandoned with the error of ctx when
// ctx is done.
func CheckDocumentContext(ctx context.Context, d *document.Document, opts ...Option) (*Report, error) {
	w := &wordCheck{checker: newChecker(ctx, opts), d: d, controls: map[markup.Node]*document.ContentControl{},
		seen: map[markup.Node]bool{}}
	if err := w.run(); err != nil {
		return nil, err
	}
	return w.done()
}

type wordCheck struct {
	*checker
	d        *document.Document
	controls map[markup.Node]*document.ContentControl
	seen     map[markup.Node]bool // the content controls already judged

	// What the walk of the current story has counted.
	story         string
	part          *opc.Part
	para, table   int
	words         int
	headings      int
	contents      bool
	language      bool
	lastHeading   int
	scheme        drawing.ThemeStyles
	page          uint32
	blank, blanks int // empty paragraphs in a row, and the number of the first
}

// backdrop is what text stands on where neither it nor its paragraph sets a
// colour behind it.
type backdrop struct {
	color   uint32
	unknown bool // a picture, gradient or pattern
}

type wordPlace struct {
	back   backdrop
	table  int // the depth of tables
	inBox  bool
	number int // inside a text box, the paragraph that holds it
}

func (w *wordCheck) run() error {
	if err := w.titleCheck(w.d.Properties); err != nil {
		return err
	}
	stories, err := w.d.Stories()
	if err != nil {
		return err
	}
	controls, err := w.d.ContentControls()
	if err != nil {
		return err
	}
	for _, c := range controls {
		w.controls[c.Node()] = c
	}
	w.page = w.pageColor(stories[0])
	if t := w.related("theme"); t != nil {
		if doc, err := parsePart(t); err == nil {
			if theme, err := drawing.ParseTheme(doc); err == nil {
				w.scheme = theme.Styles()
			}
		}
	}
	for _, s := range stories {
		switch s.Kind() {
		case document.CommentStory, document.TextBoxStory:
			continue
		}
		w.story, w.part = s.Kind().String(), s.Part()
		w.para, w.table, w.blank, w.lastHeading = 0, 0, 0, 0
		w.language = w.language || textLanguage(s.Node())
		w.blocks(s.Blocks(), wordPlace{back: backdrop{color: w.page}})
		w.endBlanks()
		if err := w.ctx.Err(); err != nil {
			return err
		}
	}
	if w.headings == 0 && !w.contents && w.words >= headingWords {
		w.addAbout(HeadingsMissing, fmt.Sprintf("%d words have no heading and no table of contents", w.words))
	}
	w.languageCheck()
	return nil
}

func parsePart(p *opc.Part) (*markup.Document, error) {
	data, err := p.Data()
	if err != nil {
		return nil, err
	}
	return markup.Parse(data, markup.WithPart(p.Name()))
}

// related returns the part of the main document with a relationship type that
// ends in name.
func (w *wordCheck) related(name string) *opc.Part {
	body, err := w.d.Body()
	if err != nil {
		return nil
	}
	rels, err := body.Part().Relationships()
	if err != nil {
		return nil
	}
	for r := range rels.ByType(nsR + "/" + name) {
		return rels.Part(r)
	}
	return nil
}

// pageColor is the page colour where the document displays one, else white.
func (w *wordCheck) pageColor(body *document.Story) uint32 {
	bg := body.Node().Parent().Child(nsW, "background")
	v, _ := bg.Attr(nsW, "color")
	rgb, ok := parseHex(v)
	if p := w.related("settings"); ok && p != nil {
		if doc, err := parsePart(p); err == nil && !doc.Root().Child(nsW, "displayBackgroundShape").IsZero() {
			return rgb
		}
	}
	return 0xFFFFFF
}

func parseHex(s string) (uint32, bool) {
	if len(s) != 6 {
		return 0, false
	}
	n, err := strconv.ParseUint(s, 16, 32)
	return uint32(n), err == nil
}

func (w *wordCheck) languageCheck() {
	if !w.wants(DocumentLanguage) || w.language {
		return
	}
	styles := w.d.Styles()
	_, defaults := styles.Defaults()
	if anyLanguage(defaults) {
		return
	}
	for s := range styles.All() {
		if anyLanguage(s.RunProperties()) {
			return
		}
	}
	w.addAbout(DocumentLanguage, "no language is set for the text", fixer{FixLanguage, func(tag string) error {
		return styles.SetDefaults(document.ParagraphProperties{}, document.RunProperties{Language: document.Set(tag)})
	}})
}

// textLanguage reports a run in n that names its language.
func textLanguage(n markup.Node) bool {
	for e := range n.Descendants() {
		if !e.Is(nsW, "lang") {
			continue
		}
		for _, a := range []string{"val", "eastAsia", "bidi"} {
			if v, ok := e.Attr(nsW, a); ok && v != "" {
				return true
			}
		}
	}
	return false
}

func anyLanguage(p document.RunProperties) bool {
	for _, o := range []document.Opt[string]{p.Language, p.LanguageEastAsia, p.LanguageBidi} {
		if v, ok := o.Get(); ok && v != "" {
			return true
		}
	}
	return false
}

func (w *wordCheck) at(number int) Location {
	return Location{Story: w.story, Paragraph: number}
}

func (w *wordCheck) blocks(seq iter.Seq[document.Block], place wordPlace) {
	for b := range seq {
		if w.ctx.Err() != nil {
			return
		}
		switch b := b.(type) {
		case document.Paragraph:
			w.paragraph(b, place)
		case document.Table:
			w.endBlanks()
			w.tableBlock(b, place)
		}
	}
}

func (w *wordCheck) endBlanks() {
	if w.blank >= 2 {
		w.add(SpacingParagraphs, w.at(w.blanks), "", fmt.Sprintf("%d empty paragraphs follow each other", w.blank))
	}
	w.blank = 0
}

func (w *wordCheck) paragraph(p document.Paragraph, place wordPlace) {
	number := place.number
	if !place.inBox {
		w.para++
		number = w.para
	}
	at := w.at(number)
	node := p.Node()
	for n := node.Parent(); !n.IsZero(); n = n.Parent() {
		if n.Is(nsW, "sdt") {
			w.control(n, at)
		}
	}
	found := w.content(node, at)
	text := p.Text()
	if w.story == "body" {
		w.words += len(strings.Fields(text))
		w.heading(p, text, at)
	}
	if spacingAbused(text) {
		w.add(SpacingCharacters, at, "", "spaces or tabs are used to set out the text")
	}
	if place.table == 0 && !place.inBox {
		empty := !found && strings.TrimSpace(text) == "" && !strings.ContainsAny(text, "\f\v") &&
			node.Child(nsW, "pPr").Child(nsW, "sectPr").IsZero()
		if empty {
			if w.blank == 0 {
				w.blanks = number
			}
			w.blank++
		} else {
			w.endBlanks()
		}
	}
	w.contrast(p, place, at)
	for box := range p.TextBoxes() {
		inner := place
		inner.inBox, inner.number = true, number
		inner.back = w.boxBackdrop(box.Node(), place.back)
		w.blocks(box.Blocks(), inner)
	}
}

// spacingAbused reports 3 or more spaces, or 2 or more tabs, between words.
func spacingAbused(text string) bool {
	for _, line := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\f' || r == '\v' }) {
		line = strings.Trim(line, " \t")
		if strings.Contains(line, "   ") || strings.Contains(line, "\t\t") {
			return true
		}
	}
	return false
}

// wordLink is a link as the walk of a paragraph gathers it.
type wordLink struct {
	text    strings.Builder
	address string
	drawn   bool // holds an object, which its own alternative text describes
}

type wordField struct {
	instr     strings.Builder
	link      wordLink
	separated bool
}

// content judges the objects, links and breaks in a paragraph, and reports
// whether it holds anything besides plain text.
func (w *wordCheck) content(p markup.Node, at Location) (found bool) {
	var fields []*wordField
	var links []*wordLink
	var walk func(n markup.Node, link *wordLink)
	walk = func(n markup.Node, link *wordLink) {
		for c := range n.Elements() {
			name := c.Name()
			switch {
			case name.Space == nsMC && name.Local == "AlternateContent":
				choice := c.Child(nsMC, "Choice")
				if choice.IsZero() {
					choice = c.Child(nsMC, "Fallback")
				}
				walk(choice, link)
				continue
			case name.Space == nsWP && (name.Local == "inline" || name.Local == "anchor"):
				found = true
				w.drawingObject(c, at)
				drawn(link, fields)
				continue
			case name.Space == nsW && (name.Local == "pict" || name.Local == "object"):
				found = true
				w.vmlObjects(c, at)
				drawn(link, fields)
				continue
			case name.Space != nsW:
				if name.Local == "oMath" || name.Local == "oMathPara" {
					found = true
				}
				walk(c, link)
				continue
			}
			switch name.Local {
			case "del", "moveFrom", "pPr", "rPr", "txbxContent":
			case "sdt":
				w.control(c, at)
				walk(c.Child(nsW, "sdtContent"), link)
			case "hyperlink":
				l := &wordLink{address: w.linkAddress(c)}
				links = append(links, l)
				walk(c, l)
			case "fldSimple":
				found = true
				instr, _ := c.Attr(nsW, "instr")
				if address, ok := w.field(instr); ok {
					l := &wordLink{address: address}
					links = append(links, l)
					walk(c, l)
				} else {
					walk(c, link)
				}
			case "fldChar":
				found = true
				switch kind, _ := c.Attr(nsW, "fldCharType"); kind {
				case "begin":
					fields = append(fields, &wordField{})
				case "separate":
					if len(fields) > 0 {
						fields[len(fields)-1].separated = true
					}
				case "end":
					if len(fields) > 0 {
						f := fields[len(fields)-1]
						fields = fields[:len(fields)-1]
						if address, ok := w.field(f.instr.String()); ok {
							f.link.address = address
							links = append(links, &f.link)
						}
					}
				}
			case "instrText":
				if len(fields) > 0 {
					fields[len(fields)-1].instr.WriteString(c.Text())
				}
			case "t":
				if link != nil {
					link.text.WriteString(c.Text())
				}
				for _, f := range fields {
					if f.separated {
						f.link.text.WriteString(c.Text())
					}
				}
			case "br":
				if kind, _ := c.Attr(nsW, "type"); kind != "" {
					found = true
				}
			case "sym", "footnoteReference", "endnoteReference":
				found = true
			default:
				walk(c, link)
			}
		}
	}
	walk(p, nil)
	for _, l := range links {
		if !l.drawn && vagueLink(l.text.String(), l.address) {
			w.add(HyperlinkText, at, "", fmt.Sprintf("the link text %q does not say where the link goes", l.text.String()))
		}
	}
	return found
}

func drawn(link *wordLink, fields []*wordField) {
	if link != nil {
		link.drawn = true
	}
	for _, f := range fields {
		f.link.drawn = true
	}
}

// field notes a table of contents and returns the address of a link field.
func (w *wordCheck) field(instr string) (address string, isLink bool) {
	switch code := document.ParseFieldCode(instr); code.Type {
	case "TOC":
		w.contents = true
	case "HYPERLINK":
		if _, rest, ok := strings.Cut(instr, `"`); ok {
			address, _, _ = strings.Cut(rest, `"`)
		}
		return address, true
	}
	return "", false
}

func (w *wordCheck) linkAddress(n markup.Node) string {
	id, ok := n.Attr(nsR, "id")
	if !ok {
		return ""
	}
	rels, err := w.part.Relationships()
	if err != nil {
		return ""
	}
	rel, _ := rels.ByID(id)
	return rel.Target
}

// hasWords reports text in a w:t under n.
func hasWords(n markup.Node) bool {
	for c := range n.Descendants() {
		if c.Is(nsW, "t") && strings.TrimSpace(c.Text()) != "" {
			return true
		}
	}
	return false
}

func (w *wordCheck) drawingObject(n markup.Node, at Location) {
	props := n.Child(nsWP, "docPr")
	name, _ := props.Attr("", "name")
	data := n.Child(nsA, "graphic").Child(nsA, "graphicData")
	floating := n.Name().Local == "anchor"
	if floating {
		w.add(FloatingObject, at, name, "the object floats, so its place in the reading order is unclear")
	}
	var shapeText, connector bool
	if shape := data.Child(nsWPS, "wsp"); !shape.IsZero() {
		connector = !shape.Child(nsWPS, "cNvCnPr").IsZero()
		text := shape.Child(nsWPS, "txbx")
		shapeText = hasWords(text) || !shape.Child(nsWPS, "linkedTxbx").IsZero()
	}
	if uri, _ := data.Attr("", "uri"); w.story == "header" && strings.HasSuffix(uri, "/picture") && watermarkName(name) {
		w.add(WatermarkImage, at, name, "a picture watermark lies behind the text")
	}
	if hidden, _ := props.Attr("", "hidden"); props.IsZero() || isDecorative(props) || hidden == "1" || hidden == "true" {
		return
	}
	descr, _ := props.Attr("", "descr")
	title, _ := props.Attr("", "title")
	if (shapeText || connector) && strings.TrimSpace(descr+title) == "" {
		return
	}
	w.altTextRules(at, name, descr, title, true, altFixes(onNode(props), w.d.Package().Strict()))
}

func watermarkName(name string) bool {
	return strings.HasPrefix(name, "PowerPlusWaterMarkObject") || strings.HasPrefix(name, "WordPictureWatermark")
}

// vmlObjects judges the VML shapes of a w:pict or w:object.
func (w *wordCheck) vmlObjects(n markup.Node, at Location) {
	for s := range n.Elements() {
		if s.NamespaceURI() != nsVML {
			continue
		}
		switch s.LocalName() {
		case "shape", "rect", "roundrect", "oval", "polyline", "curve", "arc", "image", "group":
		default:
			continue
		}
		name, _ := s.Attr("", "id")
		style, _ := s.Attr("", "style")
		if strings.Contains(strings.ReplaceAll(style, " ", ""), "position:absolute") {
			w.add(FloatingObject, at, name, "the object floats, so its place in the reading order is unclear")
		}
		if w.story == "header" && watermarkName(name) && !s.Child(nsVML, "imagedata").IsZero() {
			w.add(WatermarkImage, at, name, "a picture watermark lies behind the text")
		}
		alt, _ := s.Attr("", "alt")
		text := hasWords(s.Child(nsVML, "textbox")) || !s.Child(nsVML, "textpath").IsZero()
		if text && strings.TrimSpace(alt) == "" {
			continue
		}
		w.altTextRules(at, name, alt, "", true,
			[]fixer{{FixAltText, func(t string) error { return s.SetAttr("", "alt", t) }}})
	}
}

// control judges a content control once.
func (w *wordCheck) control(n markup.Node, at Location) {
	if w.seen[n] {
		return
	}
	w.seen[n] = true
	pr := n.Child(nsW, "sdtPr")
	if gallery, _ := pr.Child(nsW, "docPartObj").Child(nsW, "docPartGallery").Attr(nsW, "val"); gallery == "Table of Contents" {
		w.contents = true
	}
	// Building blocks, citations and groups are not fields of a form.
	for c := range pr.Elements() {
		switch c.LocalName() {
		case "docPartObj", "docPartList", "citation", "bibliography", "group", "repeatingSectionItem":
			return
		}
	}
	if alias, _ := pr.Child(nsW, "alias").Attr(nsW, "val"); strings.TrimSpace(alias) != "" {
		return
	}
	var fixes []fixer
	if c := w.controls[n]; c != nil {
		fixes = []fixer{{FixName, c.SetAlias}}
	}
	tag, _ := pr.Child(nsW, "tag").Attr(nsW, "val")
	w.add(ContentControlTitle, at, tag, "the content control has no title", fixes...)
}

func (w *wordCheck) heading(p document.Paragraph, text string, at Location) {
	f := p.Format()
	level := 0
	if f.OutlineLevel < 9 {
		level = f.OutlineLevel + 1
	}
	if s, ok := w.d.Styles().ByID(f.StyleID); ok {
		name, _ := s.Node().Child(nsW, "name").Attr(nsW, "val")
		name = strings.ToLower(name)
		if n, ok := strings.CutPrefix(name, "heading "); ok && len(n) == 1 && n[0] >= '1' && n[0] <= '9' {
			level = int(n[0] - '0')
		}
		if strings.HasPrefix(name, "toc ") {
			w.contents = true
		}
	}
	if level == 0 || strings.TrimSpace(text) == "" {
		return
	}
	w.headings++
	if w.lastHeading > 0 && level > w.lastHeading+1 {
		w.add(HeadingsSkipped, at, "", fmt.Sprintf("a heading of level %d follows one of level %d", level, w.lastHeading))
	}
	w.lastHeading = level
}

// contrast reports the first run of a paragraph whose colour is too close to
// what it stands on.
func (w *wordCheck) contrast(p document.Paragraph, place wordPlace, at Location) {
	if !w.wants(ContrastLow) {
		return
	}
	var skipped bool
	var paragraphFill string
	first := true
	for r := range p.Runs() {
		if strings.TrimSpace(r.Text()) == "" {
			continue
		}
		f := r.Format()
		red, green, blue, ok := f.Color.RGB()
		if !ok || f.Hidden {
			continue
		}
		if first {
			paragraphFill, first = string(p.Format().Fill), false
		}
		back := place.back
		if h, ok := highlightColors[f.Highlight]; ok {
			back = backdrop{color: h}
		} else if v, ok := parseHex(string(f.Fill)); ok {
			back = backdrop{color: v}
		} else if v, ok := parseHex(paragraphFill); ok {
			back = backdrop{color: v}
		}
		if back.unknown {
			if !skipped {
				w.skip(ContrastLow, at, "the text stands on a picture, gradient or pattern")
				skipped = true
			}
			continue
		}
		points := float64(f.Size) / 2
		if points == 0 {
			points = 10
		}
		ratio := ContrastRatio(uint32(red)<<16|uint32(green)<<8|uint32(blue), back.color)
		if !ContrastPasses(ratio, points, f.Bold) {
			w.add(ContrastLow, at, "", fmt.Sprintf("the text has a contrast of %.2f to 1", ratio))
			return
		}
	}
}

// boxBackdrop is what the text of a text box stands on: the fill of the shape,
// or what is behind a shape without one.
func (w *wordCheck) boxBackdrop(content markup.Node, behind backdrop) backdrop {
	shape := content.Parent().Parent()
	if shape.Is(nsWPS, "wsp") {
		fill := childFill(shape.Child(nsWPS, "spPr"))
		switch {
		case fill.Kind == drawing.SolidFill:
			resolver := &drawing.Resolver{Theme: &w.scheme}
			if c, ok := fill.Color.Resolve(resolver.Colors(drawing.Color{})); ok {
				rgb := uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B)
				return backdrop{color: blend(rgb, behind.color, c.A), unknown: behind.unknown && c.A < 255}
			}
			return backdrop{unknown: true}
		case fill.Kind == drawing.NoFill:
			return behind
		case fill.Kind != 0:
			return backdrop{unknown: true}
		}
		// The shape's style fills it where its properties do not.
		ref := shape.Child(nsWPS, "style").Child(nsA, "fillRef")
		if idx, _ := ref.Attr("", "idx"); idx != "" && idx != "0" {
			return backdrop{unknown: true}
		}
		return behind
	}
	v, ok := shape.Attr("", "fillcolor")
	if rgb, hex := parseHex(strings.TrimPrefix(strings.ToLower(v), "#")); ok && hex {
		return backdrop{color: rgb}
	}
	return behind
}

func (w *wordCheck) tableBlock(t document.Table, place wordPlace) {
	number := 0
	if !place.inBox {
		w.table++
		number = w.table
	}
	at := Location{Story: w.story, Table: number, Paragraph: place.number}
	w.tableRules(t, at, place)
	for row := range t.Rows() {
		for cell := range row.Cells() {
			inner := place
			inner.table++
			if v, ok := parseHex(string(cell.Format().Fill)); ok {
				inner.back = backdrop{color: v}
			}
			w.blocks(cell.Blocks(), inner)
		}
	}
}

func (w *wordCheck) tableRules(t document.Table, at Location, place wordPlace) {
	if place.table > 0 {
		w.add(TableNested, at, "", "the table is inside a cell of another table")
	}
	var rows []document.Row
	var widths []int
	var empty [][]bool // of each row, which grid columns hold nothing
	merged := false
	columns := 0
	for row := range t.Rows() {
		rows = append(rows, row)
		var blank []bool
		width := gridValue(row.Node().Child(nsW, "trPr"), "gridBefore", 0)
		for range width {
			blank = append(blank, false) // no cell, so nothing left empty
		}
		for cell := range row.Cells() {
			pr := cell.Node().Child(nsW, "tcPr")
			span := gridValue(pr, "gridSpan", 1)
			if span > 1 || !pr.Child(nsW, "vMerge").IsZero() || !pr.Child(nsW, "hMerge").IsZero() {
				merged = true
			}
			// A cell that continues the one above is empty by design.
			merge := pr.Child(nsW, "vMerge")
			from, _ := merge.Attr(nsW, "val")
			none := blankCell(cell.Node()) && (merge.IsZero() || from == "restart")
			for range min(span, maxColumns-len(blank)) {
				blank = append(blank, none)
			}
			width += span
		}
		width += gridValue(row.Node().Child(nsW, "trPr"), "gridAfter", 0)
		widths, empty = append(widths, width), append(empty, blank)
		columns = max(columns, len(blank))
	}
	if len(rows) == 0 {
		return
	}
	first := rows[0]
	if v := first.Direct().Header; !isOn(v) {
		w.add(TableHeaderRow, at, "", "the table has no header row", fixer{FixHeaderRow, func(string) error {
			return first.SetFormat(document.RowProperties{Header: document.Set(true)})
		}})
	}
	if merged {
		w.add(TableMergedCells, at, "", "the table has merged cells")
	} else {
		for _, width := range widths {
			if width != widths[0] {
				w.add(TableIrregularGrid, at, "", "the rows of the table differ in their number of columns")
				break
			}
		}
	}
	if blankLine(empty, columns) {
		w.add(TableBlankCells, at, "", "the table has an empty row or column")
	}
}

func isOn(v document.Opt[bool]) bool {
	on, ok := v.Get()
	return ok && on
}

// blankLine reports a whole row or column of empty cells, in a table of more
// than one row or column respectively.
func blankLine(empty [][]bool, columns int) bool {
	if len(empty) > 1 {
		for _, row := range empty {
			all := len(row) > 0
			for _, e := range row {
				all = all && e
			}
			if all {
				return true
			}
		}
	}
	if columns < 2 {
		return false
	}
	// Each row is visited once for each cell it has.
	filled := make([]bool, columns)
	present := make([]bool, columns)
	for _, row := range empty {
		for i, e := range row {
			present[i] = true
			filled[i] = filled[i] || !e
		}
	}
	for i := range filled {
		if present[i] && !filled[i] {
			return true
		}
	}
	return false
}

func gridValue(pr markup.Node, local string, def int) int {
	v, _ := pr.Child(nsW, local).Attr(nsW, "val")
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 || n > 10_000 {
		return def
	}
	return n
}

func blankCell(cell markup.Node) bool {
	for c := range cell.Descendants() {
		switch c.LocalName() {
		case "t", "instrText":
			if strings.TrimSpace(c.Text()) != "" {
				return false
			}
		case "drawing", "pict", "object", "sym", "fldSimple", "oMath", "tbl", "checkbox":
			return false
		}
	}
	return true
}

// childFill returns the fill written among the children of shape properties.
func childFill(props markup.Node) drawing.Fill {
	for c := range props.Elements() {
		if f := drawing.ParseFill(c); f.Kind != drawing.FillUnset {
			return f
		}
	}
	return drawing.Fill{}
}
