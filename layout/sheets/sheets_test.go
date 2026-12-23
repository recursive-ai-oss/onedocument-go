package sheets_test

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/layout/sheets"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func fonts(t testing.TB) *layout.Fonts {
	t.Helper()
	f := layout.NewFonts()
	if err := f.Add(testfont.Build("Test")); err != nil {
		t.Fatal(err)
	}
	return f
}

// book is a workbook of one sheet whose normal font is not in the test set, so
// that the test font stands in: at 11 points a character is 5.5 points wide.
func book(t testing.TB) (*spreadsheet.Workbook, *spreadsheet.Sheet) {
	t.Helper()
	w := spreadsheet.New()
	s, err := w.AddSheet("Data")
	if err != nil {
		t.Fatal(err)
	}
	return w, s
}

func render(t testing.TB, w *spreadsheet.Workbook, options ...sheets.Option) *sheets.Result {
	t.Helper()
	r, err := sheets.Layout(w, append([]sheets.Option{sheets.WithFonts(fonts(t))}, options...)...)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// texts are the lines of a page, in the order they are painted.
func texts(page *layout.Canvas) []string {
	var out []string
	for _, b := range page.Blocks {
		for _, l := range b.Lines {
			out = append(out, l.Text)
		}
	}
	return out
}

func ExampleLayout() {
	w := spreadsheet.New()
	s, _ := w.AddSheet("Sales")
	s.Cell("A1").SetString("Total")
	s.Cell("B1").SetNumber(1200)

	fonts := layout.NewFonts()
	if err := fonts.Add(testfont.Build("Test")); err != nil {
		fmt.Println(err)
		return
	}
	result, err := sheets.Layout(w, sheets.WithFonts(fonts))
	if err != nil {
		fmt.Println(err)
		return
	}
	for i, page := range result.Pages {
		for _, block := range page.Blocks {
			for _, line := range block.Lines {
				x, y := block.Place(line.X, line.Baseline)
				fmt.Printf("page %d: %q at %.1f, %.1f\n", i+1, line.Text, x.Points(), y.Points())
			}
		}
	}
	// Output:
	// page 1: "Total" at 51.9, 65.7
	// page 1: "1200" at 127.1, 65.7
}

func TestValuesThatDoNotFit(t *testing.T) {
	w, s := book(t)
	s.Cell("A1").SetNumber(123456789012)
	s.Cell("A2").SetString("a long text that runs on")
	s.Cell("A3").SetString("cut off by the next cell")
	s.Cell("B3").SetString("x")
	if err := s.Column(1).SetWidthChars(3); err != nil {
		t.Fatal(err)
	}
	page := render(t, w).Pages[0]
	got := texts(page)
	// General has no form of this number narrow enough for the column, which
	// fills with # signs; text is kept whole and clipped.
	if strings.Trim(got[0], "#") != "" {
		t.Errorf("number shows as %q", got[0])
	}
	var long, cut *layout.Block
	for _, b := range page.Blocks {
		for _, l := range b.Lines {
			switch l.Text {
			case "a long text that runs on":
				long = b
			case "cut off by the next cell":
				cut = b
			}
		}
	}
	if long == nil || cut == nil {
		t.Fatalf("texts %q", got)
	}
	if long.Clip.Width <= cut.Clip.Width*2 {
		t.Errorf("spilled text shows in %v points, text stopped by a value in %v", long.Clip.Width.Points(), cut.Clip.Width.Points())
	}
}

func TestPagesAndTitles(t *testing.T) {
	w, s := book(t)
	for r := 1; r <= 100; r++ {
		s.CellAt(r, 1).SetString("r" + strconv.Itoa(r))
	}
	if err := s.SetPrintTitles(1, 1, 0, 0); err != nil {
		t.Fatal(err)
	}
	setup := s.PageSetup()
	setup.Footer = "&Cpage &P of &N, &A, &D"
	if err := s.SetPageSetup(setup); err != nil {
		t.Fatal(err)
	}
	r := render(t, w, sheets.WithTime(time.Date(2030, 1, 2, 3, 4, 0, 0, time.UTC)))
	if len(r.Pages) != 3 {
		t.Fatalf("%d pages", len(r.Pages))
	}
	got := texts(r.Pages[1])
	if got[0] != "r1" || got[1] == "r2" || got[len(got)-1] != "page 2 of 3, Data, 1/2/2030" {
		t.Errorf("second page %q", got)
	}
	cells := r.Pages[1].Source.(*sheets.Page).Cells
	if cells.From.Row < 40 || cells.From.Row > 60 {
		t.Errorf("second page starts at row %d", cells.From.Row)
	}

	limited := render(t, w, sheets.WithMaxPages(2))
	if len(limited.Pages) != 2 || !slices.Contains(limited.Notes, "layout.page-limit") {
		t.Errorf("limited: %d pages, notes %q", len(limited.Pages), limited.Notes)
	}
}

func TestRightToLeftText(t *testing.T) {
	w, s := book(t)
	s.Cell("A1").SetString("abc")
	if err := s.Cell("A1").SetStyle(spreadsheet.Style{Alignment: spreadsheet.Alignment{ReadingOrder: 2}}); err != nil {
		t.Fatal(err)
	}
	page := render(t, w).Pages[0]
	for _, b := range page.Blocks {
		for _, l := range b.Lines {
			if l.X < 0 || l.Right > page.Width {
				t.Errorf("%q from %v to %v points", l.Text, l.X.Points(), l.Right.Points())
			}
		}
	}
}

func TestEmptyAndHidden(t *testing.T) {
	w, s := book(t)
	if n := len(render(t, w).Pages); n != 0 {
		t.Errorf("an empty sheet prints %d pages", n)
	}
	s.Cell("A1").SetString("a")
	other, _ := w.AddSheet("Other")
	other.Cell("A1").SetString("b")
	if err := s.SetVisibility(spreadsheet.Hidden); err != nil {
		t.Fatal(err)
	}
	if n := len(render(t, w).Pages); n != 1 {
		t.Errorf("%d pages without hidden sheets", n)
	}
	if n := len(render(t, w, sheets.WithHiddenSheets()).Pages); n != 2 {
		t.Errorf("%d pages with hidden sheets", n)
	}
}

func TestMergedRowLimit(t *testing.T) {
	w, s := book(t)
	for c := 1; c <= 3; c++ {
		s.CellAt(1, c).SetString("x")
		g := spreadsheet.Cells(spreadsheet.Ref{Row: 1, Column: c}, spreadsheet.Ref{Row: spreadsheet.MaxRows, Column: c})
		if err := s.Merge(g); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := sheets.Layout(w, sheets.WithFonts(fonts(t))); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("merged cells over three million rows: %v", err)
	}
}

func TestSheetLimits(t *testing.T) {
	many, s := book(t)
	s.Cell("A1").SetString("a")
	areas := make([]spreadsheet.Range, 300)
	for i := range areas {
		areas[i] = spreadsheet.Cells(spreadsheet.Ref{Row: i + 1, Column: 1}, spreadsheet.Ref{Row: i + 1, Column: 1})
	}
	if err := s.SetPrintArea(areas...); err != nil {
		t.Fatal(err)
	}
	deep, s := book(t)
	for i := range 5 {
		if i > 0 {
			s, _ = deep.AddSheet("S" + strconv.Itoa(i))
		}
		s.CellAt(spreadsheet.MaxRows, 1).SetString("x")
	}
	for name, w := range map[string]*spreadsheet.Workbook{"print areas": many, "rows": deep} {
		if _, err := sheets.Layout(w, sheets.WithFonts(fonts(t))); !errors.Is(err, diag.ErrLimit) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// drawn gives the first sheet a drawing part holding the anchors.
func drawn(t *testing.T, w *spreadsheet.Workbook, s *spreadsheet.Sheet, anchors string) {
	t.Helper()
	const xdr = "http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing"
	part, err := w.Package().Add("/xl/drawings/drawing1.xml", "application/vnd.openxmlformats-officedocument.drawing+xml",
		[]byte(`<wsDr xmlns="`+xdr+`" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">`+anchors+`</wsDr>`))
	if err != nil {
		t.Fatal(err)
	}
	rels, err := s.Part().Relationships()
	if err != nil {
		t.Fatal(err)
	}
	rel := rels.Add("http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing", part)
	if _, err := s.Node().AppendXML(`<drawing xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" ` +
		`xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" r:id="` + rel.ID + `"/>`); err != nil {
		t.Fatal(err)
	}
}

func marker(name string, col, colOff, row int) string {
	return fmt.Sprintf("<%s><col>%d</col><colOff>%d</colOff><row>%d</row><rowOff>0</rowOff></%[1]s>", name, col, colOff, row)
}

func between(from, to, object string) string {
	return "<twoCellAnchor>" + from + to + object + "<clientData/></twoCellAnchor>"
}

// boxes are those of the objects of a page.
func boxes(page *layout.Canvas) (out []layout.Rect) {
	for _, block := range page.Blocks {
		if o, ok := block.Source.(*sheets.Object); ok {
			out = append(out, o.Box)
		}
	}
	return out
}

func rect(x, y, width, height float64) layout.Rect {
	return layout.Rect{X: layout.Pt(x), Y: layout.Pt(y), Width: layout.Pt(width), Height: layout.Pt(height)}
}

// column is the printed width of a default column of the test font in points:
// 64 pixels, each digit of 7 printing as 46 dots.
var column = layout.Length((64*46*15240 + 3) / 7).Points()

func TestDrawingObjects(t *testing.T) {
	w, s := book(t)
	s.Cell("B2").SetString("under")
	drawn(t, w, s, between(marker("from", 1, 0, 1), marker("to", 3, 0, 4), "<pic/>")+
		// Hidden objects do not print.
		between(marker("from", 0, 0, 0), marker("to", 1, 0, 1), `<sp><nvSpPr><cNvPr id="3" name="h" hidden="1"/></nvSpPr></sp>`)+
		// An offset stays within its column of 50.47 points.
		between(marker("from", 0, 9000000, 5), marker("to", 2, 0, 6), "<sp/>"))
	r := render(t, w)
	if len(r.Pages) != 1 || len(r.Notes) != 0 {
		t.Fatalf("%d pages, notes %v", len(r.Pages), r.Notes)
	}
	// From the corner of B2 to that of D5: two columns of 50.47 points and
	// three rows of 15, inside margins of 50.4 and 54.
	want := []layout.Rect{rect(50.4+column, 69, 2*column, 45), rect(50.4+column, 129, column, 15)}
	if got := boxes(r.Pages[0]); !slices.Equal(got, want) {
		t.Errorf("boxes %v, want %v", got, want)
	}
	// Objects lie over the text of the cells.
	text, object := -1, -1
	for i, block := range r.Pages[0].Blocks {
		if len(block.Lines) > 0 {
			text = i
		}
		if _, ok := block.Source.(*sheets.Object); ok && object < 0 {
			object = i
		}
	}
	if text < 0 || object < text {
		t.Errorf("text at %d, object at %d", text, object)
	}
}

func TestAbsoluteAnchorPages(t *testing.T) {
	w, s := book(t)
	// 1,000 points down: only the second page has it, and no blank page comes
	// before.
	drawn(t, w, s, `<absoluteAnchor><pos x="0" y="12700000"/><ext cx="635000" cy="635000"/><sp/><clientData/></absoluteAnchor>`)
	r := render(t, w)
	if len(r.Pages) != 1 || len(boxes(r.Pages[0])) != 1 {
		t.Fatalf("%d pages", len(r.Pages))
	}
}

func TestObjectOverLowRows(t *testing.T) {
	w, s := book(t)
	for row := 1; row <= 100; row++ {
		s.Row(row).SetHeightPoints(5)
	}
	// 450 points over rows of 5 reach row 90, past what rows of 15 would.
	drawn(t, w, s, `<oneCellAnchor>`+marker("from", 0, 0, 0)+`<ext cx="635000" cy="5715000"/><sp/><clientData/></oneCellAnchor>`)
	r := render(t, w)
	page := r.Pages[0].Source.(*sheets.Page)
	if len(r.Pages) != 1 || page.Cells.To.Row != 90 {
		t.Errorf("%d pages to row %d", len(r.Pages), page.Cells.To.Row)
	}
}

func TestObjectOnItsSide(t *testing.T) {
	w, s := book(t)
	// The cells of the anchor bound what a quarter turn shows: two columns by
	// two rows, so the box before the turn is 30 wide and 100.94 high.
	drawn(t, w, s, between(marker("from", 1, 0, 4), marker("to", 3, 0, 6),
		`<sp><spPr><a:xfrm rot="5400000"><a:off x="0" y="0"/><a:ext cx="1" cy="1"/></a:xfrm></spPr></sp>`))
	r := render(t, w)
	if got, want := boxes(r.Pages[0]), []layout.Rect{rect(35.4+2*column, 129-column, 30, 2*column)}; !slices.Equal(got, want) {
		t.Errorf("boxes %v, want %v", got, want)
	}
}

func TestNoFont(t *testing.T) {
	w, s := book(t)
	s.Cell("A1").SetString("a")
	if _, err := sheets.Layout(w, sheets.WithFonts(layout.NewFonts())); !errors.Is(err, diag.ErrUnsupported) {
		t.Errorf("no font: %v", err)
	}
}

func TestConditionalFormatsAndTables(t *testing.T) {
	w, s := book(t)
	s.Cell("A1").SetString("Head")
	s.Cell("A2").SetNumber(5)
	s.Cell("A3").SetNumber(10)
	if _, err := s.AddTable("T", spreadsheet.Range{From: spreadsheet.Ref{Row: 1, Column: 1}, To: spreadsheet.Ref{Row: 4, Column: 1}},
		spreadsheet.TableOptions{}); err != nil {
		t.Fatal(err)
	}
	err := s.AddConditionalFormat([]spreadsheet.Range{{From: spreadsheet.Ref{Row: 2, Column: 2}, To: spreadsheet.Ref{Row: 3, Column: 2}}},
		spreadsheet.ConditionalRule{Type: "containsBlanks", Style: &spreadsheet.DifferentialStyle{
			Fill: &spreadsheet.Fill{Pattern: "solid", Foreground: spreadsheet.RGB(0xFF0000)}}})
	if err != nil {
		t.Fatal(err)
	}
	err = s.AddConditionalFormat([]spreadsheet.Range{{From: spreadsheet.Ref{Row: 2, Column: 1}, To: spreadsheet.Ref{Row: 3, Column: 1}}},
		spreadsheet.ConditionalRule{Type: "dataBar", DataBar: &spreadsheet.DataBar{Min: spreadsheet.Threshold{Type: "min"},
			Max: spreadsheet.Threshold{Type: "max"}, Color: spreadsheet.RGB(0x123456), HideValue: true}},
		spreadsheet.ConditionalRule{Type: "iconSet", IconSet: &spreadsheet.IconSet{Name: "3Arrows", Points: []spreadsheet.Threshold{
			{Type: "percent", Value: "0"}, {Type: "percent", Value: "33"}, {Type: "percent", Value: "67"}}}})
	if err != nil {
		t.Fatal(err)
	}
	// The rules show blank cells beside the data.
	s.Cell("C1").SetString("end")
	r := render(t, w)
	if len(r.Notes) != 0 {
		t.Errorf("notes %v", r.Notes)
	}
	fills := map[string]int{}
	bars, icons := 0, 0
	for _, b := range r.Pages[0].Blocks {
		for _, f := range b.Fills {
			fills[f.Color]++
		}
		switch b.Source.(type) {
		case *sheets.DataBar:
			bars++
		case *sheets.Icon:
			icons++
		}
	}
	if fills["FF0000"] != 2 || fills["123456"] != 2 || bars != 2 || icons != 2 {
		t.Errorf("fills %v, %d bars, %d icons", fills, bars, icons)
	}
	if got := texts(r.Pages[0]); slices.Contains(got, "10") || !slices.Contains(got, "Head") {
		t.Errorf("texts %v", got)
	}
	// The header of the table is filled with its accent and written in white.
	header := false
	for _, b := range r.Pages[0].Blocks {
		for _, l := range b.Lines {
			if l.Text == "Head" {
				header = l.Runs[0].Style.Color == "FFFFFF"
			}
		}
	}
	if !header {
		t.Error("the table header is not styled")
	}
}
