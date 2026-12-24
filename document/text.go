package document

import (
	"context"
	"io"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/equation"
	"recursiveai.org/go/onedocument/internal/extract"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/textops"
)

// extractor turns content into plain text.
type extractor struct {
	d       *Document
	noBoxes bool
	// linear writes equations in linear form rather than as their characters
	// alone.
	linear bool
	opts   extract.Options
	ctx    context.Context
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
	x.inline(p, func(r Run, math markup.Node) bool {
		if !math.IsZero() {
			if x.linear {
				if !x.inCode() {
					for i, eq := range equation.Find(math) {
						if i > 0 {
							b.WriteByte(' ')
						}
						b.WriteString(eq.Linear())
					}
				}
				return true
			}
			for n := range math.Descendants() {
				if n.Is(nsM, "t") && !x.inCode() {
					b.WriteString(n.Text())
				}
			}
			return true
		}
		// Called, not ranged over: the body then stays off the heap.
		r.eachItem(x.opts.Deleted, func(it Item) bool {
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
			return true
		})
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
			x.label(b, v)
			x.paragraph(b, v)
			if x.opts.Deleted || !joined(v) {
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
		x.label(b, p)
		x.paragraph(b, p)
		if x.opts.Deleted || !joined(p) {
			b.WriteByte('\n')
		}
		x.boxes(b, p)
	}
}

func (x *extractor) boxes(b *strings.Builder, p Paragraph) {
	if x.noBoxes || !mayHoldBoxes(p.node) {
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

// label writes the list label of a paragraph, when asked to.
func (x *extractor) label(b *strings.Builder, p Paragraph) {
	if !x.opts.ListLabels {
		return
	}
	if l, ok := p.ListLabel(); ok && l.Text != "" {
		b.WriteString(l.Text)
		switch l.Suffix {
		case "space":
			b.WriteByte(' ')
		case "nothing":
		default:
			b.WriteByte('\t')
		}
	}
}

// WriteText writes the text of the document to w: the body, the text of its
// diagrams and charts, the headers, footers, footnotes, endnotes and comments,
// with a blank line between parts. Every paragraph is a line and every table row
// a line with its cells separated by tabs. A text box follows the paragraph that
// holds it. Fields give their results, and equations their linear form (see
// [equation.Arg.Linear]). By default deleted text and list labels
// are left out; see the options in [textops].
func (d *Document) WriteText(w io.Writer, opts ...textops.ExtractOption) error {
	return d.WriteTextContext(context.Background(), w, opts...)
}

// WriteTextContext is [Document.WriteText], abandoned between stories when ctx
// is done, with the context's error.
func (d *Document) WriteTextContext(ctx context.Context, w io.Writer, opts ...textops.ExtractOption) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	d.missingParts()
	o := extract.Resolve(opts)
	stories, body, err := d.textStories(o)
	if err != nil {
		return err
	}
	x := &extractor{d: d, opts: o, ctx: ctx, linear: true}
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
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := emit(d.main, body); err != nil {
		return err
	}
	for _, s := range stories {
		if err := ctx.Err(); err != nil {
			return err
		}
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
		if skipped(s.kind, o) {
			continue
		}
		var b strings.Builder
		// The text of a part is seldom a quarter of its markup: room for that
		// spares the builder most of its growing.
		if start, end, ok := s.node.Span(); ok {
			b.Grow(int(end-start) / 4)
		}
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

// textStories returns the stories whose text is to be written. The text of the
// body comes back by itself when it could be read without parsing the part, and
// its story is then not among them.
func (d *Document) textStories(o extract.Options) ([]*Story, string, error) {
	if d.usable() == nil && !o.Deleted && !o.ListLabels {
		if s, ok := d.streamBody(); ok {
			side := d.sideStories()
			// A reference to nothing is reported at its element, which only
			// the tree has.
			if !slices.ContainsFunc(s.refs, func(r noteRef) bool {
				id, ok := parseInt(r.id)
				return !r.hasID || !ok || !d.noteIDs(r.kind)[id]
			}) {
				return withBoxes(side), s.out.String(), nil
			}
		}
	}
	stories, err := d.Stories()
	return stories, "", err
}

func skipped(k StoryKind, o extract.Options) bool {
	switch k {
	case HeaderStory, FooterStory:
		return o.SkipHeadersFooters
	case FootnoteStory, EndnoteStory:
		return o.SkipNotes
	case CommentStory:
		return o.SkipComments
	}
	return false
}

// ExtractText returns the text [Document.WriteText] writes.
func (d *Document) ExtractText(opts ...textops.ExtractOption) (string, error) {
	var b strings.Builder
	err := d.WriteText(&b, opts...)
	return b.String(), err
}

// NormalizedText lists the non-empty paragraphs of every story in the order of
// [Document.Stories], each with the place it was read from. A story that stands
// in a text box is listed as one.
func (d *Document) NormalizedText(ctx context.Context) ([]textops.Paragraph, error) {
	stories, err := d.Stories()
	if err != nil {
		return nil, err
	}
	var out []textops.Paragraph
	for _, s := range stories {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for p := range s.Paragraphs() {
			text := p.Text()
			if text == "" {
				continue
			}
			inTable := false
			for a := p.node.Parent(); !a.IsZero() && !inTable; a = a.Parent() {
				inTable = isW(a, "tc")
			}
			out = append(out, textops.Paragraph{Text: text, Part: p.part.Name(), Offset: p.node.Offset(),
				InTable: inTable, InTextBox: s.kind == TextBoxStory})
		}
	}
	return out, nil
}

// inline visits the runs and equations of a paragraph, the deleted and
// moved-from ones too when they are asked for.
func (x *extractor) inline(p Paragraph, visit func(r Run, math markup.Node) bool) {
	if !x.opts.Deleted {
		p.walkInline(visit)
		return
	}
	for n := range p.node.Descendants() {
		if !inParagraph(n, p.node) {
			continue
		}
		if isW(n, "r") && !isW(n.Parent(), "rPr") {
			visit(Run{p, n}, markup.Node{})
		} else if n.Is(nsM, "oMath") {
			visit(Run{}, n)
		}
	}
}

// missingParts records the stories whose part is not in the package.
func (d *Document) missingParts() {
	rels, err := d.main.Relationships()
	if err != nil {
		return
	}
	for rel := range rels.All() {
		switch strings.TrimPrefix(markup.Canonical(rel.Type), relBase) {
		case "header", "footer", "footnotes", "endnotes", "comments":
			if !rel.External && rels.Part(rel) == nil {
				d.once("docx.part-missing", d.main.Name(), "the part "+rel.Target+" is not in the package")
			}
		}
	}
}
