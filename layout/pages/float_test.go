package pages_test

import (
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/layout/pages"
)

// anchored is a run holding a floating shape, placed in points from the column
// and the paragraph.
func anchored(x, y, width, height int, wrap string) string {
	emu := func(v int) string { return strconv.Itoa(v * 12700) }
	return `<w:r><w:drawing><wp:anchor xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" distT="0" distB="0" distL="0" distR="0" simplePos="0" relativeHeight="1" behindDoc="0" locked="0" layoutInCell="1" allowOverlap="1">` +
		`<wp:positionH relativeFrom="column"><wp:posOffset>` + emu(x) + `</wp:posOffset></wp:positionH>` +
		`<wp:positionV relativeFrom="paragraph"><wp:posOffset>` + emu(y) + `</wp:posOffset></wp:positionV>` +
		`<wp:extent cx="` + emu(width) + `" cy="` + emu(height) + `"/>` + wrap + `<wp:docPr id="1" name="shape"/></wp:anchor></w:drawing></w:r>`
}

func withRun(p, run string) string { return strings.Replace(p, "</w:pPr>", "</w:pPr>"+run, 1) }

func TestWrapSquare(t *testing.T) {
	body := withRun(para(strings.TrimSpace(strings.Repeat("abcd ", 20)), ""), anchored(30, 0, 40, 24, `<wp:wrapSquare wrapText="bothSides"/>`))
	r := lay(t, body)
	lines := r.Pages[0].Body
	// 30 points to the left of the shape and 30 to the right, on two rows.
	for i, x := range []layout.Length{0, 70 * pt, 0, 70 * pt, 0} {
		if lines[i].X != x {
			t.Errorf("line %d %q at %v", i, lines[i].Text, lines[i].X.Points())
		}
	}
	if lines[0].Baseline != lines[1].Baseline || lines[4].Top != 24*pt {
		t.Errorf("rows: %v %v %v", lines[0].Baseline, lines[1].Baseline, lines[4].Top.Points())
	}
	if f := r.Pages[0].Floats; len(f) != 1 || f[0].X != 30*pt {
		t.Errorf("floats %+v", f)
	}
}

// Objects that fill the page or lie far off it leave layout able to end.
func TestFloatsWithoutRoom(t *testing.T) {
	for _, wrap := range []string{`<wp:wrapSquare wrapText="bothSides"/>`, `<wp:wrapTopAndBottom/>`,
		`<wp:wrapTight wrapText="largest"><wp:wrapPolygon><wp:start x="0" y="0"/><wp:lineTo x="999999999" y="0"/><wp:lineTo x="0" y="999999999"/></wp:wrapPolygon></wp:wrapTight>`} {
		for _, size := range [][4]int{{0, 0, 100, 100}, {0, 0, 10000000, 10000000}, {-500, -500, 50, 1000}} {
			shape := anchored(size[0], size[1], size[2], size[3], wrap)
			body := withRun(para("some words here", "<w:keepLines/>"), shape+shape) + "<w:tbl>" + row("", para("cell", "")) + "</w:tbl>"
			if r := lay(t, body, pages.WithMaxPages(10)); len(r.Pages) == 0 {
				t.Fatal("no pages")
			}
		}
	}
}

func footnoted(t *testing.T, d *document.Document, paragraph int, text string) {
	t.Helper()
	body, _ := d.Body()
	p, _ := body.Paragraph(paragraph)
	if _, err := d.AddFootnote(document.Position{Paragraph: p, Offset: p.Len()}, text); err != nil {
		t.Fatal(err)
	}
}

