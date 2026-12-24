package document

import (
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// flat is a story as the elements storyElements enters, in order, and where
// each stands, so that the text of every range of it is not looked for from
// its start.
type flat struct {
	nodes []markup.Node
	at    map[markup.Node]int
}

// flattened returns the story at root as one list.
func (d *Document) flattened(root markup.Node) *flat {
	return d.current().flats.get(root, func() *flat {
		f := &flat{at: map[markup.Node]int{}}
		for e := range storyElements(root) {
			if !e.leave {
				f.at[e.node] = len(f.nodes)
				f.nodes = append(f.nodes, e.node)
			}
		}
		return f
	})
}

// textBetween returns the text that lies after the element start and before the
// element end in a story, paragraphs separated by line feeds.
func (d *Document) textBetween(root, start, end markup.Node) string {
	f := d.flattened(root)
	from, ok := f.at[start]
	if to, found := f.at[end]; !ok || found && to < from {
		return ""
	}
	var b strings.Builder
	for _, n := range f.nodes[from+1:] {
		switch {
		case n == end:
			return strings.TrimRight(b.String(), "\n")
		case isW(n, "p"):
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
		case isW(n, "r"):
			for it := range (Run{node: n}).Items() {
				it.writeText(&b)
			}
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// span returns the places of two range markers of a story. A marker that stands
// between paragraphs gives the start of the next one or the end of the one
// before.
func (d *Document) span(part *opc.Part, root, start, end markup.Node) (from, to Position, ok bool) {
	from, to = d.positionOf(part, start), d.positionOf(part, end)
	if from.Paragraph.IsZero() {
		f := d.flattened(root)
		if at, ok := f.at[start]; ok {
			for _, n := range f.nodes[at+1:] {
				if isW(n, "p") {
					from = Position{Paragraph{d, part, n}, 0}
					break
				}
			}
		}
	}
	if to.Paragraph.IsZero() {
		f := d.flattened(root)
		at, ok := f.at[end]
		if !ok {
			at = len(f.nodes)
		}
		for i := at - 1; i >= 0; i-- {
			if isW(f.nodes[i], "p") {
				to = Paragraph{d, part, f.nodes[i]}.end()
				break
			}
		}
	}
	return from, to, !from.Paragraph.IsZero() && !to.Paragraph.IsZero()
}

// Bookmark is a named range of a story (ECMA-376 Part 1, 17.13.6).
type Bookmark struct {
	// Name is what links and fields refer to. Names that begin with an
	// underscore are hidden ones the application made.
	Name string

	story      *Story
	start, end markup.Node // end is zero for a bookmark that is not closed
}

// Bookmarks returns the bookmarks of the document, story by story in the order
// they start.
func (d *Document) Bookmarks() ([]*Bookmark, error) {
	stories, err := d.Stories()
	if err != nil {
		return nil, err
	}
	var out []*Bookmark
	for _, s := range stories {
		open := map[string]*Bookmark{}
		for e := range storyElements(s.node) {
			if e.leave {
				continue
			}
			switch wName(e.node) {
			case "bookmarkStart":
				b := &Bookmark{Name: attrS(e.node, "name"), story: s, start: e.node}
				open[attrS(e.node, "id")] = b
				out = append(out, b)
			case "bookmarkEnd":
				if b := open[attrS(e.node, "id")]; b != nil {
					b.end = e.node
				}
			}
		}
		for _, b := range open {
			if b.end.IsZero() {
				d.once("docx.bookmark-unclosed", s.part.Name(), "a bookmark has no end")
				break
			}
		}
	}
	return out, nil
}

// Bookmark returns the bookmark with the name, ignoring case as Word does.
func (d *Document) Bookmark(name string) (*Bookmark, bool) {
	x, err := d.index()
	if err != nil {
		return nil, false
	}
	start, ambiguous := x.find(itemKey{kind: itemBookmark, value: strings.ToLower(name)}, func(n markup.Node) bool {
		return inStory(n) && strings.EqualFold(attrS(n, "name"), name)
	})
	if start.IsZero() {
		return nil, false
	}
	if !ambiguous {
		id := attrS(start, "id")
		var end markup.Node
		if end, ambiguous = x.find(itemKey{start.Document(), itemBookmarkEnd, id}, func(n markup.Node) bool {
			return inStory(n) && attrS(n, "id") == id
		}); !ambiguous {
			return &Bookmark{Name: attrS(start, "name"), story: x.storyAt(d, start), start: start, end: end}, true
		}
	}
	all, err := d.Bookmarks()
	if err != nil {
		return nil, false
	}
	for _, b := range all {
		if strings.EqualFold(b.Name, name) {
			return b, true
		}
	}
	return nil, false
}

// Story returns the story that holds the bookmark.
func (b *Bookmark) Story() *Story { return b.story }

// Text returns the text the bookmark covers, "" if it covers none.
func (b *Bookmark) Text() string {
	if b.end.IsZero() {
		return ""
	}
	return b.story.d.textBetween(b.story.node, b.start, b.end)
}

// Range returns the places where the bookmark begins and ends.
func (b *Bookmark) Range() (from, to Position, ok bool) {
	if b.end.IsZero() {
		return Position{}, Position{}, false
	}
	return b.story.d.span(b.story.part, b.story.node, b.start, b.end)
}

// Remove deletes the bookmark. The content it covers stays.
func (b *Bookmark) Remove() error {
	if !b.end.IsZero() {
		if err := b.end.Remove(); err != nil {
			return err
		}
	}
	return b.start.Remove()
}

// maxMarkID returns the largest id of the bookmarks, comments and editing
// ranges of the document.
func (d *Document) maxMarkID() (int, error) {
	x, err := d.index()
	if err != nil {
		return 0, err
	}
	return x.mark, nil
}

// AddBookmark names the content between two places. It fails with
// [diag.ErrInvalid] if the name is not one Word accepts (a letter or
// underscore, then letters, digits and underscores, 40 characters in all) or is
// in use.
func (d *Document) AddBookmark(name string, from, to Position) (*Bookmark, error) {
	if !bookmarkName(name) {
		return nil, invalid("docx.bookmark-name", "not a bookmark name: "+name)
	}
	if _, taken := d.Bookmark(name); taken {
		return nil, invalid("docx.bookmark-exists", "there is a bookmark "+name)
	}
	id, err := d.maxMarkID()
	if err != nil {
		return nil, err
	}
	start, end, err := addRange(from, to, "bookmarkStart", "bookmarkEnd", itoa(id+1), "name", name)
	if err != nil {
		return nil, err
	}
	return &Bookmark{Name: name, story: d.storyOf(from.Paragraph), start: start, end: end}, nil
}

// AddBookmark names the content of the paragraph; see [Document.AddBookmark].
func (p Paragraph) AddBookmark(name string) (*Bookmark, error) {
	return p.d.AddBookmark(name, Position{p, 0}, p.end())
}

// addRange puts a pair of range markers around what lies between two places.
// extra are further attributes of the start.
func addRange(from, to Position, startName, endName, id string, extra ...string) (start, end markup.Node, err error) {
	if from.Paragraph.IsZero() || to.Paragraph.IsZero() || from.Paragraph.part != to.Paragraph.part ||
		from.Paragraph == to.Paragraph && from.Offset > to.Offset {
		return start, end, invalid("docx.range", "the range does not run forwards within one story")
	}
	if from.Offset < 0 || from.Offset > from.Paragraph.Len() {
		return start, end, invalid("docx.position", "the offset is outside the paragraph")
	}
	t := writer(to.Paragraph.node)
	if end, err = insertAt(to, t.el(endName, "", "id", id)); err != nil {
		return start, end, err
	}
	fragment := t.el(startName, "", append([]string{"id", id}, extra...)...)
	// The start goes before the end where the two are at one place.
	if from == to {
		start, err = end.InsertXMLBefore(fragment)
		return start, end, err
	}
	start, err = insertAt(from, fragment)
	return start, end, err
}

func bookmarkName(s string) bool {
	n := 0
	for i, r := range s {
		n++
		letter := r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r > 127
		if !letter && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return n > 0 && n <= 40
}

// Link is a hyperlink element of a story (w:hyperlink). Links made with
// HYPERLINK fields are fields, not links.
type Link struct {
	d    *Document
	part *opc.Part
	node markup.Node
}

func (c container) links() []*Link {
	var out []*Link
	for e := range storyElements(c.node) {
		if !e.leave && isW(e.node, "hyperlink") {
			out = append(out, &Link{c.d, c.part, e.node})
		}
	}
	return out
}

// Hyperlinks returns the links of the container in order, those of table cells
// included.
func (c container) Hyperlinks() []*Link { return c.links() }

// Hyperlinks returns the links of the paragraph in order.
func (p Paragraph) Hyperlinks() []*Link { return container(p).links() }

// Node returns the w:hyperlink element.
func (l *Link) Node() markup.Node { return l.node }

// Target returns where the link leads.
func (l *Link) Target() Hyperlink {
	h := Hyperlink{Anchor: attrS(l.node, "anchor"), Tooltip: attrS(l.node, "tooltip")}
	if id, ok := l.node.Attr(nsR, "id"); ok {
		if rels, err := l.part.Relationships(); err == nil {
			if rel, ok := rels.ByID(id); ok && rel.External {
				h.URL = rel.Target
			}
		}
	}
	return h
}

// Text returns the text of the link.
func (l *Link) Text() string {
	var b strings.Builder
	for e := range storyElements(l.node) {
		if !e.leave && isW(e.node, "r") {
			for it := range (Run{node: e.node}).Items() {
				it.writeText(&b)
			}
		}
	}
	return b.String()
}

// SetTarget changes where the link leads and its tooltip.
func (l *Link) SetTarget(h Hyperlink) error {
	if h.URL == "" && h.Anchor == "" {
		return invalid("docx.hyperlink", "a hyperlink needs an address")
	}
	old, had := l.node.Attr(nsR, "id")
	if h.URL != l.Target().URL {
		l.node.RemoveAttr(nsR, "id")
		if had {
			if err := dropRelationship(l.part, l.node.Document().Root(), old); err != nil {
				return err
			}
		}
		if h.URL != "" {
			rels, err := l.part.Relationships()
			if err != nil {
				return err
			}
			rel := rels.AddExternal(relBase+"hyperlink", h.URL)
			prefix, ok := l.node.LookupPrefix(nsR)
			if !ok || prefix == "" {
				if err := l.node.SetAttr(markup.XMLNSNamespace, "r", nsR); err != nil {
					return err
				}
			}
			if err := l.node.SetAttr(nsR, "id", rel.ID); err != nil {
				return err
			}
		}
	}
	for _, a := range []struct{ name, value string }{{"anchor", h.Anchor}, {"tooltip", h.Tooltip}} {
		if a.value == "" {
			l.node.RemoveAttr(nsW, a.name)
		} else if err := setW(l.node, a.name, a.value); err != nil {
			return err
		}
	}
	return nil
}

// dropRelationship removes a relationship of the part that nothing below root,
// the root of its tree, uses.
func dropRelationship(part *opc.Part, root markup.Node, id string) error {
	for n := range root.Descendants() {
		for a := range n.Attrs() {
			if a.Name.Space == nsR && a.Value == id {
				return nil
			}
		}
	}
	rels, err := part.Relationships()
	if err != nil {
		return err
	}
	rels.Remove(id)
	return nil
}

// Unlink removes the link and keeps its text, without the character style of
// links.
func (l *Link) Unlink() error {
	for n := range l.node.Descendants() {
		if isW(n, "rStyle") && val(n) == "Hyperlink" {
			rPr := n.Parent()
			if err := n.Remove(); err != nil {
				return err
			}
			if err := dropEmpty(rPr); err != nil {
				return err
			}
			break
		}
	}
	id, had := l.node.Attr(nsR, "id")
	l.node.RemoveAttr(nsR, "id")
	if had {
		if err := dropRelationship(l.part, l.node.Document().Root(), id); err != nil {
			return err
		}
	}
	return l.node.Unwrap()
}

// Remove deletes the link with its text.
func (l *Link) Remove() error {
	id, had := l.node.Attr(nsR, "id")
	if err := l.d.release(l.part, []markup.Node{l.node}); err != nil {
		return err
	}
	l.node.RemoveAttr(nsR, "id")
	if had {
		if err := dropRelationship(l.part, l.node.Document().Root(), id); err != nil {
			return err
		}
	}
	return l.node.Remove()
}
