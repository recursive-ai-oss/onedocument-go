package document

import (
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

// Accepting and rejecting tracked changes (ECMA-376 Part 1, 17.13.5).

// Accept accepts the changes, which must be revisions of this document. Those
// already resolved, or removed along with what held them, are passed over.
// Accepting one end of a move leaves the other tracked; to keep a move whole,
// resolve every revision with its [Revision.MoveName].
func (d *Document) Accept(revisions ...Revision) error { return d.settle(revisions, true, false) }

// Reject is [Document.Accept] for rejecting.
func (d *Document) Reject(revisions ...Revision) error { return d.settle(revisions, false, false) }

// AcceptAll accepts every tracked change of the document.
func (d *Document) AcceptAll() error { return d.settle(nil, true, true) }

// RejectAll rejects every tracked change of the document.
func (d *Document) RejectAll() error { return d.settle(nil, false, true) }

// attached reports whether the node is still part of its document.
func attached(n markup.Node) bool {
	for ; !n.IsZero(); n = n.Parent() {
		if n.Kind() == markup.DocumentNode {
			return true
		}
	}
	return false
}

func (d *Document) settle(chosen []Revision, accept, all bool) error {
	parts, roots, err := d.revisionParts()
	if err != nil {
		return err
	}
	want := map[markup.Node]bool{}
	for _, r := range chosen {
		if r.d != d {
			return invalid("docx.revision", "a revision of another document")
		}
		want[r.node] = true
	}
	var gone references
	for i, p := range parts {
		if err := resolvePart(d.scanPart(p, roots[i]), want, accept, all, &gone); err != nil {
			return err
		}
	}
	return d.dropUnreferenced(gone)
}

// references are the ids of the notes and comments that removed content
// referred to.
type references struct{ footnotes, endnotes, comments []string }

func (r *references) leaving(n markup.Node) {
	visit := func(n markup.Node) {
		switch wName(n) {
		case "footnoteReference":
			r.footnotes = append(r.footnotes, attrS(n, "id"))
		case "endnoteReference":
			r.endnotes = append(r.endnotes, attrS(n, "id"))
		case "commentReference":
			r.comments = append(r.comments, attrS(n, "id"))
		}
	}
	visit(n)
	for c := range n.Descendants() {
		visit(c)
	}
}

// dropUnreferenced removes the notes and comments whose last reference went.
func (d *Document) dropUnreferenced(gone references) error {
	if len(gone.footnotes) > 0 {
		if err := d.dropNotes("footnote", gone.footnotes, nil); err != nil {
			return err
		}
	}
	if len(gone.endnotes) > 0 {
		if err := d.dropNotes("endnote", gone.endnotes, nil); err != nil {
			return err
		}
	}
	if len(gone.comments) == 0 {
		return nil
	}
	x, err := d.index()
	if err != nil {
		return err
	}
	var orphans []string
	for _, id := range gone.comments {
		if n, _ := x.find(itemKey{kind: itemReference, value: id}, func(n markup.Node) bool {
			return attached(n) && attrS(n, "id") == id
		}); n.IsZero() {
			orphans = append(orphans, id)
		}
	}
	if len(orphans) == 0 {
		return nil
	}
	return d.dropComments(orphans, nil)
}

// cleanup collects what is removed once every revision has been dealt with.
type cleanup struct {
	joins, rows, cells []markup.Node
	emptied            []markup.Node // property elements that may be empty now
	gone               *references
}

func resolvePart(s scan, want map[markup.Node]bool, accept, all bool, gone *references) error {
	var todo []Revision
	open := map[markup.Node]bool{} // ranges with a revision that stays
	used := map[markup.Node]bool{}
	for _, r := range s.revisions {
		if all || want[r.node] {
			todo = append(todo, r)
			used[r.rangeStart] = true
		} else {
			open[r.rangeStart] = true
		}
	}
	var markers []markup.Node
	for _, m := range s.ranges {
		if !open[m.start] && (all || used[m.start]) {
			markers = append(markers, m.start, m.end)
		}
	}
	c := cleanup{gone: gone}
	// Last first, so that what is inside is resolved before what holds it.
	for _, r := range slices.Backward(todo) {
		if !attached(r.node) {
			continue
		}
		if err := c.resolve(r, accept); err != nil {
			return err
		}
	}
	for _, m := range markers {
		if !m.IsZero() && attached(m) {
			if err := m.Remove(); err != nil {
				return err
			}
		}
	}
	return c.finish()
}

func (c *cleanup) resolve(r Revision, accept bool) error {
	n := r.node
	if !r.resolvable() {
		return nil
	}
	parent := n.Parent()
	switch r.Kind {
	case InsertedContent, MovedToContent, DeletedContent, MovedFromContent:
		removes := (r.Kind == InsertedContent || r.Kind == MovedToContent) != accept
		holder := parent
		if removes {
			c.gone.leaving(n)
			if err := n.Remove(); err != nil {
				return err
			}
		} else {
			if r.Kind == DeletedContent {
				if err := restoreText(n); err != nil {
					return err
				}
			}
			if err := n.Unwrap(); err != nil {
				return err
			}
		}
		c.emptied = append(c.emptied, holder)
	case InsertedMark, MovedToMark, DeletedMark, MovedFromMark:
		if (r.Kind == InsertedMark || r.Kind == MovedToMark) != accept {
			p := parent.Parent().Parent()
			if isW(p, "p") {
				c.joins = append(c.joins, p)
			}
		}
		c.emptied = append(c.emptied, parent, parent.Parent())
		return n.Remove()
	case RunPropertyChange, MarkPropertyChange, ParagraphPropertyChange, SectionPropertyChange, TablePropertyChange,
		TableExceptionChange, TableGridChange, RowPropertyChange, CellPropertyChange:
		c.emptied = append(c.emptied, parent)
		if accept {
			return n.Remove()
		}
		return restore(parent, n)
	case InsertedRow, DeletedRow:
		if (r.Kind == InsertedRow) != accept {
			if tr := parent.Parent(); isW(tr, "tr") {
				c.rows = append(c.rows, tr)
			}
		}
		c.emptied = append(c.emptied, parent)
		return n.Remove()
	case InsertedCell, DeletedCell:
		if (r.Kind == InsertedCell) != accept {
			if tc := parent.Parent(); isW(tc, "tc") {
				c.cells = append(c.cells, tc)
			}
		}
		c.emptied = append(c.emptied, parent)
		return n.Remove()
	case MergedCell:
		return resolveMerge(n, accept)
	case NumberingChanged, NumberingInserted:
		// Word keeps the numbering either way; only the record goes.
		return n.Remove()
	case InsertedMathControl, DeletedMathControl:
		return resolveMath(n, (r.Kind == InsertedMathControl) != accept)
	case InsertedCustomXML, DeletedCustomXML, MovedFromCustomXML, MovedToCustomXML:
		if (r.Kind == InsertedCustomXML || r.Kind == MovedToCustomXML) != accept {
			if err := unwrapMarked(r.rangeStart, r.rangeEnd); err != nil {
				return err
			}
		}
		if attached(n) {
			return n.Remove()
		}
	}
	return nil
}

// restoreText turns the deleted text below a deletion back into text.
func restoreText(del markup.Node) error {
	var found []markup.Node
	stack := pushKids(nil, del)
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch wName(n) {
		case "delText", "delInstrText":
			found = append(found, n)
		case "del":
		default:
			for c := range n.Elements() {
				stack = append(stack, c)
			}
		}
	}
	for _, n := range found {
		local := "t"
		if n.LocalName() == "delInstrText" {
			local = "instrText"
		}
		if err := rename(n, local); err != nil {
			return err
		}
	}
	return nil
}

