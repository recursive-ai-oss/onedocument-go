package document

import (
	"iter"
	"slices"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// Tracked changes (ECMA-376 Part 1, 17.13.5).

// RevisionKind says what a tracked change did.
type RevisionKind uint8

// The revision kinds. The names String gives follow the elements.
const (
	InsertedContent         RevisionKind = iota + 1 // w:ins
	DeletedContent                                  // w:del
	MovedFromContent                                // w:moveFrom, the source of a move
	MovedToContent                                  // w:moveTo, its destination
	InsertedMark                                    // an inserted paragraph mark
	DeletedMark                                     // a deleted paragraph mark
	MovedFromMark                                   // a paragraph mark that was moved away
	MovedToMark                                     // a paragraph mark that was moved here
	RunPropertyChange                               // w:rPrChange of a run
	MarkPropertyChange                              // w:rPrChange of a paragraph mark
	ParagraphPropertyChange                         // w:pPrChange
	SectionPropertyChange                           // w:sectPrChange
	TablePropertyChange                             // w:tblPrChange
	TableExceptionChange                            // w:tblPrExChange
	TableGridChange                                 // w:tblGridChange
	RowPropertyChange                               // w:trPrChange
	CellPropertyChange                              // w:tcPrChange
	InsertedRow                                     // w:ins in w:trPr
	DeletedRow                                      // w:del in w:trPr
	InsertedCell                                    // w:cellIns
	DeletedCell                                     // w:cellDel
	MergedCell                                      // w:cellMerge
	NumberingChanged                                // w:numberingChange
	NumberingInserted                               // w:ins in w:numPr
	InsertedMathControl                             // w:ins in m:ctrlPr
	DeletedMathControl                              // w:del in m:ctrlPr
	InsertedCustomXML                               // w:customXmlInsRangeStart
	DeletedCustomXML                                // w:customXmlDelRangeStart
	MovedFromCustomXML                              // w:customXmlMoveFromRangeStart
	MovedToCustomXML                                // w:customXmlMoveToRangeStart
)

var revisionNames = [...]string{"", "insert", "delete", "moveFrom", "moveTo", "markInsert", "markDelete",
	"markMoveFrom", "markMoveTo", "runProperties", "markProperties", "paragraphProperties", "sectionProperties",
	"tableProperties", "tableExceptions", "tableGrid", "rowProperties", "cellProperties", "rowInsert", "rowDelete",
	"cellInsert", "cellDelete", "cellMerge", "numberingChange", "numberingInsert", "mathInsert", "mathDelete",
	"customXmlInsert", "customXmlDelete", "customXmlMoveFrom", "customXmlMoveTo"}

// String returns the name of the kind, such as "insert", "markDelete" or
// "runProperties"; "" for a value that is no kind.
func (k RevisionKind) String() string {
	if int(k) < len(revisionNames) {
		return revisionNames[k]
	}
	return ""
}

// RevisionScope is what a change is made to.
type RevisionScope int

// The scopes of a revision.
const (
	ContentScope       RevisionScope = iota + 1 // inserted, deleted or moved content, math and custom XML included
	ParagraphMarkScope                          // a paragraph mark
	FormattingScope                             // run, mark, paragraph or section properties
	TableScope                                  // a table, its grid, rows or cells
	NumberingScope                              // list numbering
)

var scopeNames = [...]string{"", "content", "paragraphMark", "formatting", "table", "numbering"}

// String returns "content", "paragraphMark", "formatting", "table" or
// "numbering"; "" for a value that is no scope.
func (s RevisionScope) String() string {
	if s >= 0 && int(s) < len(scopeNames) {
		return scopeNames[s]
	}
	return ""
}

// Scope returns what a change of the kind is made to; 0 for a value that is no
// kind.
func (k RevisionKind) Scope() RevisionScope {
	switch {
	case k >= InsertedContent && k <= MovedToContent, k >= InsertedMathControl && k <= MovedToCustomXML:
		return ContentScope
	case k >= InsertedMark && k <= MovedToMark:
		return ParagraphMarkScope
	case k >= RunPropertyChange && k <= SectionPropertyChange:
		return FormattingScope
	case k >= TablePropertyChange && k <= MergedCell:
		return TableScope
	case k == NumberingChanged || k == NumberingInserted:
		return NumberingScope
	}
	return 0
}

// Revision is one tracked change. It is a view of the element that records it,
// and is no longer usable once it has been accepted or rejected.
type Revision struct {
	Kind RevisionKind
	// ID is the w:id of the change. One change may be recorded by several
	// elements that share it.
	ID int
	// Author is "" where none is recorded, as for a table grid change.
	Author string
	// Date is zero where none is recorded.
	Date time.Time

	d        *Document
	part     *opc.Part
	node     markup.Node
	moveName string
	// rangeStart is the start marker of the move or custom XML range the
	// change is in, and rangeEnd the matching end marker.
	rangeStart, rangeEnd markup.Node
}

// Part returns the part that holds the revision.
func (r Revision) Part() *opc.Part { return r.part }

// Node returns the element that records the revision.
func (r Revision) Node() markup.Node { return r.node }

// MoveName returns the name that pairs the source and the destination of a
// move, "" for anything else.
func (r Revision) MoveName() string { return r.moveName }

// Paragraph returns the paragraph that holds the revision: for a change to a
// paragraph mark, the paragraph the mark ends. It reports false for a change
// recorded outside any paragraph, as those of a table, a row or a cell and of
// the last section are.
func (r Revision) Paragraph() (Paragraph, bool) {
	for n := r.node; !n.IsZero(); n = n.Parent() {
		if name := n.Name(); name.Space == nsW && name.Local == "p" {
			return Paragraph{r.d, r.part, n}, true
		}
	}
	return Paragraph{}, false
}

// In reports whether the revision is recorded inside the block.
func (r Revision) In(b Block) bool {
	target := b.Node()
	for n := r.node; !n.IsZero(); n = n.Parent() {
		if n == target {
			return true
		}
	}
	return false
}

// Text returns the text of an inserted, deleted or moved piece of content, and
// "" for other kinds.
func (r Revision) Text() string {
	switch r.Kind {
	case InsertedContent, DeletedContent, MovedFromContent, MovedToContent:
	default:
		return ""
	}
	var b strings.Builder
	var fields []bool
	stack := []markup.Node{r.node}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch name := n.Name(); {
		case name.Space == nsW && name.Local == "r":
			writeRunText(&b, Run{Paragraph{r.d, r.part, markup.Node{}}, n}, &fields)
		case name.Space == nsM && name.Local == "t":
			b.WriteString(n.Text())
		default:
			stack = pushKids(stack, n)
		}
	}
	return b.String()
}

