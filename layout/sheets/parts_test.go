package sheets_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/layout/sheets"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func appendXML(t *testing.T, s *spreadsheet.Sheet, xml string) {
	t.Helper()
	if _, err := s.Node().AppendXML(xml); err != nil {
		t.Fatal(err)
	}
}

const main = `xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"`

// at is where the first line with this text starts and the baseline it is on.
func at(t *testing.T, page *layout.Canvas, text string) (x, baseline layout.Length) {
	t.Helper()
	for _, b := range page.Blocks {
		for _, l := range b.Lines {
			if l.Text == text {
				return l.Runs[0].X, l.Baseline
			}
		}
	}
	t.Fatalf("no line %q in %v", text, texts(page))
	return 0, 0
}

func TestRightToLeft(t *testing.T) {
	w, s := book(t)
	s.Cell("A1").SetString("first")
	s.Cell("B1").SetString("next and wider than its cell")
	drawn(t, w, s, between(marker("from", 0, 0, 1), marker("to", 1, 0, 2), "<sp/>"))
	plain := render(t, w).Pages[0]
	appendXML(t, s, `<sheetViews `+main+`><sheetView rightToLeft="1" workbookViewId="0"/></sheetViews>`)
	r := render(t, w)
	if len(r.Pages) != 1 || len(r.Notes) != 0 {
		t.Fatalf("%d pages, notes %v", len(r.Pages), r.Notes)
	}
	page := r.Pages[0]
	// Column A is at the right margin, column B to its left.
	right := page.Width - layout.Pt(50.4)
	if got, want := boxes(page), []layout.Rect{{X: right - layout.Pt(column), Y: layout.Pt(69), Width: layout.Pt(column), Height: layout.Pt(15)}}; !slices.Equal(got, want) {
		t.Errorf("box %v, want %v", got, want)
	}
	first, _ := at(t, page, "first")
	next, _ := at(t, page, "next and wider than its cell")
	before, _ := at(t, plain, "first")
	if first <= next || first <= before || first < right-layout.Pt(column) || first > right {
		t.Errorf("first at %v (%v from left to right), next at %v", first, before, next)
	}
}

func TestComments(t *testing.T) {
	w, s := book(t)
	s.Cell("A1").SetString("a")
	if err := s.SetComment(spreadsheet.Ref{Row: 2, Column: 2}, "An", "look here"); err != nil {
		t.Fatal(err)
	}
	if r := render(t, w); len(r.Pages) != 1 || slices.ContainsFunc(texts(r.Pages[0]), func(s string) bool { return strings.Contains(s, "look") }) {
		t.Fatalf("comments print without being asked for")
	}
	setup := s.PageSetup()
	if err := s.SetPageSetup(setup); err != nil {
		t.Fatal(err)
	}
	settings := s.Node().Child("http://schemas.openxmlformats.org/spreadsheetml/2006/main", "pageSetup")
	if settings.IsZero() {
		appendXML(t, s, `<pageSetup `+main+`/>`)
		settings = s.Node().Child("http://schemas.openxmlformats.org/spreadsheetml/2006/main", "pageSetup")
	}
	if err := settings.SetAttr("", "cellComments", "atEnd"); err != nil {
		t.Fatal(err)
	}
	r := render(t, w)
	if len(r.Pages) != 2 {
		t.Fatalf("%d pages", len(r.Pages))
	}
	if got := strings.Join(texts(r.Pages[1]), "|"); !strings.Contains(got, "Cell: B2|Comment: ") || !strings.Contains(got, "look here") {
		t.Errorf("comment page %q", got)
	}

	if err := settings.SetAttr("", "cellComments", "asDisplayed"); err != nil {
		t.Fatal(err)
	}
	// A comment that is hidden on the sheet stays off the page.
	if r := render(t, w); len(r.Pages) != 1 || notes(r.Pages[0]) != 0 {
		t.Fatal("a hidden comment is printed")
	}
	shown := false
	for part := range w.Package().Parts() {
		if !strings.HasSuffix(part.Name(), ".vml") {
			continue
		}
		data, err := part.Data()
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(data, []byte("visibility:hidden")) {
			t.Fatalf("%s", data)
		}
		part.SetData(bytes.ReplaceAll(data, []byte("visibility:hidden"), []byte("visibility:visible")))
		shown = true
	}
	if !shown {
		t.Fatal("no legacy drawing")
	}
	if r := render(t, w); len(r.Pages) != 1 || notes(r.Pages[0]) != 1 ||
		!slices.ContainsFunc(texts(r.Pages[0]), func(s string) bool { return strings.Contains(s, "look") }) {
		t.Fatalf("a shown comment is not printed: %v", texts(r.Pages[0]))
	}
}

func notes(page *layout.Canvas) (n int) {
	for _, b := range page.Blocks {
		if _, ok := b.Source.(*sheets.Note); ok {
			n++
		}
	}
	return n
}