// rename replaces an element by one with another local name and the same
// attributes and content.
func rename(n markup.Node, local string) error {
	x, old := string(n.XML()), n.QName()
	name := local
	if prefix := n.Prefix(); prefix != "" {
		name = prefix + ":" + local
	}
	x = "<" + name + x[1+len(old):]
	if strings.HasSuffix(x, "</"+old+">") {
		x = x[:len(x)-len(old)-1] + name + ">"
	}
	_, err := n.ReplaceXML(x)
	return err
}

// keptOnRestore names the children of a property element that are not part of
// what its change record holds, and says whether they come after the rest.
var keptOnRestore = map[string]struct {
	names []string
	after bool
}{
	"rPr":    {[]string{"ins", "del", "moveFrom", "moveTo"}, false},
	"pPr":    {[]string{"rPr", "sectPr"}, true},
	"sectPr": {[]string{"headerReference", "footerReference"}, false},
	"trPr":   {[]string{"ins", "del"}, true},
	"tcPr":   {[]string{"cellIns", "cellDel", "cellMerge"}, true},
}

// restore replaces the properties of holder by those the change record holds.
func restore(holder, record markup.Node) error {
	kept := keptOnRestore[holder.LocalName()]
	var old strings.Builder
	for c := range record.FirstElement().Elements() {
		if !slices.Contains(kept.names, wName(c)) {
			old.Write(c.XML())
		}
	}
	var first, last markup.Node // of the kept children
	var drop []markup.Node
	for c := range holder.Elements() {
		if !slices.Contains(kept.names, wName(c)) {
			drop = append(drop, c)
			continue
		}
		if first.IsZero() {
			first = c
		}
		last = c
	}
	var err error
	switch {
	case old.Len() == 0:
	case kept.after && !first.IsZero():
		_, err = first.InsertXMLBefore(old.String())
	case !kept.after && !last.IsZero():
		_, err = last.InsertXMLAfter(old.String())
	case len(drop) > 0:
		_, err = drop[0].InsertXMLBefore(old.String())
	default:
		_, err = holder.AppendXML(old.String())
	}
	if err != nil {
		return err
	}
	for _, c := range drop {
		if err := c.Remove(); err != nil {
			return err
		}
	}
	return nil
}

