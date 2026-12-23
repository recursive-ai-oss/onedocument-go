package document

import (
	"iter"
	"strconv"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// Run is a run (w:r): content that shares one formatting.
type Run struct {
	p    Paragraph
	node markup.Node
}

// Node returns the w:r element.
func (r Run) Node() markup.Node { return r.node }

// IsZero reports whether r is no run.
func (r Run) IsZero() bool { return r.node.IsZero() }

// Paragraph returns the paragraph that holds the run.
func (r Run) Paragraph() Paragraph { return r.p }

// Text returns the text of the run, with tabs as "\t", line and page breaks as
// "\n" and non-breaking hyphens as "-". Field codes and deleted text are not
// part of it.
func (r Run) Text() string {
	var b strings.Builder
	for it := range r.Items() {
		it.writeText(&b)
	}
	return b.String()
}

// SetText replaces the content of the run with text; tabs, line feeds and form
// feeds become tabs, line breaks and page breaks.
func (r Run) SetText(text string) error {
	var old []markup.Node
	for c := range r.node.Elements() {
		if !isW(c, "rPr") {
			old = append(old, c)
		}
	}
	if err := r.p.d.release(r.p.part, old); err != nil {
		return err
	}
	for _, c := range old {
		if err := c.Remove(); err != nil {
			return err
		}
	}
	if text == "" {
		return nil
	}
	_, err := r.node.AppendXML(writer(r.node).runContent(text, "t"))
	return err
}

// Remove deletes the run.
func (r Run) Remove() error { return r.p.d.removeNode(r.p.part, r.node) }

func (r Run) rPr() markup.Node { return r.node.Child(nsW, "rPr") }

// StyleID returns the id of the character style the run names, or "".
func (r Run) StyleID() string {
	id, _ := childVal(r.rPr(), "rStyle")
	return id
}

// SetStyle sets the character style by its id or name; an empty string removes
// it. A built-in style the document lacks is added, as by [Styles.AddBuiltIn];
// any other name the document has no character style for is an error matching
// [diag.ErrInvalid].
func (r Run) SetStyle(idOrName string) error {
	id := ""
	if idOrName != "" {
		s, err := r.p.d.Styles().named(idOrName, CharacterStyle)
		if err != nil {
			return err
		}
		id = s.ID
	}
	return r.editProps(func(rPr markup.Node) error {
		if id == "" {
			return removeAll(rPr, "rStyle")
		}
		return replaceChild(rPr, rPrOrder, "rStyle", writer(rPr).el("rStyle", "", "val", id))
	})
}

func (r Run) editProps(edit func(rPr markup.Node) error) error {
	rPr, err := ensureFirst(r.node, "rPr")
	if err != nil {
		return err
	}
	if err := edit(rPr); err != nil {
		return err
	}
	return dropEmpty(rPr)
}

// Direct returns the formatting the run itself states.
func (r Run) Direct() RunProperties { return parseRunProperties(r.rPr()) }

// SetFormat applies every property that is set in props as direct formatting,
// and leaves the others as they are. The Style field names a style id and is
// not checked; see [Run.SetStyle].
func (r Run) SetFormat(props RunProperties) error {
	return r.editProps(func(rPr markup.Node) error { return writeRunProperties(rPr, props) })
}

// ClearFormat removes the direct formatting of the run; the style stays.
func (r Run) ClearFormat() error {
	if r.rPr().IsZero() {
		return nil
	}
	return r.editProps(func(rPr markup.Node) error {
		for c := range rPr.Elements() {
			switch wName(c) {
			case "", "rStyle", "ins", "del", "moveFrom", "moveTo", "rPrChange":
			default:
				if err := c.Remove(); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// Hyperlink is the target of the text of a hyperlink.
type Hyperlink struct {
	// URL is the external address, "" for a link within the document. It is
	// never fetched.
	URL string
	// Anchor is the bookmark the link goes to, "" if none.
	Anchor  string
	Tooltip string
}

// Hyperlink returns the link the run is part of, if it is in a w:hyperlink.
// Links made with HYPERLINK fields are not reported.
func (r Run) Hyperlink() (Hyperlink, bool) {
	for n := r.node.Parent(); !n.IsZero() && n != r.p.node; n = n.Parent() {
		if !isW(n, "hyperlink") {
			continue
		}
		h := Hyperlink{Anchor: attrS(n, "anchor"), Tooltip: attrS(n, "tooltip")}
		if id, ok := n.Attr(nsR, "id"); ok {
			if rels, err := r.p.part.Relationships(); err == nil {
				if rel, ok := rels.ByID(id); ok && rel.External {
					h.URL = rel.Target
				}
			}
		}
		return h, true
	}
	return Hyperlink{}, false
}

// AddHyperlink appends a link reading text, in the Hyperlink character style,
// which is added to the document if it lacks it. An address beginning with "#"
// names a bookmark in the document; anything else is stored as an external
// relationship.
func (p Paragraph) AddHyperlink(text, address string) (Run, error) {
	if address == "" || address == "#" {
		return Run{}, invalid("docx.hyperlink", "a hyperlink needs an address")
	}
	style, err := p.d.Styles().AddBuiltIn("Hyperlink")
	if err != nil {
		return Run{}, err
	}
	t := writer(p.node)
	run := t.el("r", t.el("rPr", t.el("rStyle", "", "val", style.ID))+t.runContent(text, "t"))
	var fragment string
	if anchor, ok := strings.CutPrefix(address, "#"); ok {
		fragment = t.el("hyperlink", run, "anchor", anchor)
	} else {
		rels, err := p.part.Relationships()
		if err != nil {
			return Run{}, err
		}
		rel := rels.AddExternal(relBase+"hyperlink", address)
		fragment = strings.Replace(t.el("hyperlink", run), "<"+t.p+":hyperlink",
			"<"+t.p+`:hyperlink xmlns:r="`+nsR+`" r:id="`+markup.Escape(rel.ID)+`"`, 1)
		if ns, ok := p.node.LookupNamespace("r"); ok && markup.Canonical(ns) == nsR {
			fragment = strings.Replace(fragment, ` xmlns:r="`+nsR+`"`, "", 1)
		}
	}
	n, err := p.node.AppendXML(fragment)
	if err != nil {
		return Run{}, err
	}
	return Run{p, n.FirstElement()}, nil
}

// ItemKind says what an [Item] is.
type ItemKind uint8

// The item kinds.
const (
	TextItem          ItemKind = iota + 1
	TabItem                    // a tab character
	PositionalTabItem          // an absolute position tab (w:ptab)
	LineBreakItem              // w:br of type textWrapping, and w:cr
	PageBreakItem
	ColumnBreakItem
	NoBreakHyphenItem
	SoftHyphenItem
	SymbolItem // a character of a given font (w:sym)
	DrawingItem
	// VMLItem is a legacy VML picture or an embedded object (w:pict,
	// w:object).
	VMLItem
	// The parts of a complex field: FieldBeginItem, the instruction,
	// FieldSeparateItem, the result, FieldEndItem.
	FieldBeginItem
	FieldInstructionItem
	FieldSeparateItem
	FieldEndItem
	FootnoteReferenceItem
	EndnoteReferenceItem
	CommentReferenceItem
	// NoteMarkItem is the number of the note a footnote or endnote begins
	// with.
	NoteMarkItem
	PageNumberItem // w:pgNum
	// RenderedPageBreakItem marks where the application that saved the file
	// broke a page (w:lastRenderedPageBreak). It is a hint, not content.
	RenderedPageBreakItem
	MathItem // an equation
)

// Item is one piece of the content of a run.
type Item struct {
	Kind ItemKind
	// Text holds the characters of a TextItem, the code of a
	// FieldInstructionItem and the character of a SymbolItem.
	Text string
	d    *Document
	part *opc.Part
	node markup.Node
}

// Node returns the element of the item.
func (i Item) Node() markup.Node { return i.node }

// Font returns the font of a SymbolItem.
func (i Item) Font() string {
	if i.Kind == SymbolItem {
		return attrS(i.node, "font")
	}
	return ""
}

// ID returns the note or comment id of a reference item.
func (i Item) ID() int {
	id, _ := intAttr(i.node, "id")
	return id
}

// Drawing returns the picture or shape of a DrawingItem.
func (i Item) Drawing() (Drawing, bool) {
	if i.Kind != DrawingItem {
		return Drawing{}, false
	}
	return newDrawing(i.d, i.part, i.node)
}

// Len returns the number of positions the item takes up: the characters of a
// TextItem, none for field codes and markers that show nothing, else one.
func (i Item) Len() int {
	switch i.Kind {
	case TextItem:
		return utf8.RuneCountInString(i.Text)
	case FieldBeginItem, FieldInstructionItem, FieldSeparateItem, FieldEndItem, CommentReferenceItem, RenderedPageBreakItem:
		return 0
	}
	return 1
}

func (i Item) writeText(b *strings.Builder) {
	switch i.Kind {
	case TextItem:
		b.WriteString(i.Text)
	case TabItem, PositionalTabItem:
		b.WriteByte('\t')
	case LineBreakItem, PageBreakItem, ColumnBreakItem:
		b.WriteByte('\n')
	case NoBreakHyphenItem:
		b.WriteByte('-')
	}
}

// Items iterates over the content of the run in order.
func (r Run) Items() iter.Seq[Item] {
	return r.items(false)
}

// items is Items, and with deleted also the text and codes of deletions.
func (r Run) items(deleted bool) iter.Seq[Item] {
	// Small enough to be inlined, so that ranging over it allocates nothing.
	return func(yield func(Item) bool) { r.eachItem(deleted, yield) }
}

func (r Run) eachItem(deleted bool, yield func(Item) bool) {
	for c := range kids(r.node) {
		it := Item{d: r.p.d, part: r.p.part, node: c}
		name := wName(c)
		if deleted && name == "delText" {
			name = "t"
		} else if deleted && name == "delInstrText" {
			name = "instrText"
		}
		switch name {
		case "t":
			it.Kind, it.Text = TextItem, c.Text()
		case "ruby":
			// The base of a phonetic guide is the text; the guide itself
			// is an annotation.
			it.Kind, it.Text = TextItem, textBelow(child(c, "rubyBase"))
		case "tab":
			it.Kind = TabItem
		case "ptab":
			it.Kind = PositionalTabItem
		case "br":
			switch attrS(c, "type") {
			case "page":
				it.Kind = PageBreakItem
			case "column":
				it.Kind = ColumnBreakItem
			default:
				it.Kind = LineBreakItem
			}
		case "cr":
			it.Kind = LineBreakItem
		case "noBreakHyphen":
			it.Kind = NoBreakHyphenItem
		case "softHyphen":
			it.Kind = SoftHyphenItem
		case "sym":
			it.Kind = SymbolItem
			if n, err := strconv.ParseUint(attrS(c, "char"), 16, 21); err == nil {
				it.Text = string(rune(n))
			}
		case "drawing":
			it.Kind = DrawingItem
		case "pict", "object":
			it.Kind = VMLItem
		case "fldChar":
			switch attrS(c, "fldCharType") {
			case "begin":
				it.Kind = FieldBeginItem
			case "separate":
				it.Kind = FieldSeparateItem
			case "end":
				it.Kind = FieldEndItem
			}
		case "instrText":
			it.Kind, it.Text = FieldInstructionItem, c.Text()
		case "footnoteReference":
			it.Kind = FootnoteReferenceItem
			if !deleted && r.p.d != nil {
				r.p.d.checkReference("footnote", r.p.part, c)
			}
		case "endnoteReference":
			it.Kind = EndnoteReferenceItem
			if !deleted && r.p.d != nil {
				r.p.d.checkReference("endnote", r.p.part, c)
			}
		case "commentReference":
			it.Kind = CommentReferenceItem
			if !deleted && r.p.d != nil {
				r.p.d.checkReference("comment", r.p.part, c)
			}
		case "footnoteRef", "endnoteRef":
			it.Kind = NoteMarkItem
		case "pgNum":
			it.Kind = PageNumberItem
		case "lastRenderedPageBreak":
			it.Kind = RenderedPageBreakItem
		}
		if it.Kind != 0 && !yield(it) {
			return
		}
	}
}

// textBelow returns the text of the w:t elements below n.
func textBelow(n markup.Node) string {
	var b strings.Builder
	for t := range n.Descendants() {
		if isW(t, "t") {
			b.WriteString(t.Text())
		}
	}
	return b.String()
}
