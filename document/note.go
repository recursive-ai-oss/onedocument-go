package document

import (
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

var noteRoots = map[string]struct {
	rel, root string
	kind      StoryKind
}{
	"footnote": {"footnotes", "footnotes", FootnoteStory},
	"endnote":  {"endnotes", "endnotes", EndnoteStory},
}

// Footnotes returns the stories of the footnotes in the order they are stored,
// without the separator notes. [Story.ID] is what a [FootnoteReferenceItem]
// names.
func (d *Document) Footnotes() []*Story {
	return d.notes("footnotes", "footnotes", "footnote", FootnoteStory)
}

// Endnotes is [Document.Footnotes] for endnotes.
func (d *Document) Endnotes() []*Story {
	return d.notes("endnotes", "endnotes", "endnote", EndnoteStory)
}

// AddFootnote adds a footnote holding text and puts its reference at a place
// in a paragraph. Line feeds in text separate paragraphs.
func (d *Document) AddFootnote(at Position, text string) (*Story, error) {
	return d.addNote("footnote", at, text)
}

// AddEndnote is [Document.AddFootnote] for an endnote.
func (d *Document) AddEndnote(at Position, text string) (*Story, error) {
	return d.addNote("endnote", at, text)
}

func (d *Document) addNote(kind string, at Position, text string) (*Story, error) {
	p := at.Paragraph
	if p.IsZero() || at.Offset < 0 || at.Offset > p.Len() {
		return nil, invalid("docx.position", "the position is outside the paragraph")
	}
	info := noteRoots[kind]
	root, err := d.noteRoot(kind)
	if err != nil {
		return nil, err
	}
	title := "Footnote"
	if kind == "endnote" {
		title = "Endnote"
	}
	textStyle, err := d.Styles().AddBuiltIn(title + " Text")
	if err != nil {
		textStyle, err = d.Styles().AddBuiltIn(kind + " text")
		if err != nil {
			return nil, err
		}
	}
	refStyle, err := d.Styles().AddBuiltIn(kind + " reference")
	if err != nil {
		return nil, err
	}
	x, err := d.index()
	if err != nil {
		return nil, err
	}
	id := x.footnote + 1
	if kind == "endnote" {
		id = x.endnote + 1
	}
	t := writer(root)
	style := t.el("rPr", t.el("rStyle", "", "val", refStyle.ID))
	var body strings.Builder
	for i, line := range strings.Split(text, "\n") {
		inner := t.el("pPr", t.el("pStyle", "", "val", textStyle.ID))
		if i == 0 {
			inner += t.el("r", style+t.el(kind+"Ref", ""))
		}
		if line != "" {
			inner += t.el("r", t.runContent(line, "t"))
		}
		body.WriteString(t.el("p", inner))
	}
	n, err := root.AppendXML(t.el(kind, body.String(), "id", itoa(id)))
	if err != nil {
		return nil, err
	}
	w := writer(p.node)
	ref := w.el("r", w.el("rPr", w.el("rStyle", "", "val", refStyle.ID))+w.el(kind+"Reference", "", "id", itoa(id)))
	if _, err := insertAt(at, ref); err != nil {
		return nil, err
	}
	return &Story{container{d, d.related(info.rel), n}, info.kind, id}, nil
}

// noteRoot returns the root of the footnotes or endnotes part, creating it with
// its separator notes (ECMA-376 Part 1, 17.11) and naming those in the
// settings.
func (d *Document) noteRoot(kind string) (markup.Node, error) {
	info := noteRoots[kind]
	if p := d.related(info.rel); p != nil {
		if r := d.root(p, info.root); !r.IsZero() {
			return r, nil
		}
		return markup.Node{}, invalid("docx.part-unreadable", "the "+info.root+" part cannot be read")
	}
	separator := func(typ, id string) string {
		return `<w:` + kind + ` w:type="` + typ + `" w:id="` + id + `"><w:p><w:pPr><w:spacing w:after="0" w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:` +
			typ + `/></w:r></w:p></w:` + kind + `>`
	}
	root, err := d.ensurePart(info.rel, separator("separator", "-1")+separator("continuationSeparator", "0"))
	if err != nil {
		return markup.Node{}, err
	}
	settings, err := d.ensurePart("settings", "")
	if err != nil {
		return markup.Node{}, err
	}
	pr, err := ensure(settings, settingsOrder, kind+"Pr")
	if err != nil {
		return markup.Node{}, err
	}
	if pr.Child(nsW, kind).IsZero() {
		t := writer(pr)
		if _, err := pr.AppendXML(t.el(kind, "", "id", "-1") + t.el(kind, "", "id", "0")); err != nil {
			return markup.Node{}, err
		}
	}
	return root, nil
}

// dropNotes removes the notes with the ids that nothing outside nodes refers
// to.
func (d *Document) dropNotes(kind string, ids []string, nodes []markup.Node) error {
	info := noteRoots[kind]
	stories, err := d.Stories()
	if err != nil {
		return err
	}
	used := map[string]bool{}
	for _, s := range stories {
		for n := range s.node.Descendants() {
			if isW(n, kind+"Reference") && !within(n, nodes) {
				used[attrS(n, "id")] = true
			}
		}
	}
	for _, s := range d.notes(info.rel, info.root, kind, info.kind) {
		if id := itoa(s.id); slices.Contains(ids, id) && !used[id] {
			if err := s.node.Remove(); err != nil {
				return err
			}
		}
	}
	return nil
}

// Remove deletes a footnote, endnote or comment together with what refers to
// it. It fails with [diag.ErrInvalid] for any other story.
func (s *Story) Remove() error {
	switch s.kind {
	case FootnoteStory, EndnoteStory:
		kind := s.kind.String()
		stories, err := s.d.Stories()
		if err != nil {
			return err
		}
		var refs []markup.Node
		for _, other := range stories {
			for n := range other.node.Descendants() {
				if isW(n, kind+"Reference") && attrS(n, "id") == itoa(s.id) {
					refs = append(refs, n)
				}
			}
		}
		if err := dropItems(refs); err != nil {
			return err
		}
		if err := s.d.release(s.part, []markup.Node{s.node}); err != nil {
			return err
		}
		return s.node.Remove()
	case CommentStory:
		return s.d.dropComments([]string{itoa(s.id)}, nil)
	}
	return invalid("docx.story", "a "+s.kind.String()+" cannot be removed")
}

// SetText replaces the content of the story with the lines of text as
// paragraphs, in the formatting of the first paragraph and of its first run of
// text. A note or comment keeps the mark it begins with. A story of the body
// cannot be set this way.
func (s *Story) SetText(text string) error {
	if s.kind == BodyStory {
		return invalid("docx.story", "the body is not replaced as a whole")
	}
	t := writer(s.node)
	pPr, rPr, mark := "", "", ""
	for p := range s.Paragraphs() {
		if n := p.pPr(); !n.IsZero() {
			pPr = t.el("pPr", xmlWithout(n, "sectPr", "pPrChange"))
		}
		for r := range p.Runs() {
			isMark := false
			for _, name := range []string{"footnoteRef", "endnoteRef", "annotationRef"} {
				isMark = isMark || !r.node.Child(nsW, name).IsZero()
			}
			if isMark {
				mark = string(r.node.XML())
				continue
			}
			rPr = rPrXML(r.node)
			break
		}
		break
	}
	var old []markup.Node
	for c := range s.node.Elements() {
		switch wName(c) {
		case "tcPr", "sectPr":
		default:
			old = append(old, c)
		}
	}
	var body strings.Builder
	for i, line := range strings.Split(text, "\n") {
		inner := pPr
		if i == 0 {
			inner += mark
		}
		if line != "" {
			inner += t.el("r", rPr+t.runContent(line, "t"))
		}
		body.WriteString(t.el("p", inner))
	}
	if _, err := s.node.AppendXML(body.String()); err != nil {
		return err
	}
	if err := s.d.release(s.part, old); err != nil {
		return err
	}
	for _, n := range old {
		if err := n.Remove(); err != nil {
			return err
		}
	}
	return nil
}

// NoteNumbering says how the notes of one kind are numbered and where they go
// (ECMA-376 Part 1, 17.11). The values are those of the file; a zero field is
// one nothing states.
type NoteNumbering struct {
	// Format is a number format such as "decimal" or "lowerRoman".
	Format string
	// Start is the number of the first note.
	Start int
	// Restart is "continuous", "eachSect" or "eachPage".
	Restart string
	// Position is "pageBottom" or "beneathText" for footnotes, and "docEnd"
	// or "sectEnd" for endnotes.
	Position string
}

func (n *NoteNumbering) read(holder markup.Node) {
	for c := range kids(holder) {
		switch wName(c) {
		case "numFmt":
			n.Format = val(c)
		case "numStart":
			if v, ok := intAttr(c, "val"); ok {
				n.Start = v
			}
		case "numRestart":
			n.Restart = val(c)
		case "pos":
			n.Position = val(c)
		}
	}
}

// numbering combines what the settings and then the section say over the
// defaults.
func (s *Section) numbering(kind string) NoteNumbering {
	n := NoteNumbering{Format: "decimal", Start: 1, Restart: "continuous", Position: "pageBottom"}
	if kind == "endnote" {
		n.Format, n.Position = "lowerRoman", "docEnd"
	}
	n.read(child(s.d.secondary("settings", "settings"), kind+"Pr"))
	// A position counts in one place only. Endnotes are placed by the settings:
	// a section's position is ignored (ECMA-376 Part 1, 17.11.22). Footnotes
	// are placed by the section: Word ignores the settings ([MS-OE376] on pos).
	pos := n.Position
	if kind == "footnote" {
		n.Position = "pageBottom"
	}
	n.read(child(s.sect, kind+"Pr"))
	if kind == "endnote" {
		n.Position = pos
	}
	return n
}

// FootnoteNumbering returns how the footnotes of the section are numbered:
// what the section says, over the settings of the document, over the defaults.
func (s *Section) FootnoteNumbering() NoteNumbering { return s.numbering("footnote") }

// EndnoteNumbering is [Section.FootnoteNumbering] for endnotes.
func (s *Section) EndnoteNumbering() NoteNumbering { return s.numbering("endnote") }

// SetFootnoteNumbering sets what the section itself says about its footnotes;
// zero fields are left unsaid.
func (s *Section) SetFootnoteNumbering(n NoteNumbering) error {
	return s.setNumbering("footnote", n)
}

// SetEndnoteNumbering is [Section.SetFootnoteNumbering] for endnotes.
func (s *Section) SetEndnoteNumbering(n NoteNumbering) error { return s.setNumbering("endnote", n) }

func (s *Section) setNumbering(kind string, n NoteNumbering) error {
	return s.edit(func(sect markup.Node) error {
		return writeNumbering(sect, sectPrOrder, kind, n)
	})
}

// SetFootnoteNumbering sets how footnotes are numbered where a section says
// nothing; zero fields are left unsaid.
func (d *Document) SetFootnoteNumbering(n NoteNumbering) error {
	return d.setNumbering("footnote", n)
}

// SetEndnoteNumbering is [Document.SetFootnoteNumbering] for endnotes.
func (d *Document) SetEndnoteNumbering(n NoteNumbering) error {
	return d.setNumbering("endnote", n)
}

func (d *Document) setNumbering(kind string, n NoteNumbering) error {
	root, err := d.ensurePart("settings", "")
	if err != nil {
		return err
	}
	return writeNumbering(root, settingsOrder, kind, n)
}

func writeNumbering(parent markup.Node, o map[string]int, kind string, n NoteNumbering) error {
	pr, err := ensure(parent, o, kind+"Pr")
	if err != nil {
		return err
	}
	t := writer(pr)
	var x strings.Builder
	for _, e := range []struct{ name, val string }{{"pos", n.Position}, {"numFmt", n.Format}, {"numStart", strconv.Itoa(n.Start)}, {"numRestart", n.Restart}} {
		if e.val != "" && !(e.name == "numStart" && n.Start <= 0) {
			x.WriteString(t.el(e.name, "", "val", e.val))
		}
	}
	// The settings also name the separator notes here, which stay.
	var old []markup.Node
	for c := range pr.Elements() {
		if wName(c) != kind {
			old = append(old, c)
		}
	}
	for _, c := range old {
		if err := c.Remove(); err != nil {
			return err
		}
	}
	if x.Len() > 0 {
		if _, err := pr.PrependXML(x.String()); err != nil {
			return err
		}
	}
	return dropEmpty(pr)
}
