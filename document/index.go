package document

import (
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// itemIndex is what adding and finding items needs to know of the whole
// document. It is brought up to date from the elements added to the trees since
// it was last read, so edits keep it valid and adding many items does not walk
// the document once for each. Elements that were removed stay in it: the
// largest ids count them, and lookups leave them out.
type itemIndex struct {
	marks map[*markup.Document]markup.Mark
	parts map[*markup.Document]*opc.Part

	// The largest ids in use: of bookmarks, comments and editing exceptions,
	// of content controls, of drawings, of footnotes and endnotes, and of
	// paragraphs.
	mark, control, drawing, footnote, endnote int
	para                                      uint64

	elements map[itemKey][]markup.Node

	// While the index is first built: the comment markers, to be checked.
	reading bool
	markers []markup.Node
}

type itemKind uint8

const (
	itemBookmark    itemKind = iota + 1 // bookmarkStart, by lower-cased name
	itemBookmarkEnd                     // by id
	itemRangeStart                      // commentRangeStart, by id
	itemRangeEnd                        // by id
	itemReference                       // commentReference, by id
	itemParagraph                       // paragraphs by w14:paraId
	itemEntry                           // extension parts, by attribute and value
)

type itemKey struct {
	doc   *markup.Document // nil to look in every part
	kind  itemKind
	value string
}

// maxParaID bounds the paragraph ids new ones are numbered after, leaving room
// below the 0x80000000 that [MS-DOCX] sets.
const maxParaID = 0x7FFFFF00

// storyRelations are the parts that hold stories, beside the main part.
var storyRelations = []string{"header", "footer", "footnotes", "endnotes", "comments"}

// index returns the index, up to date with every story part.
func (d *Document) index() (*itemIndex, error) {
	if _, err := d.mainRoot(); err != nil {
		return nil, err
	}
	rels, err := d.main.Relationships()
	if err != nil {
		return nil, err
	}
	for _, kind := range storyRelations {
		for r := range rels.ByType(relBase + kind) {
			if p := rels.Part(r); p != nil {
				// A part that cannot be read is reported where it is used.
				_, _ = d.parse(p)
			}
		}
	}
	d.indexMu.Lock()
	defer d.indexMu.Unlock()
	x := d.items
	first := x == nil
	if first {
		x = &itemIndex{marks: map[*markup.Document]markup.Mark{}, parts: map[*markup.Document]*opc.Part{}, elements: map[itemKey][]markup.Node{}, reading: true}
		d.items = x
	}
	d.mu.Lock()
	trees := slices.Clone(d.parsed)
	d.mu.Unlock()
	for _, t := range trees {
		x.parts[t.doc] = t.part
		added, now := t.doc.Since(x.marks[t.doc])
		for n := range added {
			x.add(n)
		}
		x.marks[t.doc] = now
	}
	if first {
		d.checkCommentMarkers(x, x.markers)
		x.reading, x.markers = false, nil
	}
	return x, nil
}

func (x *itemIndex) keep(k itemKey, n markup.Node) { x.elements[k] = append(x.elements[k], n) }

func largestID(n markup.Node, largest *int) {
	if id, ok := intAttr(n, "id"); ok {
		*largest = max(*largest, id)
	}
}

func (x *itemIndex) add(n markup.Node) {
	name := n.Name()
	switch name.Space {
	case nsW:
		switch name.Local {
		case "bookmarkStart":
			largestID(n, &x.mark)
			x.keep(itemKey{kind: itemBookmark, value: strings.ToLower(attrS(n, "name"))}, n)
		case "bookmarkEnd":
			x.keep(itemKey{n.Document(), itemBookmarkEnd, attrS(n, "id")}, n)
		case "commentRangeStart":
			largestID(n, &x.mark)
			if x.reading {
				x.markers = append(x.markers, n)
			}
			x.keep(itemKey{kind: itemRangeStart, value: attrS(n, "id")}, n)
		case "commentRangeEnd":
			if x.reading {
				x.markers = append(x.markers, n)
			}
			x.keep(itemKey{kind: itemRangeEnd, value: attrS(n, "id")}, n)
		case "commentReference":
			largestID(n, &x.mark)
			if x.reading {
				x.markers = append(x.markers, n)
			}
			x.keep(itemKey{kind: itemReference, value: attrS(n, "id")}, n)
		case "permStart", "comment":
			largestID(n, &x.mark)
		case "footnote":
			largestID(n, &x.footnote)
		case "endnote":
			largestID(n, &x.endnote)
		case "id":
			if isW(n.Parent(), "sdtPr") {
				if v, ok := intAttr(n, "val"); ok {
					x.control = max(x.control, v)
				}
			}
		case "p":
			if v, ok := n.Attr(nsW14, "paraId"); ok {
				if id, err := strconv.ParseUint(v, 16, 32); err == nil && id < maxParaID {
					x.para = max(x.para, id)
				}
				x.keep(itemKey{kind: itemParagraph, value: strings.ToUpper(v)}, n)
			}
		}
	case nsWP:
		if name.Local == "docPr" {
			x.drawing = max(x.drawing, int(emuAttr(n, "id")))
		}
	case nsW15, nsW16cid, nsW16cex:
		for _, a := range [...]string{"paraId", "durableId"} {
			if v, ok := n.Attr(name.Space, a); ok {
				x.keep(itemKey{n.Document(), itemEntry, a + " " + strings.ToUpper(v)}, n)
			}
		}
	}
}

// inStory reports whether the element is part of what a story reads as: in its
// tree, and neither deleted, moved away nor in the branch for older readers.
func inStory(n markup.Node) bool {
	for p := n.Parent(); !p.IsZero(); p = p.Parent() {
		if p.Kind() == markup.DocumentNode {
			return true
		}
		if isW(p, "del") || isW(p, "moveFrom") || p.Name().Space == nsMC && p.Name().Local == "Fallback" {
			return false
		}
	}
	return false
}

// find returns the element under the key that passes: nil for none, and
// ambiguous when more than one does, which only reading the stories in order
// settles.
func (x *itemIndex) find(k itemKey, passes func(markup.Node) bool) (found markup.Node, ambiguous bool) {
	for _, n := range x.elements[k] {
		if n == found || !passes(n) {
			continue
		}
		if !found.IsZero() {
			return found, true
		}
		found = n
	}
	return found, false
}

// storyAt returns the story that holds the element.
func (x *itemIndex) storyAt(d *Document, n markup.Node) *Story {
	return d.storyOf(Paragraph{d, x.parts[n.Document()], n})
}