func TestHeaderPicture(t *testing.T) {
	w, s := book(t)
	s.Cell("A1").SetString("a")
	part, err := w.Package().Add("/xl/drawings/vmlDrawing9.vml", "application/vnd.openxmlformats-officedocument.vmlDrawing",
		[]byte(`<xml xmlns:v="urn:schemas-microsoft-com:vml"><v:shape id="RH" style="width:40pt;height:20pt"/></xml>`))
	if err != nil {
		t.Fatal(err)
	}
	rels, err := s.Part().Relationships()
	if err != nil {
		t.Fatal(err)
	}
	rel := rels.Add("http://schemas.openxmlformats.org/officeDocument/2006/relationships/vmlDrawing", part)
	appendXML(t, s, `<headerFooter `+main+`><oddHeader>&amp;Rlogo&amp;G</oddHeader></headerFooter>`)
	appendXML(t, s, `<legacyDrawingHF `+main+` xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" r:id="`+rel.ID+`"/>`)
	r := render(t, w)
	var picture *sheets.HeaderPicture
	for _, b := range r.Pages[0].Blocks {
		if p, ok := b.Source.(*sheets.HeaderPicture); ok {
			picture = p
		}
	}
	if picture == nil || len(r.Notes) != 0 {
		t.Fatalf("no picture, notes %v", r.Notes)
	}
	// Against the right margin, under the header margin of 0.3 inches, with the
	// text before it and at its foot.
	want := layout.Rect{X: r.Pages[0].Width - layout.Pt(50.4) - layout.Pt(40), Y: layout.Pt(21.6), Width: layout.Pt(40), Height: layout.Pt(20)}
	if picture.Box != want {
		t.Errorf("box %v, want %v", picture.Box, want)
	}
	if x, baseline := at(t, r.Pages[0], "logo"); x >= want.X || baseline < want.Y+layout.Pt(14) || baseline > want.Y+want.Height {
		t.Errorf("text at %v, %v", x, baseline)
	}
}

func TestShading(t *testing.T) {
	w, s := book(t)
	if err := s.Cell("A1").SetStyle(spreadsheet.Style{Fill: spreadsheet.Fill{Pattern: "darkGrid", Foreground: spreadsheet.RGB(0x112233)}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Cell("A2").SetStyle(spreadsheet.Style{Fill: spreadsheet.Fill{Gradient: &spreadsheet.Gradient{Degree: 90,
		Stops: []spreadsheet.GradientStop{{Color: spreadsheet.RGB(0xFF0000)}, {Position: 1, Color: spreadsheet.RGB(0x0000FF)}}}}}); err != nil {
		t.Fatal(err)
	}
	r := render(t, w)
	var got []string
	for _, b := range r.Pages[0].Blocks {
		if f, ok := b.Source.(*sheets.Shading); ok {
			got = append(got, f.Pattern+" "+f.Foreground+" "+f.Background+" "+strings.Join(f.Colors, ",")+" "+b.Fills[0].Color)
		}
	}
	if want := []string{"darkGrid 112233 FFFFFF  112233", "   FF0000,0000FF FF0000"}; !slices.Equal(got, want) || len(r.Notes) != 0 {
		t.Errorf("shadings %q, notes %v", got, r.Notes)
	}
}

// TestChartSheet prints a sheet that is one chart.
func TestChartSheet(t *testing.T) {
	w, _ := book(t)
	add := func(name, kind, xml string) string {
		if _, err := w.Package().Add(name, kind, []byte(xml)); err != nil {
			t.Fatal(err)
		}
		return name
	}
	const rel = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	add("/xl/drawings/drawing7.xml", "application/vnd.openxmlformats-officedocument.drawing+xml",
		`<wsDr xmlns="http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing"><absoluteAnchor><pos x="0" y="0"/>`+
			`<ext cx="1" cy="1"/><graphicFrame/><clientData/></absoluteAnchor></wsDr>`)
	add("/xl/chartsheets/sheet1.xml", "application/vnd.openxmlformats-officedocument.spreadsheetml.chartsheet+xml",
		`<chartsheet `+main+` xmlns:r="`+rel+`"><drawing r:id="rId1"/></chartsheet>`)
	chart, drawing := w.Package().Part("/xl/chartsheets/sheet1.xml"), w.Package().Part("/xl/drawings/drawing7.xml")
	rels, err := chart.Relationships()
	if err != nil {
		t.Fatal(err)
	}
	rels.Add(rel+"/drawing", drawing)
	book, err := w.Package().Part("/xl/workbook.xml").Relationships()
	if err != nil {
		t.Fatal(err)
	}
	id := book.Add(rel+"/chartsheet", chart).ID
	if _, err := w.Node().Child("http://schemas.openxmlformats.org/spreadsheetml/2006/main", "sheets").AppendXML(
		`<sheet ` + main + ` xmlns:r="` + rel + `" name="Chart" sheetId="9" r:id="` + id + `"/>`); err != nil {
		t.Fatal(err)
	}
	var file bytes.Buffer
	if err := w.Sheet("Data").Cell("A1").SetString("a"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteTo(&file); err != nil {
		t.Fatal(err)
	}
	opened, err := spreadsheet.OpenBytes(file.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	r := render(t, opened)
	if len(r.Pages) != 2 || len(r.Notes) != 0 {
		t.Fatalf("%d pages, notes %v", len(r.Pages), r.Notes)
	}
	// Letter lying down, inside margins of 0.7 and 0.75 inches.
	want := []layout.Rect{rect(50.4, 54, 691.2, 504)}
	if got := boxes(r.Pages[1]); r.Pages[1].Width != layout.Pt(792) || !slices.Equal(got, want) {
		t.Errorf("width %v, boxes %v", r.Pages[1].Width, got)
	}
}
