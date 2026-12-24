package odt

import (
	"iter"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/internal/dmlpicture"
	"recursiveai.org/go/onedocument/internal/vmlshape"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/odf/internal/odfchart"
	"recursiveai.org/go/onedocument/opc"
)

const (
	nsM  = "http://schemas.openxmlformats.org/officeDocument/2006/math"
	nsMC = "http://schemas.openxmlformats.org/markup-compatibility/2006"
	nsV  = "urn:schemas-microsoft-com:vml"
)

type exporter struct {
	d     *document.Document
	c     config
	loss  diag.LossReport
	fonts map[string]bool

	styles           map[string]namedStyle // by family and Word style id
	defaultStyle     string
	defaultParagraph props
	defaultText      props

	// The automatic styles of the part being written.
	auto  *pool
	lists map[*pool]map[int]bool // the list styles each part has

	regions        strings.Builder // text:changed-region elements
	changes        int
	sequences      map[string]bool
	footnotes      map[int]*document.Story
	endnotes       map[int]*document.Story
	comments       map[int]*document.Comment
	notes          [2]int
	bookmarks      map[string]string // name by id
	pictures       map[string]string // entry name by part name
	entries        []picture
	charts         odfchart.Charts
	objects        []*odfchart.Object
	tables, frames int
	nesting        int
}

type picture struct {
	name, mediaType string
	data            []byte
}

func (x *exporter) lose(code, message string) {
	x.loss.Add("odt."+code, diag.Omitted, diag.Location{}, message)
}

func (x *exporter) approximate(code, message string) {
	x.loss.Add("odt."+code, diag.Approximated, diag.Location{}, message)
}

// revision says who made the tracked change that content stands in.
type revision struct {
	kind         string // "insertion", "deletion" or "format-change"
	author, date string
}

func revisionOf(kind string, n markup.Node) revision {
	r := revision{kind: kind}
	r.author, _ = n.Attr(nsW, "author")
	date, _ := n.Attr(nsW, "date")
	if t, ok := parseDate(date); ok {
		r.date = t.Format("2006-01-02T15:04:05")
	}
	return r
}

// region records a tracked change and returns its id.
func (x *exporter) region(r revision, content string) string {
	x.changes++
	id := "ct" + strconv.Itoa(x.changes)
	date := r.date
	if date == "" {
		date = "1970-01-01T00:00:00" // the schema requires one
	}
	x.regions.WriteString(`<text:changed-region xml:id="` + id + `" text:id="` + id + `"><text:` + r.kind +
		"><office:change-info><dc:creator>" + escape(r.author) + "</dc:creator><dc:date>" + date +
		"</dc:date></office:change-info>" + content + "</text:" + r.kind + "></text:changed-region>")
	return id
}

// flow writes the block content of one story, or of a cell.
type flow struct {
	x   *exporter
	out strings.Builder

	// The open lists, outermost first; each has an open item.
	depth    int
	list     int // definition id of the open list
	num      int
	listUsed map[int]bool
	numUsed  map[int]bool

	// The paragraph being gathered. It outlives a paragraph of the document
	// whose mark is deleted.
	tokens tokens
	open   *openParagraph

	inserting struct {
		id  string
		rev revision
	}
	deleted    []string // paragraphs of the deletion being gathered
	deletion   tokens
	deletedRev revision
	deleting   bool

	fields []*field
	master string // the master page the next block switches to
	start  int    // the page number to start at there
}

type openParagraph struct {
	p     document.Paragraph
	f     document.ParagraphFormat
	named namedStyle
}

func (x *exporter) newFlow() *flow {
	return &flow{x: x, listUsed: map[int]bool{}, numUsed: map[int]bool{}}
}

func (fl *flow) blocks(blocks iter.Seq[document.Block]) error {
	for b := range blocks {
		switch v := b.(type) {
		case document.Paragraph:
			if err := fl.paragraph(v); err != nil {
				return err
			}
		case document.Table:
			fl.finish()
			fl.closeLists()
			if err := fl.table(v); err != nil {
				return err
			}
		}
	}
	return nil
}

// result completes the flow and returns its XML.
func (fl *flow) result() string {
	fl.finish()
	fl.closeLists()
	return fl.out.String()
}

func (fl *flow) closeLists() {
	for ; fl.depth > 0; fl.depth-- {
		fl.out.WriteString("</text:list-item></text:list>")
	}
}

func (x *exporter) named(family, id string) namedStyle {
	if s, ok := x.styles[family+"\x00"+id]; ok {
		return s
	}
	if family == "paragraph" {
		if s, ok := x.styles[family+"\x00"+x.defaultStyle]; ok {
			return s
		}
		return namedStyle{paragraph: x.defaultParagraph, text: x.defaultText}
	}
	return namedStyle{}
}

func markRevision(p document.Paragraph, local string) markup.Node {
	return p.Node().Child(nsW, "pPr").Child(nsW, "rPr").Child(nsW, local)
}

func (fl *flow) paragraph(p document.Paragraph) error {
	x := fl.x
	if fl.open == nil {
		f := p.Format()
		fl.open = &openParagraph{p, f, x.named("paragraph", f.StyleID)}
		fl.tokens = nil
	}
	formats := map[markup.Node]document.RunFormat{}
	for r := range p.AllRuns() {
		formats[r.Node()] = r.Format()
	}
	w := &walker{fl: fl, p: p, named: fl.open.named, formats: formats, boxes: slices.Collect(p.TextBoxes())}
	if err := w.walk(p.Node(), revision{}, 0); err != nil {
		return err
	}
	// The mark.
	if del := markRevision(p, "del"); !del.IsZero() {
		if !fl.deleting {
			fl.deleting, fl.deletedRev = true, revisionOf("deletion", del)
		}
		fl.closeInsertion()
		fl.deleted = append(fl.deleted, fl.deletedParagraph())
		return nil
	}
	fl.flushDeletion()
	if ins := markRevision(p, "ins"); !ins.IsZero() {
		fl.openInsertion(revisionOf("insertion", ins))
	} else {
		fl.closeInsertion()
	}
	for _, f := range fl.fields {
		x.endField(f, &fl.tokens)
	}
	fl.emit()
	return nil
}

// finish writes a paragraph that is still open after a deleted mark.
func (fl *flow) finish() {
	if fl.open != nil {
		fl.flushDeletion()
		fl.emit()
	}
}

func (fl *flow) deletedParagraph() string {
	s := `<text:p text:style-name="` + escape(fl.open.named.name) + `">` + fl.deletion.Encode() + "</text:p>"
	if fl.open.named.name == "" {
		s = "<text:p>" + fl.deletion.Encode() + "</text:p>"
	}
	fl.deletion = nil
	return s
}