// resolveMerge sets the vertical merge of a cell to the state after or before a
// tracked merge or split (ECMA-376 Part 1, 17.13.5.3).
func resolveMerge(record markup.Node, accept bool) error {
	tcPr := record.Parent()
	state := attrS(record, "vMergeOrig")
	if accept {
		state = attrS(record, "vMerge")
	}
	if err := record.Remove(); err != nil {
		return err
	}
	if err := removeAll(tcPr, "vMerge"); err != nil {
		return err
	}
	if state != "cont" {
		return dropEmpty(tcPr)
	}
	_, err := insertOrdered(tcPr, tcPrOrder, "vMerge", writer(tcPr).el("vMerge", ""))
	return err
}

// resolveMath deals with a tracked math control character. Removing the
// structure it controls keeps what its arguments hold, which is tracked on its
// own.
func resolveMath(record markup.Node, removes bool) error {
	ctrl := record.Parent()
	for ctrl.LocalName() != "ctrlPr" {
		ctrl = ctrl.Parent()
	}
	if !removes {
		return record.Unwrap()
	}
	object := ctrl.Parent().Parent()
	if object.Name().Space != nsM {
		return record.Remove()
	}
	var arguments []markup.Node
	for c := range object.Elements() {
		if !strings.HasSuffix(c.LocalName(), "Pr") {
			arguments = append(arguments, c)
		}
	}
	for _, a := range arguments {
		var content []markup.Node
		for c := range a.Elements() {
			if !strings.HasSuffix(c.LocalName(), "Pr") {
				content = append(content, c)
			}
		}
		for _, c := range content {
			if err := object.InsertBefore(c); err != nil {
				return err
			}
		}
	}
	return object.Remove()
}

// unwrapMarked takes the markup of the content controls and custom XML elements
// whose start or end tag lies in the range away, keeping their content.
func unwrapMarked(start, end markup.Node) error {
	if start.IsZero() || end.IsZero() {
		return nil
	}
	var found []markup.Node
	inside := false
	type frame struct {
		node  markup.Node
		leave bool
	}
	add := func(n markup.Node) {
		if (isW(n, "sdt") || isW(n, "customXml")) && !slices.Contains(found, n) {
			found = append(found, n)
		}
	}
	stack := []frame{{node: start.Document().Root()}}
walking:
	for len(stack) > 0 {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch {
		case f.node == start:
			inside = true
		case f.node == end:
			break walking
		case inside:
			add(f.node)
		}
		if f.leave {
			continue
		}
		if inside && (isW(f.node, "sdt") || isW(f.node, "customXml")) {
			add(f.node)
		}
		// Coming back to an element is passing its end tag.
		stack = append(stack, frame{f.node, true})
		mark := len(stack)
		for c := range f.node.Elements() {
			stack = append(stack, frame{node: c})
		}
		slices.Reverse(stack[mark:])
	}
	for _, n := range found {
		if !attached(n) {
			continue
		}
		if isW(n, "sdt") {
			for c := range n.Elements() {
				if !isW(c, "sdtContent") {
					if err := c.Remove(); err != nil {
						return err
					}
				}
			}
			if content := child(n, "sdtContent"); !content.IsZero() {
				if err := content.Unwrap(); err != nil {
					return err
				}
			}
		} else if pr := child(n, "customXmlPr"); !pr.IsZero() {
			if err := pr.Remove(); err != nil {
				return err
			}
		}
		if err := n.Unwrap(); err != nil {
			return err
		}
	}
	return nil
}

