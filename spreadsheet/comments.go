package spreadsheet

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

// Comment is a note on a cell.
type Comment struct {
	Ref    Ref
	Author string
	Text   string
}

// ThreadEntry is one message of a threaded comment.
type ThreadEntry struct {
	Author string
	Text   string
	// Time is when it was written; zero when not recorded.
	Time time.Time
}

// Thread is a conversation on a cell: the first entry and its replies.
type Thread struct {
	Ref      Ref
	Entries  []ThreadEntry
	Resolved bool
}

// notes are the comment parts of a sheet.
type notes struct {
	legacy, drawing, threads *xpart
	err                      error
}

func (s *Sheet) comments() (*notes, error) {
	if err := s.Load(); err != nil {
		return nil, err
	}
	s.notesOnce.Do(func() {
		n := &notes{}
		s.notes = n
		rels, err := s.part.Relationships()
		if err != nil {
			n.err = err
			return
		}
		read := func(typ string) *xpart {
			rel, ok := rels.First(typ)
			if !ok {
				return nil
			}
			part := rels.Part(rel)
			if part == nil {
				return nil
			}
			x, err := s.wb.xml(part)
			if err != nil {
				// Old drawings are not always well-formed XML; they stay as
				// stored.
				s.defect("xlsx.comments-unreadable", diag.Dropped, err.Error(), Ref{})
				if typ != relVML {
					n.err = err
				}
				return nil
			}
			return x
		}
		n.legacy, n.threads = read(relComments), read(relThreaded)
		for _, c := range commentNodes(n.legacy) {
			if _, err := ParseRef(attr(c, "ref")); err != nil {
				s.defect("xlsx.comment-reference", diag.Dropped, "a comment names no cell and is left out", Ref{})
			}
		}
		n.drawing = read(relVML)
	})
	return s.notes, s.notes.err
}

func commentNodes(x *xpart) []markup.Node {
	if x == nil {
		return nil
	}
	var out []markup.Node
	for n := range x.root().Child(nsMain, "commentList").Elements() {
		if n.Is(nsMain, "comment") {
			out = append(out, n)
		}
	}
	return out
}

// richText returns the text of an element holding t and r children.
func richText(n markup.Node) string {
	var b strings.Builder
	for c := range n.Elements() {
		switch {
		case c.Is(nsMain, "t"):
			b.WriteString(textOf(c))
		case c.Is(nsMain, "r"):
			b.WriteString(textOf(c.Child(nsMain, "t")))
		}
	}
	return decodeText(b.String())
}

// Comments returns the notes of the sheet. A threaded comment also has one,
// for applications that do not show threads.
func (s *Sheet) Comments() []Comment {
	notes, _ := s.comments()
	if notes == nil || notes.legacy == nil {
		return nil
	}
	var authors []string
	for n := range notes.legacy.root().Child(nsMain, "authors").Elements() {
		authors = append(authors, textOf(n))
	}
	var out []Comment
	for _, n := range commentNodes(notes.legacy) {
		ref, err := ParseRef(attr(n, "ref"))
		if err != nil {
			continue
		}
		c := Comment{Ref: ref, Text: richText(n.Child(nsMain, "text"))}
		if i := attrInt(n, "authorId", -1); i >= 0 && i < len(authors) {
			c.Author = authors[i]
		}
		out = append(out, c)
	}
	return out
}

// SetComment puts a note on a cell, replacing one that is there.
func (s *Sheet) SetComment(at Ref, author, text string) error {
	notes, err := s.comments()
	if err != nil {
		return err
	}
	if !at.Valid() {
		return invalid("xlsx.invalid-reference", "not a cell")
	}
	if textTooLong(text) {
		return invalid("xlsx.comment-too-long", "a comment is too long")
	}
	// The drawing first, so that a drawing that cannot be read leaves the
	// sheet unchanged.
	if err := s.addNoteShape(notes, at); err != nil {
		return err
	}
	if notes.legacy == nil {
		space := s.wb.space()
		data := el("comments").add(el("authors"), el("commentList")).document("", space)
		if notes.legacy, err = s.newRelated("comments#", ".xml", ctComments, relComments, data); err != nil {
			return err
		}
	}
	root := notes.legacy.root()
	authors, err := ensure(root, []string{"authors", "commentList", "extLst"}, "authors")
	if err != nil {
		return err
	}
	id, count := -1, 0
	for n := range authors.Elements() {
		if textOf(n) == author && id < 0 {
			id = count
		}
		count++
	}
	if id < 0 {
		if _, err := appendElem(authors, textElem("author", author)); err != nil {
			return err
		}
		id = count
	}
	list, err := ensure(root, []string{"authors", "commentList", "extLst"}, "commentList")
	if err != nil {
		return err
	}
	for _, n := range commentNodes(notes.legacy) {
		if attr(n, "ref") == at.String() {
			n.Remove()
		}
	}
	e := el("comment", "ref", at.String()).num("authorId", id).add(
		el("text").add(el("r").add(textElem("t", encodeText(text)))))
	// Excel wants the comments in row order.
	var next markup.Node
	for _, n := range commentNodes(notes.legacy) {
		if r, err := ParseRef(attr(n, "ref")); err == nil && (r.Row > at.Row || r.Row == at.Row && r.Column > at.Column) {
			next = n
			break
		}
	}
	if next.IsZero() {
		_, err = appendElem(list, e)
	} else {
		_, err = next.InsertXMLBefore(e.xml(list.Prefix()))
	}
	if err != nil {
		return err
	}
	notes.legacy.touch()
	return nil
}

