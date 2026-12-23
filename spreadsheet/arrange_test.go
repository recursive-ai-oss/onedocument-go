package spreadsheet_test

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// thrice repeats row 2 of rows 1 to 3 three times.
func thrice() []spreadsheet.Stretch {
	out := []spreadsheet.Stretch{{From: 1, Count: 1}}
	for i := range 3 {
		out = append(out, spreadsheet.Stretch{From: 2, Count: 1, Copy: []spreadsheet.Repetition{{Index: i}}})
	}
	return append(out, spreadsheet.Stretch{From: 3, Count: 1})
}

func band(t testing.TB) (*spreadsheet.Workbook, *spreadsheet.Sheet) {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	s.Cell("A1").SetString("Qty")
	s.Cell("B1").SetString("Twice")
	s.Cell("A2").SetNumber(2)
	s.Cell("B2").SetFormula("A2*2")
	s.Cell("A3").SetFormula("SUM(A2:A2)")
	s.Cell("B3").SetFormula("A2")
	if err := s.Merge(spreadsheet.Cells(spreadsheet.Ref{Row: 2, Column: 3}, spreadsheet.Ref{Row: 2, Column: 4})); err != nil {
		t.Fatal(err)
	}
	s.SetComment(spreadsheet.Ref{Row: 2, Column: 1}, "Ada", "each")
	return w, s
}

func formulaText(s *spreadsheet.Sheet, at string) string {
	f, _ := s.Cell(at).Formula()
	return f.Text
}

