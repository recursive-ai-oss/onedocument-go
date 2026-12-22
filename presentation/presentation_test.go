package presentation

import (
	"bytes"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func save(t *testing.T, p *Presentation) []byte {
	t.Helper()
	var b bytes.Buffer
	_, err := p.WriteTo(&b)
	check(t, err)
	return b.Bytes()
}

func reopen(t *testing.T, p *Presentation) *Presentation {
	t.Helper()
	q, err := OpenBytes(save(t, p))
	check(t, err)
	return q
}

func parts(t *testing.T, b []byte) map[string]string {
	t.Helper()
	pkg, err := opc.OpenBytes(b)
	check(t, err)
	m := map[string]string{}
	for part := range pkg.Parts() {
		data, err := part.Data()
		check(t, err)
		m[part.Name()] = string(data)
	}
	return m
}

// deck is a presentation with a title slide and a content slide.
func deck(t *testing.T) *Presentation {
	t.Helper()
	p, err := New()
	check(t, err)
	title, err := p.AddSlide(p.Layout("Title Slide"))
	check(t, err)
	setText(t, title, 0, "Quarterly results")
	body, err := p.AddSlide(p.Layout("Title and Content"))
	check(t, err)
	setText(t, body, 0, "Agenda")
	setText(t, body, 1, "First\nSecond")
	return p
}

func shapes(s Surface) []*Shape { return slices.Collect(s.Shapes()) }

func setText(t *testing.T, s *Slide, i int, text string) {
	t.Helper()
	check(t, shapes(s)[i].SetText(text))
}

// rewrite changes a part of a saved presentation and opens the result.
func rewrite(t *testing.T, b []byte, name, old, new string) []byte {
	t.Helper()
	pkg, err := opc.OpenBytes(b)
	check(t, err)
	data, err := pkg.Part(name).Data()
	check(t, err)
	if !bytes.Contains(data, []byte(old)) {
		t.Fatalf("%s holds no %q: %s", name, old, data)
	}
	pkg.Part(name).SetData(bytes.Replace(data, []byte(old), []byte(new), 1))
	var out bytes.Buffer
	_, err = pkg.WriteTo(&out)
	check(t, err)
	return out.Bytes()
}

func noDefects(t *testing.T, p *Presentation) {
	t.Helper()
	if d := p.Defects(); len(d) != 0 {
		t.Errorf("defects: %v", d)
	}
}

func TestNewAndReopen(t *testing.T) {
	p := reopen(t, deck(t))
	if p.Format() != format.PPTX || p.SlideCount() != 2 || p.SlideSize() != (drawing.Size{CX: 12192000, CY: 6858000}) {
		t.Fatal(p.Format(), p.SlideCount(), p.SlideSize())
	}
	var names []string
	for m := range p.Masters() {
		if m.ThemePart() == nil {
			t.Error("no theme")
		}
		for _, sh := range shapes(m) {
			if ph, _ := sh.Placeholder(); ph.Type == PlaceholderSubtitle || ph.Type == PlaceholderCenterTitle {
				t.Error("a master may not hold", ph.Type)
			}
		}
		for l := range m.Layouts() {
			names = append(names, l.Name())
		}
	}
	want := []string{"Title Slide", "Title and Content", "Section Header", "Two Content", "Title Only", "Blank"}
	if !slices.Equal(names, want) {
		t.Fatal(names)
	}
	s := p.Slide(1)
	if s.ID() != 257 || s.Index() != 1 || s.Title() != "Agenda" || s.Layout().Name() != "Title and Content" || s.Layout().Type() != "obj" {
		t.Fatal(s.ID(), s.Index(), s.Title(), s.Layout().Name())
	}
	if got := shapes(s)[1].Text(); got != "First\nSecond" {
		t.Fatalf("%q", got)
	}
	if p.Slide(2) != nil || p.Slide(-1) != nil {
		t.Error("Slide")
	}
	noDefects(t, p)
	if !bytes.Equal(save(t, deck(t)), save(t, deck(t))) {
		t.Error("the same calls give different bytes")
	}
}

func TestOpenRejects(t *testing.T) {
	pkg := opc.New()
	part, err := pkg.Add("/word/document.xml", "application/xml", []byte("<a/>"))
	check(t, err)
	pkg.Relationships().Add(relOfficeDocument, part)
	var b bytes.Buffer
	_, err = pkg.WriteTo(&b)
	check(t, err)
	for _, input := range [][]byte{nil, []byte("hello"), b.Bytes()} {
		if _, err := OpenBytes(input); !errors.Is(err, diag.ErrFormat) {
			t.Errorf("%q: %v", input, err)
		}
	}
}

func TestUntouchedPartsAndUnknownMarkup(t *testing.T) {
	const planted = `<v:extra xmlns:v="urn:example" v:a="1"><!-- kept --></v:extra>`
	saved := rewrite(t, save(t, deck(t)), "/ppt/slides/slide2.xml", "</p:spTree>", "</p:spTree>"+planted)
	p, err := OpenBytes(saved)
	check(t, err)
	// Reading everything changes nothing.
	_, err = p.ExtractText()
	check(t, err)
	for s := range p.Slides() {
		for _, sh := range shapes(s) {
			s.Resolve().Text(sh)
		}
		s.ColorMap()
	}
	before := parts(t, saved)
	for name, data := range parts(t, save(t, p)) {
		if data != before[name] {
			t.Error("changed by reading:", name)
		}
	}
	check(t, p.Slide(1).SetHidden(true))
	after := parts(t, save(t, p))
	for name, data := range after {
		if (data != before[name]) != (name == "/ppt/slides/slide2.xml") {
			t.Error("unexpected state of", name)
		}
	}
	if want := strings.Replace(before["/ppt/slides/slide2.xml"], `>`+"<p:cSld>", ` show="0"><p:cSld>`, 1); after["/ppt/slides/slide2.xml"] != want {
		t.Error(after["/ppt/slides/slide2.xml"])
	}
	if !reopen(t, p).Slide(1).Hidden() {
		t.Error("not hidden")
	}
}

func TestPlaceholderMatching(t *testing.T) {
	p := deck(t)
	describe := func(chain []*Shape) string {
		var out []string
		for _, c := range chain {
			ph, _ := c.Placeholder()
			out = append(out, string(ph.Type)+"@"+rootNames[c.surface.kind])
		}
		return strings.Join(out, " ")
	}
	for i, want := range [][]string{
		{"ctrTitle@sld ctrTitle@sldLayout title@sldMaster", "subTitle@sld subTitle@sldLayout body@sldMaster"},
		{"title@sld title@sldLayout title@sldMaster", "obj@sld obj@sldLayout body@sldMaster"},
	} {
		for j, sh := range shapes(p.Slide(i)) {
			if got := describe(sh.Chain()); got != want[j] {
				t.Errorf("slide %d shape %d: %s", i, j, got)
			}
		}
	}
	// Shape, layout and master list styles, the master's style for the role
	// and the presentation's default.
	if n := len(p.Slide(1).Resolve().TextStyles(shapes(p.Slide(1))[1])); n != 5 {
		t.Error("styles:", n)
	}
	// The index decides between placeholders of one type.
	s, err := p.AddSlide(p.Layout("Two Content"))
	check(t, err)
	for i, sh := range shapes(s)[1:] {
		if parent := sh.Parent(); parent == nil || parent.Name() != shapes(s.Layout())[i+1].Name() {
			t.Error("wrong parent of", sh.Name())
		}
	}
	// An index the layout does not have falls back on the master.
	check(t, shapes(s)[2].ph().SetAttr("", "idx", "77"))
	if got := describe(shapes(s)[2].Chain()); got != "obj@sld body@sldMaster" {
		t.Error(got)
	}
}

func TestColorMapAndBackground(t *testing.T) {
	saved := rewrite(t, save(t, deck(t)), "/ppt/slideLayouts/slideLayout1.xml", "<a:masterClrMapping/>",
		`<a:overrideClrMapping bg1="dk1" tx1="lt1" bg2="dk2" tx2="lt2" accent1="accent2" accent2="accent2" accent3="accent3" accent4="accent4" accent5="accent5" accent6="accent6" hlink="hlink" folHlink="folHlink"/>`)
	p, err := OpenBytes(saved)
	check(t, err)
	if m := p.Slide(0).ColorMap(); m[drawing.Background1] != drawing.Dark1 || m[drawing.MappedAccent1] != drawing.Accent2 {
		t.Error(m)
	}
	if m := p.Slide(1).ColorMap(); m != drawing.DefaultColorMap {
		t.Error(m)
	}
	bg, from := p.Slide(0).Resolve().Background()
	// The layout maps the first background to the first dark colour.
	if _, ok := from.(*Master); !ok || bg.Kind != drawing.SolidFill {
		t.Error(from)
	}
}

func names(p *Presentation) (out []string) {
	for s := range p.Slides() {
		out = append(out, s.Title())
	}
	return out
}

func TestCopyMoveRemove(t *testing.T) {
	p := deck(t)
	s := p.Slide(1)
	check(t, s.SetNotesText("Say hello.\nThen leave."))
	check(t, s.AddComment(Comment{Author: "Ada Lovelace", Text: "one", X: 10, Y: 20, Time: time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)}))
	check(t, shapes(p.Slide(0))[0].SetLink(Link{Slide: s}))
	c, err := p.CopySlide(s)
	check(t, err)
	check(t, c.SetNotesText("Other notes."))
	setText(t, c, 0, "Copy")
	p = reopen(t, p)
	if got := names(p); !slices.Equal(got, []string{"Quarterly results", "Agenda", "Copy"}) {
		t.Fatal(got)
	}
	if a, b := p.Slide(1).NotesText(), p.Slide(2).NotesText(); a != "Say hello.\nThen leave." || b != "Other notes." {
		t.Fatalf("%q %q", a, b)
	}
	if n := p.Slide(2).Notes(); n.Slide() != p.Slide(2) {
		t.Error("the notes of the copy belong to another slide")
	}
	a, b := p.Slide(1).Comments(), p.Slide(2).Comments()
	if len(a) != 1 || len(b) != 1 || a[0].ID == b[0].ID || b[0].Author != "Ada Lovelace" || b[0].Initials != "AL" || b[0].Text != "one" || b[0].Time.Year() != 2020 || b[0].Y != 20 {
		t.Fatalf("%+v %+v", a, b)
	}
	if l, ok := shapes(p.Slide(0))[0].Link(); !ok || l.Slide != p.Slide(1) || l.Action != slideJump {
		t.Fatalf("%+v", l)
	}

	check(t, p.MoveSlide(p.Slide(2), 0))
	if got := names(p); !slices.Equal(got, []string{"Copy", "Quarterly results", "Agenda"}) {
		t.Fatal(got)
	}
	check(t, p.MoveSlide(p.Slide(0), 2))
	if got := names(p); !slices.Equal(got, []string{"Quarterly results", "Agenda", "Copy"}) {
		t.Fatal(got)
	}

	removed := p.Slide(1)
	check(t, p.RemoveSlide(removed))
	if removed.Index() != -1 || removed.ID() != 0 {
		t.Error("the removed slide is still listed")
	}
	if err := removed.SetHidden(true); !errors.Is(err, diag.ErrInvalid) {
		t.Error(err)
	}
	if err := p.RemoveSlide(removed); !errors.Is(err, diag.ErrInvalid) {
		t.Error(err)
	}
	if _, ok := shapes(p.Slide(0))[0].Link(); ok {
		t.Error("the link to the removed slide is still there")
	}
	files := parts(t, save(t, p))
	for _, gone := range []string{"/ppt/slides/slide2.xml", "/ppt/notesSlides/notesSlide1.xml", "/ppt/comments/comment1.xml"} {
		if _, ok := files[gone]; ok {
			t.Error("left behind:", gone)
		}
	}
	for _, kept := range []string{"/ppt/slides/slide3.xml", "/ppt/notesSlides/notesSlide2.xml", "/ppt/notesMasters/notesMaster1.xml", "/ppt/commentAuthors.xml"} {
		if _, ok := files[kept]; !ok {
			t.Error("missing:", kept)
		}
	}
	noDefects(t, reopen(t, p))
}