// writeRunText writes the text of a run, deleted text included, leaving out
// field codes. fields holds, for each open complex field, whether its code is
// being read.
func writeRunText(b *strings.Builder, r Run, fields *[]bool) {
	for it := range r.items(true) {
		switch it.Kind {
		case FieldBeginItem:
			*fields = append(*fields, true)
		case FieldSeparateItem:
			if n := len(*fields); n > 0 {
				(*fields)[n-1] = false
			}
		case FieldEndItem:
			if n := len(*fields); n > 0 {
				*fields = (*fields)[:n-1]
			}
		default:
			if !slices.Contains(*fields, true) {
				it.writeText(b)
			}
		}
	}
}

// revisionParts returns the parts that can hold tracked changes: the main part,
// then those of headers, footers, notes, comments, styles, numbering and the
// glossary.
func (d *Document) revisionParts() ([]*opc.Part, []markup.Node, error) {
	root, err := d.mainRoot()
	if err != nil {
		return nil, nil, err
	}
	parts, roots := []*opc.Part{d.main}, []markup.Node{root}
	rels, err := d.main.Relationships()
	if err != nil {
		return parts, roots, nil
	}
	seen := map[*opc.Part]bool{d.main: true}
	for _, kind := range []string{"header", "footer", "footnotes", "endnotes", "comments", "styles", "numbering", "glossaryDocument"} {
		for r := range rels.ByType(relBase + kind) {
			p := rels.Part(r)
			if p == nil || seen[p] {
				continue
			}
			seen[p] = true
			if n := d.root(p, ""); !n.IsZero() {
				parts, roots = append(parts, p), append(roots, n)
			}
		}
	}
	return parts, roots, nil
}

