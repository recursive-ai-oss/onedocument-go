package document

import (
	"iter"
	"recursiveai.org/go/onedocument/diag"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

func itoa(i int) string { return strconv.Itoa(i) }

// StoryKind says what a story is.
type StoryKind uint8

// The story kinds, in the order [Document.Stories] yields them; text boxes
// follow the story that holds them.
const (
	BodyStory StoryKind = iota + 1
	HeaderStory
	FooterStory
	FootnoteStory
	EndnoteStory
	CommentStory
	TextBoxStory
)

var storyNames = [...]string{"", "body", "header", "footer", "footnote", "endnote", "comment", "textbox"}

// String returns "body", "header", "footer", "footnote", "endnote", "comment"
// or "textbox".
func (k StoryKind) String() string {
	if int(k) < len(storyNames) {
		return storyNames[k]
	}
	return ""
}

// Block is a [Paragraph] or a [Table].
type Block interface {
	// Node returns the element of the block.
	Node() markup.Node
	isBlock()
}

// container is an element that holds blocks.
type container struct {
	d    *Document
	part *opc.Part
	node markup.Node
}

// Story is one flow of text: the body, a header or footer, a footnote, endnote
// or comment, or the content of a text box.
type Story struct {
	container
	kind StoryKind
	id   int
}

// Kind returns what the story is.
func (s *Story) Kind() StoryKind { return s.kind }

// ID returns the id of a footnote, endnote or comment, and 0 otherwise.
func (s *Story) ID() int { return s.id }

// Part returns the part that holds the story.
func (s *Story) Part() *opc.Part { return s.part }

// Node returns the element whose children are the blocks of the story.
func (c container) Node() markup.Node { return c.node }

// wrapped is what a wrapper element stands for when content is enumerated: the
// element whose children take its place, or the zero Node.
func wrapped(n markup.Node) markup.Node {
	switch wName(n) {
	case "sdt":
		return child(n, "sdtContent")
	case "customXml", "ins", "moveTo", "smartTag", "hyperlink", "fldSimple", "dir", "bdo":
		return n
	}
	return markup.Node{}
}

// walk visits the elements below n that are not wrappers, in document order,
// going into content controls, custom XML and tracked insertions. Deleted and
// moved-away content is not visited. It does not recurse.
func walk(n markup.Node, visit func(markup.Node) bool) bool {
	var arr [16]markup.Node
	pending := pushKids(arr[:0], n)
	for len(pending) > 0 {
		c := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if w := wrapped(c); !w.IsZero() {
			pending = pushKids(pending, w)
			continue
		}
		switch wName(c) {
		case "del", "moveFrom", "sdt":
			continue
		}
		if !visit(c) {
			return false
		}
	}
	return true
}

// pushKids appends the children of n so that the first is popped first.
func pushKids(stack []markup.Node, n markup.Node) []markup.Node {
	mark := len(stack)
	for c := range kids(n) {
		stack = append(stack, c)
	}
	slices.Reverse(stack[mark:])
	return stack
}

func (c container) block(n markup.Node) Block {
	switch wName(n) {
	case "p":
		return Paragraph{c.d, c.part, n}
	case "tbl":
		return Table{c.d, c.part, n}
	}
	return nil
}

// Blocks iterates over the paragraphs and tables in order, going into content
// controls, custom XML and tracked insertions.
func (c container) Blocks() iter.Seq[Block] {
	return func(yield func(Block) bool) {
		walk(c.node, func(n markup.Node) bool {
			b := c.block(n)
			return b == nil || yield(b)
		})
	}
}

// Paragraphs iterates over every paragraph in order, those in table cells
// included. The paragraphs of text boxes are not among them; see
// [Paragraph.TextBoxes].
func (c container) Paragraphs() iter.Seq[Paragraph] {
	return func(yield func(Paragraph) bool) {
		stack := []markup.Node{c.node}
		var buf []markup.Node
		for len(stack) > 0 {
			n := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			switch wName(n) {
			case "p":
				if !yield(Paragraph{c.d, c.part, n}) {
					return
				}
				continue
			}
			buf = buf[:0]
			walk(n, func(k markup.Node) bool {
				switch wName(k) {
				case "p", "tbl", "tr", "tc":
					buf = append(buf, k)
				}
				return true
			})
			for _, k := range slices.Backward(buf) {
				stack = append(stack, k)
			}
		}
	}
}

// Tables iterates over the tables of the container itself; tables nested in
// cells are reached through the cells.
func (c container) Tables() iter.Seq[Table] {
	return func(yield func(Table) bool) {
		for b := range c.Blocks() {
			if t, ok := b.(Table); ok && !yield(t) {
				return
			}
		}
	}
}

// Paragraph returns the i-th paragraph of [Story.Paragraphs], counting from
// zero.
func (c container) Paragraph(i int) (Paragraph, bool) {
	for p := range c.Paragraphs() {
		if i == 0 {
			return p, true
		}
		i--
	}
	return Paragraph{}, false
}

// appendBlock adds a block element at the end of the container: before the
// section properties of a body, and after the cell properties of a cell.
func (c container) appendBlock(fragment string) (markup.Node, error) {
	if s := c.node.Child(nsW, "sectPr"); !s.IsZero() {
		return s.InsertXMLBefore(fragment)
	}
	return c.node.AppendXML(fragment)
}

// AddParagraph appends a paragraph holding text; tabs, line feeds and form
// feeds become tabs, line breaks and page breaks. An empty text gives an empty
// paragraph.
func (c container) AddParagraph(text string) (Paragraph, error) {
	t := writer(c.node)
	n, err := c.appendBlock(t.paragraph(text, ""))
	if err != nil {
		return Paragraph{}, err
	}
	return Paragraph{c.d, c.part, n}, nil
}

func (t tag) paragraph(text, pPr string) string {
	if text != "" {
		pPr += t.el("r", t.runContent(text, "t"))
	}
	return t.el("p", pPr)
}

// Text returns the text of the container: paragraphs separated by line feeds,
// the cells of a table row by tabs.
func (c container) Text() string {
	var b strings.Builder
	x := extractor{d: c.d, noBoxes: true}
	x.blocks(&b, c)
	return strings.TrimSuffix(b.String(), "\n")
}

// Body returns the main story. It parses the main part on first use and fails
// if that part is not well-formed WordprocessingML.
func (d *Document) Body() (*Story, error) {
	if err := d.usable(); err != nil {
		return nil, err
	}
	root, err := d.mainRoot()
	if err != nil {
		return nil, err
	}
	body := root.Child(nsW, "body")
	if body.IsZero() {
		if body, err = d.emptyBody(root); err != nil {
			return nil, err
		}
	}
	return &Story{container{d, d.main, body}, BodyStory, 0}, nil
}

// notes returns the stories of footnotes, endnotes or comments, leaving out the
// separator notes.
func (d *Document) notes(rel, rootName, local string, kind StoryKind) []*Story {
	p := d.related(rel)
	root := d.root(p, rootName)
	var out []*Story
	var seen map[int]bool
	for c := range kids(root) {
		if !isW(c, local) {
			continue
		}
		if t := attrS(c, "type"); t != "" && t != "normal" {
			continue
		}
		id, _ := intAttr(c, "id")
		if seen[id] {
			code := "docx.note-duplicate-id"
			if local == "comment" {
				code = "docx.comment-duplicate-id"
			}
			d.report(code, diag.Repaired, p, c, "two "+local+"s have the id "+itoa(id))
		} else {
			if seen == nil {
				seen = map[int]bool{}
			}
			seen[id] = true
		}
		out = append(out, &Story{container{d, p, c}, kind, id})
	}
	return out
}

// headerFooter returns the story of a header or footer part, or nil.
func (d *Document) headerFooter(p *opc.Part, kind StoryKind) *Story {
	name := "hdr"
	if kind == FooterStory {
		name = "ftr"
	}
	root := d.root(p, name)
	if root.IsZero() {
		return nil
	}
	return &Story{container{d, p, root}, kind, 0}
}

// Stories returns every story of the document: the body, the headers, the
// footers, the footnotes, the endnotes and the comments, each followed by the
// text boxes anchored in it. Headers and footers are in the order of the
// relationships of the main part. A secondary part that cannot be read is left
// out and reported by [Document.Defects].
func (d *Document) Stories() ([]*Story, error) {
	body, err := d.Body()
	if err != nil {
		return nil, err
	}
	return withBoxes(append([]*Story{body}, d.sideStories()...)), nil
}

// sideStories returns the stories outside the main part.
func (d *Document) sideStories() []*Story {
	var base []*Story
	if rels, err := d.main.Relationships(); err == nil {
		for _, k := range []struct {
			rel  string
			kind StoryKind
		}{{"header", HeaderStory}, {"footer", FooterStory}} {
			seen := map[*opc.Part]bool{}
			for r := range rels.ByType(relBase + k.rel) {
				if p := rels.Part(r); p != nil && !seen[p] {
					seen[p] = true
					if s := d.headerFooter(p, k.kind); s != nil {
						base = append(base, s)
					}
				}
			}
		}
	}
	base = append(base, d.notes("footnotes", "footnotes", "footnote", FootnoteStory)...)
	base = append(base, d.notes("endnotes", "endnotes", "endnote", EndnoteStory)...)
	return append(base, d.notes("comments", "comments", "comment", CommentStory)...)
}

// withBoxes puts after each story the text boxes anchored in it.
func withBoxes(base []*Story) []*Story {
	var out []*Story
	for _, s := range base {
		out = append(out, s)
		if !mayHoldBoxes(s.node) {
			continue
		}
		for p := range s.Paragraphs() {
			for b := range p.TextBoxes() {
				out = append(out, b)
				// Boxes inside boxes follow their host.
				for i := len(out) - 1; i < len(out); i++ {
					for q := range out[i].Paragraphs() {
						for inner := range q.TextBoxes() {
							out = append(out, inner)
						}
					}
				}
			}
		}
	}
	return out
}
