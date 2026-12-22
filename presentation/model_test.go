package presentation

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/opc"
)

const styleID = "{11111111-2222-4333-8444-555555555555}"

const tableStyle = `<a:tblStyle xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" styleId="` + styleID + `" styleName="T">` +
	`<a:wholeTbl><a:tcStyle><a:tcBdr><a:right><a:ln w="100"/></a:right><a:insideV><a:ln w="200"/></a:insideV>` +
	`<a:bottom><a:ln w="300"/></a:bottom><a:insideH><a:ln w="400"/></a:insideH></a:tcBdr>` +
	`<a:fill><a:solidFill><a:srgbClr val="111111"/></a:solidFill></a:fill></a:tcStyle></a:wholeTbl>` +
	`<a:firstRow><a:tcTxStyle b="on"><a:srgbClr val="FFFFFF"/></a:tcTxStyle>` +
	`<a:tcStyle><a:fill><a:solidFill><a:srgbClr val="222222"/></a:solidFill></a:fill></a:tcStyle></a:firstRow></a:tblStyle>`

func styledTable(t *testing.T) (*Presentation, *Table) {
	t.Helper()
	p := deck(t)
	list, err := p.root(p.related(p.main, relTableStyles), nsA, "tblStyleLst")
	check(t, err)
	_, err = list.AppendXML(tableStyle)
	check(t, err)
	sh, err := p.Slide(0).AddTable(3, 3, Rect{0, 0, 300, 300})
	check(t, err)
	tbl, _ := sh.Table()
	check(t, tbl.Node().Child(nsA, "tblPr").Child(nsA, "tableStyleId").SetText(styleID))
	return p, tbl
}

func TestTableStyleResolution(t *testing.T) {
	p, tbl := styledTable(t)
	check(t, tbl.Cell(0, 0).SetText("head"))
	check(t, tbl.Cell(1, 0).SetText("body"))
	check(t, tbl.Merge(1, 1, 2, 2))
	check(t, tbl.Cell(2, 2).SetText("hidden"))
	res := p.Slide(0).Resolve()
	rgb := func(f drawing.Fill) string {
		c, _ := f.Color.Resolve(drawing.ColorContext{})
		return drawing.RGB{R: c.R, G: c.G, B: c.B}.Hex()
	}
	head := res.CellText(tbl.Cell(0, 0)).Paragraphs[0].Runs[0].Properties
	if !head.Bold.Value || rgb(head.Fill) != "FFFFFF" {
		t.Error("header text", head.Bold, rgb(head.Fill))
	}
	body := res.CellText(tbl.Cell(1, 0)).Paragraphs[0].Runs[0].Properties
	if body.Bold.Value || rgb(body.Fill) != "000000" {
		t.Error("body text", body.Bold, rgb(body.Fill))
	}
	if a, b := rgb(res.Cell(tbl.Cell(0, 1)).Fill), rgb(res.Cell(tbl.Cell(1, 0)).Fill); a != "222222" || b != "111111" {
		t.Error("fills", a, b)
	}
	// The merged block reaches the edges of the table, so its far borders are
	// the outer ones, also as a covered cell sees it.
	for _, c := range []*Cell{tbl.Cell(1, 1), tbl.Cell(2, 2)} {
		got := res.Cell(c)
		if got.Right.Width.Value != 100 || got.Bottom.Width.Value != 300 || got.Left.Width.Value != 200 {
			t.Error("borders", got.Left.Width, got.Right.Width, got.Bottom.Width)
		}
	}
	check(t, tbl.Cell(0, 0).SetFill(drawing.Solid(drawing.SRGB(drawing.RGB{R: 9}))))
	if got := rgb(res.Cell(tbl.Cell(0, 0)).Fill); got != "090000" {
		t.Error("own fill", got)
	}
}

func TestImportTakesTableStyle(t *testing.T) {
	p, _ := styledTable(t)
	q, err := New()
	check(t, err)
	s, err := q.ImportSlide(p.Slide(0), nil)
	check(t, err)
	for sh := range s.Shapes() {
		if tbl, ok := sh.Table(); ok {
			if got := s.Resolve().Cell(tbl.Cell(0, 0)).Text.Default.DefaultRun.Bold; !got.Value {
				t.Error("the style did not come along")
			}
			return
		}
	}
	t.Fatal("no table")
}

// contains reports whether a saved part holds a text.
func contains(t *testing.T, p *Presentation, part, text string) bool {
	t.Helper()
	data, ok := parts(t, save(t, p))[part]
	if !ok {
		t.Fatal("no part", part)
	}
	return strings.Contains(data, text)
}