var (
	contentKinds = map[string]RevisionKind{"ins": InsertedContent, "del": DeletedContent, "moveFrom": MovedFromContent, "moveTo": MovedToContent}
	markKinds    = map[string]RevisionKind{"ins": InsertedMark, "del": DeletedMark, "moveFrom": MovedFromMark, "moveTo": MovedToMark}
	changeKinds  = map[string]RevisionKind{"pPrChange": ParagraphPropertyChange, "sectPrChange": SectionPropertyChange,
		"tblPrChange": TablePropertyChange, "tblPrExChange": TableExceptionChange, "tblGridChange": TableGridChange,
		"trPrChange": RowPropertyChange, "tcPrChange": CellPropertyChange, "numberingChange": NumberingChanged,
		"cellIns": InsertedCell, "cellDel": DeletedCell, "cellMerge": MergedCell}
	customKinds = map[string]RevisionKind{"customXmlInsRangeStart": InsertedCustomXML, "customXmlDelRangeStart": DeletedCustomXML,
		"customXmlMoveFromRangeStart": MovedFromCustomXML, "customXmlMoveToRangeStart": MovedToCustomXML}
)

// revisionKind tells what revision an element records, 0 for none.
func revisionKind(n markup.Node) RevisionKind {
	name := wName(n)
	if name == "" {
		return 0
	}
	parent := n.Parent()
	if k, ok := contentKinds[name]; ok {
		switch up := parent.LocalName(); {
		case up == "ctrlPr" || up == "rPr" && parent.Parent().LocalName() == "ctrlPr":
			if name == "ins" {
				return InsertedMathControl
			}
			return DeletedMathControl
		case up == "rPr":
			return markKinds[name]
		case up == "trPr":
			if name == "ins" {
				return InsertedRow
			}
			return DeletedRow
		case up == "numPr":
			return NumberingInserted
		}
		return k
	}
	if name == "rPrChange" {
		if parent.Parent().LocalName() == "pPr" {
			return MarkPropertyChange
		}
		return RunPropertyChange
	}
	if k, ok := changeKinds[name]; ok {
		return k
	}
	return customKinds[name]
}

// rangeFamily returns "moveFrom", "customXmlIns" and the like for a range
// marker, and whether it starts the range.
func rangeFamily(n markup.Node) (family string, start, ok bool) {
	name := wName(n)
	if f, found := strings.CutSuffix(name, "RangeStart"); found {
		return f, true, strings.HasPrefix(f, "move") || strings.HasPrefix(f, "customXml")
	}
	if f, found := strings.CutSuffix(name, "RangeEnd"); found {
		return f, false, strings.HasPrefix(f, "move") || strings.HasPrefix(f, "customXml")
	}
	return "", false, false
}

// markerRange is a move or custom XML range of a part.
type markerRange struct {
	family     string
	start, end markup.Node
	name       string
	closed     bool
}

// scan is what a walk over a part finds.
type scan struct {
	revisions []Revision
	ranges    []*markerRange
}