// newRelated adds a part and relates it to the sheet.
func (s *Sheet) newRelated(stem, ext, contentType, typ string, data []byte) (*xpart, error) {
	part, err := s.wb.newPart(stem, ext, contentType, data)
	if err != nil {
		return nil, err
	}
	rels, err := s.part.Relationships()
	if err != nil {
		return nil, err
	}
	rels.Add(relType(s.wb.pkg, typ), part)
	return s.wb.xml(part)
}

const (
	nsVML   = "urn:schemas-microsoft-com:vml"
	nsVMLx  = "urn:schemas-microsoft-com:office:excel"
	nsVMLo  = "urn:schemas-microsoft-com:office:office"
	noteTyp = "_x0000_t202"
)

// nameLegacyDrawing makes the sheet name its VML drawing, unless it already
// does, in the open or inside an AlternateContent. In a Strict sheet, whose
// schema has no such element, it is written as Excel writes it: for consumers
// that know VML.
func (s *Sheet) nameLegacyDrawing(id string) error {
	root := s.frame.Root()
	if !root.Child(nsMain, "legacyDrawing").IsZero() {
		return nil
	}
	for c := range root.Elements() {
		if !c.Is(markup.CompatibilityNamespace, "AlternateContent") {
			continue
		}
		for branch := range c.Elements() {
			if !branch.Child(nsMain, "legacyDrawing").IsZero() {
				return nil
			}
		}
	}
	e := el("legacyDrawing", relPrefix(root, s.wb.pkg.Strict())+":id", id)
	x := e.xml(root.Prefix())
	if s.wb.pkg.Strict() {
		x = `<mc:AlternateContent xmlns:mc="` + markup.CompatibilityNamespace + `"><mc:Choice xmlns:v="` + nsVML +
			`" Requires="v">` + x + `</mc:Choice></mc:AlternateContent>`
	}
	var err error
	if next := childAfter(root, worksheetOrder, "legacyDrawing"); !next.IsZero() {
		_, err = next.InsertXMLBefore(x)
	} else {
		_, err = root.AppendXML(x)
	}
	if err == nil {
		s.changed()
	}
	return err
}

// noteShape returns the shape of the note on a cell and its client data.
func noteShape(x *xpart, at Ref) (shape, data markup.Node) {
	for sh := range x.root().Elements() {
		if !sh.Is(nsVML, "shape") {
			continue
		}
		d := sh.Child(nsVMLx, "ClientData")
		if attr(d, "ObjectType") == "Note" && vmlInt(d, "Row") == at.Row-1 && vmlInt(d, "Column") == at.Column-1 {
			return sh, d
		}
	}
	return markup.Node{}, markup.Node{}
}

func vmlInt(data markup.Node, name string) int {
	v, err := strconv.Atoi(strings.TrimSpace(textOf(data.Child(nsVMLx, name))))
	if err != nil {
		return -1
	}
	return v
}

// nextShapeBlock returns a block of shape numbers no drawing of the workbook
// uses.
func (w *Workbook) nextShapeBlock() int {
	next := 1
	for p := range w.pkg.Parts() {
		if p.ContentType() != ctVML {
			continue
		}
		x, err := w.xml(p)
		if err != nil {
			continue
		}
		for n := range x.root().Descendants() {
			if n.Is(nsVMLo, "idmap") {
				for f := range strings.SplitSeq(attr(n, "data"), ",") {
					if v, err := strconv.Atoi(strings.TrimSpace(f)); err == nil {
						next = max(next, v+1)
					}
				}
			}
		}
	}
	return next
}