func TestConnectorsAndGroups(t *testing.T) {
	p := deck(t)
	s := p.Slide(1)
	a, err := s.AddShape("rect", Rect{100, 100, 100, 100})
	check(t, err)
	b, err := s.AddShape("rect", Rect{400, 300, 100, 100})
	check(t, err)
	c, err := s.AddConnector("straightConnector1", drawing.Point{X: 400, Y: 300}, drawing.Point{X: 200, Y: 150})
	check(t, err)
	if x, _ := c.Transform(); !x.FlipH || !x.FlipV || x.Offset.Value != (drawing.Point{X: 200, Y: 150}) {
		t.Error(x)
	}
	check(t, c.SetConnections(Connection{a.ID(), 3}, Connection{b.ID(), 1}))
	check(t, c.SetConnections(Connection{a.ID(), 2}, Connection{b.ID(), 1}))
	if from, to := c.Connections(); from != (Connection{a.ID(), 2}) || to != (Connection{b.ID(), 1}) {
		t.Error(from, to)
	}
	for _, bad := range []Connection{{99, 0}, {c.ID(), 0}} {
		if err := c.SetConnections(bad, Connection{}); !errors.Is(err, diag.ErrInvalid) {
			t.Error(err)
		}
	}
	g, err := s.Group(b, a)
	check(t, err)
	if x, _ := g.Transform(); x.Offset.Value != (drawing.Point{X: 100, Y: 100}) || x.Extent.Value != (drawing.Size{CX: 400, CY: 300}) {
		t.Error(x)
	}
	var members []uint32
	for m := range g.Shapes() {
		members = append(members, m.ID())
	}
	if !slices.Equal(members, []uint32{a.ID(), b.ID()}) {
		t.Error("members keep their order", members)
	}
	check(t, g.SetBounds(Rect{0, 0, 800, 600}))
	for m := range g.Shapes() {
		if r, _ := m.SlideBounds(); m.ID() == b.ID() && r != (Rect{600, 400, 200, 200}) {
			t.Error(r)
		}
	}
	if _, err := s.Group(); !errors.Is(err, diag.ErrInvalid) {
		t.Error(err)
	}
	// Removing the group detaches the connector from its members.
	check(t, g.Remove())
	if from, to := c.Connections(); from != (Connection{}) || to != (Connection{}) {
		t.Error(from, to)
	}
	noDefects(t, reopen(t, p))
}

func TestRemoveShapeTakesAnimations(t *testing.T) {
	p := deck(t)
	s := p.Slide(1)
	a, err := s.AddShape("rect", Rect{0, 0, 1, 1})
	check(t, err)
	b, err := s.AddShape("rect", Rect{0, 0, 1, 1})
	check(t, err)
	id := func(sh *Shape) string { return attr(sh.cNvPr(), "id") }
	first := id(a)
	effect := func(n, spid string) string {
		return `<p:par><p:cTn id="` + n + `"><p:childTnLst><p:set><p:cBhvr><p:cTn id="9"/><p:tgtEl><p:spTgt spid="` + spid +
			`"/></p:tgtEl></p:cBhvr></p:set></p:childTnLst></p:cTn></p:par>`
	}
	timing := `<p:timing><p:tnLst><p:par><p:cTn id="1" nodeType="tmRoot"><p:childTnLst>` +
		`<p:seq><p:cTn id="2" nodeType="mainSeq"><p:childTnLst>` + effect("33", id(a)) + effect("44", id(b)) + `</p:childTnLst></p:cTn></p:seq>` +
		`<p:seq><p:cTn id="5" nodeType="interactiveSeq"><p:stCondLst><p:cond evt="onClick"><p:tgtEl><p:spTgt spid="` + id(a) +
		`"/></p:tgtEl></p:cond></p:stCondLst><p:childTnLst>` + effect("66", id(b)) + `</p:childTnLst></p:cTn></p:seq>` +
		`</p:childTnLst></p:cTn></p:par></p:tnLst><p:bldLst><p:bldP spid="` + id(a) + `" grpId="0"/></p:bldLst></p:timing>`
	_, err = p.appendTo(s.Node(), timing)
	check(t, err)
	check(t, a.Remove())
	if !s.HasAnimations() || !contains(t, p, "/ppt/slides/slide2.xml", `spid="`+id(b)+`"`) {
		t.Error("the animation of the other shape is gone")
	}
	for _, gone := range []string{`spid="` + first + `"`, "bldLst", "interactiveSeq", `id="33"`, `id="66"`} {
		if contains(t, p, "/ppt/slides/slide2.xml", gone) {
			t.Error("left behind:", gone)
		}
	}
	check(t, b.Remove())
	if contains(t, p, "/ppt/slides/slide2.xml", "mainSeq") || contains(t, p, "/ppt/slides/slide2.xml", "childTnLst") {
		t.Error("an empty sequence stayed")
	}
}