// scanPart lists the revisions below root in document order. The copy that
// mc:Fallback holds of content is not listed, nor what a change record says was
// there before.
func (d *Document) scanPart(part *opc.Part, root markup.Node) scan {
	var out scan
	// The ranges open in each family, the innermost last; closed ones are
	// dropped when they come to the top.
	open := map[string][]*markerRange{}
	byID := map[[2]string]*markerRange{}
	type frame struct {
		node  markup.Node
		leave bool
		marks []int // the mark revisions of a paragraph
	}
	stack := []frame{{node: root}}
	var paragraphs []*frame
	// assign gives a revision the innermost range open that it belongs to.
	assign := func(i int) {
		r := &out.revisions[i]
		family := ""
		switch r.Kind {
		case MovedFromContent, MovedFromMark:
			family = "moveFrom"
		case MovedToContent, MovedToMark:
			family = "moveTo"
		default:
			return
		}
		for s := open[family]; len(s) > 0; s = s[:len(s)-1] {
			if m := s[len(s)-1]; !m.closed {
				r.moveName, r.rangeStart = m.name, m.start
				open[family] = s
				return
			}
		}
		open[family] = nil
	}
	for len(stack) > 0 {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := f.node
		if f.leave {
			// A paragraph mark stands at the end of its paragraph.
			for _, i := range paragraphs[len(paragraphs)-1].marks {
				assign(i)
			}
			paragraphs = paragraphs[:len(paragraphs)-1]
			continue
		}
		if n.Is(nsMC, "Fallback") {
			continue
		}
		if family, start, ok := rangeFamily(n); ok {
			if start {
				m := &markerRange{family: family, start: n, name: attrS(n, "name")}
				out.ranges, open[family] = append(out.ranges, m), append(open[family], m)
				byID[[2]string{family, attrS(n, "id")}] = m
			} else if m := byID[[2]string{family, attrS(n, "id")}]; m != nil && !m.closed {
				m.end, m.closed = n, true
			}
		}
		if k := revisionKind(n); k != 0 {
			d.checkRevision(part, n, k)
			r := Revision{Kind: k, Author: attrS(n, "author"), Date: parseDate(attrS(n, "date")), d: d, part: part, node: n}
			r.ID, _ = intAttr(n, "id")
			if k >= InsertedCustomXML {
				r.rangeStart = n
			}
			out.revisions = append(out.revisions, r)
			i := len(out.revisions) - 1
			if k >= InsertedMark && k <= MovedToMark && len(paragraphs) > 0 {
				p := paragraphs[len(paragraphs)-1]
				p.marks = append(p.marks, i)
			} else {
				assign(i)
			}
		}
		if name := wName(n); strings.HasSuffix(name, "PrChange") || name == "tblGridChange" {
			continue
		} else if name == "p" {
			paragraphs = append(paragraphs, &frame{})
			stack = append(stack, frame{leave: true})
		}
		mark := len(stack)
		for c := range n.Elements() {
			stack = append(stack, frame{node: c})
		}
		slices.Reverse(stack[mark:])
	}
	ends := map[markup.Node]markup.Node{}
	for _, m := range out.ranges {
		ends[m.start] = m.end
	}
	for i := range out.revisions {
		if r := &out.revisions[i]; !r.rangeStart.IsZero() {
			r.rangeEnd = ends[r.rangeStart]
		}
	}
	return out
}