func TestSections(t *testing.T) {
	p := deck(t)
	describe := func(p *Presentation) string {
		var out []string
		for s := range p.Sections() {
			var ids []string
			for _, sl := range s.Slides() {
				ids = append(ids, sl.Title())
			}
			out = append(out, s.Name()+"["+strings.Join(ids, ",")+"]")
		}
		return strings.Join(out, " ")
	}
	sec, err := p.AddSection("Body", p.Slide(1))
	check(t, err)
	if got := describe(p); got != "Default Section[Quarterly results] Body[Agenda]" {
		t.Fatal(got)
	}
	_, err = p.CopySlide(p.Slide(0))
	check(t, err)
	setText(t, p.Slide(1), 0, "Copy")
	if got := describe(reopen(t, p)); got != "Default Section[Quarterly results,Copy] Body[Agenda]" {
		t.Fatal(got)
	}
	if p.Slide(2).Section().Name() != "Body" {
		t.Error("Section")
	}
	_, err = p.AddSection("End", nil)
	check(t, err)
	check(t, p.RemoveSection(sec))
	if got := describe(p); got != "Default Section[Quarterly results,Copy,Agenda] End[]" {
		t.Fatal(got)
	}
	for s := range p.Sections() {
		check(t, p.RemoveSection(s))
		break
	}
	if got := describe(p); got != "End[Quarterly results,Copy,Agenda]" {
		t.Fatal(got)
	}
	for s := range p.Sections() {
		check(t, p.RemoveSection(s))
	}
	if !p.Node().Child(nsP, "extLst").IsZero() {
		t.Error("the empty extension list is left")
	}
}