func (fl *flow) flushDeletion() {
	if !fl.deleting {
		return
	}
	paragraphs := append(fl.deleted, fl.deletedParagraph())
	id := fl.x.region(fl.deletedRev, strings.Join(paragraphs, ""))
	fl.tokens.Markup(`<text:change text:change-id="` + id + `"/>`)
	fl.deleting, fl.deleted = false, nil
}

func (fl *flow) openInsertion(r revision) {
	if fl.inserting.id != "" && fl.inserting.rev == r {
		return
	}
	fl.closeInsertion()
	fl.inserting.id, fl.inserting.rev = fl.x.region(r, ""), r
	fl.tokens.Markup(`<text:change-start text:change-id="` + fl.inserting.id + `"/>`)
}

func (fl *flow) closeInsertion() {
	if fl.inserting.id != "" {
		fl.tokens.Markup(`<text:change-end text:change-id="` + fl.inserting.id + `"/>`)
		fl.inserting.id = ""
	}
}

// The markers a paragraph is split at.
const (
	pageBreak   = "\x00page"
	columnBreak = "\x00column"
)

// emit writes the gathered paragraph, as several where it holds page or column
// breaks, which OpenDocument has only before a paragraph.
func (fl *flow) emit() {
	o := fl.open
	fl.open = nil
	start, breakBefore := 0, ""
	for i := 0; i <= len(fl.tokens); i++ {
		brk := ""
		if i < len(fl.tokens) {
			switch fl.tokens[i].XML {
			case pageBreak:
				brk = "page"
			case columnBreak:
				brk = "column"
			default:
				continue
			}
		}
		// Nothing before a break leaves no paragraph of its own.
		if part := fl.tokens[start:i]; brk == "" || len(part) > 0 {
			fl.write(o, part.Encode(), breakBefore, start == 0)
		}
		start, breakBefore = i+1, brk
	}
	fl.tokens = nil
}

func (fl *flow) write(o *openParagraph, content, breakBefore string, first bool) {
	x := fl.x
	want := paragraphProps(o.f)
	if breakBefore != "" {
		want["fo:break-before"] = breakBefore
	}
	paragraph := differences(want, o.named.paragraph)
	tabs := tabStops(o.f.Tabs, o.f.IndentStart)
	var text props
	if content == "" {
		text = differences(x.textProps(o.p.MarkFormat()), o.named.text)
	}
	master := ""
	if fl.master != "" {
		master = ` style:master-page-name="` + fl.master + `"`
		if fl.start > 0 {
			paragraph["style:page-number"] = strconv.Itoa(fl.start)
		}
		fl.master = ""
	}
	name := o.named.name
	if len(paragraph) > 0 || tabs != "" || len(text) > 0 || master != "" {
		parent := ""
		if name != "" {
			parent = ` style:parent-style-name="` + escape(name) + `"`
		}
		name = x.auto.style("paragraph", "P", parent+master, styleXML(paragraph, tabs, text))
	}
	element, attrs := "text:p", ""
	if name != "" {
		attrs = ` text:style-name="` + escape(name) + `"`
	}
	if level := o.f.OutlineLevel; level >= 0 && level < 9 {
		element = "text:h"
		attrs += ` text:outline-level="` + strconv.Itoa(level+1) + `"`
	}
	xml := "<" + element + attrs + ">" + content + "</" + element + ">"
	if o.f.NumID > 0 {
		if list, ok := x.list(o); ok {
			// Only the first paragraph of a split one is numbered.
			if first {
				fl.item(list, max(0, min(o.f.Level, 8)))
			}
			fl.out.WriteString(xml)
			return
		}
	}
	fl.closeLists()
	fl.out.WriteString(xml)
}

// item opens the list item a numbered paragraph stands in.
func (fl *flow) item(list document.List, level int) {
	x := fl.x
	def := list.DefinitionID
	if x.lists[x.auto] == nil {
		x.lists[x.auto] = map[int]bool{}
	}
	if !x.lists[x.auto][def] {
		x.lists[x.auto][def] = true
		x.listStyle(list)
	}
	name := x.auto.prefix + "L" + strconv.Itoa(def)
	// An instance that restarts says so at its first item.
	start := ""
	if !fl.numUsed[list.ID] {
		fl.numUsed[list.ID] = true
		if v, ok := list.StartOverrides[level].Get(); ok && fl.listUsed[def] {
			start = ` text:start-value="` + strconv.Itoa(max(0, v)) + `"`
		}
	}
	if fl.depth > 0 && fl.list != def {
		fl.closeLists()
	}
	open := "<text:list-item" + start + ">"
	switch {
	case fl.depth == 0:
		continued := ""
		if fl.listUsed[def] {
			continued = ` text:continue-numbering="true"`
		}
		fl.out.WriteString(`<text:list text:style-name="` + name + `"` + continued + ">")
		for range level {
			fl.out.WriteString("<text:list-item><text:list>")
		}
		fl.out.WriteString(open)
		fl.depth = level + 1
	case level+1 > fl.depth:
		for ; fl.depth < level; fl.depth++ {
			fl.out.WriteString("<text:list><text:list-item>")
		}
		fl.out.WriteString("<text:list>" + open)
		fl.depth++
	default:
		for ; fl.depth > level+1; fl.depth-- {
			fl.out.WriteString("</text:list-item></text:list>")
		}
		fl.out.WriteString("</text:list-item>" + open)
	}
	fl.list, fl.num, fl.listUsed[def] = def, list.ID, true
}

var writtenFormats = map[string]string{
	"": "1", "decimal": "1", "lowerLetter": "a", "upperLetter": "A", "lowerRoman": "i", "upperRoman": "I", "none": "",
}