func parseDate(s string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// Revisions returns every tracked change of the document: those of the body,
// headers, footers, footnotes, endnotes, comments, styles and numbering, part
// by part and in document order within a part.
func (d *Document) Revisions() ([]Revision, error) {
	parts, roots, err := d.revisionParts()
	if err != nil {
		return nil, err
	}
	var out []Revision
	for i, p := range parts {
		out = append(out, d.scanPart(p, roots[i]).revisions...)
	}
	return out, nil
}

// View selects how text with tracked changes is read.
type View uint8

// The views.
const (
	// Accepted reads the document as it would be with every change accepted.
	Accepted View = iota
	// Original reads it as it would be with every change rejected.
	Original
	// Marked reads everything: what is there and what has been taken away.
	Marked
)

// Change says what a tracked change does to a piece of content or a paragraph
// mark.
type Change uint8

// The changes.
const (
	Unchanged Change = iota
	Inserted
	Deleted
	MovedFrom
	MovedTo
)

var changeNames = [...]string{"", "insert", "delete", "moveFrom", "moveTo"}

// String returns "insert", "delete", "moveFrom", "moveTo" or, for no change,
// "".
func (c Change) String() string {
	if int(c) < len(changeNames) {
		return changeNames[c]
	}
	return ""
}

func changeOf(n markup.Node) Change {
	switch wName(n) {
	case "ins":
		return Inserted
	case "del":
		return Deleted
	case "moveFrom":
		return MovedFrom
	case "moveTo":
		return MovedTo
	}
	return Unchanged
}

// hides reports whether content with the change is absent from the view.
func (v View) hides(c Change) bool {
	switch v {
	case Accepted:
		return c == Deleted || c == MovedFrom
	case Original:
		return c == Inserted || c == MovedTo
	}
	return false
}

// hidesAny applies hides to the revision elements among the children of a
// property element.
func (v View) hidesAny(props markup.Node, ins, del string) bool {
	for c := range kids(props) {
		if wName(c) == ins && v.hides(Inserted) || wName(c) == del && v.hides(Deleted) {
			return true
		}
	}
	return false
}

// ParagraphsIn iterates over the paragraphs the view holds, those of table
// cells included and those of text boxes not. Rows and cells that are not there
// in the view are skipped.
func (c container) ParagraphsIn(v View) iter.Seq[Paragraph] {
	return func(yield func(Paragraph) bool) {
		stack := pushKids(nil, c.node)
		for len(stack) > 0 {
			n := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			switch wName(n) {
			case "p":
				if !yield(Paragraph{c.d, c.part, n}) {
					return
				}
			case "tbl", "customXml":
				stack = pushKids(stack, n)
			case "sdt":
				stack = pushKids(stack, child(n, "sdtContent"))
			case "tr":
				if !v.hidesAny(child(n, "trPr"), "ins", "del") {
					stack = pushKids(stack, n)
				}
			case "tc":
				if !v.hidesAny(child(n, "tcPr"), "cellIns", "cellDel") {
					stack = pushKids(stack, n)
				}
			case "ins", "del", "moveFrom", "moveTo":
				if !v.hides(changeOf(n)) {
					stack = pushKids(stack, n)
				}
			}
		}
	}
}

// MarkChange returns what tracked changes did to the paragraph mark. A mark
// that is absent from a view joins the paragraph to the one after it.
func (p Paragraph) MarkChange() Change {
	var out Change
	for c := range kids(child(p.pPr(), "rPr")) {
		if k := changeOf(c); k == Deleted || k == MovedFrom || out == Unchanged {
			if k != Unchanged {
				out = k
			}
		}
	}
	return out
}

// JoinsNextIn reports whether the paragraph's mark is absent from the view, so
// that its content reads on into the next paragraph.
func (p Paragraph) JoinsNextIn(v View) bool {
	for c := range kids(child(p.pPr(), "rPr")) {
		if v.hides(changeOf(c)) {
			return true
		}
	}
	return false
}

// Segment is a stretch of a paragraph's text in one state of change.
type Segment struct {
	Text   string
	Change Change
}

// Segments returns the text of the paragraph in the [Marked] view, in order.
// Field codes are left out. Where changes nest, as a deletion inside an
// insertion, the innermost one is reported.
func (p Paragraph) Segments() []Segment { return p.segments(Marked) }

// TextIn returns the text of the paragraph as the view reads it, without
// joining it to its neighbours; see [Paragraph.JoinsNextIn].
func (p Paragraph) TextIn(v View) string {
	var b strings.Builder
	for _, s := range p.segments(v) {
		b.WriteString(s.Text)
	}
	return b.String()
}

func (p Paragraph) segments(v View) []Segment {
	var out []Segment
	var fields []bool
	var b strings.Builder
	current := Unchanged
	flush := func() {
		if b.Len() > 0 {
			out = append(out, Segment{b.String(), current})
			b.Reset()
		}
	}
	type frame struct {
		node   markup.Node
		change Change
	}
	var stack []frame
	push := func(n markup.Node, c Change) {
		mark := len(stack)
		for k := range kids(n) {
			stack = append(stack, frame{k, c})
		}
		slices.Reverse(stack[mark:])
	}
	push(p.node, Unchanged)
	for len(stack) > 0 {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if f.change != current {
			flush()
			current = f.change
		}
		name := f.node.Name()
		switch {
		case name.Space == nsM && (name.Local == "oMath" || name.Local == "oMathPara"):
			for n := range f.node.Descendants() {
				if n.Is(nsM, "t") && !slices.Contains(fields, true) {
					b.WriteString(n.Text())
				}
			}
		case name.Space != nsW:
		case name.Local == "r":
			writeRunText(&b, Run{p, f.node}, &fields)
		case name.Local == "sdt":
			push(child(f.node, "sdtContent"), f.change)
		case contentKinds[name.Local] != 0:
			if c := changeOf(f.node); !v.hides(c) {
				push(f.node, c)
			}
		case !wrapped(f.node).IsZero():
			push(f.node, f.change)
		}
	}
	flush()
	return out
}
