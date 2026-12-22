package presentation

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/drawing"
)

var dotPNG = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00\x90wS\xde\x00\x00\x00\x0cIDATx\x9cc\xf8\xcf\xc0\x00\x00\x03\x01\x01\x00\xc9\xfe\x92\xef\x00\x00\x00\x00IEND\xaeB`\x82")

type broken struct{}

func (broken) WriteTo(io.Writer) (int64, error) { return 0, errors.New("the source cannot be read") }

func TestFailedImportChangesNothing(t *testing.T) {
	src := deck(t)
	s := src.Slide(1)
	_, err := s.AddPicture(dotPNG, Rect{0, 0, 100, 100})
	check(t, err)
	check(t, s.AddComment(Comment{Author: "a", Text: "c"}))
	check(t, s.SetNotesText("n"))
	src = reopen(t, src)
	// The notes are copied after the design, so a good deal has been added by
	// the time this fails.
	src.Package().Part("/ppt/notesSlides/notesSlide1.xml").SetSource(broken{})

	dst, err := New(WithSlideSize(9144000, 6858000))
	check(t, err)
	_, err = dst.AddSlide(dst.Layout("Blank"))
	check(t, err)
	dst = reopen(t, dst)
	before := save(t, dst)
	if _, err := dst.ImportSlide(src.Slide(1), nil); err == nil {
		t.Fatal("the import did not fail")
	}
	if !bytes.Equal(save(t, dst), before) {
		before, after := parts(t, before), parts(t, save(t, dst))
		for name, data := range after {
			if before[name] != data {
				t.Error("left changed:", name)
			}
		}
		t.Error("the destination is not as it was", len(before), len(after))
	}
	_, err = dst.ImportSlide(src.Slide(0), nil)
	check(t, err)
	if dst.SlideCount() != 2 || reopen(t, dst).SlideCount() != 2 {
		t.Error("the presentation cannot be used after a failed import")
	}
}

func TestFootersKeepFormatting(t *testing.T) {
	p := deck(t)
	s := p.Slide(0)
	check(t, s.SetFooters(Footers{ShowDate: true, Date: "1 May"}))
	date := s.placeholderOf(PlaceholderDate)
	for para := range date.TextBody().Paragraphs() {
		check(t, para.SetProperties(drawing.ParagraphProperties{Align: drawing.Some("r")}))
		for r := range para.Runs() {
			check(t, r.SetProperties(drawing.RunProperties{Bold: drawing.Some(true), Size: drawing.Some(drawing.TextPoints(900))}))
		}
	}
	for _, f := range []Footers{{ShowDate: true, Date: "2 May"}, {ShowDate: true, Date: "3 May", DateField: "datetime1"}} {
		check(t, s.SetFooters(f))
		text, ok := s.Resolve().Text(s.placeholderOf(PlaceholderDate))
		if !ok || len(text.Paragraphs) != 1 || len(text.Paragraphs[0].Runs) != 1 {
			t.Fatal(text)
		}
		para := text.Paragraphs[0]
		run := para.Runs[0]
		if run.Text != f.Date || !run.Properties.Bold.Value || run.Properties.Size.Value != 900 || para.Properties.Align.Value != "r" {
			t.Errorf("%q bold %v size %v align %v", run.Text, run.Properties.Bold, run.Properties.Size, para.Properties.Align)
		}
	}
}

func TestShapes(t *testing.T) {
	p := deck(t)
	s := p.Slide(1)
	box := Rect{100000, 200000, 3000000, 1000000}
	tb, err := s.AddTextBox(box, "one\ntwo\vthree")
	check(t, err)
	star, err := s.AddShape("star5", box)
	check(t, err)
	check(t, star.SetText("in a star"))
	if _, err := s.AddShape("notAShape", box); !errors.Is(err, diag.ErrInvalid) {
		t.Error(err)
	}
	if _, err := s.AddPicture([]byte("text"), box); !errors.Is(err, diag.ErrInvalid) {
		t.Error(err)
	}
	pic, err := s.AddPicture(dotPNG, box)
	check(t, err)
	again, err := s.AddPicture(dotPNG, box)
	check(t, err)
	if pic.Picture() == nil || pic.Picture() != again.Picture() {
		t.Error("the same picture is stored twice")
	}
	check(t, pic.SetAltText("a dot", ""))
	for para := range tb.TextBody().Paragraphs() {
		for r := range para.Runs() {
			if r.Kind() == drawing.PlainRun {
				check(t, r.SetProperties(drawing.RunProperties{Italic: drawing.Some(true)}))
			}
		}
	}
	// Replacing the text keeps the formatting of the first run.
	check(t, tb.SetText("four"))
	// A placeholder moves from where it inherited its place.
	body := shapes(s)[1]
	if _, ok := body.ownTransform(); ok {
		t.Fatal("the placeholder has a transform of its own")
	}
	if x, ok := body.Transform(); !ok || x.Offset.Value != (drawing.Point{X: 838200, Y: 1825625}) {
		t.Error("inherited position:", x.Offset)
	}
	check(t, body.SetBounds(box))

	p = reopen(t, p)
	s = p.Slide(1)
	list := shapes(s)
	if len(list) != 6 {
		t.Fatal(len(list))
	}
	ids := map[uint32]bool{}
	for _, sh := range list {
		if ids[sh.ID()] {
			t.Error("id used twice:", sh.ID())
		}
		ids[sh.ID()] = true
	}
	r := s.Resolve()
	text, _ := r.Text(list[2])
	if len(text.Paragraphs) != 1 || text.Paragraphs[0].Runs[0].Text != "four" || !text.Paragraphs[0].Runs[0].Properties.Italic.Value {
		t.Errorf("text box: %+v", text)
	}
	// A text box takes the default text style of the presentation.
	if size := text.Paragraphs[0].Runs[0].Properties.Size.Value; size != 1800 || text.Body.Autofit.Value.Kind != drawing.AutofitShape {
		t.Error(size, text.Body.Autofit)
	}
	// A new shape is filled with the accent and lettered in light.
	look := r.Shape(list[3])
	text, _ = r.Text(list[3])
	if c, _ := look.Fill.Color.Resolve(drawing.ColorContext{}); look.Fill.Kind != drawing.SolidFill || c.B != 0xC4 {
		t.Error("fill:", look.Fill)
	}
	if c, _ := text.Paragraphs[0].Runs[0].Properties.Fill.Color.Resolve(drawing.ColorContext{}); c.R != 0xFF || c.G != 0xFF {
		t.Error("text colour:", c)
	}
	if d, _ := list[4].AltText(); d != "a dot" || list[4].Kind() != KindPicture {
		t.Error(d, list[4].Kind())
	}
	if x, _ := list[1].Transform(); x.Extent.Value != (drawing.Size{CX: 3000000, CY: 1000000}) {
		t.Error("bounds:", x.Extent)
	}

	// The picture part goes with the last shape that shows it.
	check(t, list[4].Remove())
	if list[5].Picture() == nil {
		t.Fatal("the picture went too early")
	}
	check(t, list[5].SetPicture(append(slices.Clone(dotPNG), 0)))
	if p.Package().Part("/ppt/media/image1.png") != nil {
		t.Error("the old picture is left")
	}
	check(t, list[5].Remove())
	for part := range p.Package().Parts() {
		if strings.HasPrefix(part.Name(), "/ppt/media/") {
			t.Error("left:", part.Name())
		}
	}
	if len(shapes(s)) != 4 {
		t.Error(len(shapes(s)))
	}
	noDefects(t, reopen(t, p))
}

// describe writes a table with the spans of its cells.
func describe(tb *Table) string {
	var rows []string
	for r := range tb.Rows() {
		var cells []string
		for c := range tb.Columns() {
			cell := tb.Cell(r, c)
			h, w := cell.Span()
			s := strings.ReplaceAll(cell.Text(), "\n", "+")
			switch {
			case h == 0:
				s = "-"
			case h > 1 || w > 1:
				s += "(" + string(rune('0'+h)) + "x" + string(rune('0'+w)) + ")"
			}
			cells = append(cells, s)
		}
		rows = append(rows, strings.Join(cells, ","))
	}
	return strings.Join(rows, " / ")
}

func TestTables(t *testing.T) {
	p := deck(t)
	s := p.Slide(1)
	sh, err := s.AddTable(3, 3, Rect{0, 0, 3000001, 900000})
	check(t, err)
	tb, ok := sh.Table()
	if !ok || sh.Kind() != KindTable {
		t.Fatal("no table")
	}
	for r := range 3 {
		for c := range 3 {
			check(t, tb.Cell(r, c).SetText(string(rune('a'+r*3+c))))
		}
	}
	if tb.ColumnWidth(2) != 1000001 || tb.RowHeight(0) != 300000 || tb.Cell(3, 0) != nil || tb.Cell(0, -1) != nil {
		t.Error(tb.ColumnWidth(2), tb.RowHeight(0))
	}
	steps := []struct {
		do   func() error
		want string
	}{
		{func() error { return tb.Merge(0, 0, 2, 2) }, "a+b+d+e(2x2),-,c / -,-,f / g,h,i"},
		{func() error { return tb.InsertRow(1) }, "a+b+d+e(3x2),-,c / -,-, / -,-,f / g,h,i"},
		{func() error { return tb.InsertColumn(1) }, "a+b+d+e(3x3),-,-,c / -,-,-, / -,-,-,f / g,,h,i"},
		{func() error { return tb.RemoveRow(0) }, "a+b+d+e(2x3),-,-, / -,-,-,f / g,,h,i"},
		{func() error { return tb.RemoveColumn(0) }, "a+b+d+e(2x2),-, / -,-,f / ,h,i"},
		{func() error { return tb.Cell(0, 0).Split() }, "a+b+d+e,, / ,,f / ,h,i"},
		{func() error { return tb.InsertRow(3) }, "a+b+d+e,, / ,,f / ,h,i / ,,"},
		{func() error { return tb.InsertColumn(3) }, "a+b+d+e,,, / ,,f, / ,h,i, / ,,,"},
	}
	for i, step := range steps {
		check(t, step.do())
		if got := describe(tb); got != step.want {
			t.Fatalf("step %d: %s", i, got)
		}
	}
	for _, bad := range []func() error{
		func() error { return tb.Merge(3, 3, 2, 2) },
		func() error { return tb.RemoveRow(4) },
		func() error { return tb.InsertColumn(-1) },
		func() error { check(t, tb.Merge(0, 0, 1, 2)); return tb.Merge(0, 1, 2, 1) },
	} {
		if err := bad(); !errors.Is(err, diag.ErrInvalid) {
			t.Error(err)
		}
	}
	check(t, tb.Cell(1, 1).SetFill(drawing.Solid(drawing.ThemeColorRef("accent2"))))
	check(t, tb.SetRowHeight(0, 500000))
	if x, _ := sh.Transform(); x.Extent.Value.CY != 500000+3*300000 || x.Extent.Value.CX != 1000000+1000001+1000001+1000001-1 && x.Extent.Value.CX != tb.ColumnWidth(0)+tb.ColumnWidth(1)+tb.ColumnWidth(2)+tb.ColumnWidth(3) {
		t.Error("frame:", x.Extent)
	}
	p = reopen(t, p)
	s = p.Slide(1)
	tb, _ = shapes(s)[2].Table()
	if tb.Cell(1, 1).Fill().Kind != drawing.SolidFill || tb.Style() == "" {
		t.Error("fill or style lost")
	}
	text := s.Resolve().CellText(tb.Cell(0, 0))
	if len(text.Paragraphs) != 4 || text.Paragraphs[0].Runs[0].Properties.Size.Value != 1800 || text.Body.InsetLeft.Value != 91440 {
		t.Errorf("cell text: %+v", text)
	}
}

func TestBackgroundAndProperties(t *testing.T) {
	p := deck(t)
	s := p.Slide(0)
	red := drawing.Solid(drawing.SRGB(drawing.RGB{R: 255}))
	check(t, s.SetBackground(red))
	check(t, s.SetBackground(red))
	props, err := p.Properties()
	check(t, err)
	check(t, props.Set(docprops.Title, "Results"))
	p = reopen(t, p)
	s = p.Slide(0)
	fill, from := s.Resolve().Background()
	if fill.Kind != drawing.SolidFill || from != Surface(s) {
		t.Error(fill, from)
	}
	props, err = p.Properties()
	check(t, err)
	if v, _ := props.Get(docprops.Title); v != "Results" {
		t.Error("title:", v)
	}
	check(t, s.SetBackground(drawing.Fill{}))
	if _, from := s.Resolve().Background(); from == Surface(s) {
		t.Error("the background was not removed")
	}
}

func TestGroupFillAndThemeChange(t *testing.T) {
	const group = `<p:grpSp><p:nvGrpSpPr><p:cNvPr id="20" name="g"/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr><a:solidFill><a:schemeClr val="accent1"/></a:solidFill></p:grpSpPr>` +
		`<p:sp><p:nvSpPr><p:cNvPr id="21" name="c"/><p:cNvSpPr/><p:nvPr/></p:nvSpPr><p:spPr><a:grpFill/></p:spPr></p:sp></p:grpSp>`
	saved := rewrite(t, save(t, deck(t)), "/ppt/slides/slide1.xml", "</p:spTree>", group+"</p:spTree>")
	p, err := OpenBytes(saved)
	check(t, err)
	s := p.Slide(0)
	member := func() drawing.RGB {
		var last *Shape
		for sh := range s.AllShapes() {
			last = sh
		}
		c, _ := s.Resolve().Shape(last).Fill.Color.Resolve(drawing.ColorContext{})
		return drawing.RGB{R: c.R, G: c.G, B: c.B}
	}
	if got := member(); got.Hex() != "4472C4" {
		t.Error(got.Hex())
	}
	theme, err := s.Layout().Master().Theme()
	check(t, err)
	check(t, theme.SetColor(drawing.Accent1, drawing.SRGB(drawing.RGB{G: 128})))
	p = reopen(t, p)
	s = p.Slide(0)
	if got := member(); got.Hex() != "008000" {
		t.Error(got.Hex())
	}
}