func TestImport(t *testing.T) {
	src := deck(t)
	check(t, src.Slide(1).SetNotesText("Imported notes"))
	check(t, src.Slide(1).AddComment(Comment{Author: "Grace", Text: "hm"}))
	check(t, shapes(src.Slide(1))[0].SetLink(Link{Slide: src.Slide(0)}))
	dst, err := New(WithSlideSize(9144000, 6858000))
	check(t, err)
	count := func(p *Presentation) (n int) {
		for range p.Masters() {
			n++
		}
		return n
	}
	// The destination's own master differs in the positions, so the source's
	// comes along, and only once.
	_, err = dst.ImportSlide(src.Slide(1), nil)
	check(t, err)
	_, err = dst.ImportSlide(src.Slide(0), nil)
	check(t, err)
	if count(dst) != 2 {
		t.Fatal("masters:", count(dst))
	}
	dst = reopen(t, dst)
	first := dst.Slide(0)
	if first.Title() != "Agenda" || first.Layout().Name() != "Title and Content" || first.NotesText() != "Imported notes" {
		t.Fatal(first.Title(), first.NotesText())
	}
	if c := first.Comments(); len(c) != 1 || c[0].Author != "Grace" {
		t.Fatalf("%+v", c)
	}
	if _, ok := shapes(first)[0].Link(); ok {
		t.Error("a link to a slide that stayed behind")
	}
	if first.Layout().Master() != dst.Slide(1).Layout().Master() {
		t.Error("two masters were used")
	}
	ids := map[string]bool{}
	for m := range dst.Masters() {
		for l := range m.Layouts() {
			if l.Master() != m {
				t.Error("layout of another master")
			}
		}
		for e := range m.Node().Child(nsP, "sldLayoutIdLst").Elements() {
			if ids[attr(e, "id")] {
				t.Error("layout id used twice:", attr(e, "id"))
			}
			ids[attr(e, "id")] = true
		}
	}
	// Onto a layout of the destination.
	s, err := dst.ImportSlide(src.Slide(1), dst.Layout("Blank"))
	check(t, err)
	if s.Layout() != dst.Layout("Blank") || count(dst) != 2 {
		t.Error(s.Layout().Name(), count(dst))
	}
	noDefects(t, dst)
	// A master that differs only in a picture is another master.
	logo := func(data string) *Presentation {
		p := deck(t)
		for m := range p.Masters() {
			part, err := p.pkg.Add("/ppt/media/image1.png", "image/png", []byte(data))
			check(t, err)
			rels, err := m.Part().Relationships()
			check(t, err)
			rels.Add(relImage, part)
		}
		return p
	}
	branded := logo("one")
	_, err = branded.ImportSlide(logo("two").Slide(0), nil)
	check(t, err)
	if count(branded) != 2 {
		t.Error("masters:", count(branded))
	}
	// An identical master is not copied again.
	same, err := New()
	check(t, err)
	_, err = same.ImportSlide(src.Slide(0), nil)
	check(t, err)
	if count(same) != 1 {
		t.Error("masters:", count(same))
	}
	if _, err := same.ImportSlide(same.Slide(0), nil); !errors.Is(err, diag.ErrInvalid) {
		t.Error(err)
	}
}