// listStyle writes the list style of a numbering definition.
func (x *exporter) listStyle(list document.List) {
	var b strings.Builder
	b.WriteString(`<text:list-style style:name="` + x.auto.prefix + "L" + strconv.Itoa(list.DefinitionID) + `">`)
	for i, level := range list.Levels {
		left, hanging := document.Twips(720*(i+1)), document.Twips(360)
		if level.Text == "" && level.Format == "" {
			continue
		}
		if v, ok := level.Paragraph.IndentStart.Get(); ok {
			left = v
		}
		if v, ok := level.Paragraph.Hanging.Get(); ok {
			hanging = v
		} else if v, ok := level.Paragraph.FirstLine.Get(); ok {
			hanging = -v
		}
		follow := map[string]string{"space": "space", "nothing": "nothing"}[level.Suffix]
		if follow == "" {
			follow = "listtab"
		}
		properties := `<style:list-level-properties text:list-level-position-and-space-mode="label-alignment">` +
			element("style:list-level-label-alignment", "text:label-followed-by", follow, "fo:margin-left", points(left),
				"fo:text-indent", points(-hanging)) + "</style:list-level-properties>"
		attrs := []string{"text:level", strconv.Itoa(i + 1)}
		name := "text:list-level-style-number"
		if level.Format == "bullet" {
			name = "text:list-level-style-bullet"
			bullet := []rune(level.Text)
			if len(bullet) == 0 {
				bullet = []rune{'•'}
			}
			attrs = append(attrs, "text:bullet-char", string(bullet[0]))
		} else {
			format, ok := writtenFormats[level.Format]
			if !ok {
				x.approximate("number-format", "a number format is written as decimal")
				format = "1"
			}
			// "%1.%2)" is a prefix, the number of levels shown and a suffix.
			prefix, suffix, shown := level.Text, "", 0
			if at := strings.IndexByte(level.Text, '%'); at >= 0 {
				end := strings.LastIndexByte(level.Text, '%')
				prefix, suffix = level.Text[:at], level.Text[min(end+2, len(level.Text)):]
				shown = strings.Count(level.Text, "%")
				if between := level.Text[at:min(end+2, len(level.Text))]; strings.Count(between, ".") != shown-1 || len(between) != 3*shown-1 {
					x.approximate("number-separators", "the numbers of a label are separated by periods")
				}
			} else {
				format = ""
			}
			attrs = append(attrs, "style:num-format", format)
			if prefix != "" {
				attrs = append(attrs, "style:num-prefix", prefix)
			}
			if suffix != "" {
				attrs = append(attrs, "style:num-suffix", suffix)
			}
			if shown > 1 {
				attrs = append(attrs, "text:display-levels", strconv.Itoa(shown))
			}
			start := level.Start
			if v, ok := list.StartOverrides[i].Get(); ok {
				start = v
			}
			if start > 0 {
				attrs = append(attrs, "text:start-value", strconv.Itoa(start))
			}
		}
		w := xw{}
		w.open(name, attrs...)
		b.WriteString(w.String() + properties + "</" + name + ">")
	}
	b.WriteString("</text:list-style>")
	x.auto.xml.WriteString(b.String())
}

// walker writes the content of one paragraph of the document.
type walker struct {
	fl      *flow
	p       document.Paragraph
	named   namedStyle
	formats map[markup.Node]document.RunFormat
	boxes   []*document.Story
}

func wAttr(n markup.Node, local string) string {
	v, _ := n.Attr(nsW, local)
	return v
}

// nsChartEx is the namespace of the newer kinds of chart.
const nsChartEx = "http://schemas.microsoft.com/office/drawing/2014/chartex"

// extended reports a chart of the newer kinds, of which only the fallback of
// its mc:AlternateContent is read.
func (x *exporter) extended(n markup.Node) {
	if !find(n, nsChartEx, "chart").IsZero() {
		x.lose("chart-types", "a chart of a kind OpenDocument does not have, such as a waterfall or a treemap, is left out")
	}
}

// alternative is the branch of mc:AlternateContent that the document model
// reads: the fallback, which needs no extension to be understood.
func alternative(n markup.Node) markup.Node {
	choice, fallback := n.Child(nsMC, "Choice"), n.Child(nsMC, "Fallback")
	if fallback.IsZero() {
		return choice
	}
	// The older form is read where it holds what the newer one does. Some
	// files leave it empty, or without the text boxes.
	empty := fallback.FirstElement().IsZero() && !find(choice, nsW, "drawing").IsZero()
	if empty || boxes(choice) > boxes(fallback) {
		return choice
	}
	return fallback
}

// boxes counts the text boxes below n, whatever their alternative.
func boxes(n markup.Node) int {
	count := 0
	for d := range n.Descendants() {
		if d.Is(nsW, "txbxContent") {
			count++
		}
	}
	return count
}