func TestArrangeRows(t *testing.T) {
	w, s := band(t)
	starts, err := s.ArrangeRows(3, thrice())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(starts, []int{1, 2, 3, 4, 5}) {
		t.Error("starts", starts)
	}
	var buf bytes.Buffer
	if _, err := w.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	w, err = spreadsheet.OpenBytes(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	s = w.SheetAt(0)
	for at, want := range map[string]string{"B2": "A2*2", "B3": "A3*2", "B4": "A4*2", "A5": "SUM(A2:A4)", "B5": "A2"} {
		if got := formulaText(s, at); got != want {
			t.Errorf("%s: %q, want %q", at, got, want)
		}
	}
	if got := fmt.Sprint(s.MergedCells()); got != "[C2:D2 C3:D3 C4:D4]" {
		t.Error("merged", got)
	}
	var notes []string
	for _, c := range s.Comments() {
		notes = append(notes, c.Ref.String()+" "+c.Text)
	}
	if got := fmt.Sprint(notes); got != "[A2 each A3 each A4 each]" {
		t.Error("comments", got)
	}
}

func TestArrangeRowsRemoved(t *testing.T) {
	_, s := band(t)
	if _, err := s.ArrangeRows(3, []spreadsheet.Stretch{{From: 1, Count: 1}, {From: 3, Count: 1}}); err != nil {
		t.Fatal(err)
	}
	if a, b := formulaText(s, "A2"), formulaText(s, "B2"); a != "SUM(#REF!)" || b != "#REF!" {
		t.Error(a, b)
	}
	if len(s.Comments()) != 0 || len(s.MergedCells()) != 0 {
		t.Error("what was on the row stayed")
	}
}

func TestArrangeTables(t *testing.T) {
	_, s := band(t)
	table, err := s.AddTable("T", spreadsheet.Cells(spreadsheet.Ref{Row: 1, Column: 1}, spreadsheet.Ref{Row: 2, Column: 2}), spreadsheet.TableOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// Without its row of data a table gets a blank one, which the starts tell.
	starts, err := s.ArrangeRows(3, []spreadsheet.Stretch{{From: 1, Count: 1}, {From: 3, Count: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if table.Range().String() != "A1:B2" || !slices.Equal(starts, []int{1, 3}) {
		t.Error(table.Range(), starts)
	}
	// A repeated column of a table gets a name of its own.
	if _, err := s.ArrangeColumns(2, []spreadsheet.Stretch{{From: 1, Count: 1},
		{From: 2, Count: 1, Copy: []spreadsheet.Repetition{{Index: 0}}},
		{From: 2, Count: 1, Copy: []spreadsheet.Repetition{{Index: 1}}}}); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range table.Columns() {
		names = append(names, c.Name)
	}
	if got := fmt.Sprint(names, s.Cell("C1").Value().Text); got != "[Qty Twice Twice2]Twice2" {
		t.Error(got)
	}
}

func TestArrangeRefuses(t *testing.T) {
	_, s := band(t)
	for _, layout := range [][]spreadsheet.Stretch{
		{{From: 4, Count: 1}},
		{{From: 1, Count: -1}},
		{{From: 1, Count: spreadsheet.MaxRows + 1}},
		{{Count: spreadsheet.MaxRows}, {Count: 1}},
	} {
		if _, err := s.ArrangeRows(3, layout); err == nil {
			t.Error("accepted", layout)
		}
	}
}

func ExampleSheet_ArrangeRows() {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	s.Cell("A1").SetNumber(5)
	s.Cell("A2").SetFormula("SUM(A1:A1)")
	// Row 1 twice, and the row below it.
	_, err := s.ArrangeRows(2, []spreadsheet.Stretch{
		{From: 1, Count: 1, Copy: []spreadsheet.Repetition{{Index: 0}}},
		{From: 1, Count: 1, Copy: []spreadsheet.Repetition{{Index: 1}}},
		{From: 2, Count: 1},
	})
	f, _ := s.Cell("A3").Formula()
	fmt.Println(f.Text, err)
	// Output:
	// SUM(A1:A2) <nil>
}

func ExampleSheet_ArrangeColumns() {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	s.Cell("A1").SetString("a")
	s.Cell("B1").SetString("b")
	// The columns the other way round.
	_, err := s.ArrangeColumns(2, []spreadsheet.Stretch{{From: 2, Count: 1}, {From: 1, Count: 1}})
	fmt.Println(s.Cell("A1").Value().Text, s.Cell("B1").Value().Text, err)
	// Output:
	// b a <nil>
}

func ExampleSheet_AddPicture() {
	s := spreadsheet.New().SheetAt(0)
	err := s.AddPicture(spreadsheet.Ref{Row: 2, Column: 2}, spreadsheet.Picture{
		Data: []byte("\x89PNG\r\n\x1a\n"), ContentType: "image/png", Extension: "png",
		Width: 914400, Height: 457200, Description: "Logo",
	})
	fmt.Println(err)
	// Output:
	// <nil>
}

func TestEditTextBoxesWithoutAny(t *testing.T) {
	s := spreadsheet.New().SheetAt(0)
	if err := bridge.EditTextBoxes(s, func([]markup.Node) bool {
		t.Error("a new sheet has no text boxes")
		return false
	}); err != nil {
		t.Fatal(err)
	}
}

func ExampleSheet_SetCommentText() {
	s := spreadsheet.New().SheetAt(0)
	at := spreadsheet.Ref{Row: 1, Column: 1}
	s.SetComment(at, "Ada", "draft")
	err := s.SetCommentText(at, "final")
	fmt.Println(s.Comments()[0].Text, err)
	// Output:
	// final <nil>
}

func ExampleWorkbook_UpdateChartCaches() {
	w := spreadsheet.New()
	// Call it after changing cells that charts plot.
	fmt.Println(w.UpdateChartCaches(w.SheetAt(0)))
	// Output:
	// <nil>
}

func TestArrangeThreads(t *testing.T) {
	w, s := band(t)
	at := spreadsheet.Ref{Row: 2, Column: 2}
	for _, text := range []string{"why?", "because"} {
		if err := s.AddThreadEntry(at, spreadsheet.ThreadEntry{Author: "Ada", Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.ArrangeRows(3, thrice()); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := w.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	w, err := spreadsheet.OpenBytes(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	s = w.SheetAt(0)
	var got []string
	for _, th := range s.Threads() {
		line := th.Ref.String()
		for _, e := range th.Entries {
			line += " " + e.Author + ":" + e.Text
		}
		got = append(got, line)
	}
	want := "[B2 Ada:why? Ada:because B3 Ada:why? Ada:because B4 Ada:why? Ada:because]"
	if fmt.Sprint(got) != want {
		t.Error(got)
	}
	// Every entry has an id of its own, a reply names the head of its thread
	// and the note of each thread names that head as its author.
	var threads, notes []byte
	for p := range w.Package().Parts() {
		switch {
		case strings.Contains(p.ContentType(), "threadedcomments"):
			threads, _ = p.Data()
		case strings.HasSuffix(p.ContentType(), "spreadsheetml.comments+xml"):
			notes, _ = p.Data()
		}
	}
	ids := map[string]bool{}
	head := ""
	for _, m := range regexp.MustCompile(`<(?:\w+:)?threadedComment [^>]*>`).FindAll(threads, -1) {
		attr := func(name string) string {
			if v := regexp.MustCompile(` ` + name + `="([^"]*)"`).FindSubmatch(m); v != nil {
				return string(v[1])
			}
			return ""
		}
		if ids[attr("id")] {
			t.Error("id used twice", attr("id"))
		}
		ids[attr("id")] = true
		if parent := attr("parentId"); parent == "" {
			head = attr("id")
			if !bytes.Contains(notes, []byte("tc="+head)) {
				t.Error("no note for", head)
			}
		} else if parent != head {
			t.Error("reply to", parent, "not", head)
		}
	}
	if len(ids) != 6 {
		t.Error(len(ids), "entries")
	}
}