func TestFooters(t *testing.T) {
	p := deck(t)
	want := Footers{ShowDate: true, Date: "1 May", DateField: "datetime1", ShowFooter: true, Footer: "A <B> & C", ShowSlideNumber: true}
	s := p.Slide(1)
	check(t, s.SetFooters(want))
	check(t, s.SetFooters(want))
	p = reopen(t, p)
	s = p.Slide(1)
	if got := s.Footers(); got != want {
		t.Fatalf("%+v", got)
	}
	if n := len(shapes(s)); n != 5 {
		t.Fatal(n)
	}
	if parent := shapes(s)[3].Parent(); parent == nil || parent.Surface() != Surface(s.Layout()) {
		t.Error("the footer does not stand on the layout's")
	}
	text, err := p.ExtractText()
	check(t, err)
	if text != "Quarterly results\n\nAgenda\nFirst\nSecond\n1 May\nA <B> & C\n" {
		t.Errorf("%q", text)
	}
	want = Footers{ShowFooter: true, Footer: "new"}
	check(t, s.SetFooters(want))
	if got := s.Footers(); got != want {
		t.Fatalf("%+v", got)
	}
	if err := s.SetFooters(Footers{ShowDate: true, DateField: "datetime99"}); !errors.Is(err, diag.ErrInvalid) {
		t.Error(err)
	}
}

