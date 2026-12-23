package presentation

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/extract"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/textops"
)

// textBuffer collects the text of shapes, a paragraph on a line.
type textBuffer struct {
	text      []byte
	skipEmpty bool
}

func (b *textBuffer) shape(s *Shape) {
	switch s.Kind() {
	case KindShape:
		b.body(s.TextBody().Node)
	case KindGroup:
		for c := range s.Shapes() {
			b.shape(c)
		}
	case KindTable:
		for tbl := range consumer.Children(s.graphicData()) {
			for tr := range consumer.Children(tbl) {
				if tr.Is(nsA, "tr") {
					b.row(tr)
				}
			}
		}
	}
}

// row writes a table row on one line, its cells separated by tabs.
func (b *textBuffer) row(tr markup.Node) {
	start, cells := len(b.text), 0
	for tc := range consumer.Children(tr) {
		if !tc.Is(nsA, "tc") {
			continue
		}
		if cells > 0 {
			b.text = append(b.text, '\t')
		}
		cells++
		cell := textBuffer{skipEmpty: true}
		cell.body(tc.Child(nsA, "txBody"))
		t := strings.TrimSuffix(string(cell.text), "\n")
		b.text = append(b.text, strings.NewReplacer("\n", " ", "\v", " ").Replace(t)...)
	}
	if b.skipEmpty && strings.Trim(string(b.text[start:]), "\t") == "" {
		b.text = b.text[:start]
		return
	}
	b.text = append(b.text, '\n')
}

func (b *textBuffer) body(body markup.Node) {
	for p := range (drawing.TextBody{Node: body}).Paragraphs() {
		b.paragraph(p)
	}
}

func (b *textBuffer) paragraph(p drawing.Paragraph) {
	if t := p.Text(); t != "" || !b.skipEmpty {
		b.text = append(b.text, t...)
		b.text = append(b.text, '\n')
	}
}

// ExtractText returns the text of the slides and their notes, as
// [Presentation.WriteText] writes it.
func (p *Presentation) ExtractText(opts ...textops.ExtractOption) (string, error) {
	var b strings.Builder
	err := p.WriteText(&b, opts...)
	return b.String(), err
}

// WriteText writes the text of the presentation to w, which it does not close: the slides in order, hidden
// ones included, each followed by its speaker notes. Shapes come in reading
// order, a paragraph on a line and a table row on a line with tabs between the
// cells; the text of a slide's diagrams and charts follows its shapes. Empty
// paragraphs and slide numbers are left out, and a blank line separates a slide
// or notes page from the text before it.
//
// A slide or notes page that cannot be read is skipped and listed by
// [Presentation.Defects]; one that exceeds a limit is an error.
func (p *Presentation) WriteText(w io.Writer, opts ...textops.ExtractOption) error {
	return p.WriteTextContext(context.Background(), w, opts...)
}

// WriteTextContext is [Presentation.WriteText], abandoned between slides when
// ctx is done, with the error of ctx. w stays open. Of the extraction options
// only [textops.WithoutNotes] applies.
func (p *Presentation) WriteTextContext(ctx context.Context, w io.Writer, opts ...textops.ExtractOption) error {
	o := extract.Resolve(opts)
	written := false
	emit := func(b *textBuffer) error {
		if len(b.text) == 0 {
			return nil
		}
		if written {
			if _, err := io.WriteString(w, "\n"); err != nil {
				return err
			}
		}
		written = true
		// Extracted text has a line feed for a line break.
		_, err := w.Write(bytes.ReplaceAll(b.text, []byte("\v"), []byte("\n")))
		return err
	}
	b := &textBuffer{skipEmpty: true}
	surfaceText := func(s Surface) error {
		if err := s.Load(); errors.Is(err, diag.ErrLimit) {
			return err
		}
		b.text = b.text[:0]
		for sh := range s.Shapes() {
			if ph, ok := sh.Placeholder(); ok && (ph.Type == PlaceholderSlideNumber || ph.Type == PlaceholderSlideImage) {
				continue
			}
			b.shape(sh)
		}
		if s.base().kind == slideSurface {
			if err := b.related(s.base()); err != nil {
				return err
			}
		}
		return emit(b)
	}
	for _, s := range p.listSlides() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := surfaceText(s); err != nil {
			return err
		}
		if n := s.Notes(); n != nil && !o.SkipNotes {
			if err := surfaceText(n); err != nil {
				return err
			}
		}
	}
	return nil
}

