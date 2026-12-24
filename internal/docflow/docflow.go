// Package docflow reads a word-processing document as the block tree of
// package flow.
package docflow

import (
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/internal/stop"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/dmlpicture"
	"recursiveai.org/go/onedocument/internal/flow"
	"recursiveai.org/go/onedocument/internal/imagehead"
	"recursiveai.org/go/onedocument/internal/vmlshape"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// maxDepth is the deepest tables and text boxes are followed, counted together.
const maxDepth = 16

type converter struct {
	stop   *stop.Check
	d      *document.Document
	out    *flow.Document
	loss   *diag.LossReport
	format string // the prefix of loss codes
	hidden bool

	styles  map[string]styleKind
	marks   map[document.Paragraph][]string
	stories map[[2]int]*document.Story // footnotes and endnotes by kind and id
	noted   map[[2]int]int             // their index in out.Notes
	pending []*document.Story          // the stories of out.Notes, in order
	fields  []*field
	link    *flow.Link // the last link made, shared by runs with the same target
	err     error
	// The pictures read, each once however often it is shown: a part of a
	// file is expanded anew by every read.
	data map[*opc.Part][]byte
}

type field struct {
	code   strings.Builder
	result bool
	link   *flow.Link
}

type styleKind struct {
	heading     int
	code, quote bool
	list        bool // a style for further paragraphs of list items
}

// Convert reads the body and the notes of d. Losses are named format+".name".
func Convert(d *document.Document, format string, hidden bool, loss *diag.LossReport, check *stop.Check) (*flow.Document, error) {
	c := &converter{d: d, stop: check, out: &flow.Document{}, loss: loss, format: format, hidden: hidden, styles: map[string]styleKind{},
		marks: map[document.Paragraph][]string{}, stories: map[[2]int]*document.Story{}, noted: map[[2]int]int{}}
	sections, err := d.Sections()
	if err != nil {
		return nil, err
	}
	if err := c.collect(sections); err != nil {
		return nil, err
	}
	for i, s := range sections {
		if i > 0 && s.Setup().Type != document.Continuous {
			c.out.Blocks = append(c.out.Blocks, &flow.Block{Kind: flow.PageBreak})
		}
		c.blocks(&c.out.Blocks, s.Blocks(), 0)
	}
	// Notes may refer to further notes, which join the end of the list.
	for i := 0; i < len(c.pending) && i < 100_000; i++ {
		c.fields = nil
		var list []*flow.Block
		c.blocks(&list, c.pending[i].Blocks(), 0)
		trimNote(list)
		c.out.Notes[i].Blocks = list
	}
	return c.out, c.err
}

// holds reports a story with something to see: text or a drawing.
func holds(s *document.Story) bool {
	if strings.TrimSpace(s.Text()) != "" {
		return true
	}
	for n := range s.Node().Descendants() {
		if name := n.LocalName(); name == "drawing" || name == "pict" || name == "object" {
			return true
		}
	}
	return false
}

// trimNote drops the space Word writes between a note's number and its text.
func trimNote(list []*flow.Block) {
	if len(list) == 0 || list[0].Kind != flow.Paragraph {
		return
	}
	for _, in := range list[0].Inlines {
		if in.Kind == flow.Text {
			in.Text = strings.TrimLeft(in.Text, " \t")
			if in.Text != "" {
				return
			}
		}
	}
}

func (c *converter) lose(name string, kind diag.LossKind, message string) {
	c.loss.Add(c.format+"."+name, kind, diag.Location{}, message)
}

func (c *converter) collect(sections []*document.Section) error {
	_, run := c.d.Styles().Defaults()
	if s, ok := c.d.Styles().Default(document.ParagraphStyle); ok {
		p := s.RunProperties()
		if v, ok := p.ASCII.Name.Get(); ok {
			run.ASCII.Name = document.Set(v)
		}
		if v, ok := p.Size.Get(); ok {
			run.Size = document.Set(v)
		}
		if v, ok := p.Language.Get(); ok {
			run.Language = document.Set(v)
		}
	}
	if v, ok := run.ASCII.Name.Get(); ok {
		c.out.Font = v
	}
	if v, ok := run.Size.Get(); ok {
		c.out.Size = int(v)
	}
	if v, ok := run.Language.Get(); ok {
		c.out.Lang = v
	}
	p, err := c.d.Properties()
	if err != nil {
		return err
	}
	c.out.Title, _ = p.Get(docprops.Title)
	c.out.Author, _ = p.Get(docprops.Creator)
	c.out.Subject, _ = p.Get(docprops.Subject)
	c.out.Keywords, _ = p.Get(docprops.Keywords)
	c.out.Description, _ = p.Get(docprops.Description)

	bookmarks, err := c.d.Bookmarks()
	if err != nil {
		return err
	}
	for _, b := range bookmarks {
		if from, _, ok := b.Range(); ok && b.Name != "_GoBack" {
			c.marks[from.Paragraph] = append(c.marks[from.Paragraph], b.Name)
		}
	}
	for k, list := range [2][]*document.Story{c.d.Footnotes(), c.d.Endnotes()} {
		for _, s := range list {
			c.stories[[2]int{k, s.ID()}] = s
		}
	}
	if len(c.d.Comments()) > 0 {
		c.lose("comments", diag.Omitted, "comments are not written")
	}
	revisions, err := c.d.Revisions()
	if err != nil {
		return err
	}
	if len(revisions) > 0 {
		c.lose("revisions", diag.Approximated, "tracked changes are written as accepted")
	}
	for _, s := range sections {
		for _, t := range []document.HeaderType{0, 1, 2} {
			header, ok1 := s.OwnHeader(t)
			footer, ok2 := s.OwnFooter(t)
			if ok1 && holds(header) || ok2 && holds(footer) {
				c.lose("headers-footers", diag.Omitted, "headers and footers are not written")
				return nil
			}
		}
	}
	return nil
}

func (c *converter) blocks(dst *[]*flow.Block, blocks func(func(document.Block) bool), depth int) {
	var listIndent document.Twips // the indent of the list item just before
	var item *flow.Item
	for b := range blocks {
		if c.stop.Stopped() {
			return
		}
		switch v := b.(type) {
		case document.Paragraph:
			f := v.Format()
			made := c.paragraph(dst, v, depth)
			switch {
			case made == nil:
			case made.List != nil:
				item, listIndent = made.List, f.IndentStart
			case item != nil && c.style(f.StyleID).list && f.IndentStart == listIndent && listIndent > 0:
				cont := *item
				cont.Continued, cont.Task = true, 0
				made.List, made.Style = &cont, ""
			default:
				item = nil
			}
		case document.Table:
			item = nil
			if depth >= maxDepth {
				c.lose("table-depth", diag.Omitted, "tables nested too deeply are left out")
				continue
			}
			if t := c.table(v, depth+1); t != nil {
				*dst = append(*dst, &flow.Block{Kind: flow.Table, Table: t})
			}
		}
	}
}

func (c *converter) style(id string) styleKind {
	if k, ok := c.styles[id]; ok {
		return k
	}
	var k styleKind
	next := id
	for range 20 {
		s, ok := c.d.Styles().ByID(next)
		if !ok {
			break
		}
		name := strings.ToLower(s.Name)
		if n, ok := strings.CutPrefix(name, "heading "); ok && k.heading == 0 {
			if level, err := strconv.Atoi(n); err == nil && level >= 1 && level <= 9 {
				k.heading = min(level, 6)
			}
		}
		switch name {
		case "source code", "html preformatted", "macro":
			k.code = true
		case "quote", "intense quote", "block text":
			k.quote = true
		case "list paragraph", "list continue":
			k.list = true
		}
		next = s.BasedOn
	}
	c.styles[id] = k
	return k
}

func hex(c document.Color) string {
	if _, _, _, ok := c.RGB(); ok {
		return string(c)
	}
	return ""
}

func border(b document.Border) flow.Border {
	if !b.Visible() {
		return flow.Border{}
	}
	out := flow.Border{Width: max(int(b.Width), 4)}
	out.Color = hex(b.Color.Value)
	return out
}

func props(f document.ParagraphFormat) flow.Props {
	p := flow.Props{IndentLeft: int(f.IndentStart), IndentRight: int(f.IndentEnd), FirstLine: int(f.FirstLineIndent),
		RTL: f.RightToLeft, PageBreakBefore: f.PageBreakBefore, Fill: hex(f.Fill),
		BorderTop: border(f.BorderTop), BorderLeft: border(f.BorderLeft), BorderBottom: border(f.BorderBottom),
		BorderRight: border(f.BorderRight)}
	end := "right"
	if f.RightToLeft {
		end = "left"
		p.IndentLeft, p.IndentRight = p.IndentRight, p.IndentLeft
	}
	switch f.Alignment {
	case document.AlignStart:
	case document.AlignEnd:
		p.Align = end
	case document.AlignCenter:
		p.Align = "center"
	default:
		p.Align = "justify"
	}
	if f.LineSpacing.Rule == document.LineMultiple && f.LineSpacing.Value != 240 {
		p.Line = int(f.LineSpacing.Value)
	}
	return p
}

// paragraph appends the blocks of one paragraph, more than one where a page
// break splits it, and returns the first.
func (c *converter) paragraph(dst *[]*flow.Block, p document.Paragraph, depth int) *flow.Block {
	f := p.Format()
	kind := c.style(f.StyleID)
	block := &flow.Block{Kind: flow.Paragraph, Heading: kind.heading, Code: kind.code, Props: props(f)}
	if s, ok := c.d.Styles().Default(document.ParagraphStyle); !ok || s.ID != f.StyleID {
		block.Style = f.StyleID
	}
	if kind.quote {
		block.Quote = max(1, int(f.IndentStart)/720)
	}
	for _, name := range c.marks[p] {
		block.Inlines = append(block.Inlines, &flow.Inline{Kind: flow.Anchor, Text: name})
	}
	if l, ok := p.ListLabel(); ok && l.Format != "none" && l.Text != "" {
		if kind.heading > 0 {
			block.AddText(l.Text+" ", flow.Format{}, nil)
		} else {
			block.List = listItem(l)
		}
	}
	first := block
	added := 0
	emit := func() {
		*dst = append(*dst, block)
		added++
	}
	// shown records whether the paragraph holds anything, hidden or not.
	sawHidden := false
	var (
		lastRun document.Run
		format  flow.Format
		skip    bool
		runLink *flow.Link
		boxes   []*document.Story
	)
	for r, it := range p.Items() {
		if r.IsZero() {
			if it.Kind == document.MathItem || it.Kind == 0 {
				c.math(block, it.Node())
			}
			continue
		}
		if r != lastRun {
			lastRun = r
			format, skip = c.runFormat(r)
			runLink = c.runLink(r, p)
		}
		switch it.Kind {
		case document.FieldBeginItem:
			if len(c.fields) < 100 {
				c.fields = append(c.fields, &field{})
			}
			continue
		case document.FieldInstructionItem:
			if n := len(c.fields); n > 0 && !c.fields[n-1].result && c.fields[n-1].code.Len() < 1<<16 {
				c.fields[n-1].code.WriteString(it.Text)
			}
			continue
		case document.FieldSeparateItem:
			if n := len(c.fields); n > 0 {
				c.fields[n-1].result = true
				c.fields[n-1].link = fieldLink(c.fields[n-1].code.String())
			}
			continue
		case document.FieldEndItem:
			if n := len(c.fields); n > 0 {
				c.fields = c.fields[:n-1]
			}
			continue
		}
		if skip {
			sawHidden = true
			continue
		}
		link := runLink
		for i := len(c.fields) - 1; i >= 0 && link == nil; i-- {
			link = c.fields[i].link
		}
		switch it.Kind {
		case document.TextItem:
			block.AddText(it.Text, format, link)
		case document.TabItem, document.PositionalTabItem:
			block.AddText("\t", format, link)
		case document.NoBreakHyphenItem:
			block.AddText("\u2011", format, link)
		case document.SoftHyphenItem:
			block.AddText("\u00ad", format, link)
		case document.SymbolItem:
			block.AddText(it.Text, format, link)
		case document.LineBreakItem, document.ColumnBreakItem:
			block.Inlines = append(block.Inlines, &flow.Inline{Kind: flow.Break, Format: format, Link: link})
		case document.PageBreakItem:
			if !block.Empty() {
				emit()
			}
			*dst = append(*dst, &flow.Block{Kind: flow.PageBreak})
			next := *block
			next.Inlines, next.List = nil, nil
			block = &next
		case document.DrawingItem:
			for _, img := range c.drawing(it, &boxes) {
				block.Inlines = append(block.Inlines, &flow.Inline{Kind: flow.Picture, Format: format, Link: link, Image: img})
			}
		case document.VMLItem:
			for _, img := range c.vml(it, &boxes) {
				block.Inlines = append(block.Inlines, &flow.Inline{Kind: flow.Picture, Format: format, Link: link, Image: img})
			}
		case document.FootnoteReferenceItem, document.EndnoteReferenceItem:
			k := 0
			if it.Kind == document.EndnoteReferenceItem {
				k = 1
			}
			key := [2]int{k, it.ID()}
			story := c.stories[key]
			if story == nil {
				continue
			}
			i, ok := c.noted[key]
			if !ok {
				i = len(c.out.Notes)
				c.noted[key] = i
				c.out.Notes = append(c.out.Notes, &flow.Note{Endnote: k == 1})
				c.pending = append(c.pending, story)
			}
			block.Inlines = append(block.Inlines, &flow.Inline{Kind: flow.NoteRef, Format: format, Note: i})
		case document.MathItem:
			c.math(block, it.Node())
		}
	}
	if sawHidden {
		c.lose("hidden", diag.Omitted, "hidden text is not written")
		if block.Empty() && added == 0 {
			first = nil
		}
	}
	if first != nil && (added == 0 || !block.Empty()) {
		emit()
	}
	// The text of the boxes anchored here follows the paragraph.
	for _, story := range boxes {
		if depth >= maxDepth {
			c.lose("text-box-depth", diag.Omitted, "the text of text boxes nested too deeply is left out")
			break
		}
		c.lose("text-boxes", diag.Approximated, "the text of a text box follows the paragraph it is anchored in")
		// A field of the box's text ends in the box, and none around it
		// reaches into it.
		fields := c.fields
		c.fields = nil
		c.blocks(dst, story.Blocks(), depth+1)
		c.fields = fields
	}
	return first
}

// vml is the pictures of a VML shape, group or embedded object; it collects
// the text boxes and reports what is not written.
func (c *converter) vml(it document.Item, boxes *[]*document.Story) []*flow.Image {
	before := len(*boxes)
	*boxes = slices.AppendSeq(*boxes, it.TextBoxes())
	content := vmlshape.Read(it.Node())
	if content.Floating {
		c.lose("floating-pictures", diag.Approximated, "a floating picture is written in the line")
	}
	var out []*flow.Image
	pictures := false
	for p := range it.VMLPictures() {
		pictures = true
		img := &flow.Image{Alt: p.Description, Width: pixels(p.Width), Height: pixels(p.Height)}
		_, linked := p.ImageID()
		if img = c.picture(img, p.Image(), linked, false); img != nil {
			if p.Crop != [4]int{} && img.Data != nil {
				c.cropped()
			}
			out = append(out, img)
		}
	}
	if content.Object && pictures {
		c.lose("ole-objects", diag.Approximated, "an embedded object is written as its preview picture")
	}
	if content.Others || !pictures && len(*boxes) == before {
		c.lose("drawings", diag.Omitted, "shapes and embedded objects are not written")
	}
	return out
}

func (c *converter) math(block *flow.Block, n markup.Node) {
	var b strings.Builder
	for t := range n.Descendants() {
		if t.LocalName() == "t" {
			b.WriteString(t.Text())
		}
	}
	if b.Len() > 0 {
		c.lose("equations", diag.Approximated, "an equation is written as its text")
		block.Inlines = append(block.Inlines, &flow.Inline{Kind: flow.Math, Text: b.String()})
	}
}

var monospaced = map[string]bool{"courier": true, "courier new": true, "consolas": true, "liberation mono": true,
	"cousine": true, "dejavu sans mono": true, "lucida console": true, "menlo": true, "monaco": true,
	"noto sans mono": true, "source code pro": true, "cascadia code": true, "cascadia mono": true, "monospace": true}

var highlights = map[string]string{"black": "000000", "blue": "0000FF", "cyan": "00FFFF", "darkBlue": "000080",
	"darkCyan": "008080", "darkGray": "808080", "darkGreen": "008000", "darkMagenta": "800080", "darkRed": "800000",
	"darkYellow": "808000", "green": "00FF00", "lightGray": "C0C0C0", "magenta": "FF00FF", "red": "FF0000",
	"white": "FFFFFF", "yellow": "FFFF00"}

// runFormat is the formatting of a run, and whether it is hidden.
func (c *converter) runFormat(r document.Run) (flow.Format, bool) {
	f := r.Format()
	out := flow.Format{Bold: f.Bold, Italic: f.Italic, Underline: f.Underline != "" && f.Underline != "none",
		Strike: f.Strike || f.DoubleStrike, Mono: monospaced[strings.ToLower(f.ASCII)], Caps: f.Caps, SmallCaps: f.SmallCaps,
		RTL: f.RightToLeft, Color: hex(f.Color), Fill: hex(f.Fill), Size: int(f.Size), Font: f.ASCII, Lang: f.Language}
	if h := highlights[f.Highlight]; h != "" {
		out.Fill = h
	}
	switch f.VerticalAlign {
	case document.Superscript:
		out.Vert = 1
	case document.Subscript:
		out.Vert = -1
	}
	return out, !c.hidden && (f.Hidden || f.WebHidden || f.SpecHidden)
}

// share returns the last link made when it leads to the same place.
func (c *converter) share(l flow.Link) *flow.Link {
	if c.link == nil || *c.link != l {
		c.link = &l
	}
	return c.link
}

func (c *converter) runLink(r document.Run, p document.Paragraph) *flow.Link {
	if h, ok := r.Hyperlink(); ok {
		return c.share(flow.Link{URL: h.URL, Anchor: h.Anchor, Title: h.Tooltip})
	}
	stop := p.Node()
	for n := r.Node().Parent(); !n.IsZero() && n != stop; n = n.Parent() {
		if n.LocalName() == "fldSimple" {
			instr, _ := n.Attr(n.NamespaceURI(), "instr")
			if l := fieldLink(instr); l != nil {
				return c.share(*l)
			}
		}
	}
	return nil
}

// fieldLink is the target of a HYPERLINK field, else nil (ECMA-376 Part 1,
// 17.16.5.25).
func fieldLink(instr string) *flow.Link {
	code := document.ParseFieldCode(instr)
	if code.Type != "HYPERLINK" {
		return nil
	}
	l := &flow.Link{}
	if len(code.Arguments) > 0 {
		l.URL = code.Arguments[0]
	}
	l.Anchor, _ = code.Switch("l")
	l.Title, _ = code.Switch("o")
	if l.URL == "" && l.Anchor == "" {
		return nil
	}
	return l
}

func listItem(l document.Label) *flow.Item {
	it := &flow.Item{List: l.NumID, Level: l.Level, Number: l.Number, Ordered: true, Type: "1"}
	switch l.Format {
	case "bullet":
		it.Ordered, it.Type = false, "disc"
		switch l.Text {
		case "o", "\u25e6", "\u25cb":
			it.Type = "circle"
		case "\u25aa", "\u00a7", "\u25a0", "\uf0a7":
			it.Type = "square"
		}
	case "lowerLetter":
		it.Type = "a"
	case "upperLetter":
		it.Type = "A"
	case "lowerRoman":
		it.Type = "i"
	case "upperRoman":
		it.Type = "I"
	}
	return it
}

func attr(n markup.Node, name string) string {
	for a := range n.Attrs() {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

// drawing is the pictures of a drawing, and collects its text boxes.
func (c *converter) drawing(it document.Item, boxes *[]*document.Story) []*flow.Image {
	g, ok := it.Drawing()
	if !ok {
		return nil
	}
	before := len(*boxes)
	*boxes = slices.AppendSeq(*boxes, g.TextBoxes())
	if g.Floating {
		c.lose("floating-pictures", diag.Approximated, "a floating picture is written in the line")
	}
	var out []*flow.Image
	pictures := false
	for p := range g.Pictures() {
		pictures = true
		img := &flow.Image{Alt: p.Description, Width: pixels(p.Width), Height: pixels(p.Height)}
		if img.Width == 0 || img.Height == 0 {
			img.Width, img.Height = 0, 0
		}
		_, linked := p.ImageID()
		if img = c.picture(img, p.Image(), linked, false); img != nil {
			if p.Crop != [4]int{} && img.Data != nil {
				c.cropped()
			}
			out = append(out, img)
		}
	}
	if content := dmlpicture.Read(g.Node()); content.Others || !pictures && len(*boxes) == before {
		// A drawing that is no picture may still be described.
		if !pictures && g.Description != "" && !content.Grouped {
			out = append(out, &flow.Image{Alt: g.Description})
		}
		c.lose("drawings", diag.Omitted, "shapes and charts are not written")
	}
	return out
}

func (c *converter) cropped() {
	c.lose("cropped-pictures", diag.Approximated, "a cropped picture is written whole")
}

// pixels is a length in pixels at 96 to the inch, 0 if it is none.
func pixels(v document.EMU) int {
	if v <= 0 || v >= 1<<40 {
		return 0
	}
	return int((v + 4762) / 9525)
}

// picture gives img the data of its part. Where there is none it reports why,
// and keeps the picture only for its description. explained says that the
// drawing holds something else, which accounts for the missing data.
func (c *converter) picture(img *flow.Image, part *opc.Part, linked, explained bool) *flow.Image {
	if part == nil {
		if linked {
			c.lose("external-image", diag.Omitted, "a linked picture is not fetched")
		} else if !explained {
			c.lose("drawings", diag.Omitted, "shapes and charts are not written")
		}
		if img.Alt == "" {
			return nil
		}
		return img
	}
	data, err := c.read(part)
	if err != nil {
		if c.err == nil {
			c.err = err
		}
		return nil
	}
	Fill(img, data)
	return img
}

// read returns the content of a part, the same data for the same part.
func (c *converter) read(part *opc.Part) ([]byte, error) {
	if data, ok := c.data[part]; ok {
		return data, nil
	}
	data, err := part.Data()
	if err == nil {
		if c.data == nil {
			c.data = map[*opc.Part][]byte{}
		}
		c.data[part] = data
	}
	return data, err
}

// Fill gives img its data and the type its header shows; a picture of a type
// that cannot be told keeps an empty type.
func Fill(img *flow.Image, data []byte) {
	img.Data = data
	if info, ok := imagehead.Read(data); ok {
		img.ContentType, img.Ext = info.ContentType, info.Ext
		if img.Width <= 0 || img.Height <= 0 {
			img.Width, img.Height = info.Width, info.Height
		}
	}
}

func (c *converter) table(t document.Table, depth int) *flow.Grid {
	f := t.Format()
	g := &flow.Grid{}
	for _, w := range t.Grid() {
		g.Widths = append(g.Widths, int(w))
	}
	switch f.Width.Type {
	case "dxa":
		g.Width = f.Width.Value
	case "pct":
		g.Percent = f.Width.Value * 2
	}
	switch f.Alignment {
	case document.AlignCenter:
		g.Align = "center"
	case document.AlignEnd:
		g.Align = "right"
	}
	for _, b := range []document.Border{f.BorderInsideHorizontal, f.BorderInsideVertical, f.BorderTop} {
		if g.Border = border(b); g.Border.Width > 0 {
			break
		}
	}
	for r := range t.Rows() {
		if len(g.Rows) >= 100_000 {
			c.lose("table-size", diag.Omitted, "the further cells of a very large table are left out")
			break
		}
		row := &flow.Row{}
		if pr := child(r.Node(), "trPr"); !pr.IsZero() {
			if h := child(pr, "tblHeader"); !h.IsZero() {
				v := attr(h, "val")
				row.Header = v != "0" && v != "false" && v != "off"
			}
		}
		g.Rows = append(g.Rows, row)
	}
	cells := 0
	for lc := range t.Logical().Cells() {
		if cells++; cells > 200_000 {
			c.lose("table-size", diag.Omitted, "the further cells of a very large table are left out")
			break
		}
		if lc.Row < 0 || lc.Row >= len(g.Rows) {
			continue
		}
		cf := lc.Format()
		cell := &flow.Cell{Column: lc.Column, ColSpan: lc.Columns, RowSpan: lc.Rows, Fill: hex(cf.Fill), VAlign: cf.VerticalAlign}
		for _, b := range []document.Border{cf.BorderTop, cf.BorderLeft, cf.BorderBottom, cf.BorderRight} {
			if cell.Border = border(b); cell.Border.Width > 0 {
				break
			}
		}
		c.blocks(&cell.Blocks, lc.Blocks(), depth)
		g.Rows[lc.Row].Cells = append(g.Rows[lc.Row].Cells, cell)
	}
	return g
}

func child(n markup.Node, local string) markup.Node {
	for e := range n.Elements() {
		if e.LocalName() == local {
			return e
		}
	}
	return markup.Node{}
}
