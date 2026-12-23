package mailmerge

import (
	"bytes"
	"crypto/sha256"
	"strconv"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/databind"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/binddata"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// merger is one merge.
type merger struct {
	cfg       config
	src       []byte
	records   binddata.Value
	selected  []int // the records merged, by their place in the data
	variables map[string]string
	defects   []diag.Defect
	seen      map[diag.Defect]bool
	written   int64

	mainData       []byte
	headers        map[string]headerPart // by relationship id of the main part
	references     map[[2]string]bool    // the kinds and types of header and footer references
	seeds          ids
	keepBlankLines bool
	mapped         map[string]string // data column by mapped name, in lower case
}

type headerPart struct {
	name      string
	data      []byte
	hasFields bool
}

// ids are the largest identifiers in use.
type ids struct{ mark, drawing, control, comment, footnote, endnote int64 }

// pass is one reading of the main document.
type pass struct {
	start, cursor int // places in the selected records
	sequence      int
	skipped       bool
	notes         []noteRef
	m             *merger
}

type noteRef struct {
	ref    markup.Node
	cursor int
}

// record returns the record the pass stands on; there is none past the last.
func (p *pass) record() (binddata.Value, bool, error) {
	m := p.m
	if p.cursor >= len(m.selected) {
		return binddata.Value{}, false, nil
	}
	if m.records.Kind != binddata.List {
		return m.records, true, nil
	}
	v, err := m.records.Index(m.selected[p.cursor])
	return v, err == nil, err
}

func (m *merger) report(code string, severity diag.Severity, part string, at markup.Node, message string) {
	loc := diag.Location{Part: part}
	if !at.IsZero() && at.Offset() >= 0 {
		loc = diag.At(part, at.Offset())
	}
	d := diag.Defect{Code: code, Severity: severity, Location: loc}
	if m.seen[d] || len(m.defects) >= 1000 {
		return
	}
	m.seen[d] = true
	d.Message = message
	m.defects = append(m.defects, d)
}

func (m *merger) spend(n int) error {
	if m.written += int64(n); m.written > m.cfg.maxBytes {
		return &diag.LimitError{Limit: "MaxOutputBytes", Max: m.cfg.maxBytes}
	}
	return nil
}

// recordsOf reads the data as a list of records, one record or none.
func recordsOf(data any, max int) (binddata.Value, int, error) {
	// The records of an XML document are the elements of the root, when they
	// all have one name.
	if x, ok := data.(databind.XMLData); ok {
		var name string
		same, count := true, 0
		for n := range x.Root().Elements() {
			same = same && (count == 0 || n.LocalName() == name) && !n.FirstElement().IsZero()
			name, count = n.LocalName(), count+1
		}
		if same && count > 0 {
			root, err := binddata.Of(x, max)
			if err != nil {
				return binddata.Value{}, 0, err
			}
			if v, _, err := root.Field(name); err != nil {
				return v, 0, err
			} else if v.Kind == binddata.List {
				return v, v.Len(), nil
			} else {
				return v, 1, nil
			}
		}
	}
	v, err := binddata.Of(data, max)
	if err != nil {
		return v, 0, err
	}
	switch v.Kind {
	case binddata.Null:
		return v, 0, nil
	case binddata.Object:
		return v, 1, nil
	case binddata.List:
		return v, v.Len(), nil
	}
	return v, 0, diag.NewError(diag.ErrInvalid, "mailmerge.data", diag.Location{}, "the data is not a record or a list of records")
}

func newMerger(src []byte, data any, cfg config) (*merger, error) {
	m := &merger{cfg: cfg, src: src, variables: map[string]string{}, seen: map[diag.Defect]bool{},
		headers: map[string]headerPart{}, references: map[[2]string]bool{},
		mapped: map[string]string{}}
	records, n, err := recordsOf(data, cfg.maxRecords)
	if err != nil {
		return nil, err
	}
	m.records = records
	pkg, err := opc.OpenBytes(src)
	if err != nil {
		return nil, err
	}
	main := pkg.MainPart()
	if main == nil {
		return nil, diag.NewError(diag.ErrFormat, "docx.no-main-part", diag.Location{}, "the package has no main document")
	}
	if m.mainData, err = main.Data(); err != nil {
		return nil, err
	}
	tree, err := m.parse(main.Name(), m.mainData)
	if err != nil {
		return nil, err
	}
	for _, sect := range sections(tree.Root().Child(nsW, "body")) {
		for ref := range sect.Elements() {
			if name := wName(ref); name == "headerReference" || name == "footerReference" {
				m.references[[2]string{name, wAttr(ref, "type")}] = true
			}
		}
	}
	rels, err := main.Relationships()
	if err != nil {
		return nil, err
	}
	for rel := range rels.All() {
		p := rels.Part(rel)
		if p == nil {
			continue
		}
		kind := rel.Type[strings.LastIndexByte(rel.Type, '/')+1:]
		switch kind {
		case "header", "footer", "footnotes", "endnotes", "comments", "settings":
		default:
			continue
		}
		data, err := p.Data()
		if err != nil {
			return nil, err
		}
		doc, err := m.parse(p.Name(), data)
		if err != nil {
			return nil, err
		}
		m.seed(doc.Root())
		switch kind {
		case "header", "footer":
			m.headers[rel.ID] = headerPart{p.Name(), data,
				bytes.Contains(data, []byte("fldChar")) || bytes.Contains(data, []byte("fldSimple"))}
		case "settings":
			kind := doc.Root().Child(nsW, "mailMerge").Child(nsW, "mainDocumentType")
			if !kind.IsZero() && wAttr(kind, "val") == "catalog" && m.cfg.mode == SingleDocument {
				m.cfg.mode = Directory
			}
			// \m names a field by the name it is mapped to (ECMA-376 Part 1,
			// 17.14.15).
			for n := range doc.Root().Child(nsW, "mailMerge").Child(nsW, "odso").Elements() {
				if isW(n, "fieldMapData") {
					column := wAttr(n.Child(nsW, "name"), "val")
					if to := wAttr(n.Child(nsW, "mappedName"), "val"); to != "" && column != "" {
						m.mapped[strings.ToLower(to)] = column
					}
				}
			}
			x := doc.Root().Child(nsW, "mailMerge").Child(nsW, "doNotSuppressBlankLines")
			if !x.IsZero() {
				v := wAttr(x, "val")
				m.keepBlankLines = v != "0" && v != "false" && v != "off"
			}
		}
	}
	m.seed(tree.Root())
	return m, m.choose(n)
}

func (m *merger) parse(name string, data []byte) (*markup.Document, error) {
	return markup.Parse(data, markup.WithPart(name))
}

// choose picks the records to merge out of the n there are. It comes last, so
// that a filter finds fields as the merge does.
func (m *merger) choose(n int) error {
	for i := range n {
		if i+1 < m.cfg.first || m.cfg.last > 0 && i+1 > m.cfg.last {
			continue
		}
		if m.cfg.filter != nil {
			record := m.records
			if record.Kind == binddata.List {
				var err error
				if record, err = m.records.Index(i); err != nil {
					return err
				}
			}
			var failed error
			keep := m.cfg.filter(i+1, func(name string) (string, bool) {
				v, ok, err := m.lookup(record, name)
				if err != nil {
					failed = err
				}
				return fieldValue(v).Text, ok
			})
			if failed != nil {
				return failed
			}
			if !keep {
				continue
			}
		}
		m.selected = append(m.selected, i)
	}
	return nil
}

// seed raises the largest identifiers to those below root.
func (m *merger) seed(root markup.Node) {
	number := func(v *int64, s string) {
		if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > *v && n < 1<<30 {
			*v = n
		}
	}
	for n := range root.Descendants() {
		if n.Kind() != markup.ElementNode {
			continue
		}
		if n.Is(nsWP, "docPr") {
			v, _ := n.Attr("", "id")
			number(&m.seeds.drawing, v)
			continue
		}
		switch name := wName(n); {
		case name == "bookmarkStart" || isRevision(name):
			number(&m.seeds.mark, wAttr(n, "id"))
		case name == "comment":
			number(&m.seeds.comment, wAttr(n, "id"))
		case name == "footnote":
			number(&m.seeds.footnote, wAttr(n, "id"))
		case name == "endnote":
			number(&m.seeds.endnote, wAttr(n, "id"))
		case name == "sdtPr":
			number(&m.seeds.control, wAttr(n.Child(nsW, "id"), "val"))
		}
	}
}

func isRevision(local string) bool {
	switch local {
	case "ins", "del", "moveFrom", "moveTo", "rPrChange", "pPrChange", "tblPrChange", "trPrChange", "tcPrChange", "sectPrChange":
		return true
	}
	return false
}

// sections returns the section properties of a body in order.
func sections(body markup.Node) []markup.Node {
	var out []markup.Node
	for n := range body.Descendants() {
		if n.Kind() == markup.ElementNode && isW(n, "sectPr") {
			if p := n.Parent(); p == body || isW(p, "pPr") && !isW(p.Parent(), "pPrChange") {
				out = append(out, n)
			}
		}
	}
	return out
}

// output is one merged document being built.
type output struct {
	pkg    *opc.Package
	main   *opc.Part
	base   *markup.Document // the body of the first pass, which grows
	passes int
	ids    ids
	media  map[[sha256.Size]byte]*opc.Part
	notes  map[string]*noteTree // by reference element
	empty  map[string]string    // the relationship of the empty header and footer
}

type noteTree struct {
	part *opc.Part
	data []byte // as in the template
	out  *markup.Document
}

func (m *merger) open() (*output, error) {
	pkg, err := opc.OpenBytes(m.src)
	if err != nil {
		return nil, err
	}
	return &output{pkg: pkg, main: pkg.MainPart(), ids: m.seeds, media: map[[sha256.Size]byte]*opc.Part{},
		notes: map[string]*noteTree{}, empty: map[string]string{}}, nil
}

func (m *merger) run(emit func([]byte) error) error {
	var out *output
	finish := func() error {
		b, err := m.finish(out)
		out = nil
		if err != nil {
			return err
		}
		return emit(b)
	}
	sequence := 1
	for cursor := 0; cursor < len(m.selected); {
		if out == nil {
			var err error
			if out, err = m.open(); err != nil {
				return err
			}
		}
		if err := m.cfg.ctx.Err(); err != nil {
			return err
		}
		p := &pass{start: cursor, cursor: cursor, sequence: sequence, m: m}
		tree, err := m.parse(out.main.Name(), m.mainData)
		if err != nil {
			return err
		}
		body := tree.Root().Child(nsW, "body")
		if body.IsZero() {
			return diag.NewError(diag.ErrFormat, "docx.no-body", diag.Location{Part: out.main.Name()}, "the document has no body")
		}
		s := &story{m: m, out: out, pass: p, part: out.main, name: out.main.Name()}
		if err := s.run(body); err != nil {
			return err
		}
		cursor = max(p.cursor, cursor) + 1
		if p.skipped {
			continue
		}
		sequence++
		if err := m.add(out, p, tree); err != nil {
			return err
		}
		if m.cfg.mode == PerRecord {
			if err := finish(); err != nil {
				return err
			}
		}
	}
	if out != nil && out.passes > 0 {
		return finish()
	}
	return nil
}

// add joins the body of a pass, and the headers and notes it goes with, to the
// output.
func (m *merger) add(out *output, p *pass, tree *markup.Document) error {
	body := tree.Root().Child(nsW, "body")
	first := out.passes == 0
	sects := sections(body)
	if first || m.cfg.mode != Directory {
		if err := m.addHeaders(out, p, sects); err != nil {
			return err
		}
	}
	comments := map[string]string{}
	for _, ref := range p.notes {
		if err := m.addNote(out, p, ref, comments); err != nil {
			return err
		}
	}
	out.passes++
	if first {
		out.base = tree
		return nil
	}
	renames := map[string]string{}
	if err := out.renumber(body, comments, renames); err != nil {
		return err
	}
	if err := renameReferences(body, renames); err != nil {
		return err
	}
	base := out.base.Root().Child(nsW, "body")
	final := base.Child(nsW, "sectPr")
	w := prefix(base)
	if m.cfg.mode == SingleDocument {
		if len(sects) > 0 {
			if err := m.startSection(out, sects[0]); err != nil {
				return err
			}
		}
		if final.IsZero() {
			var err error
			if final, err = base.AppendXML("<" + w + "sectPr/>"); err != nil {
				return err
			}
		}
		// The section of the pass before ends in its last paragraph.
		last := final.PrevElement()
		if !isW(last, "p") || !last.Child(nsW, "pPr").Child(nsW, "sectPr").IsZero() {
			var err error
			if last, err = final.InsertXMLBefore("<" + w + "p/>"); err != nil {
				return err
			}
		}
		pPr := last.Child(nsW, "pPr")
		if pPr.IsZero() {
			var err error
			if pPr, err = last.PrependXML("<" + w + "pPr/>"); err != nil {
				return err
			}
		}
		var err error
		if change := pPr.Child(nsW, "pPrChange"); !change.IsZero() {
			err = change.InsertBefore(final)
		} else {
			err = pPr.AppendChild(final)
		}
		if err != nil {
			return err
		}
		final = markup.Node{}
	}
	for n := range body.Elements() {
		if isW(n, "sectPr") && m.cfg.mode == Directory {
			continue
		}
		xml := string(n.XML())
		if err := m.spend(len(xml)); err != nil {
			return err
		}
		var err error
		if final.IsZero() {
			_, err = base.AppendXML(xml)
		} else {
			_, err = final.InsertXMLBefore(xml)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// startSection makes the first section of a later pass begin on a new page and
// take no header or footer from the pass before.
func (m *merger) startSection(out *output, sect markup.Node) error {
	if t := sect.Child(nsW, "type"); !t.IsZero() {
		if v := wAttr(t, "val"); v == "continuous" || v == "nextColumn" {
			if err := t.Remove(); err != nil {
				return err
			}
		}
	}
	has := map[[2]string]bool{}
	for ref := range sect.Elements() {
		has[[2]string{wName(ref), wAttr(ref, "type")}] = true
	}
	w := prefix(sect)
	for _, kind := range []string{"header", "footer"} {
		for _, typ := range []string{"default", "first", "even"} {
			key := [2]string{kind + "Reference", typ}
			if !m.references[key] || has[key] {
				continue
			}
			rid := out.empty[kind]
			if rid == "" {
				element := map[string]string{"header": "hdr", "footer": "ftr"}[kind]
				var err error
				rid, err = out.addStory(kind, []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`+
					`<w:`+element+` xmlns:w="`+nsW+`"><w:p/></w:`+element+`>`))
				if err != nil {
					return err
				}
				out.empty[kind] = rid
			}
			if _, err := sect.PrependXML("<" + w + kind + `Reference xmlns:r="` + nsR + `" ` + w + `type="` + typ +
				`" r:id="` + rid + `"/>`); err != nil {
				return err
			}
		}
	}
	return nil
}

// addStory adds a header or footer part and returns the relationship that
// names it.
func (out *output) addStory(kind string, data []byte) (string, error) {
	var name string
	for i := 1; ; i++ {
		name = "/word/" + kind + strconv.Itoa(i) + ".xml"
		if out.pkg.Part(name) == nil {
			break
		}
	}
	p, err := out.pkg.Add(name, "application/vnd.openxmlformats-officedocument.wordprocessingml."+kind+"+xml", data)
	if err != nil {
		return "", err
	}
	rels, err := out.main.Relationships()
	if err != nil {
		return "", err
	}
	return rels.Add(relBase+kind, p).ID, nil
}

// addHeaders merges the headers and footers of a pass with its first record.
// Those of later passes are parts of their own.
func (m *merger) addHeaders(out *output, p *pass, sects []markup.Node) error {
	merged := map[string]string{}
	for _, sect := range sects {
		for ref := range sect.Elements() {
			kind, ok := strings.CutSuffix(wName(ref), "Reference")
			if !ok || kind != "header" && kind != "footer" {
				continue
			}
			rid, _ := ref.Attr(nsR, "id")
			h, ok := m.headers[rid]
			if !ok || !h.hasFields {
				continue
			}
			to, done := merged[rid]
			if !done {
				doc, err := m.parse(h.name, h.data)
				if err != nil {
					return err
				}
				part := out.pkg.Part(h.name)
				to = rid
				if out.passes > 0 {
					if to, err = out.addStory(kind, h.data); err != nil {
						return err
					}
					rels, err := out.main.Relationships()
					if err != nil {
						return err
					}
					rel, _ := rels.ByID(to)
					copied := rels.Part(rel)
					from, err := part.Relationships()
					if err != nil {
						return err
					}
					own, err := copied.Relationships()
					if err != nil {
						return err
					}
					for r := range from.All() {
						own.Set(r)
					}
					part = copied
				}
				hp := &pass{start: p.start, cursor: p.start, sequence: p.sequence, m: m}
				s := &story{m: m, out: out, pass: hp, part: part, name: h.name}
				if err := s.run(doc.Root()); err != nil {
					return err
				}
				if out.passes > 0 {
					if err := out.renumber(doc.Root(), nil, map[string]string{}); err != nil {
						return err
					}
				}
				data := doc.Bytes()
				if err := m.spend(len(data)); err != nil {
					return err
				}
				part.SetData(data)
				merged[rid] = to
			}
			if to != rid {
				if err := ref.SetAttr(nsR, "id", to); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// addNote merges a footnote, endnote or comment a pass refers to. A later pass
// gets a copy under a new number.
func (m *merger) addNote(out *output, p *pass, ref noteRef, comments map[string]string) error {
	kind := strings.TrimSuffix(ref.ref.LocalName(), "Reference") // footnote, endnote or comment
	id := wAttr(ref.ref, "id")
	t := out.notes[kind]
	if t == nil {
		rels, err := out.main.Relationships()
		if err != nil {
			return err
		}
		rel, ok := rels.First(relBase + kind + "s")
		part := rels.Part(rel)
		if !ok || part == nil {
			return nil
		}
		data, err := part.Data()
		if err != nil {
			return err
		}
		doc, err := m.parse(part.Name(), data)
		if err != nil {
			return err
		}
		t = &noteTree{part: part, data: data, out: doc}
		out.notes[kind] = t
	}
	find := func(root markup.Node) markup.Node {
		for n := range root.Elements() {
			if isW(n, kind) && wAttr(n, "id") == id {
				return n
			}
		}
		return markup.Node{}
	}
	original := find(t.out.Root())
	if original.IsZero() {
		return nil
	}
	// Notes are read from the template's own text, one at a time.
	doc, err := m.parse(t.part.Name(), t.data)
	if err != nil {
		return err
	}
	note := find(doc.Root())
	if note.IsZero() {
		return nil
	}
	np := &pass{start: p.start, cursor: ref.cursor, sequence: p.sequence, m: m}
	s := &story{m: m, out: out, pass: np, part: t.part, name: t.part.Name()}
	if err := s.run(note); err != nil {
		return err
	}
	if out.passes == 0 {
		if !note.Edited() {
			return nil
		}
		_, err := original.ReplaceXML(string(note.XML()))
		return err
	}
	counter := map[string]*int64{"footnote": &out.ids.footnote, "endnote": &out.ids.endnote, "comment": &out.ids.comment}[kind]
	*counter++
	next := strconv.FormatInt(*counter, 10)
	if kind == "comment" {
		comments[id] = next
	}
	if err := note.SetAttr(nsW, "id", next); err != nil {
		return err
	}
	if err := out.renumber(note, nil, map[string]string{}); err != nil {
		return err
	}
	xml := string(note.XML())
	if err := m.spend(len(xml)); err != nil {
		return err
	}
	if _, err := t.out.Root().AppendXML(xml); err != nil {
		return err
	}
	return ref.ref.SetAttr(nsW, "id", next)
}

// renumber gives the copies below root identifiers of their own. Comment ids
// are mapped as comments says; renames receives the bookmarks renamed.
func (out *output) renumber(root markup.Node, comments, renames map[string]string) error {
	var err error
	set := func(n markup.Node, space, local, value string) {
		if e := n.SetAttr(space, local, value); e != nil && err == nil {
			err = e
		}
	}
	next := func(v *int64) string {
		*v++
		return strconv.FormatInt(*v, 10)
	}
	marks := map[string]string{}
	for n := range root.Descendants() {
		if n.Kind() != markup.ElementNode {
			continue
		}
		n.RemoveAttr(nsW14, "paraId")
		n.RemoveAttr(nsW14, "textId")
		if n.Is(nsWP, "docPr") {
			set(n, "", "id", next(&out.ids.drawing))
			continue
		}
		switch name := wName(n); {
		case name == "bookmarkStart":
			id := next(&out.ids.mark)
			marks[wAttr(n, "id")] = id
			set(n, nsW, "id", id)
			if old := wAttr(n, "name"); old != "" {
				suffix := "_" + strconv.Itoa(out.passes)
				// Word limits bookmark names to 40 characters.
				base := old
				for utf8.RuneCountInString(base)+len(suffix) > 40 {
					_, size := utf8.DecodeLastRuneInString(base)
					base = base[:len(base)-size]
				}
				renames[old] = base + suffix
				set(n, nsW, "name", base+suffix)
			}
		case name == "bookmarkEnd":
			if id, ok := marks[wAttr(n, "id")]; ok {
				set(n, nsW, "id", id)
			}
		case name == "commentRangeStart" || name == "commentRangeEnd":
			if id, ok := comments[wAttr(n, "id")]; ok {
				set(n, nsW, "id", id)
			}
		case isRevision(name):
			if wAttr(n, "id") != "" {
				set(n, nsW, "id", next(&out.ids.mark))
			}
		case name == "sdtPr":
			if c := n.Child(nsW, "id"); !c.IsZero() {
				set(c, nsW, "val", next(&out.ids.control))
			}
		}
	}
	return err
}

// renameReferences points the links and references of a copy to its own
// bookmarks.
func renameReferences(root markup.Node, renames map[string]string) error {
	if len(renames) == 0 {
		return nil
	}
	var err error
	for n := range root.Descendants() {
		if n.Kind() != markup.ElementNode {
			continue
		}
		switch wName(n) {
		case "hyperlink":
			if to, ok := renames[wAttr(n, "anchor")]; ok && err == nil {
				err = n.SetAttr(nsW, "anchor", to)
			}
		case "instrText":
			words := strings.Split(n.Text(), " ")
			changed := false
			for i, w := range words {
				if to, ok := renames[strings.Trim(w, `"`)]; ok {
					words[i] = strings.Replace(w, strings.Trim(w, `"`), to, 1)
					changed = true
				}
			}
			if changed && err == nil {
				err = n.SetText(strings.Join(words, " "))
			}
		}
	}
	return err
}

// finish writes an output, without its connection to the data source.
func (m *merger) finish(out *output) ([]byte, error) {
	out.main.SetData(out.base.Bytes())
	for _, t := range out.notes {
		if t.out.Modified() {
			t.part.SetData(t.out.Bytes())
		}
	}
	if err := m.disconnect(out); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if _, err := out.pkg.WriteTo(&b); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// disconnect removes the mail merge settings and the relationships to the data
// source.
func (m *merger) disconnect(out *output) error {
	rels, err := out.main.Relationships()
	if err != nil {
		return err
	}
	rel, ok := rels.First(relBase + "settings")
	part := rels.Part(rel)
	if !ok || part == nil {
		return nil
	}
	data, err := part.Data()
	if err != nil {
		return err
	}
	doc, err := m.parse(part.Name(), data)
	if err != nil {
		return err
	}
	mm := doc.Root().Child(nsW, "mailMerge")
	if mm.IsZero() {
		return nil
	}
	own, err := part.Relationships()
	if err != nil {
		return err
	}
	for n := range mm.Descendants() {
		if n.Kind() != markup.ElementNode {
			continue
		}
		if id, ok := n.Attr(nsR, "id"); ok {
			if r, found := own.ByID(id); found {
				if target := own.Part(r); target != nil {
					out.pkg.Remove(target.Name())
				}
				own.Remove(id)
			}
		}
	}
	if err := mm.Remove(); err != nil {
		return err
	}
	part.SetData(doc.Bytes())
	return nil
}
