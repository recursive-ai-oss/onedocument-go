package document

import (
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// The faults here are noticed by the code that reads the elements concerned, so
// that finding them costs no pass of its own.

// report records a fault of an element, once however often it is read.
func (d *Document) report(code string, sev diag.Severity, part *opc.Part, n markup.Node, msg string) {
	type fault struct {
		code string
		node markup.Node
	}
	if _, seen := d.reported.LoadOrStore(fault{code, n}, true); seen {
		return
	}
	if part == nil {
		// A view taken to resolve formatting does not say which part it is of.
		part = d.partOf(n)
	}
	at := diag.Location{Part: part.Name()}
	if o := n.Offset(); o >= 0 {
		at = diag.At(part.Name(), int64(o))
	}
	d.log.Add(diag.Defect{Code: code, Severity: sev, Message: msg, Location: at})
}

// defectPart names the part a fault without a place of its own belongs to: the
// one that holds, or should hold, the definition concerned.
func (d *Document) defectPart(code string) string {
	kind := ""
	switch {
	case strings.HasPrefix(code, "docx.style-"):
		kind = "styles"
	case strings.HasPrefix(code, "docx.num-"), code == "docx.label-too-long":
		kind = "numbering"
	case strings.HasPrefix(code, "docx.header-"), strings.HasPrefix(code, "docx.section-"):
		// Sections and their references are in the main part.
		return d.main.Name()
	default:
		return ""
	}
	if p := d.related(kind); p != nil {
		return p.Name()
	}
	return d.main.Name()
}

// checkReference reports a reference to a footnote, endnote or comment that is
// not there. kind is "footnote", "endnote" or "comment".
func (d *Document) checkReference(kind string, part *opc.Part, ref markup.Node) {
	ids := d.noteIDs(kind)
	if id, ok := intAttr(ref, "id"); !ok || !ids[id] {
		code := "docx.note-missing"
		if kind == "comment" {
			code = "docx.comment-missing"
		}
		d.report(code, diag.Repaired, part, ref, "a reference to a "+kind+" that is not there")
	}
}

// noteIDs returns the ids of the notes or comments there are.
func (d *Document) noteIDs(kind string) map[int]bool {
	return d.current().noteIDs.get(kind, func() map[int]bool {
		ids := map[int]bool{}
		for _, s := range d.notes(kind+"s", kind+"s", kind, 0) {
			ids[s.id] = true
		}
		return ids
	})
}

// checkCommentMarkers reports the comment references that name no comment and
// the comment ranges that lack their start or their end (ECMA-376 Part 1,
// 17.13.4).
func (d *Document) checkCommentMarkers(x *itemIndex, markers []markup.Node) {
	for _, n := range markers {
		part, id := x.parts[n.Document()], attrS(n, "id")
		var other itemKind
		switch wName(n) {
		case "commentReference":
			d.checkReference("comment", part, n)
			continue
		case "commentRangeStart":
			other = itemRangeEnd
		case "commentRangeEnd":
			other = itemRangeStart
		}
		if len(x.elements[itemKey{kind: other, value: id}]) == 0 {
			d.report("docx.comment-range-unmatched", diag.Repaired, part, n, "a comment range lacks its start or its end")
		}
	}
}

// checkRevision reports what a tracked change lacks of its required attributes
// (ECMA-376 Part 1, 17.13.5).
func (d *Document) checkRevision(part *opc.Part, n markup.Node, kind RevisionKind) {
	if id, ok := intAttr(n, "id"); !ok || id < 0 {
		d.report("docx.revision-id-invalid", diag.Repaired, part, n, "a tracked change has no usable id")
	}
	// A change of the table grid has an id and nothing else.
	if _, ok := attr(n, "author"); !ok && kind != TableGridChange {
		d.report("docx.revision-author-missing", diag.Repaired, part, n, "a tracked change has no author")
	}
	if s, ok := attr(n, "date"); ok && parseDate(s).IsZero() {
		d.report("docx.revision-date-invalid", diag.Repaired, part, n, "a tracked change has a date that is not one")
	}
}

// resolvable reports whether a mark of a row or cell stands where one belongs,
// and records a defect if it does not: the change can then be neither accepted
// nor rejected.
func (r Revision) resolvable() bool {
	pr := r.node.Parent()
	var ok bool
	switch r.Kind {
	case InsertedRow, DeletedRow:
		ok = isW(pr.Parent(), "tr")
	case InsertedCell, DeletedCell, MergedCell:
		ok = isW(pr, "tcPr") && isW(pr.Parent(), "tc")
	default:
		return true
	}
	if !ok {
		r.d.report("docx.revision-unresolvable", diag.Dropped, r.part, r.node, "a mark of a row or cell stands outside one")
	}
	return ok
}

func (d *Document) partOf(n markup.Node) *opc.Part {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, t := range d.parsed {
		if t.doc == n.Document() {
			return t.part
		}
	}
	return d.main
}