// markerNames are the elements that stand between blocks or runs without being
// content.
var markerNames = map[string]bool{"bookmarkStart": true, "bookmarkEnd": true, "proofErr": true, "permStart": true,
	"permEnd": true, "commentRangeStart": true, "commentRangeEnd": true}

func isMarker(n markup.Node) bool {
	if _, _, ok := rangeFamily(n); ok {
		return true
	}
	return markerNames[wName(n)]
}

// join removes the mark of a paragraph: its content goes to the front of the
// paragraph that follows, whose properties stay. With no paragraph after it, the
// paragraph itself stays unless it is empty.
func join(p markup.Node) error {
	var content []markup.Node
	real := false
	for c := range p.Elements() {
		if !isW(c, "pPr") {
			content = append(content, c)
			real = real || !isMarker(c)
		}
	}
	next := p.NextElement()
	for !next.IsZero() && isMarker(next) {
		next = next.NextElement()
	}
	if isW(next, "p") {
		var first markup.Node
		for c := range next.Elements() {
			if !isW(c, "pPr") {
				first = c
				break
			}
		}
		for _, c := range content {
			var err error
			if first.IsZero() {
				err = next.AppendChild(c)
			} else {
				err = first.InsertBefore(c)
			}
			if err != nil {
				return err
			}
		}
		return p.Remove()
	}
	if real {
		return nil
	}
	if parent := p.Parent(); isW(parent, "tc") {
		n := 0
		for c := range parent.Elements() {
			if isW(c, "p") {
				n++
			}
		}
		if n == 1 {
			return nil
		}
	}
	for _, c := range content {
		if err := p.InsertBefore(c); err != nil {
			return err
		}
	}
	return p.Remove()
}

// needsParagraph are the elements that must hold block content, and tables a
// cell must not end with.
var needsParagraph = map[string]bool{"tc": true, "txbxContent": true, "footnote": true, "endnote": true, "comment": true,
	"hdr": true, "ftr": true}

func endWithParagraph(n markup.Node) error {
	if !needsParagraph[wName(n)] || !attached(n) {
		return nil
	}
	var last markup.Node
	for c := range n.Elements() {
		if !isMarker(c) && !isW(c, "tcPr") {
			last = c
		}
	}
	if !last.IsZero() && !isW(last, "tbl") {
		return nil
	}
	_, err := n.AppendXML(writer(n).el("p", ""))
	return err
}

func (c *cleanup) finish() error {
	// joins were found last first, so a chain of marks folds into its end.
	for _, p := range c.joins {
		if !attached(p) {
			continue
		}
		parent := p.Parent()
		if err := join(p); err != nil {
			return err
		}
		c.emptied = append(c.emptied, parent)
	}
	var holders []markup.Node
	for _, n := range slices.Concat(c.cells, c.rows) {
		if !attached(n) {
			continue
		}
		parent := n.Parent()
		c.gone.leaving(n)
		if err := n.Remove(); err != nil {
			return err
		}
		if isW(parent, "tr") && parent.Child(nsW, "tc").IsZero() {
			row := parent
			parent = row.Parent()
			if err := row.Remove(); err != nil {
				return err
			}
		}
		if isW(parent, "tbl") {
			holders = append(holders, parent)
		}
	}
	for _, t := range holders {
		if !attached(t) || hasRow(t) {
			continue
		}
		parent := t.Parent()
		if err := t.Remove(); err != nil {
			return err
		}
		c.emptied = append(c.emptied, parent)
	}
	for _, n := range c.emptied {
		if !attached(n) {
			continue
		}
		switch wName(n) {
		case "rPr", "pPr", "trPr", "tblPrEx", "numPr":
			if err := dropEmpty(n); err != nil {
				return err
			}
		default:
			if err := endWithParagraph(n); err != nil {
				return err
			}
		}
	}
	return nil
}

func hasRow(tbl markup.Node) bool {
	found := false
	walk(tbl, func(n markup.Node) bool {
		found = isW(n, "tr")
		return !found
	})
	// A row the walk passes over is a deleted one.
	return found || !tbl.Child(nsW, "del").IsZero()
}