// addNoteShape makes the box of a note, which Excel needs to show one.
func (s *Sheet) addNoteShape(notes *notes, at Ref) error {
	rels, err := s.part.Relationships()
	if err != nil {
		return err
	}
	if notes.drawing == nil {
		if _, ok := rels.First(relVML); ok {
			return invalid("xlsx.comments-unreadable", "the drawing that holds the notes cannot be read")
		}
		block := strconv.Itoa(s.wb.nextShapeBlock())
		data := `<xml xmlns:v="` + nsVML + `" xmlns:o="` + nsVMLo + `" xmlns:x="` + nsVMLx + `">` +
			`<o:shapelayout v:ext="edit"><o:idmap v:ext="edit" data="` + block + `"/></o:shapelayout>` +
			`<v:shapetype id="` + noteTyp + `" coordsize="21600,21600" o:spt="202" path="m,l,21600r21600,l21600,xe">` +
			`<v:stroke joinstyle="miter"/><v:path gradientshapeok="t" o:connecttype="rect"/></v:shapetype></xml>`
		if notes.drawing, err = s.newRelated("drawings/vmlDrawing#", ".vml", ctVML, relVML, []byte(data)); err != nil {
			return err
		}
	}
	rel, _ := rels.First(relVML)
	if err := s.nameLegacyDrawing(rel.ID); err != nil {
		return err
	}
	if sh, _ := noteShape(notes.drawing, at); !sh.IsZero() {
		return nil
	}
	root := notes.drawing.root()
	block, used := 1, 0
	for n := range root.Descendants() {
		if n.Is(nsVMLo, "idmap") {
			first, _, _ := strings.Cut(attr(n, "data"), ",")
			if v, err := strconv.Atoi(first); err == nil {
				block = v
			}
		}
		if id, ok := strings.CutPrefix(attr(n, "id"), "_x0000_s"); ok {
			if v, err := strconv.Atoi(id); err == nil {
				used = max(used, v)
			}
		}
	}
	id := max(used+1, block*1024+1)
	row, col := at.Row-1, at.Column-1
	anchor := fmt.Sprintf("%d, 15, %d, 2, %d, 15, %d, 16", min(col+1, MaxColumns-1), max(row-1, 0),
		min(col+3, MaxColumns-1), row+3)
	shape := `<v:shape xmlns:v="` + nsVML + `" xmlns:o="` + nsVMLo + `" xmlns:x="` + nsVMLx + `" id="_x0000_s` +
		strconv.Itoa(id) + `" type="#` + noteTyp + `" style="position:absolute;margin-left:59.25pt;margin-top:1.5pt;` +
		`width:108pt;height:59.25pt;z-index:1;visibility:hidden" fillcolor="#ffffe1" o:insetmode="auto">` +
		`<v:fill color2="#ffffe1"/><v:shadow on="t" color="black" obscured="t"/><v:path o:connecttype="none"/>` +
		`<v:textbox style="mso-direction-alt:auto"><div style="text-align:left"></div></v:textbox>` +
		`<x:ClientData ObjectType="Note"><x:MoveWithCells/><x:SizeWithCells/><x:Anchor>` + anchor + `</x:Anchor>` +
		`<x:AutoFill>False</x:AutoFill><x:Row>` + strconv.Itoa(row) + `</x:Row><x:Column>` + strconv.Itoa(col) +
		`</x:Column></x:ClientData></v:shape>`
	if _, err := root.AppendXML(shape); err != nil {
		return err
	}
	notes.drawing.touch()
	return nil
}

// RemoveComment removes the note and the thread of a cell and reports whether
// there was one.
func (s *Sheet) RemoveComment(at Ref) bool {
	notes, err := s.comments()
	if err != nil {
		return false
	}
	found := false
	for _, n := range commentNodes(notes.legacy) {
		if attr(n, "ref") == at.String() {
			n.Remove()
			notes.legacy.touch()
			found = true
		}
	}
	if notes.drawing != nil {
		if sh, _ := noteShape(notes.drawing, at); !sh.IsZero() {
			sh.Remove()
			notes.drawing.touch()
		}
	}
	if notes.threads != nil {
		for _, n := range slices.Collect(notes.threads.root().Elements()) {
			if attr(n, "ref") == at.String() {
				n.Remove()
				notes.threads.touch()
				found = true
			}
		}
	}
	return found
}