// related writes the text of the diagrams and charts of a slide, which is held
// in parts of their own.
func (b *textBuffer) related(s *surface) error {
	for sh := range s.AllShapes() {
		var id, ns, root string
		switch sh.Kind() {
		case KindDiagram:
			ns, root = nsDgm, "dataModel"
			for n := range consumer.Children(sh.graphicData()) {
				id, _ = n.Attr(nsR, "dm")
			}
		case KindChart:
			ns, root = nsC, "chartSpace"
			for n := range consumer.Children(sh.graphicData()) {
				id = relID(n)
			}
		default:
			continue
		}
		r, err := s.p.root(s.p.byID(s.part, id), ns, root)
		if errors.Is(err, diag.ErrLimit) {
			return err
		}
		for n := range r.Descendants() {
			if n.Is(nsA, "p") {
				b.paragraph(drawing.Paragraph{Node: n})
			}
		}
	}
	return nil
}

// setBodyText replaces the paragraphs of a text body, a line feed ending a
// paragraph and a vertical tab a line. Every paragraph takes the paragraph
// properties of the first one, and the run properties of its first run.
func (p *Presentation) setBodyText(body markup.Node, text string) error {
	var pPr, rPr string
	first := body.Child(nsA, "p")
	if n := first.Child(nsA, "pPr"); !n.IsZero() {
		pPr = string(n.XML())
	}
	run := first.Child(nsA, "r")
	if n := run.Child(nsA, "rPr"); !n.IsZero() {
		rPr = string(n.XML())
	} else if n := first.Child(nsA, "endParaRPr"); run.IsZero() && !n.IsZero() {
		rPr = renamed(n, "rPr")
	}
	var paragraphs []string
	for line := range strings.SplitSeq(text, "\n") {
		var b strings.Builder
		b.WriteString("<a:p>" + pPr)
		for i, segment := range strings.Split(line, "\v") {
			if i > 0 {
				b.WriteString("<a:br/>")
			}
			if segment != "" {
				b.WriteString("<a:r>" + rPr + "<a:t>" + markup.Escape(segment) + "</a:t></a:r>")
			}
		}
		b.WriteString("</a:p>")
		paragraphs = append(paragraphs, b.String())
	}
	// The new paragraphs go in before the old ones go, so that a failure
	// leaves the text as it was.
	for _, frag := range paragraphs {
		if _, err := p.appendTo(body, frag); err != nil {
			return err
		}
	}
	old := 0
	for c := range body.Elements() {
		if c.Is(nsA, "p") {
			old++
		}
	}
	old -= len(paragraphs)
	for c := range body.Elements() {
		if old > 0 && c.Is(nsA, "p") {
			if err := c.Remove(); err != nil {
				return err
			}
			old--
		}
	}
	return nil
}

// NormalizedText lists the non-empty paragraphs of the slides in order, each
// slide followed by its speaker notes. Slide numbers are left out.
func (p *Presentation) NormalizedText(ctx context.Context) ([]textops.Paragraph, error) {
	var out []textops.Paragraph
	for _, sp := range p.searched([]Part{SlidePart, NotesPart}) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		t := paragraphText(sp.node)
		if t.text == "" || sp.fallback {
			continue
		}
		out = append(out, textops.Paragraph{Text: strings.ReplaceAll(t.text, "\v", "\n"), Part: sp.part, Offset: sp.node.Offset(),
			InTable: sp.inTable, InTextBox: !sp.inTable})
	}
	return out, nil
}