func TestText(t *testing.T) {
	const table = `<p:graphicFrame><p:nvGraphicFramePr><p:cNvPr id="9" name="t"/><p:cNvGraphicFramePr/><p:nvPr/></p:nvGraphicFramePr><p:xfrm/><a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/table"><a:tbl><a:tblGrid/>` +
		`<a:tr h="1"><a:tc><a:txBody><a:bodyPr/><a:p><a:r><a:t>a</a:t></a:r></a:p><a:p><a:r><a:t>b</a:t></a:r></a:p></a:txBody></a:tc><a:tc><a:txBody><a:bodyPr/><a:p/></a:txBody></a:tc></a:tr>` +
		`</a:tbl></a:graphicData></a:graphic></p:graphicFrame>`
	const alternate = `<mc:AlternateContent xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" xmlns:v="urn:example"><mc:Choice Requires="v"><p:sp><p:txBody><a:p><a:r><a:t>no</a:t></a:r></a:p></p:txBody></p:sp></mc:Choice>` +
		`<mc:Fallback><p:grpSp><p:sp><p:txBody><a:p><a:r><a:t>yes</a:t></a:r><a:br/><a:fld id="x"><a:t>7</a:t></a:fld></a:p></p:txBody></p:sp></p:grpSp></mc:Fallback></mc:AlternateContent>`
	p := deck(t)
	check(t, p.Slide(0).SetNotesText("notes"))
	saved := rewrite(t, save(t, p), "/ppt/slides/slide1.xml", "</p:spTree>", table+alternate+"</p:spTree>")
	p, err := OpenBytes(saved)
	check(t, err)
	text, err := p.ExtractText()
	check(t, err)
	if want := "Quarterly results\na b\t\nyes\n7\n\nnotes\n\nAgenda\nFirst\nSecond\n"; text != want {
		t.Errorf("%q", text)
	}
	var kinds []string
	for sh := range p.Slide(0).AllShapes() {
		kinds = append(kinds, sh.Kind().String())
	}
	if got := strings.Join(kinds, " "); got != "shape shape table group shape" {
		t.Error(got)
	}
}

