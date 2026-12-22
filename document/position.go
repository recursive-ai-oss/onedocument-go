package document

import (
	"cmp"

	"recursiveai.org/go/onedocument/markup"
)

// Position is a place in the text of a document. It stays valid while the
// document is edited elsewhere, and two positions are equal when they are the
// same place.
type Position struct {
	Paragraph Paragraph
	// Offset counts characters from the start of the paragraph: a tab, break,
	// picture, equation or reference counts as one, and field codes as none
	// (see [Item.Len]).
	Offset int
}

// Len returns the number of positions in the paragraph.
func (p Paragraph) Len() int {
	n := 0
	for _, it := range p.Items() {
		n += it.Len()
	}
	return n
}

var rootRank = map[string]int{"document": 0, "hdr": 1, "ftr": 2, "footnotes": 3, "endnotes": 4, "comments": 5}

// Compare returns -1, 0 or +1 as a comes before, at or after b in reading
// order: the body, then headers, footers, footnotes, endnotes and comments. A
// text box comes after the start of the paragraph that holds it.
func (d *Document) Compare(a, b Position) int {
	x, y := a.Paragraph.node, b.Paragraph.node
	if x == y {
		return cmp.Compare(a.Offset, b.Offset)
	}
	if x.Document() != y.Document() {
		return cmp.Or(
			cmp.Compare(rootRank[x.Document().Root().LocalName()], rootRank[y.Document().Root().LocalName()]),
			cmp.Compare(a.Paragraph.part.Name(), b.Paragraph.part.Name()))
	}
	order := d.order(x.Document())
	return cmp.Compare(order[x], order[y])
}

// order numbers the paragraphs of a part in document order.
func (d *Document) order(doc *markup.Document) map[markup.Node]int {
	return d.current().order.get(doc, func() map[markup.Node]int {
		m := map[markup.Node]int{}
		for n := range doc.Root().Descendants() {
			if isW(n, "p") {
				m[n] = len(m)
			}
		}
		return m
	})
}
