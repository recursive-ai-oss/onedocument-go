package document

import (
	"bytes"
	"context"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/officecrypt"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// maxSplitPieces bounds a split, each piece of which starts as a copy of the
// whole document.
const maxSplitPieces = 1000

// SplitSections returns one document for each section of d that holds a body
// block; see [Document.SplitBefore].
func (d *Document) SplitSections() ([]*Document, error) {
	return d.SplitSectionsContext(context.Background())
}

// SplitSectionsContext is [Document.SplitSections], abandoned with the error
// of ctx when ctx is done, without any pieces. d is not changed.
func (d *Document) SplitSectionsContext(ctx context.Context) ([]*Document, error) {
	body, err := d.bodyBlocks()
	if err != nil {
		return nil, err
	}
	var cuts []int
	for i, n := range body {
		if !sectionEnd(n).IsZero() && i+1 < len(body) {
			cuts = append(cuts, i+1)
		}
	}
	return d.SplitBeforeContext(ctx, cuts...)
}

// SplitHeadings cuts before every paragraph of the body whose outline level,
// counted from 1, is at most level; what stands before the first of them is a
// piece of its own. Level 1 cuts at the main headings only. It fails with
// [diag.ErrInvalid] for a level outside 1 to 9. See [Document.SplitBefore].
func (d *Document) SplitHeadings(level int) ([]*Document, error) {
	return d.SplitHeadingsContext(context.Background(), level)
}

// SplitHeadingsContext is [Document.SplitHeadings], abandoned with the error
// of ctx when ctx is done, without any pieces. d is not changed.
func (d *Document) SplitHeadingsContext(ctx context.Context, level int) ([]*Document, error) {
	if level < 1 || level > 9 {
		return nil, invalid("docx.heading-level", "a heading level is 1 to 9")
	}
	body, err := d.bodyBlocks()
	if err != nil {
		return nil, err
	}
	var cuts []int
	for i, n := range body {
		if !isW(n, "p") {
			continue
		}
		if l := headingLevel(Paragraph{d, d.main, n}); l > 0 && l <= level {
			cuts = append(cuts, i)
		}
	}
	return d.SplitBeforeContext(ctx, cuts...)
}

// SplitBefore cuts the body before the blocks with the given indexes, counted
// from 0 over the children of w:body other than its final w:sectPr, and
// returns the pieces in order. Indexes may be in any order; 0 and repeats cut
// nothing, and without a cut the result is one copy of the document. d is not
// changed.
//
// Each piece keeps the styles, lists, theme and settings of the document, the
// page setup, headers and footers that applied to its content, and the notes
// and comments that its content refers to. The notes, comments, pictures and
// other parts of the rest are left out. A field cut in two becomes its result,
// and so does a reference to a bookmark that is in another piece.
//
// An index that names no block fails with [diag.ErrInvalid], and a cut into
// more than 1000 pieces with [diag.ErrLimit].
func (d *Document) SplitBefore(blocks ...int) ([]*Document, error) {
	return d.SplitBeforeContext(context.Background(), blocks...)
}

// SplitBeforeContext is [Document.SplitBefore], abandoned with the error of
// ctx when ctx is done, without any pieces. d is not changed.
func (d *Document) SplitBeforeContext(ctx context.Context, blocks ...int) ([]*Document, error) {
	check := stop.New(ctx)
	if err := check.Err(); err != nil {
		return nil, err
	}
	body, err := d.bodyBlocks()
	if err != nil {
		return nil, err
	}
	cuts := slices.Clone(blocks)
	slices.Sort(cuts)
	cuts = slices.Compact(cuts)
	if len(cuts) > 0 && (cuts[0] < 0 || cuts[len(cuts)-1] >= len(body)) {
		return nil, invalid("docx.split-position", "the document has no such block")
	}
	if len(cuts) > 0 && cuts[0] == 0 {
		cuts = cuts[1:]
	}
	if n := len(cuts) + 1; n > maxSplitPieces {
		return nil, diag.NewError(diag.ErrLimit, "docx.too-many-pieces", diag.Location{}, "the document would split into "+itoa(n)+" pieces")
	}
	var whole bytes.Buffer
	if _, err := d.WriteToContext(ctx, &whole, officecrypt.WithoutEncryption()); err != nil {
		return nil, err
	}
	cuts = append(cuts, len(body))
	out := make([]*Document, 0, len(cuts))
	lo := 0
	for _, hi := range cuts {
		if err := check.Err(); err != nil {
			return nil, err
		}
		piece, err := OpenBytes(whole.Bytes(), WithLimits(d.lim))
		if err != nil {
			return nil, err
		}
		if len(cuts) > 1 {
			if err := piece.keep(lo, hi); err != nil {
				return nil, err
			}
		}
		piece.protection = d.protection
		out, lo = append(out, piece), hi
	}
	if err := check.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (d *Document) bodyBlocks() ([]markup.Node, error) {
	root, err := d.mainRoot()
	if err != nil {
		return nil, err
	}
	return blocksOf(root.Child(nsW, "body")), nil
}

// sectionEnd is the w:sectPr of a paragraph that ends a section, or the zero
// Node.
func sectionEnd(n markup.Node) markup.Node {
	if !isW(n, "p") {
		return markup.Node{}
	}
	return child(child(n, "pPr"), "sectPr")
}

// keep cuts the document down to the body blocks from lo up to hi.
func (d *Document) keep(lo, hi int) error {
	root, err := d.mainRoot()
	if err != nil {
		return err
	}
	body := root.Child(nsW, "body")
	all := blocksOf(body)
	if err := d.keepSections(body, all, lo, hi); err != nil {
		return err
	}
	leaving := slices.Concat(all[:lo], all[hi:])
	if err := d.release(d.main, leaving); err != nil {
		return err
	}
	for _, n := range leaving {
		if err := n.Remove(); err != nil {
			return err
		}
	}
	if kept := blocksOf(body); len(kept) == 0 || isW(kept[len(kept)-1], "tbl") {
		// A body ends in a paragraph.
		p := writer(root).el("p", "")
		if sect := body.Child(nsW, "sectPr"); !sect.IsZero() {
			_, err = sect.InsertXMLBefore(p)
		} else {
			_, err = body.AppendXML(p)
		}
		if err != nil {
			return err
		}
	}
	if err := d.dropHalfRanges(body); err != nil {
		return err
	}
	if err := d.dropLostReferences(body); err != nil {
		return err
	}
	return d.dropUnused()
}

// keepSections gives the piece the page setups that applied to it: the section
// its last block is in becomes the body's, and its first section states the
// headers and footers it had from the sections before (ECMA-376 Part 1,
// 17.10.5).
func (d *Document) keepSections(body markup.Node, all []markup.Node, lo, hi int) error {
	final := body.Child(nsW, "sectPr")
	governing, at := final, -1
	for i := hi - 1; i < len(all); i++ {
		if s := sectionEnd(all[i]); !s.IsZero() {
			governing, at = s, i
			break
		}
	}
	first := governing
	for i := lo; i < hi; i++ {
		if s := sectionEnd(all[i]); !s.IsZero() {
			first = s
			break
		}
	}
	if !first.IsZero() {
		var sects []markup.Node
		for _, n := range all {
			if s := sectionEnd(n); !s.IsZero() {
				sects = append(sects, s)
			}
		}
		sects = append(sects, final)
		inherited := map[string]string{}
		var order []string
		own := map[string]bool{}
		for _, s := range sects {
			for c := range kids(s) {
				if !isW(c, "headerReference") && !isW(c, "footerReference") {
					continue
				}
				k := wName(c) + " " + attrS(c, "type")
				if s == first {
					own[k] = true
					continue
				}
				if _, ok := inherited[k]; !ok {
					order = append(order, k)
				}
				inherited[k] = string(c.XML())
			}
			if s == first {
				break
			}
		}
		// References lead the properties of a section.
		head := first.FirstElement()
		for _, k := range order {
			if own[k] {
				continue
			}
			var err error
			if head.IsZero() {
				_, err = first.AppendXML(inherited[k])
			} else {
				_, err = head.InsertXMLBefore(inherited[k])
			}
			if err != nil {
				return err
			}
		}
	}
	if at < 0 {
		return nil
	}
	sect := string(governing.XML())
	if at == hi-1 {
		pPr := governing.Parent()
		if err := governing.Remove(); err != nil {
			return err
		}
		if err := dropEmpty(pPr); err != nil {
			return err
		}
	}
	var err error
	if final.IsZero() {
		_, err = body.AppendXML(sect)
	} else {
		_, err = final.ReplaceXML(sect)
	}
	return err
}

// rangeEnds names, for each element that opens or closes a range, the family
// of ranges it belongs to.
var rangeEnds = map[string]string{
	"bookmarkStart": "bookmark", "bookmarkEnd": "bookmark", "permStart": "permission", "permEnd": "permission",
	"commentRangeStart": "comment", "commentRangeEnd": "comment",
	"moveFromRangeStart": "moveFrom", "moveFromRangeEnd": "moveFrom", "moveToRangeStart": "moveTo", "moveToRangeEnd": "moveTo",
	"customXmlInsRangeStart": "xmlIns", "customXmlInsRangeEnd": "xmlIns", "customXmlDelRangeStart": "xmlDel", "customXmlDelRangeEnd": "xmlDel",
}

// dropHalfRanges removes the range markers whose other end is gone.
func (d *Document) dropHalfRanges(body markup.Node) error {
	type key struct{ family, id string }
	marks := map[key][]markup.Node{}
	var order []key
	for n := range body.Descendants() {
		if family := rangeEnds[wName(n)]; family != "" {
			k := key{family, attrS(n, "id")}
			if marks[k] == nil {
				order = append(order, k)
			}
			marks[k] = append(marks[k], n)
		}
	}
	for _, k := range order {
		if m := marks[k]; len(m) == 1 {
			if err := m[0].Remove(); err != nil {
				return err
			}
		}
	}
	return nil
}

// dropLostReferences turns links and references to bookmarks that are not
// there into their text.
func (d *Document) dropLostReferences(body markup.Node) error {
	marks := map[string]bool{"_top": true}
	var links []markup.Node
	for n := range body.Descendants() {
		switch wName(n) {
		case "bookmarkStart":
			marks[strings.ToLower(attrS(n, "name"))] = true
		case "hyperlink":
			links = append(links, n)
		}
	}
	for _, n := range links {
		anchor := attrS(n, "anchor")
		if id, _ := n.Attr(nsR, "id"); anchor == "" || id != "" || marks[strings.ToLower(anchor)] {
			continue
		}
		if err := n.Unwrap(); err != nil {
			return err
		}
	}
	story, err := d.Body()
	if err != nil {
		return err
	}
	fields := d.fields(story)
	// The fields inside come first, while the outer ones still stand.
	for _, f := range slices.Backward(fields) {
		code := f.Code()
		switch code.Type {
		case "REF", "PAGEREF", "NOTEREF":
		default:
			continue
		}
		if len(code.Arguments) == 0 || marks[strings.ToLower(code.Arguments[0])] || !f.Simple() && f.end.IsZero() {
			continue
		}
		if err := f.Unlink(); err != nil {
			return err
		}
	}
	return nil
}

// referencedTypes are the last segments of the types of relationships that
// content names by id, so that one nothing names leads to nothing.
var referencedTypes = map[string]bool{
	"image": true, "hyperlink": true, "header": true, "footer": true, "chart": true, "chartEx": true,
	"diagramData": true, "diagramLayout": true, "diagramQuickStyle": true, "diagramColors": true,
	"oleObject": true, "package": true, "aFChunk": true, "control": true, "video": true, "audio": true, "media": true,
	"subDocument": true,
}

// dropUnused removes the relationships that no content of the body or of the
// notes names any more, and then the parts that nothing leads to.
func (d *Document) dropUnused() error {
	for _, p := range []*opc.Part{d.main, d.related("footnotes"), d.related("endnotes"), d.related("comments")} {
		if p == nil {
			continue
		}
		root := d.root(p, "")
		if root.IsZero() {
			continue
		}
		used := map[string]bool{}
		collect := func(n markup.Node) {
			for a := range n.Attrs() {
				if a.Prefix != "xmlns" && (markup.Canonical(a.Name.Space) == nsR || a.Name.Local == "relid") {
					used[a.Value] = true
				}
			}
		}
		collect(root)
		for n := range root.Descendants() {
			if n.Kind() == markup.ElementNode {
				collect(n)
			}
		}
		rels, err := p.Relationships()
		if err != nil {
			return err
		}
		var unused, drawings []string
		diagrams := false
		for rel := range rels.All() {
			kind := rel.Type[strings.LastIndexByte(rel.Type, '/')+1:]
			switch {
			case kind == "diagramDrawing":
				drawings = append(drawings, rel.ID)
			case referencedTypes[kind] && !used[rel.ID]:
				unused = append(unused, rel.ID)
			case kind == "diagramData":
				diagrams = true
			}
		}
		// A diagram's drawing is named by its data part.
		if !diagrams {
			unused = append(unused, drawings...)
		}
		for _, id := range unused {
			rels.Remove(id)
		}
	}
	if err := d.flush(); err != nil {
		return err
	}
	removed, err := d.pkg.Prune()
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	gone := func(t *tree) bool { return slices.Contains(removed, t.part.Name()) }
	for p, t := range d.trees {
		if gone(t) {
			delete(d.trees, p)
		}
	}
	d.parsed = slices.DeleteFunc(d.parsed, gone)
	d.cache = nil
	return nil
}