func TestLinks(t *testing.T) {
	p := deck(t)
	sh := shapes(p.Slide(0))[0]
	check(t, sh.SetLink(Link{URL: "https://example.org/?a=1&b=2", Tooltip: "go"}))
	check(t, sh.SetLink(Link{URL: "https://example.org/b"}))
	q := reopen(t, p)
	links := slices.Collect(q.Slide(0).Hyperlinks())
	if len(links) != 1 || links[0].URL != "https://example.org/b" || links[0].Hover {
		t.Fatalf("%+v", links)
	}
	check(t, sh.SetLink(Link{}))
	rels, err := p.Slide(0).Part().Relationships()
	check(t, err)
	if rels.Len() != 1 {
		t.Error("relationships left:", rels.Len())
	}
}

func TestModernComments(t *testing.T) {
	p := deck(t)
	_, err := p.modernAuthor(Comment{Author: "Ada"})
	check(t, err)
	c := Comment{Author: "Ada", Text: "two\nlines", Status: "resolved", Time: time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC),
		Replies: []Comment{{Author: "Bob", Text: "reply"}}}
	check(t, p.Slide(0).AddComment(c))
	_, err = p.CopySlide(p.Slide(0))
	check(t, err)
	p = reopen(t, p)
	got := p.Slide(1).Comments()
	if len(got) != 1 || !got[0].Modern || got[0].Text != c.Text || got[0].Status != "resolved" || !got[0].Time.Equal(c.Time) ||
		len(got[0].Replies) != 1 || got[0].Replies[0].Author != "Bob" || got[0].Replies[0].Text != "reply" {
		t.Fatalf("%+v", got)
	}
	var moniker string
	root, err := p.root(p.related(p.Slide(1).part, relModernComments), nsP188, "cmLst")
	check(t, err)
	for n := range root.Descendants() {
		if n.Is(nsPC, "sldMk") {
			moniker = attr(n, "sldId")
		}
	}
	if moniker != "257" && moniker != "258" {
		t.Error("the moniker names slide", moniker)
	}
	dst, err := New()
	check(t, err)
	s, err := dst.ImportSlide(p.Slide(0), nil)
	check(t, err)
	if got := s.Comments(); len(got) != 1 || got[0].Author != "Ada" || got[0].Replies[0].Author != "Bob" {
		t.Fatalf("%+v", got)
	}
	check(t, s.RemoveComment(s.Comments()[0].ID))
	if len(s.Comments()) != 0 || s.p.related(s.part, relModernComments) != nil {
		t.Error("the empty comment part is left")
	}
}

func TestFormat(t *testing.T) {
	p := deck(t)
	check(t, p.SetFormat(format.POTX))
	if got := reopen(t, p).Format(); got != format.POTX {
		t.Error(got)
	}
	if err := p.SetFormat(format.DOCX); !errors.Is(err, diag.ErrInvalid) {
		t.Error(err)
	}
}

// percentValue finds the Transitional percentages of a theme.
var percentValue = regexp.MustCompile(`(<a:(?:tint|shade|satMod|lumMod|lumOff|alpha) val="|<a:gs pos="|<a:miter lim=")([0-9]+)"`)

// strict turns a presentation this package wrote into one of the Strict class.
func strict(t *testing.T, b []byte) []byte {
	t.Helper()
	pkg, err := opc.OpenBytes(b)
	check(t, err)
	replace := strings.NewReplacer(
		nsP, "http://purl.oclc.org/ooxml/presentationml/main",
		nsA, "http://purl.oclc.org/ooxml/drawingml/main",
		nsR, "http://purl.oclc.org/ooxml/officeDocument/relationships")
	retype := func(rels *opc.Relationships) {
		for _, rel := range slices.Collect(rels.All()) {
			rel.Type = replace.Replace(rel.Type)
			rels.Set(rel)
		}
	}
	retype(pkg.Relationships())
	for part := range pkg.Parts() {
		rels, err := part.Relationships()
		check(t, err)
		retype(rels)
		data, err := part.Data()
		check(t, err)
		part.SetData(percentValue.ReplaceAllFunc([]byte(replace.Replace(string(data))), func(m []byte) []byte {
			s := percentValue.FindSubmatch(m)
			v, _ := strconv.Atoi(string(s[2]))
			return []byte(string(s[1]) + strconv.FormatFloat(float64(v)/1000, 'f', -1, 64) + `%"`)
		}))
	}
	var out bytes.Buffer
	_, err = pkg.WriteTo(&out)
	check(t, err)
	return out.Bytes()
}

