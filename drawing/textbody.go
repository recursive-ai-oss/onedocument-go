package drawing

import (
	"iter"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

// TextBody is a view of a text body: p:txBody, a:txBody, xdr:txBody,
// dsp:txBody, c:rich or c:txPr.
type TextBody struct{ Node markup.Node }

// BodyProperties returns a:bodyPr.
func (t TextBody) BodyProperties() BodyProperties { return ParseBodyProperties(dml(t.Node, "bodyPr")) }

var textBodySlots = slots{"bodyPr", "lstStyle", "p"}

// SetBodyProperties writes a:bodyPr.
func (t TextBody) SetBodyProperties(p BodyProperties) error {
	if t.Node.IsZero() {
		return errNoNode
	}
	n, err := textBodySlots.ensure(t.Node, 0, "bodyPr")
	if err != nil {
		return err
	}
	return SetBodyProperties(n, p)
}

// ListStyle returns the body's a:lstStyle.
func (t TextBody) ListStyle() ListStyle { return ParseListStyle(t.ListStyleElement()) }

// ListStyleElement returns the a:lstStyle element, the zero Node when there is
// none.
func (t TextBody) ListStyleElement() markup.Node { return dml(t.Node, "lstStyle") }

// ListStyleNode returns the a:lstStyle element, creating it when there is
// none, for [SetListLevel].
func (t TextBody) ListStyleNode() (markup.Node, error) {
	if t.Node.IsZero() {
		return markup.Node{}, errNoNode
	}
	return textBodySlots.ensure(t.Node, 1, "lstStyle")
}

// Paragraphs iterates over the paragraphs.
func (t TextBody) Paragraphs() iter.Seq[Paragraph] {
	return func(yield func(Paragraph) bool) {
		for c := range consumer.Children(t.Node) {
			if dmlName(c) == "p" && !yield(Paragraph{c}) {
				return
			}
		}
	}
}

// Text returns the text of the paragraphs, separated by line feeds.
func (t TextBody) Text() string {
	var b strings.Builder
	first := true
	for p := range t.Paragraphs() {
		if !first {
			b.WriteByte('\n')
		}
		first = false
		p.appendText(&b)
	}
	return b.String()
}

// AddParagraph adds an empty paragraph after the last one.
func (t TextBody) AddParagraph() (Paragraph, error) {
	if t.Node.IsZero() {
		return Paragraph{}, errNoNode
	}
	var last markup.Node
	for p := range t.Paragraphs() {
		last = p.Node
	}
	var n markup.Node
	var err error
	if !last.IsZero() && last.Parent() == t.Node {
		n, err = last.InsertXMLAfter(declared(t.Node, "<a:p/>"))
	} else {
		n, err = t.Node.AppendXML(declared(t.Node, "<a:p/>"))
	}
	return Paragraph{n}, err
}

// Paragraph is a view of a:p.
type Paragraph struct{ Node markup.Node }

var textParagraphSlots = slots{"pPr", "r br fld", "endParaRPr"}

// Properties returns a:pPr as written.
func (p Paragraph) Properties() ParagraphProperties {
	return ParseParagraphProperties(dml(p.Node, "pPr"))
}

// SetProperties writes a:pPr: the modelled attributes and children become what
// props says, and anything else stays.
func (p Paragraph) SetProperties(props ParagraphProperties) error {
	if p.Node.IsZero() {
		return errNoNode
	}
	n, err := textParagraphSlots.ensure(p.Node, 0, "pPr")
	if err != nil {
		return err
	}
	return props.write(n)
}

// EndProperties returns a:endParaRPr, the formatting of the paragraph mark.
func (p Paragraph) EndProperties() RunProperties {
	return ParseRunProperties(dml(p.Node, "endParaRPr"))
}

// Runs iterates over the runs, line breaks and fields in order. Content that
// only newer applications read, such as mathematics, is represented by its
// fallback.
func (p Paragraph) Runs() iter.Seq[TextRun] {
	return func(yield func(TextRun) bool) {
		for c := range consumer.Children(p.Node) {
			switch dmlName(c) {
			case "r", "br", "fld":
				if !yield(TextRun{c}) {
					return
				}
			}
		}
	}
}

func (p Paragraph) appendText(b *strings.Builder) {
	for r := range p.Runs() {
		b.WriteString(r.Text())
	}
}

// Text returns the text of the runs; a break is a vertical tab, as
// presentations export it.
func (p Paragraph) Text() string {
	var b strings.Builder
	p.appendText(&b)
	return b.String()
}

// add inserts a new run before the a:endParaRPr.
func (p Paragraph) add(frag string, props RunProperties) (TextRun, error) {
	if p.Node.IsZero() {
		return TextRun{}, errNoNode
	}
	var n markup.Node
	var err error
	if end := dml(p.Node, "endParaRPr"); !end.IsZero() {
		n, err = end.InsertXMLBefore(declared(p.Node, frag))
	} else {
		n, err = p.Node.AppendXML(declared(p.Node, frag))
	}
	if err != nil {
		return TextRun{}, err
	}
	r := TextRun{n}
	if !props.isZero() {
		err = r.SetProperties(props)
	}
	return r, err
}

// AddRun adds a run of text at the end of the paragraph.
func (p Paragraph) AddRun(text string, props RunProperties) (TextRun, error) {
	return p.add("<a:r><a:t>"+markup.Escape(text)+"</a:t></a:r>", props)
}

// AddBreak adds a line break.
func (p Paragraph) AddBreak() (TextRun, error) { return p.add("<a:br/>", RunProperties{}) }

// AddField adds a field. id is a GUID in braces that identifies it, kind is
// such as "slidenum" or "datetime1", and text is what it shows now.
func (p Paragraph) AddField(id, kind, text string, props RunProperties) (TextRun, error) {
	return p.add(`<a:fld id="`+markup.Escape(id)+`" type="`+markup.Escape(kind)+`"><a:t>`+
		markup.Escape(text)+`</a:t></a:fld>`, props)
}

// RunKind is what a [TextRun] is.
type RunKind uint8

// The kinds: a:r, a:br and a:fld.
const (
	PlainRun RunKind = iota + 1
	BreakRun
	FieldRun
)

// TextRun is a view of a run, a line break or a field.
type TextRun struct{ Node markup.Node }

// Kind returns what the run is, or 0 for the zero TextRun.
func (r TextRun) Kind() RunKind {
	switch dmlName(r.Node) {
	case "r":
		return PlainRun
	case "br":
		return BreakRun
	case "fld":
		return FieldRun
	}
	return 0
}

// Text returns the text of a run or the current text of a field; a break gives
// a vertical tab.
func (r TextRun) Text() string {
	if r.Kind() == BreakRun {
		return "\v"
	}
	return dml(r.Node, "t").Text()
}

var textRunSlots = slots{"rPr", "pPr", "t"}

// SetText replaces the text of a run or field.
func (r TextRun) SetText(s string) error {
	if k := r.Kind(); k != PlainRun && k != FieldRun {
		return errNoNode
	}
	t, err := textRunSlots.ensure(r.Node, 2, "t")
	if err != nil {
		return err
	}
	return t.SetText(s)
}

// Field returns the id and type of a field.
func (r TextRun) Field() (id, kind string) { return attr(r.Node, "id"), attr(r.Node, "type") }

// Properties returns a:rPr as written.
func (r TextRun) Properties() RunProperties { return ParseRunProperties(dml(r.Node, "rPr")) }

// SetProperties writes a:rPr: the modelled attributes and children become what
// props says, and anything else, such as the spelling state, stays.
func (r TextRun) SetProperties(props RunProperties) error {
	if r.Kind() == 0 {
		return errNoNode
	}
	n, err := textRunSlots.ensure(r.Node, 0, "rPr")
	if err != nil {
		return err
	}
	return props.write(n)
}