func TestRunLinks(t *testing.T) {
	p := deck(t)
	s := p.Slide(1)
	box, err := s.AddTextBox(Rect{0, 0, 1, 1}, "link")
	check(t, err)
	run := func() drawing.TextRun {
		for q := range box.TextBody().Paragraphs() {
			for r := range q.Runs() {
				return r
			}
		}
		t.Fatal("no run")
		return drawing.TextRun{}
	}
	relations := func() int {
		rels, err := s.Part().Relationships()
		check(t, err)
		return len(slices.Collect(rels.All()))
	}
	before := relations()
	check(t, box.SetRunLink(run(), Link{URL: "https://example.invalid/", Tooltip: "tip"}))
	check(t, box.SetRunLink(run(), Link{Slide: p.Slide(0)}))
	link := p.ResolveLink(s, run().Node.Child(nsA, "rPr").Child(nsA, "hlinkClick"))
	if link.Slide != p.Slide(0) || link.Action != slideJump || relations() != before+1 {
		t.Error(link, relations())
	}
	check(t, box.SetRunLink(run(), Link{}))
	if relations() != before || contains(t, p, "/ppt/slides/slide2.xml", "hlinkClick") {
		t.Error("the link stayed", relations())
	}
	other, err := p.Slide(0).AddTextBox(Rect{}, "x")
	check(t, err)
	if err := other.SetRunLink(run(), Link{}); !errors.Is(err, diag.ErrInvalid) {
		t.Error(err)
	}
}

func TestBackgroundPicture(t *testing.T) {
	p := deck(t)
	s := p.Slide(1)
	images := func() (n int) {
		for part := range p.Package().Parts() {
			if part.ContentType() == "image/png" {
				n++
			}
		}
		return n
	}
	before := images()
	check(t, s.SetBackgroundPicture([]byte("\x89PNG\r\n\x1a\nbackground")))
	res := s.Resolve()
	if f, _ := res.Background(); f.Kind != drawing.PictureFill || res.BackgroundPicture() == nil || images() != before+1 {
		t.Error(f.Kind, images())
	}
	check(t, s.SetBackground(drawing.Fill{}))
	if images() != before {
		t.Error("the picture stayed")
	}
}

// TestCopyCarriesParts copies a slide with the parts a slide can own.
func TestCopyCarriesParts(t *testing.T) {
	p := deck(t)
	s := p.Slide(1)
	add := func(owner *opc.Part, name, contentType, typ string) *opc.Part {
		part, err := p.pkg.Add(name, contentType, []byte("<x/>"))
		check(t, err)
		rels, err := owner.Relationships()
		check(t, err)
		rels.Add(typ, part)
		return part
	}
	chart := add(s.Part(), "/ppt/charts/chart1.xml", "application/vnd.openxmlformats-officedocument.drawingml.chart+xml", relBase+"chart")
	add(chart, "/ppt/embeddings/data1.xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", relBase+"package")
	add(s.Part(), "/ppt/diagrams/data1.xml", "application/vnd.openxmlformats-officedocument.drawingml.diagramData+xml", relBase+"diagramData")
	add(s.Part(), "/ppt/embeddings/oleObject1.bin", ctBase+"oleObject", relBase+"oleObject")
	add(s.Part(), "/ppt/tags/tag1.xml", ctPML+"tags+xml", relBase+"tags")
	add(s.Part(), "/ppt/media/media1.mp4", "video/mp4", relMedia)
	_, err := p.appendTo(s.Node(), `<p:extLst><p:ext uri="{BB962C8B-B14F-4D97-AF65-F5344CB8AC3E}">`+
		`<p14:creationId xmlns:p14="`+nsP14+`" val="7"/></p:ext></p:extLst>`)
	check(t, err)
	n, err := p.CopySlide(s)
	check(t, err)
	if id := n.creationID(); id == "" || id == "7" {
		t.Error("creation id", id)
	}
	count := map[string]int{}
	for part := range p.pkg.Parts() {
		count[strings.TrimRight(strings.TrimSuffix(part.Name(), part.Name()[strings.LastIndexByte(part.Name(), '.'):]), "0123456789")]++
	}
	for name, want := range map[string]int{"/ppt/charts/chart": 2, "/ppt/embeddings/data": 2, "/ppt/diagrams/data": 2,
		"/ppt/embeddings/oleObject": 2, "/ppt/tags/tag": 2, "/ppt/media/media": 1} {
		if count[name] != want {
			t.Error(name, count[name])
		}
	}
	check(t, p.RemoveSlide(n))
	check(t, p.RemoveSlide(s))
	for part := range p.pkg.Parts() {
		if strings.Contains(part.Name(), "chart") || strings.Contains(part.Name(), "embeddings") || strings.Contains(part.Name(), "media") {
			t.Error("left behind:", part.Name())
		}
	}
}