func TestStrict(t *testing.T) {
	src := deck(t)
	p, err := OpenBytes(strict(t, save(t, src)))
	check(t, err)
	s, err := p.AddSlide(p.Layout("Title and Content"))
	check(t, err)
	setText(t, s, 0, "Added")
	check(t, s.SetNotesText("n"))
	check(t, s.AddComment(Comment{Author: "A", Text: "c"}))
	check(t, shapes(s)[0].SetLink(Link{Slide: p.Slide(0)}))
	_, err = p.AddSection("S", nil)
	check(t, err)
	for name, data := range parts(t, save(t, p)) {
		if strings.Contains(data, "schemas.openxmlformats.org/presentationml") || strings.Contains(data, "schemas.openxmlformats.org/drawingml") {
			t.Error("Transitional namespace in", name)
		}
	}
	_, err = s.AddShape("rect", Rect{0, 0, 1, 1})
	check(t, err)
	for name, data := range parts(t, save(t, p)) {
		if percentValue.MatchString(data) {
			t.Error("a Transitional percentage in", name)
		}
	}
	q := reopen(t, p)
	if q.SlideCount() != 3 || q.Slide(2).Title() != "Added" || q.Slide(2).NotesText() != "n" || len(q.Slide(2).Comments()) != 1 {
		t.Error(q.SlideCount(), q.Slide(2).Title())
	}
	noDefects(t, q)
	if _, err := q.ImportSlide(src.Slide(0), nil); !errors.Is(err, diag.ErrUnsupported) {
		t.Error(err)
	}
}

func TestDamagedParts(t *testing.T) {
	saved := rewrite(t, save(t, deck(t)), "/ppt/slides/slide1.xml", "</p:sld>", "")
	p, err := OpenBytes(saved)
	check(t, err)
	if err := p.Slide(0).Load(); !errors.Is(err, diag.ErrFormat) {
		t.Error(err)
	}
	text, err := p.ExtractText()
	check(t, err)
	if text != "Agenda\nFirst\nSecond\n" {
		t.Errorf("%q", text)
	}
	if err := p.Slide(0).SetNotesText("x"); err == nil {
		t.Error("a damaged slide was edited")
	}
	if d := p.Defects(); len(d) != 1 || d[0].Code != "pptx.part-unreadable" {
		t.Error(d)
	}
}

func TestLimits(t *testing.T) {
	deep := strings.Repeat("<p:grpSp>", 100) + strings.Repeat("</p:grpSp>", 100)
	saved := rewrite(t, save(t, deck(t)), "/ppt/slides/slide1.xml", "</p:spTree>", deep+"<!--"+strings.Repeat("x", 60000)+"--></p:spTree>")
	for name, lim := range map[string]diag.Limits{
		"MaxParts":         {MaxParts: 3},
		"MaxPartSize":      {MaxPartSize: 50000},
		"MaxXMLDepth":      {MaxXMLDepth: 30},
		"MaxXMLNodes":      {MaxXMLNodes: 100},
		"MaxTotalSize":     {MaxTotalSize: 1000},
		"MaxXMLAttributes": {MaxXMLAttributes: 2},
	} {
		p, err := OpenBytes(saved, WithLimits(lim))
		if err == nil {
			_, err = p.ExtractText()
		}
		if !errors.Is(err, diag.ErrLimit) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestQualify(t *testing.T) {
	// A document that names the namespaces differently.
	d, err := markup.Parse([]byte(`<x:sld xmlns:x="` + nsP + `" xmlns:p="urn:other"/>`))
	check(t, err)
	p, err := New()
	check(t, err)
	n, err := p.appendTo(d.Root(), `<p:cSld><a:x r:id="1"/></p:cSld>`)
	check(t, err)
	if !n.Is(nsP, "cSld") || !n.FirstElement().Is(nsA, "x") {
		t.Error(string(d.Bytes()))
	}
}
