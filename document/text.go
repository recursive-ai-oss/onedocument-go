package document

import (
	"io"
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// extractor turns content into plain text.
type extractor struct {
	d       *Document
	noBoxes bool
	// fields holds, for every complex field that is open, whether its
	// instruction is being read.
	fields []bool
}

func (x *extractor) inCode() bool {
	for _, code := range x.fields {
		if code {
			return true
		}
	}
	return false
}

// paragraph writes the text of a paragraph, without a line end.
func (x *extractor) paragraph(b *strings.Builder, p Paragraph) {
	p.walkInline(func(r Run, math markup.Node) bool {
		if !math.IsZero() {
			for n := range math.Descendants() {
				if n.Is(nsM, "t") && !x.inCode() {
					b.WriteString(n.Text())
				}
			}
			return true
		}
		for it := range r.Items() {
			switch it.Kind {
			case FieldBeginItem:
				x.fields = append(x.fields, true)
			case FieldSeparateItem:
				if n := len(x.fields); n > 0 {
					x.fields[n-1] = false
				}
			case FieldEndItem:
				if n := len(x.fields); n > 0 {
					x.fields = x.fields[:n-1]
				}
			default:
				if !x.inCode() {
					it.writeText(b)
					if isW(it.node, "ruby") {
						b.WriteString(textBelow(child(it.node, "rt")))
					}
				}
			}
		}
		return true
	})
}

// joined reports a paragraph whose mark was deleted, which reads on into the
// next (ECMA-376 Part 1, 17.13.5).
func joined(p Paragraph) bool {
	rPr := child(p.pPr(), "rPr")
	return !child(rPr, "del").IsZero() || !child(rPr, "moveFrom").IsZero()
}

var flatten = strings.NewReplacer("\n", " ")

// blocks writes every paragraph of c on a line, and every table row on a line
// with its cells separated by tabs.
func (x *extractor) blocks(b *strings.Builder, c container) {
	for block := range c.Blocks() {
		switch v := block.(type) {
		case Paragraph:
			x.paragraph(b, v)
			if !joined(v) {
				b.WriteByte('\n')
			}
			x.boxes(b, v)
		case Table:
			for row := range v.Rows() {
				i := 0
				for cell := range row.Cells() {
					if i > 0 {
						b.WriteByte('\t')
					}
					i++
					var inner strings.Builder
					x.cell(&inner, cell.container)
					b.WriteString(flatten.Replace(strings.TrimSuffix(inner.String(), "\n")))
				}
				b.WriteByte('\n')
			}
		}
	}
}

// cell writes a cell's paragraphs, those of tables inside it included.
func (x *extractor) cell(b *strings.Builder, c container) {
	for p := range c.Paragraphs() {
		x.paragraph(b, p)
		if !joined(p) {
			b.WriteByte('\n')
		}
		x.boxes(b, p)
	}
}

func (x *extractor) boxes(b *strings.Builder, p Paragraph) {
	if x.noBoxes {
		return
	}
	for box := range p.TextBoxes() {
		saved := x.fields
		x.fields = nil
		x.blocks(b, box.container)
		x.fields = saved
	}
}

// drawingText returns the text of diagrams and the rich text of charts.
func (x *extractor) drawingText(p *opc.Part, chart bool) string {
	doc, err := x.d.parse(p)
	if err != nil {
		x.d.once("docx.part-unreadable", p.Name(), err.Error())
		return ""
	}
	var b strings.Builder
	for n := range doc.Root().Descendants() {
		if !n.Is(nsA, "p") {
			continue
		}
		if chart {
			rich := false
			for a := n.Parent(); !a.IsZero() && !rich; a = a.Parent() {
				rich = a.Is(nsC, "rich")
			}
			if !rich {
				continue
			}
		}
		start := b.Len()
		for t := range n.Descendants() {
			if t.Is(nsA, "t") {
				b.WriteString(t.Text())
			}
		}
		if b.Len() > start {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// WriteText writes the text of the document to w: the body, the text of its
// diagrams and charts, the headers, footers, footnotes, endnotes and comments,
// with a blank line between parts. Every paragraph is a line and every table row
// a line with its cells separated by tabs. A text box follows the paragraph that
// holds it. Fields give their results, and deleted text is left out. List labels
// are not included; see [Paragraph.ListLabel].
func (d *Document) WriteText(w io.Writer) error {
	stories, err := d.Stories()
	if err != nil {
		return err
	}
	x := &extractor{d: d}
	var written bool
	var last *opc.Part
	emit := func(part *opc.Part, text string) error {
		if text == "" {
			return nil
		}
		if written && part != last {
			text = "\n" + text
		}
		written, last = true, part
		_, err := io.WriteString(w, text)
		return err
	}
	drawings := func() error {
		rels, err := d.main.Relationships()
		if err != nil {
			return nil
		}
		for _, k := range []string{"diagramData", "chart"} {
			for r := range rels.ByType(relBase + k) {
				if p := rels.Part(r); p != nil {
					if err := emit(p, x.drawingText(p, k == "chart")); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}
	done := false
	for _, s := range stories {
		// Text boxes are written after their host paragraph.
		if s.kind == TextBoxStory {
			continue
		}
		if s.kind != BodyStory && !done {
			done = true
			if err := drawings(); err != nil {
				return err
			}
		}
		var b strings.Builder
		x.fields = nil
		x.blocks(&b, s.container)
		if err := emit(s.part, b.String()); err != nil {
			return err
		}
	}
	if !done {
		return drawings()
	}
	return nil
}

// ExtractText returns the text [Document.WriteText] writes.
func (d *Document) ExtractText() (string, error) {
	var b strings.Builder
	err := d.WriteText(&b)
	return b.String(), err
}