func layDoc(t *testing.T, d *document.Document, opts ...pages.Option) *pages.Result {
	t.Helper()
	r, err := pages.Layout(d, append([]pages.Option{pages.WithFonts(fonts(t))}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Every note is shown once, also when its row or paragraph is split.
func TestNotesShownOnce(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("abcdefghijklmnopqrs ", 12))
	body, _ := numbered(4)
	d := doc(t, body+"<w:tbl>"+row("", para(long, ""))+"</w:tbl>"+para("tail", "")+square)
	footnoted(t, d, 4, "in the row")
	footnoted(t, d, 5, long)
	r := layDoc(t, d)
	count := map[string]int{}
	for _, p := range r.Pages {
		for _, l := range p.Footnotes {
			count[l.Text]++
			if l.Top+l.Height > 100*pt {
				t.Errorf("page %d: note line at %v", p.Number, l.Top.Points())
			}
		}
	}
	lines := 0
	for _, n := range count {
		lines += n
	}
	// One line of the first note and twelve of the second, none twice.
	if lines < 13 || lines > 14 {
		t.Errorf("%d note lines: %v", lines, count)
	}
}

func TestPageFieldsInBody(t *testing.T) {
	body, _ := numbered(8)
	d := doc(t, body+para("at", "")+square)
	s, _ := d.Body()
	p, _ := s.Paragraph(8)
	if _, err := p.AddField("PAGE", "0"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.AddSimpleField("NUMPAGES", "0"); err != nil {
		t.Fatal(err)
	}
	r := layDoc(t, d)
	if got := r.Pages[1].Body[0].Text; got != "at22" {
		t.Errorf("%q", got)
	}
}

func TestUpdatedFields(t *testing.T) {
	d := doc(t, para("see ", "")+para("target", `<w:pageBreakBefore/>`)+square)
	s, _ := d.Body()
	p, _ := s.Paragraph(0)
	if _, err := p.AddField("PAGEREF there", "9"); err != nil {
		t.Fatal(err)
	}
	target, _ := s.Paragraph(1)
	if _, err := target.Node().PrependXML(`<w:bookmarkStart w:id="1" w:name="there"/><w:bookmarkEnd w:id="1"/>`); err != nil {
		t.Fatal(err)
	}
	if got := layDoc(t, d).Pages[0].Body[0].Text; got != "see 2" {
		t.Errorf("page references are computed: %q", got)
	}
	if got := layDoc(t, d, pages.WithUpdatedFields()).Pages[0].Body[0].Text; got != "see 2" {
		t.Errorf("updated: %q", got)
	}
}

func TestPieces(t *testing.T) {
	body, names := numbered(20)
	var got [][]string
	for _, piece := range lay(t, body).Pieces(2) {
		var texts []string
		for _, b := range piece.Blocks {
			texts = append(texts, b.(document.Paragraph).Text())
		}
		got = append(got, texts)
	}
	if want := [][]string{names[:16], names[16:]}; !reflect.DeepEqual(got, want) {
		t.Errorf("%q", got)
	}
}

// Fields that never end, frames and notes that do not exist still lay out.
func TestBrokenReferences(t *testing.T) {
	body := `<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> TOC </w:instrText></w:r></w:p>` +
		`<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r><w:r><w:footnoteReference w:id="7"/></w:r></w:p>` +
		para("framed", `<w:framePr w:w="99999999" w:h="99999999" w:hRule="exact" w:wrap="around" w:vAnchor="text"/>`) + para("after", "")
	r := lay(t, body, pages.WithUpdatedFields(), pages.WithMaxPages(5))
	var texts []string
	for _, p := range r.Pages {
		for _, l := range p.Body {
			texts = append(texts, l.Text)
		}
	}
	if !slices.Contains(texts, "after") {
		t.Errorf("%q", texts)
	}
}

// Text set down a box is laid out along it and turned about the middle of the
// room inside the insets.
func TestVerticalBoxText(t *testing.T) {
	content := `<w:txbxContent>` + para("abcd abcd abcd", "") + `</w:txbxContent>`
	shape := func(vert string) string {
		return `<w:r><w:drawing><wp:anchor xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" simplePos="0">` +
			`<wp:positionH relativeFrom="page"><wp:posOffset>0</wp:posOffset></wp:positionH><wp:positionV relativeFrom="page"><wp:posOffset>0</wp:posOffset></wp:positionV>` +
			`<wp:extent cx="508000" cy="2540000"/><wp:wrapNone/><wp:docPr id="1" name="box"/><a:graphic xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">` +
			`<a:graphicData><wps:wsp xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape"><wps:txbx>` + content +
			`</wps:txbx><wps:bodyPr vert="` + vert + `" lIns="0" tIns="0" rIns="0" bIns="0"/></wps:wsp></a:graphicData></a:graphic></wp:anchor></w:drawing></w:r>`
	}
	vml := func(style string) string {
		return `<w:r><w:pict><v:rect xmlns:v="urn:schemas-microsoft-com:vml" style="position:absolute;width:40pt;height:200pt">` +
			`<v:textbox inset="0,0,0,0" style="` + style + `">` + content + `</v:textbox></v:rect></w:pict></w:r>`
	}
	for _, test := range []struct {
		name, run string
		angle     int32
	}{
		{"vert", shape("vert"), layout.FullTurn / 4},
		{"vert270", shape("vert270"), layout.FullTurn / 4 * 3},
		{"level", shape("horz"), 0},
		{"VML", vml("layout-flow:vertical"), layout.FullTurn / 4},
		{"VML upwards", vml("layout-flow:vertical;mso-layout-flow-alt:bottom-to-top"), layout.FullTurn / 4 * 3},
	} {
		r := lay(t, `<w:p>`+test.run+`</w:p>`)
		if len(r.Pages[0].Floats) != 1 {
			t.Fatal(test.name, "no float")
		}
		f := r.Pages[0].Floats[0]
		if f.Turn.Angle != test.angle {
			t.Errorf("%s: turned %d", test.name, f.Turn.Angle)
		}
		if test.angle == 0 {
			continue
		}
		// One line along the 200 points, not one for each word across the 40.
		if len(f.Lines) != 1 || f.Turn.X != 20*pt || f.Turn.Y != 100*pt || f.Lines[0].Left != -80*pt || f.Lines[0].Top != 80*pt {
			t.Errorf("%s: %d lines, turned about %v %v", test.name, len(f.Lines), f.Turn.X.Points(), f.Turn.Y.Points())
		}
	}
}