func (w *walker) walk(n markup.Node, rev revision, depth int) error {
	fl, x := w.fl, w.fl.x
	if depth > maxDepth {
		x.lose("nesting", "content nested too deeply was left out")
		return nil
	}
	for c := range n.Elements() {
		if err := x.c.stop.Step(); err != nil {
			return err
		}
		space, local := markup.Canonical(c.NamespaceURI()), c.LocalName()
		var err error
		switch {
		case space == nsM:
			if local == "oMath" || local == "oMathPara" {
				x.approximate("equations", "an equation is written as its text")
				var b strings.Builder
				for t := range c.Descendants() {
					if t.Is(nsM, "t") {
						b.WriteString(t.Text())
					}
				}
				fl.tokens.Chars("", b.String())
			}
		case space == nsMC && local == "AlternateContent":
			x.extended(c)
			err = w.walk(alternative(c), rev, depth+1)
		case space != nsW:
			err = w.walk(c, rev, depth+1)
		default:
			switch local {
			case "pPr", "rPr", "sdtPr", "sdtEndPr", "customXmlPr", "smartTagPr", "proofErr", "permStart", "permEnd":
			case "r":
				err = w.run(c, rev, depth+1)
			case "ins", "moveTo":
				if local == "moveTo" {
					x.approximate("moves", "a tracked move is written as a deletion and an insertion")
				}
				err = w.walk(c, revisionOf("insertion", c), depth+1)
			case "del", "moveFrom":
				err = w.walk(c, revisionOf("deletion", c), depth+1)
			case "hyperlink":
				href := ""
				if id, ok := c.Attr(nsR, "id"); ok {
					if rels, e := w.p.Part().Relationships(); e == nil {
						if rel, ok := rels.ByID(id); ok {
							href = rel.Target
						}
					}
				}
				if anchor := wAttr(c, "anchor"); anchor != "" {
					href += "#" + anchor
				}
				if href == "" {
					err = w.walk(c, rev, depth+1)
					break
				}
				fl.flushDeletion()
				fl.tokens.Markup(`<text:a xlink:type="simple" xlink:href="` + escape(href) + `">`)
				err = w.walk(c, rev, depth+1)
				fl.flushDeletion()
				fl.tokens.Markup("</text:a>")
			case "fldSimple":
				f := &field{}
				f.instr.WriteString(wAttr(c, "instr"))
				x.beginField(f, &fl.tokens)
				fl.fields = append(fl.fields, f)
				err = w.walk(c, rev, depth+1)
				fl.fields = fl.fields[:len(fl.fields)-1]
				x.endField(f, &fl.tokens)
			case "bookmarkStart":
				name := wAttr(c, "name")
				x.bookmarks[wAttr(c, "id")] = name
				fl.tokens.Markup(`<text:bookmark-start text:name="` + escape(name) + `"/>`)
			case "bookmarkEnd":
				if name, ok := x.bookmarks[wAttr(c, "id")]; ok {
					delete(x.bookmarks, wAttr(c, "id"))
					fl.tokens.Markup(`<text:bookmark-end text:name="` + escape(name) + `"/>`)
				}
			case "commentRangeStart":
				err = w.comment(wAttr(c, "id"), true)
			case "commentRangeEnd":
				if id, e := strconv.Atoi(wAttr(c, "id")); e == nil && x.comments[id] == nil {
					fl.tokens.Markup(`<office:annotation-end office:name="comment` + strconv.Itoa(id) + `"/>`)
				}
			default:
				err = w.walk(c, rev, depth+1)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// comment writes the annotation of a comment, once.
func (w *walker) comment(ref string, ranged bool) error {
	fl, x := w.fl, w.fl.x
	id, err := strconv.Atoi(ref)
	if err != nil || x.comments[id] == nil {
		return nil
	}
	c := x.comments[id]
	delete(x.comments, id)
	var b strings.Builder
	b.WriteString("<office:annotation")
	if ranged {
		b.WriteString(` office:name="comment` + strconv.Itoa(id) + `"`)
	}
	info := c.Info()
	b.WriteString("><dc:creator>" + escape(info.Author) + "</dc:creator>")
	if !info.Date.IsZero() {
		b.WriteString("<dc:date>" + info.Date.UTC().Format("2006-01-02T15:04:05") + "</dc:date>")
	}
	inner := x.newFlow()
	if err := x.nested(inner, c.Story().Blocks()); err != nil {
		return err
	}
	b.WriteString(inner.result() + "</office:annotation>")
	fl.tokens.Markup(b.String())
	return nil
}

// nested writes a story inside another, within a bound.
func (x *exporter) nested(fl *flow, blocks iter.Seq[document.Block]) error {
	if x.nesting >= 32 {
		x.lose("nesting", "content nested too deeply was left out")
		return nil
	}
	x.nesting++
	defer func() { x.nesting-- }()
	return fl.blocks(blocks)
}

func (w *walker) span(f document.RunFormat) string {
	x := w.fl.x
	parent, name := w.named.text, ""
	if f.StyleID != "" {
		if s, ok := x.styles["text\x00"+f.StyleID]; ok {
			parent, name = maps.Clone(parent), s.name
			if parent == nil {
				parent = props{}
			}
			maps.Copy(parent, s.text)
		}
	}
	diff := differences(x.textProps(f), parent)
	if len(diff) == 0 {
		return name
	}
	attrs := ""
	if name != "" {
		attrs = ` style:parent-style-name="` + escape(name) + `"`
	}
	return x.auto.style("text", "T", attrs, styleXML(nil, "", diff))
}

func (w *walker) run(r markup.Node, rev revision, depth int) error {
	fl, x := w.fl, w.fl.x
	change := r.Child(nsW, "rPr").Child(nsW, "rPrChange")
	span, spanned := "", false
	style := func() string {
		if !spanned {
			span, spanned = w.span(w.formats[r]), true
		}
		return span
	}
	// Where the content of the run goes: the paragraph, or the deletion being
	// gathered.
	target := func() *tokens {
		if rev.kind == "deletion" {
			if !fl.deleting {
				fl.closeInsertion()
				fl.deleting, fl.deletedRev = true, rev
			}
			return &fl.deletion
		}
		fl.flushDeletion()
		if rev.kind == "insertion" {
			fl.openInsertion(rev)
		} else {
			fl.closeInsertion()
		}
		return &fl.tokens
	}
	formatting := ""
	if !change.IsZero() && rev.kind != "deletion" {
		target()
		formatting = x.region(revisionOf("format-change", change), "")
		fl.tokens.Markup(`<text:change-start text:change-id="` + formatting + `"/>`)
	}
	text := func(s string) {
		t := target()
		// Inside a field the text is its instruction or its result.
		for _, f := range fl.fields {
			if !f.result {
				return
			}
		}
		if n := len(fl.fields); n > 0 {
			if f := fl.fields[n-1]; f.element != "" {
				if f.text.Len() == 0 {
					f.span = style()
				}
				f.text.WriteString(s)
				return
			}
		}
		if s != "" {
			t.Chars(style(), s)
		}
	}
	var content func(c markup.Node) error
	content = func(c markup.Node) error {
		space, local := markup.Canonical(c.NamespaceURI()), c.LocalName()
		if space == nsMC && local == "AlternateContent" {
			x.extended(c)
			for n := range alternative(c).Elements() {
				if err := content(n); err != nil {
					return err
				}
			}
			return nil
		}
		if space != nsW {
			return nil
		}
		switch local {
		case "t", "delText":
			text(c.Text())
		case "tab", "ptab":
			text("\t")
		case "cr":
			text("\n")
		case "br":
			switch wAttr(c, "type") {
			case "page":
				target().Markup(pageBreak)
			case "column":
				target().Markup(columnBreak)
			default:
				text("\n")
			}
		case "noBreakHyphen":
			text("\u2011")
		case "softHyphen":
			text("\u00ad")
		case "sym":
			if v, err := strconv.ParseUint(wAttr(c, "char"), 16, 32); err == nil && v <= 0x10FFFF {
				text(string(rune(v)))
			}
		case "fldChar":
			switch wAttr(c, "fldCharType") {
			case "begin":
				fl.fields = append(fl.fields, &field{})
			case "separate":
				if n := len(fl.fields); n > 0 {
					x.beginField(fl.fields[n-1], target())
				}
			case "end":
				if n := len(fl.fields); n > 0 {
					f := fl.fields[n-1]
					t := target()
					x.beginField(f, t)
					fl.fields = fl.fields[:n-1]
					x.endField(f, t)
				}
			}
		case "instrText", "delInstrText":
			if n := len(fl.fields); n > 0 && !fl.fields[n-1].result {
				fl.fields[n-1].instr.WriteString(c.Text())
			}
		case "footnoteReference", "endnoteReference":
			return w.note(c, local == "endnoteReference", target())
		case "commentReference":
			target()
			return w.comment(wAttr(c, "id"), false)
		case "drawing", "pict", "object":
			return w.drawing(c, style(), target())
		case "ruby":
			x.lose("ruby", "ruby text was left out")
			for n := range c.Child(nsW, "rubyBase").Elements() {
				for m := range n.Elements() {
					if err := content(m); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}
	for c := range r.Elements() {
		if err := content(c); err != nil {
			return err
		}
	}
	if formatting != "" {
		fl.tokens.Markup(`<text:change-end text:change-id="` + formatting + `"/>`)
	}
	return nil
}

func (w *walker) note(ref markup.Node, end bool, t *tokens) error {
	x := w.fl.x
	id, err := strconv.Atoi(wAttr(ref, "id"))
	if err != nil {
		return nil
	}
	kind, stories, i := "footnote", x.footnotes, 0
	if end {
		kind, stories, i = "endnote", x.endnotes, 1
	}
	story := stories[id]
	if story == nil {
		return nil
	}
	x.notes[i]++
	n := strconv.Itoa(x.notes[i])
	inner := x.newFlow()
	if err := x.nested(inner, story.Blocks()); err != nil {
		return err
	}
	body := inner.result()
	if body == "" {
		body = "<text:p/>"
	}
	t.Markup(`<text:note text:id="` + kind + n + `" text:note-class="` + kind + `"><text:note-citation>` + n +
		"</text:note-citation><text:note-body>" + body + "</text:note-body></text:note>")
	return nil
}

func find(n markup.Node, space, local string) markup.Node {
	for d := range n.Descendants() {
		if d.Is(space, local) {
			return d
		}
	}
	return markup.Node{}
}

func emuLength(s string) string {
	v, _ := strconv.ParseInt(s, 10, 64)
	return strconv.FormatFloat(float64(v)/12700, 'f', -1, 64) + "pt"
}

// cssSize reads a length from the style of a VML shape.
func cssSize(style, key, fallback string) string {
	for _, p := range strings.Split(style, ";") {
		if k, v, ok := strings.Cut(p, ":"); ok && strings.TrimSpace(k) == key {
			if _, ok := odf.ParseLength(strings.TrimSpace(v)); ok {
				return strings.TrimSpace(v)
			}
		}
	}
	return fallback
}

// boxCount is the number of text boxes of a drawing, those inside them not
// counted.
func boxCount(n markup.Node) int {
	count := 0
	stack := []markup.Node{n}
	for len(stack) > 0 {
		c := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch {
		case c.Is(nsW, "txbxContent"):
			count++
		case markup.Canonical(c.NamespaceURI()) == nsMC && c.LocalName() == "AlternateContent":
			stack = append(stack, alternative(c))
		default:
			for e := range c.Elements() {
				stack = append(stack, e)
			}
		}
	}
	return count
}

// drawing writes a picture or a text box as a frame.
func (w *walker) drawing(n markup.Node, span string, t *tokens) error {
	x := w.fl.x
	width, height, anchor := "72pt", "72pt", `text:anchor-type="as-char"`
	var name, title, desc string
	if shape := find(n, nsWP, "extent"); !shape.IsZero() {
		cx, _ := shape.Attr("", "cx")
		cy, _ := shape.Attr("", "cy")
		width, height = emuLength(cx), emuLength(cy)
		if pr := find(n, nsWP, "docPr"); !pr.IsZero() {
			name, _ = pr.Attr("", "name")
			title, _ = pr.Attr("", "title")
			desc, _ = pr.Attr("", "descr")
		}
		if a := find(n, nsWP, "anchor"); !a.IsZero() {
			offset := func(local string) string {
				return emuLength(a.Child(nsWP, local).Child(nsWP, "posOffset").Text())
			}
			anchor = `text:anchor-type="paragraph" svg:x="` + offset("positionH") + `" svg:y="` + offset("positionV") + `"`
		}
	} else if shape := find(n, nsV, "shape"); !shape.IsZero() {
		style, _ := shape.Attr("", "style")
		width, height = cssSize(style, "width", width), cssSize(style, "height", height)
	}
	x.frames++
	frame := func(inner string) {
		if name == "" {
			name = "Frame" + strconv.Itoa(x.frames)
		}
		s := `<draw:frame draw:name="` + escape(name+"_"+strconv.Itoa(x.frames)) + `" ` + anchor + ` svg:width="` + width +
			`" svg:height="` + height + `">` + inner
		if title != "" {
			s += "<svg:title>" + escape(title) + "</svg:title>"
		}
		if desc != "" {
			s += "<svg:desc>" + escape(desc) + "</svg:desc>"
		}
		t.Spanned(span, s+"</draw:frame>")
	}
	// The boxes come first: what they hold is theirs, not the drawing's.
	if count := min(boxCount(n), len(w.boxes)); count > 0 {
		boxes := w.boxes[:count]
		w.boxes = w.boxes[count:]
		for i, box := range boxes {
			inner := x.newFlow()
			if err := x.nested(inner, box.Blocks()); err != nil {
				return err
			}
			if i > 0 {
				x.frames++
			}
			frame("<draw:text-box>" + inner.result() + "</draw:text-box>")
		}
	}
	// The pictures of VML shapes, or of a DrawingML group.
	type shown struct {
		id            string
		linked        bool
		width, height int64
		description   string
	}
	var shapes []shown
	others := false // a shape beside them that is not written
	if n.LocalName() != "drawing" {
		content := vmlshape.Read(n)
		others = content.Others && len(content.Pictures) > 0
		for _, p := range content.Pictures {
			id, _ := p.Data.Attr(nsR, "id")
			_, byRelation := p.Data.Attr(nsR, "href")
			shapes = append(shapes, shown{id, id == "" && byRelation, p.Width, p.Height, p.Description})
		}
	} else {
		content := dmlpicture.Read(n)
		others = content.Others && len(content.Pictures) > 0
		for _, p := range content.Pictures {
			id, _ := p.Blip.Attr(nsR, "embed")
			linked := false
			if id == "" {
				_, linked = p.Blip.Attr(nsR, "link")
			}
			shapes = append(shapes, shown{id, linked, p.Width, p.Height, p.Description})
		}
	}
	boxed := boxCount(n) > 0
	if boxed && len(shapes) == 0 {
		return nil
	}
	if reference := find(n, nsC, "chart"); !reference.IsZero() {
		id, _ := reference.Attr(nsR, "id")
		if object := x.chart(w.p.Part(), id, width, height); object != "" {
			frame(object)
		}
		return nil
	}
	if n.LocalName() == "object" {
		x.lose("ole-objects", "an embedded object keeps only its preview picture")
	}
	// show writes the frame of the picture a relationship names.
	show := func(id string, linked bool) error {
		entry := ""
		if id != "" {
			rels, err := w.p.Part().Relationships()
			if err != nil {
				return err
			}
			if rel, ok := rels.ByID(id); ok {
				if rel.External {
					linked = true
				} else if part := rels.Part(rel); part != nil {
					if entry, err = x.picture(part); err != nil {
						return err
					}
				}
			}
		}
		switch {
		case entry != "":
			frame(`<draw:image xlink:href="` + entry + `" xlink:type="simple" xlink:show="embed" xlink:actuate="onLoad"/>`)
		case linked:
			x.lose("linked-images", "a linked picture was left out")
		case n.LocalName() != "object":
			x.lose("shapes", "a drawing that is not a picture or a text box was left out")
		}
		return nil
	}
	if others {
		x.lose("shapes", "a drawing that is not a picture or a text box was left out")
	}
	for i, p := range shapes {
		if i > 0 || boxed {
			x.frames++
		}
		if p.width > 0 && p.height > 0 {
			width, height = emuLength(strconv.FormatInt(p.width, 10)), emuLength(strconv.FormatInt(p.height, 10))
		}
		desc = p.description
		if err := show(p.id, p.linked); err != nil {
			return err
		}
	}
	if len(shapes) > 0 {
		return nil
	}
	id, linked := "", false
	if blip := find(n, nsA, "blip"); !blip.IsZero() {
		if id, _ = blip.Attr(nsR, "embed"); id == "" {
			_, linked = blip.Attr(nsR, "link")
		}
	}
	return show(id, linked)
}

// chart writes a chart of a part as a chart object and returns the element
// that shows it, "" when it has no counterpart.
func (x *exporter) chart(host *opc.Part, id, width, height string) string {
	x.charts.Package = x.d.Package()
	c := x.charts.Of(host, id)
	if c == nil {
		x.lose("charts", "a chart that cannot be read is left out")
		return ""
	}
	points := func(s string) float64 {
		v, _ := odf.ParseLength(s)
		return v
	}
	o, losses := odfchart.Write(c, odfchart.Options{Width: points(width), Height: points(height)})
	for _, l := range losses {
		x.lose(l.Code, l.Message)
	}
	if o == nil {
		return ""
	}
	x.objects = append(x.objects, o)
	return odfchart.Reference(len(x.objects), o)
}

func (x *exporter) picture(part *opc.Part) (string, error) {
	if name, ok := x.pictures[part.Name()]; ok {
		return name, nil
	}
	data, err := part.Data()
	if err != nil {
		return "", err
	}
	ext := strings.ToLower(path.Ext(part.Name()))
	if !slices.Contains([]string{".png", ".jpg", ".jpeg", ".gif", ".bmp", ".tif", ".tiff", ".emf", ".wmf", ".svg"}, ext) {
		ext = ".bin"
	}
	name := "Pictures/image" + strconv.Itoa(len(x.entries)+1) + ext
	x.pictures[part.Name()] = name
	x.entries = append(x.entries, picture{name, part.ContentType(), data})
	return name, nil
}

func (fl *flow) table(t document.Table) error {
	x := fl.x
	x.tables++
	number := strconv.Itoa(x.tables)
	tf := t.Format()
	grid := t.Grid()
	logical := t.Logical()
	cells := map[[2]int]document.LogicalCell{}
	covered := map[[2]int]bool{}
	columns, rows := len(grid), logical.Rows()
	for c := range logical.Cells() {
		cells[[2]int{c.Row, c.Column}] = c
		columns = max(columns, c.Column+c.Columns)
		for i := range c.Rows {
			for j := range c.Columns {
				covered[[2]int{c.Row + i, c.Column + j}] = true
			}
		}
	}
	if rows == 0 || columns == 0 {
		return nil
	}
	total := document.Twips(0)
	for _, w := range grid {
		total += w
	}
	tableProps := ""
	if total > 0 {
		tableProps = ` style:width="` + points(total) + `"`
	}
	align := map[string]string{"left": "left", "start": "left", "center": "center", "right": "right", "end": "right"}[tf.Alignment.String()]
	if align == "" {
		align = "left"
	}
	tableProps += ` table:align="` + align + `"`
	if tf.Indent != 0 && align == "left" {
		tableProps += ` fo:margin-left="` + points(tf.Indent) + `"`
	}
	master := ""
	if fl.master != "" {
		master, fl.master = ` style:master-page-name="`+fl.master+`"`, ""
	}
	style := x.auto.style("table", "Ta", master, "<style:table-properties"+tableProps+"/>")
	w := &fl.out
	w.WriteString(`<table:table table:name="Table` + number + `" table:style-name="` + style + `">`)
	for i := range columns {
		width := document.Twips(0)
		if i < len(grid) {
			width = grid[i]
		}
		column := ""
		if width > 0 {
			column = ` table:style-name="` + x.auto.style("table-column", "Co", "",
				`<style:table-column-properties style:column-width="`+points(width)+`"/>`) + `"`
		}
		w.WriteString("<table:table-column" + column + "/>")
	}
	direct := slices.Collect(t.Rows())
	header := true
	inHeader := false
	for r := range rows {
		var rp document.RowProperties
		if r < len(direct) {
			rp = direct[r].Direct()
		}
		header = header && rp.Header.Or(false)
		if header && !inHeader {
			w.WriteString("<table:table-header-rows>")
			inHeader = true
		} else if !header && inHeader {
			w.WriteString("</table:table-header-rows>")
			inHeader = false
		}
		rowProps := ""
		if h, ok := rp.Height.Get(); ok && h > 0 {
			key := "style:min-row-height"
			if rp.ExactHeight.Or(false) {
				key = "style:row-height"
			}
			rowProps = " " + key + `="` + points(h) + `"`
		}
		if rp.CantSplit.Or(false) {
			rowProps += ` fo:keep-together="always"`
		}
		rowStyle := ""
		if rowProps != "" {
			rowStyle = ` table:style-name="` + x.auto.style("table-row", "Ro", "", "<style:table-row-properties"+rowProps+"/>") + `"`
		}
		w.WriteString("<table:table-row" + rowStyle + ">")
		for c := range columns {
			cell, ok := cells[[2]int{r, c}]
			switch {
			case ok:
				if err := x.cell(w, cell); err != nil {
					return err
				}
			case covered[[2]int{r, c}]:
				w.WriteString("<table:covered-table-cell/>")
			default:
				w.WriteString("<table:table-cell/>")
			}
		}
		w.WriteString("</table:table-row>")
	}
	if inHeader {
		w.WriteString("</table:table-header-rows>")
	}
	w.WriteString("</table:table>")
	return nil
}

func (x *exporter) cell(w *strings.Builder, c document.LogicalCell) error {
	f := c.Format()
	p := props{}
	for side, b := range map[string]document.Border{"top": f.BorderTop, "left": f.BorderLeft, "bottom": f.BorderBottom, "right": f.BorderRight} {
		if b.Visible() {
			p["fo:border-"+side] = borderValue(b)
		}
	}
	for side, m := range map[string]document.Twips{"top": f.MarginTop, "left": f.MarginLeft, "bottom": f.MarginBottom, "right": f.MarginRight} {
		p["fo:padding-"+side] = points(m)
	}
	if fill, ok := hexColour(f.Fill); ok {
		p["fo:background-color"] = fill
	}
	switch f.VerticalAlign {
	case "center":
		p["style:vertical-align"] = "middle"
	case "bottom":
		p["style:vertical-align"] = "bottom"
	}
	var b strings.Builder
	b.WriteString("<style:table-cell-properties")
	p.attrs(&b)
	b.WriteString("/>")
	w.WriteString(`<table:table-cell table:style-name="` + x.auto.style("table-cell", "Ce", "", b.String()) + `"`)
	if c.Columns > 1 {
		w.WriteString(` table:number-columns-spanned="` + strconv.Itoa(c.Columns) + `"`)
	}
	if c.Rows > 1 {
		w.WriteString(` table:number-rows-spanned="` + strconv.Itoa(c.Rows) + `"`)
	}
	w.WriteString(">")
	inner := x.newFlow()
	if err := x.nested(inner, c.Blocks()); err != nil {
		return err
	}
	w.WriteString(inner.result() + "</table:table-cell>")
	return nil
}

// masterPage writes the page layout and master page of a section.
func (x *exporter) masterPage(s *document.Section, name, layout string, styles *pool) (string, string, error) {
	setup := s.Setup()
	evenAndOdd := x.d.EvenAndOddHeaders()
	var headers strings.Builder
	present := map[string]bool{}
	for _, kind := range []string{"header", "footer"} {
		get := s.Header
		if kind == "footer" {
			get = s.Footer
		}
		content := func(t document.HeaderType, used bool) (string, error) {
			story, ok := get(t)
			if !used || !ok {
				return "", nil
			}
			fl := x.newFlow()
			if err := fl.blocks(story.Blocks()); err != nil {
				return "", err
			}
			return fl.result(), nil
		}
		main, err := content(document.DefaultHeader, true)
		if err != nil {
			return "", "", err
		}
		even, err := content(document.EvenHeader, evenAndOdd)
		if err != nil {
			return "", "", err
		}
		first, err := content(document.FirstHeader, setup.TitlePage)
		if err != nil {
			return "", "", err
		}
		// A first or even page with nothing of its own is blank in Word, and
		// takes the main header in OpenDocument unless one is given.
		_, hasEven := get(document.EvenHeader)
		_, hasFirst := get(document.FirstHeader)
		_, hasMain := get(document.DefaultHeader)
		if !hasMain && !(setup.TitlePage && hasFirst) && !(evenAndOdd && hasEven) {
			continue
		}
		present[kind] = true
		write := func(suffix, content string) {
			if content == "" {
				content = "<text:p/>"
			}
			headers.WriteString("<style:" + kind + suffix + ">" + content + "</style:" + kind + suffix + ">")
		}
		write("", main)
		if evenAndOdd {
			write("-left", even)
		}
		if setup.TitlePage {
			write("-first", first)
		}
	}
	m := setup.Margins
	p := props{
		"fo:page-width": points(setup.Width), "fo:page-height": points(setup.Height),
		"style:print-orientation": choose(setup.Landscape, "landscape", "portrait"),
		"fo:margin-left":          points(m.Left + m.Gutter), "fo:margin-right": points(m.Right),
		"style:writing-mode": choose(setup.RightToLeft, "rl-tb", "lr-tb"),
	}
	if format, ok := writtenFormats[setup.PageNumberFormat]; ok && format != "" {
		p["style:num-format"] = format
	}
	var sides strings.Builder
	band := func(kind, gap string, margin, distance document.Twips) document.Twips {
		margin = max(margin, -margin)
		if !present[kind] {
			return margin
		}
		distance = min(distance, margin)
		sides.WriteString("<style:" + kind + `-style><style:header-footer-properties fo:min-height="` + points(margin-distance) +
			`" ` + gap + `="0pt"/></style:` + kind + "-style>")
		return distance
	}
	p["fo:margin-top"] = points(band("header", "fo:margin-bottom", m.Top, m.Header))
	p["fo:margin-bottom"] = points(band("footer", "fo:margin-top", m.Bottom, m.Footer))
	columns := ""
	if setup.Columns > 1 {
		if len(setup.Unequal) > 0 {
			x.approximate("column-widths", "columns are written with equal widths")
		}
		columns = `<style:columns fo:column-count="` + strconv.Itoa(setup.Columns) + `" fo:column-gap="` + points(setup.ColumnSpace) + `"/>`
	}
	var b strings.Builder
	b.WriteString(`<style:page-layout style:name="` + layout + `"><style:page-layout-properties`)
	p.attrs(&b)
	b.WriteString(">" + columns + "</style:page-layout-properties>" + sides.String() + "</style:page-layout>")
	master := `<style:master-page style:name="` + name + `" style:page-layout-name="` + layout + `">` + headers.String() + "</style:master-page>"
	return b.String(), master, nil
}

func export(d *document.Document, c config) (*odf.Package, *diag.LossReport, error) {
	if err := c.protect(d.Encryption()); err != nil {
		return nil, nil, err
	}
	media := odf.MediaText
	switch c.format {
	case format.Unknown, format.ODT:
	case format.OTT:
		media = odf.MediaTextTemplate
	case format.FODT:
		if c.password != "" {
			return nil, nil, diag.NewError(diag.ErrInvalid, "odt.flat-password", diag.Location{},
				"a flat document cannot be encrypted")
		}
	default:
		return nil, nil, diag.NewError(diag.ErrInvalid, "odt.format", diag.Location{},
			"not an OpenDocument text format: "+c.format.String())
	}
	x := &exporter{
		d: d, c: c, fonts: map[string]bool{}, styles: map[string]namedStyle{}, lists: map[*pool]map[int]bool{},
		sequences: map[string]bool{}, footnotes: map[int]*document.Story{}, endnotes: map[int]*document.Story{},
		comments: map[int]*document.Comment{}, bookmarks: map[string]string{}, pictures: map[string]string{},
	}
	sections, err := d.Sections()
	if err != nil {
		return nil, nil, err
	}
	controls, err := d.ContentControls()
	if err != nil {
		return nil, nil, err
	}
	if len(controls) > 0 {
		x.lose("content-controls", "content controls are written as their content")
	}
	for _, s := range d.Footnotes() {
		x.footnotes[s.ID()] = s
	}
	for _, s := range d.Endnotes() {
		x.endnotes[s.ID()] = s
	}
	for _, cm := range d.Comments() {
		x.comments[cm.ID()] = cm
	}
	named := x.namedStyles()

	// Headers come first: their automatic styles belong to styles.xml.
	masterPool := newPool("M")
	var layouts, masters strings.Builder
	names := make([]string, len(sections))
	var previous string
	for i, s := range sections {
		name, layout := "Standard", "pm1"
		if i > 0 {
			name, layout = "Section"+strconv.Itoa(i+1), "pm"+strconv.Itoa(i+1)
		}
		x.auto = masterPool
		pl, mp, err := x.masterPage(s, name, layout, masterPool)
		if err != nil {
			return nil, nil, err
		}
		// A continuous break that changes nothing needs no new page.
		_, body, _ := strings.Cut(mp, `style:page-layout-name="`+layout+`"`)
		same := strings.Replace(pl, `"`+layout+`"`, `""`, 1) + body
		setup := s.Setup()
		if i > 0 && setup.Type == document.Continuous {
			x.approximate("continuous-sections", "a continuous section break has no counterpart")
			if same == previous {
				continue
			}
		}
		previous, names[i] = same, name
		layouts.WriteString(pl)
		masters.WriteString(mp)
	}

	x.auto = newPool("")
	body := x.newFlow()
	for i, s := range sections {
		if i > 0 && names[i] != "" {
			body.finish()
			body.closeLists()
			body.master = names[i]
		}
		if start, ok := s.Setup().PageNumberStart.Get(); ok {
			body.master, body.start = names[i], start
			if names[i] == "" {
				body.start = 0
				x.approximate("page-numbering", "a restart of page numbers was left out")
			}
		} else {
			body.start = 0
		}
		if err := body.blocks(s.Blocks()); err != nil {
			return nil, nil, err
		}
	}
	text := body.result()

	var decls strings.Builder
	if x.changes > 0 {
		decls.WriteString("<text:tracked-changes>" + x.regions.String() + "</text:tracked-changes>")
	}
	if len(x.sequences) > 0 {
		decls.WriteString("<text:sequence-decls>")
		for _, name := range slices.Sorted(maps.Keys(x.sequences)) {
			decls.WriteString(`<text:sequence-decl text:display-outline-level="0" text:name="` + escape(name) + `"/>`)
		}
		decls.WriteString("</text:sequence-decls>")
	}
	var faces strings.Builder
	faces.WriteString("<office:font-face-decls>")
	for _, f := range slices.Sorted(maps.Keys(x.fonts)) {
		faces.WriteString(element("style:font-face", "style:name", f, "svg:font-family", f))
	}
	faces.WriteString("</office:font-face-decls>")
	part := func(root, inner string) []byte {
		return []byte(`<?xml version="1.0" encoding="UTF-8"?>` + "\n<office:" + root + odf.Declarations() +
			` office:version="1.3">` + faces.String() + inner + "</office:" + root + ">")
	}

	p, err := odf.New(media, odf.WithLimits(c.lim))
	if err != nil {
		return nil, nil, err
	}
	content := "<office:automatic-styles>" + x.auto.xml.String() + "</office:automatic-styles><office:body><office:text>" +
		decls.String() + text + "</office:text></office:body>"
	if err := p.Set(odf.ContentPart, "text/xml", part("document-content", content)); err != nil {
		return nil, nil, err
	}
	styles := "<office:styles>" + named + "</office:styles><office:automatic-styles>" + layouts.String() + masterPool.xml.String() +
		"</office:automatic-styles><office:master-styles>" + masters.String() + "</office:master-styles>"
	if err := p.Set(odf.StylesPart, "text/xml", part("document-styles", styles)); err != nil {
		return nil, nil, err
	}
	for i, o := range x.objects {
		if err := odfchart.Store(p, i+1, o); err != nil {
			return nil, nil, err
		}
	}
	for _, f := range x.entries {
		if err := p.Set(f.name, f.mediaType, f.data); err != nil {
			return nil, nil, err
		}
	}
	if err := x.metadata(p); err != nil {
		return nil, nil, err
	}
	if c.password != "" {
		if err := p.SetPassword(c.password, c.encryption...); err != nil {
			return nil, nil, err
		}
	}
	return p, &x.loss, nil
}

// metadata copies the properties of the document to meta.xml.
func (x *exporter) metadata(p *odf.Package) error {
	props, err := x.d.Properties()
	if err != nil {
		return err
	}
	get := func(f docprops.Field) string {
		v, _ := props.Get(f)
		return v
	}
	m := odf.Metadata{
		Title: get(docprops.Title), Subject: get(docprops.Subject), Description: get(docprops.Description),
		InitialCreator: get(docprops.Creator), Creator: get(docprops.LastModifiedBy), Language: get(docprops.Language),
		Generator: get(docprops.Application),
	}
	for _, k := range strings.FieldsFunc(get(docprops.Keywords), func(r rune) bool { return r == ',' || r == ';' }) {
		if k = strings.TrimSpace(k); k != "" {
			m.Keywords = append(m.Keywords, k)
		}
	}
	date := func(f docprops.Field) string {
		if t, ok := props.Time(f); ok {
			return t.UTC().Format("2006-01-02T15:04:05Z")
		}
		return ""
	}
	m.Created, m.Modified = date(docprops.Created), date(docprops.Modified)
	for name := range props.CustomNames() {
		value, ok := props.Custom(name)
		if !ok {
			continue
		}
		u := odf.UserProperty{Name: name}
		switch v := value.(type) {
		case bool:
			u.Type, u.Value = "boolean", strconv.FormatBool(v)
		case int64:
			u.Type, u.Value = "float", strconv.FormatInt(v, 10)
		case float64:
			u.Type, u.Value = "float", strconv.FormatFloat(v, 'g', -1, 64)
		case time.Time:
			u.Type, u.Value = "date", v.UTC().Format("2006-01-02T15:04:05Z")
		case string:
			u.Value = v
		}
		m.UserDefined = append(m.UserDefined, u)
	}
	return p.SetMetadata(m)
}

// list is the list a numbered paragraph belongs to. A document without a
// numbering part defines none, yet its paragraphs are numbered at the first
// level: that implied list is written as their labels show it, shared by every
// list id so that the numbers count on.
func (x *exporter) list(o *openParagraph) (document.List, bool) {
	if list, ok := x.d.Numbering().List(o.f.NumID); ok {
		return list, true
	}
	label, ok := o.p.ListLabel()
	if !ok || label.Level != 0 {
		return document.List{}, false
	}
	list := document.List{ID: o.f.NumID, DefinitionID: -1}
	list.Levels[0] = document.ListLevel{Start: 1, Format: "decimal", Text: "%1.",
		Paragraph: document.ParagraphProperties{IndentStart: document.Set(document.Twips(720)), Hanging: document.Set(document.Twips(720))}}
	return list, true
}