func TestMotionAndShows(t *testing.T) {
	p := deck(t)
	s := p.Slide(0)
	if s.HasTransition() || s.HasAnimations() {
		t.Error("a new slide moves")
	}
	_, err := p.appendTo(s.Node(), `<p:transition/>`)
	check(t, err)
	if !s.HasTransition() || s.HasAnimations() {
		t.Error("transition")
	}
	rels, err := p.main.Relationships()
	check(t, err)
	var rid string
	for rel := range rels.All() {
		if rels.Part(rel) == p.Slide(1).Part() {
			rid = rel.ID
		}
	}
	_, err = p.ensureChild(p.Node(), nsP, "p", "custShowLst", presentationOrder)
	check(t, err)
	_, err = p.appendTo(p.Node().Child(nsP, "custShowLst"),
		`<p:custShow name="Short" id="0"><p:sldLst><p:sld r:id="`+rid+`"/></p:sldLst></p:custShow>`)
	check(t, err)
	shows := p.CustomShows()
	if len(shows) != 1 || shows[0].Name != "Short" || !slices.Equal(shows[0].Slides, []*Slide{p.Slide(1)}) {
		t.Fatal(shows)
	}
}

// TestRemoveSlideLeavesNothing removes a slide that a link, a section, a show
// and the outline view name.
func TestRemoveSlideLeavesNothing(t *testing.T) {
	p := deck(t)
	s := p.Slide(1)
	sh, err := p.Slide(0).AddShape("rect", Rect{0, 0, 1, 1})
	check(t, err)
	check(t, sh.SetLink(Link{Slide: s}))
	_, err = p.AddSection("S", s)
	check(t, err)
	view := p.related(p.main, relViewProps)
	rels, err := view.Relationships()
	check(t, err)
	rid := rels.Add(relSlide, s.Part()).ID
	root, err := p.root(view, nsP, "viewPr")
	check(t, err)
	_, err = p.appendTo(root, `<p:outlineViewPr><p:cViewPr><p:scale><a:sx n="1" d="1"/><a:sy n="1" d="1"/></p:scale><p:origin x="0" y="0"/></p:cViewPr><p:sldLst><p:sld r:id="`+rid+`" collapse="1"/></p:sldLst></p:outlineViewPr>`)
	check(t, err)
	id := attr(s.entry(), "id")
	check(t, p.RemoveSlide(s))
	saved := parts(t, save(t, p))
	for name, gone := range map[string]string{
		"/ppt/slides/slide1.xml": "hlinkClick", "/ppt/viewProps.xml": "<p:sld ", "/ppt/presentation.xml": `id="` + id + `"`,
	} {
		if strings.Contains(saved[name], gone) {
			t.Error(name, "still has", gone)
		}
	}
	for name, data := range saved {
		if strings.Contains(data, `Target="../slides/slide2.xml"`) || strings.Contains(data, `Target="slides/slide2.xml"`) {
			t.Error("a relationship to the slide stayed:", name)
		}
	}
}

func TestStrictPercentages(t *testing.T) {
	p, err := OpenBytes(strict(t, save(t, deck(t))))
	check(t, err)
	s := p.Slide(1)
	sh, err := s.AddShape("rect", Rect{0, 0, 1, 1})
	check(t, err)
	half := drawing.SRGB(drawing.RGB{R: 1}).With(drawing.OpAlpha, 50000).With(drawing.OpHueOff, 60000)
	check(t, sh.Properties().SetFill(drawing.Solid(half)))
	run, err := s.AddTextBox(Rect{}, "x")
	check(t, err)
	for q := range run.TextBody().Paragraphs() {
		for r := range q.Runs() {
			props := r.Properties()
			props.Baseline = drawing.Some(drawing.Percentage(30000))
			check(t, r.SetProperties(props))
			props.Baseline = drawing.Some(drawing.Percentage(-2500))
			check(t, r.SetProperties(props))
		}
	}
	for _, want := range []string{`<a:shade val="50%"/>`, `<a:alpha val="50%"/>`, `<a:hueOff val="60000"/>`, `baseline="-2.5%"`} {
		if !contains(t, p, "/ppt/slides/slide2.xml", want) {
			t.Error("missing", want)
		}
	}
}