// persons returns the list of the authors of threads, by id.
func (w *Workbook) persons() (map[string]string, *xpart) {
	out := map[string]string{}
	part := w.relatedPart(relPerson)
	if part == nil {
		return out, nil
	}
	x, err := w.xml(part)
	if err != nil {
		return out, nil
	}
	for n := range x.root().Elements() {
		if n.Is(nsTC, "person") {
			out[attr(n, "id")] = attr(n, "displayName")
		}
	}
	return out, x
}

// Threads returns the threaded comments of the sheet.
func (s *Sheet) Threads() []Thread {
	notes, _ := s.comments()
	if notes == nil || notes.threads == nil {
		return nil
	}
	persons, _ := s.wb.persons()
	var out []Thread
	at := map[Ref]int{}
	for n := range notes.threads.root().Elements() {
		ref, err := ParseRef(attr(n, "ref"))
		if err != nil || !n.Is(nsTC, "threadedComment") {
			continue
		}
		i, ok := at[ref]
		if !ok {
			i = len(out)
			at[ref] = i
			out = append(out, Thread{Ref: ref, Resolved: attrBool(n, "done", false)})
		}
		e := ThreadEntry{Author: persons[attr(n, "personId")], Text: textOf(n.Child(nsTC, "text"))}
		if t, err := time.Parse("2006-01-02T15:04:05.999", strings.TrimSuffix(attr(n, "dT"), "Z")); err == nil {
			e.Time = t
		}
		out[i].Entries = append(out[i].Entries, e)
	}
	return out
}

// guid derives an identifier from what it names, so that the same calls give
// the same file.
func guid(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	h[6], h[8] = h[6]&0x0F|0x40, h[8]&0x3F|0x80
	return fmt.Sprintf("{%X-%X-%X-%X-%X}", h[0:4], h[4:6], h[6:8], h[8:10], h[10:16])
}

func (w *Workbook) person(name string) (string, error) {
	persons, x := w.persons()
	for id, n := range persons {
		if n == name {
			return id, nil
		}
	}
	if x == nil {
		part, err := w.newPart("persons/person", ".xml", ctPersons, el("personList").document("", nsTC))
		if err != nil {
			return "", err
		}
		w.main().Add(relPerson, part)
		if x, err = w.xml(part); err != nil {
			return "", err
		}
	}
	id := guid("person", name)
	if _, err := appendElem(x.root(), el("person", "displayName", name, "id", id, "userId", name, "providerId", "None")); err != nil {
		return "", err
	}
	x.touch()
	return id, nil
}

// AddThreadEntry starts a threaded comment on a cell, or replies to the one
// that is there.
func (s *Sheet) AddThreadEntry(at Ref, e ThreadEntry) error {
	notes, err := s.comments()
	if err != nil {
		return err
	}
	if !at.Valid() {
		return invalid("xlsx.invalid-reference", "not a cell")
	}
	var first markup.Node
	count := 0
	if notes.threads != nil {
		for n := range notes.threads.root().Elements() {
			if attr(n, "ref") == at.String() {
				if first.IsZero() {
					first = n
				}
				count++
			}
		}
	}
	id := guid("thread", s.name, at.String(), strconv.Itoa(count), e.Author, e.Text)
	head := id
	if !first.IsZero() {
		head = attr(first, "id")
	}
	// The note that stands for the thread names it as its author.
	var text strings.Builder
	text.WriteString("[Threaded comment]\n\nYour version of Excel can show this threaded comment but cannot change it.\n")
	for _, t := range s.Threads() {
		if t.Ref == at {
			for i, old := range t.Entries {
				label := "Comment"
				if i > 0 {
					label = "Reply"
				}
				text.WriteString("\n" + label + ":\n    " + old.Text)
			}
		}
	}
	label := "Comment"
	if count > 0 {
		label = "Reply"
	}
	text.WriteString("\n" + label + ":\n    " + e.Text)
	if err := s.SetComment(at, "tc="+head, text.String()); err != nil {
		return err
	}
	person, err := s.wb.person(e.Author)
	if err != nil {
		return err
	}
	if notes.threads == nil {
		data := el("ThreadedComments").document("", nsTC)
		if notes.threads, err = s.newRelated("threadedComments/threadedComment#", ".xml", ctThreaded, relThreaded, data); err != nil {
			return err
		}
	}
	x := el("threadedComment", "ref", at.String())
	if !e.Time.IsZero() {
		x.set("dT", e.Time.UTC().Format("2006-01-02T15:04:05.00"))
	}
	x.set("personId", person).set("id", id)
	if !first.IsZero() {
		x.set("parentId", head)
	}
	x.add(textElem("text", e.Text))
	if _, err := appendElem(notes.threads.root(), x); err != nil {
		return err
	}
	notes.threads.touch()
	return nil
}
