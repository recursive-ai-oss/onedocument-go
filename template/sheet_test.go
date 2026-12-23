package template_test

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/template"
)

// book makes a workbook of one sheet from cells given as address and content.
// Content that starts with = is a formula.
func book(t testing.TB, cells ...string) []byte {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	for i := 0; i < len(cells); i += 2 {
		var err error
		if text := cells[i+1]; len(text) > 0 && text[0] == '=' {
			err = s.Cell(cells[i]).SetFormula(text[1:])
		} else {
			err = s.Cell(cells[i]).SetString(text)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	if _, err := w.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func renderBook(t testing.TB, file []byte, data any, opts ...template.Option) (*spreadsheet.Workbook, *template.Report, error) {
	tm, err := template.New(file, opts...)
	if err != nil {
		return nil, nil, err
	}
	var out, again bytes.Buffer
	report, err := tm.Render(&out, data)
	if err != nil {
		return nil, nil, err
	}
	if _, err := tm.Render(&again, data); err != nil || !bytes.Equal(out.Bytes(), again.Bytes()) {
		t.Error("a second rendering differs", err)
	}
	w, err := spreadsheet.OpenBytes(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return w, report, nil
}

// shown lists the cells of a sheet with what they hold.
func shown(s *spreadsheet.Sheet) string {
	var out []string
	for c := range s.Cells() {
		if f, ok := c.Formula(); ok {
			out = append(out, c.Address()+"=="+f.Text)
		} else if v := c.Value(); v.Type != spreadsheet.Empty {
			out = append(out, c.Address()+"="+c.DisplayText())
		}
	}
	return fmt.Sprint(out)
}

var stock = map[string]any{"items": []map[string]any{{"name": "Pen", "qty": 2}, {"name": "Ink", "qty": 5}}}

func TestWorkbookRows(t *testing.T) {
	file := book(t, "A1", "{% for i in items %}{{ i.name }}", "B1", "{{ i.qty }}", "C1", "=B1*2", "D1", "{% endfor %}",
		"B2", "=SUM(B1:B1)")
	w, _, err := renderBook(t, file, stock, template.Recalculate())
	if err != nil {
		t.Fatal(err)
	}
	s := w.SheetAt(0)
	if got := shown(s); got != "[A1=Pen B1=2 C1==B1*2 A2=Ink B2=5 C2==B2*2 B3==SUM(B1:B2)]" {
		t.Error(got)
	}
	if n, _ := s.Cell("B3").Number(); n != 7 {
		t.Error("not calculated", n)
	}
}

func TestWorkbookColumnsAndSheets(t *testing.T) {
	file := book(t, "A1", "{% for i in items scope=column %}{{ i.name }}{% endfor %}", "B1", "end")
	w, _, err := renderBook(t, file, stock)
	if err != nil {
		t.Fatal(err)
	}
	if got := shown(w.SheetAt(0)); got != "[A1=Pen B1=Ink C1=end]" {
		t.Error(got)
	}
	file = book(t, "A1", "{% for i in items scope=sheet %}{{ i.qty }}{% endfor %}")
	if w, _, err = renderBook(t, file, stock); err != nil {
		t.Fatal(err)
	}
	if w.NumSheets() != 2 || w.SheetAt(1).Name() != "Sheet1 (2)" || shown(w.SheetAt(1)) != "[A1=5]" {
		t.Error(w.NumSheets(), w.SheetAt(1).Name(), shown(w.SheetAt(1)))
	}
	// The last sheet stays, without what it was to repeat.
	if w, _, err = renderBook(t, file, map[string]any{"items": []int{}}); err != nil {
		t.Fatal(err)
	}
	if w.NumSheets() != 1 || shown(w.SheetAt(0)) != "[]" {
		t.Error(w.NumSheets(), shown(w.SheetAt(0)))
	}
}

func TestWorkbookOverflow(t *testing.T) {
	file := book(t, "A1", "{% for x in xs scope=column %}{{ x }}{% endfor %}")
	_, _, err := renderBook(t, file, map[string]any{"xs": make([]int, spreadsheet.MaxColumns+1)})
	var e *diag.Error
	if !errors.As(err, &e) || e.Defect.Code != "template.sheet-overflow" {
		t.Error(err)
	}
}

func TestWorkbookTextBoxAndDefects(t *testing.T) {
	w, err := spreadsheet.OpenBytes(book(t, "B2", "{{ nope }}", "A1", "{% html x %}", "A3", "{{ 1/0 }}"))
	if err != nil {
		t.Fatal(err)
	}
	s := w.SheetAt(0)
	// A drawing to hold a text box.
	if err := s.AddPicture(spreadsheet.Ref{Row: 5, Column: 5}, spreadsheet.Picture{Data: []byte("x"), ContentType: "image/png",
		Extension: "png", Width: 9525, Height: 9525}); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := w.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	file := addTextBox(t, buf.Bytes(), "Total {{ t }}")
	w, report, err := renderBook(t, file, map[string]any{"t": 5, "x": "y"})
	if err != nil {
		t.Fatal(err)
	}
	s = w.SheetAt(0)
	if err := bridge.EditTextBoxes(s, func(p []markup.Node) bool {
		if got := p[0].Child(p[0].NamespaceURI(), "r").Child(p[0].NamespaceURI(), "t").Text(); got != "Total 5" {
			t.Error("text box", got)
		}
		return false
	}); err != nil {
		t.Fatal(err)
	}
	if got := shown(s); got != "[A3=#DIV/0!]" {
		t.Error(got)
	}
	var codes []string
	for _, d := range report.Defects {
		codes = append(codes, d.Code+" "+d.Location.Cell)
	}
	if got := fmt.Sprint(codes); got != "[template.missing-data B2 template.expression-error A3 template.tag-not-bound A1]" {
		t.Error(got)
	}
}

// addTextBox puts a shape with a text into the drawing of a workbook.
func addTextBox(t testing.TB, file []byte, text string) []byte {
	p, err := opc.OpenBytes(file)
	if err != nil {
		t.Fatal(err)
	}
	part := p.Part("/xl/drawings/drawing1.xml")
	data, err := part.Data()
	if err != nil {
		t.Fatal(err)
	}
	shape := `<xdr:absoluteAnchor xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><xdr:pos x="0" y="0"/>` +
		`<xdr:ext cx="9" cy="9"/><xdr:sp><xdr:nvSpPr><xdr:cNvPr id="9" name="Box"/><xdr:cNvSpPr/></xdr:nvSpPr><xdr:spPr/><xdr:txBody>` +
		`<a:bodyPr/><a:p><a:r><a:t>` + text + `</a:t></a:r></a:p></xdr:txBody></xdr:sp><xdr:clientData/></xdr:absoluteAnchor></xdr:wsDr>`
	part.SetData(bytes.Replace(data, []byte("</xdr:wsDr>"), []byte(shape), 1))
	var out bytes.Buffer
	if _, err := p.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func FuzzWorkbook(f *testing.F) {
	f.Add("{% for x in xs %}{{ x }}", "{% endfor %}")
	f.Add("{% for x in xs scope=column %}", "{% else %}{% endfor %}")
	f.Add("{% if xs scope=sheet %}", "{% endif %}")
	f.Fuzz(func(t *testing.T, a, b string) {
		if len(a) > spreadsheet.MaxTextLength || len(b) > spreadsheet.MaxTextLength {
			return
		}
		file := book(t, "A1", "x", "A2", "=A1", "B1", "=SUM(A1:A3)")
		w, err := spreadsheet.OpenBytes(file)
		if err != nil {
			t.Fatal(err)
		}
		if w.SheetAt(0).Cell("A1").SetString(a) != nil || w.SheetAt(0).Cell("C3").SetString(b) != nil {
			return
		}
		var buf bytes.Buffer
		if _, err := w.WriteTo(&buf); err != nil {
			return
		}
		tm, err := template.New(buf.Bytes(), template.WithLimits(template.Limits{MaxIterations: 100}))
		if err != nil {
			return
		}
		var out bytes.Buffer
		if _, err := tm.Render(&out, map[string]any{"xs": []int{1, 2, 3}}); err == nil {
			if _, err := spreadsheet.OpenBytes(out.Bytes()); err != nil {
				t.Fatal(err)
			}
		}
	})
}

func ExampleNew_workbook() {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	s.Cell("A1").SetString("{% for i in items %}{{ i.name }}")
	s.Cell("B1").SetString("{{ i.qty }}{% endfor %}")
	s.Cell("B2").SetFormula("SUM(B1:B1)")
	var file, out bytes.Buffer
	if _, err := w.WriteTo(&file); err != nil {
		fmt.Println(err)
		return
	}
	t, err := template.New(file.Bytes(), template.Recalculate())
	if err != nil {
		fmt.Println(err)
		return
	}
	if _, err := t.Render(&out, stock); err != nil {
		fmt.Println(err)
		return
	}
	w, err = spreadsheet.OpenBytes(out.Bytes())
	if err != nil {
		fmt.Println(err)
		return
	}
	s = w.SheetAt(0)
	for _, at := range []string{"A1", "B1", "A2", "B2", "B3"} {
		fmt.Println(at, s.Cell(at).DisplayText())
	}
	// Output:
	// A1 Pen
	// B1 2
	// A2 Ink
	// B2 5
	// B3 7
}

func ExampleRecalculate() {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	s.Cell("A1").SetString("{{ n }}")
	s.Cell("B1").SetFormula("A1*2")
	var file, out bytes.Buffer
	w.WriteTo(&file)
	t, _ := template.New(file.Bytes(), template.Recalculate())
	t.Render(&out, map[string]any{"n": 21})
	w, _ = spreadsheet.OpenBytes(out.Bytes())
	fmt.Println(w.SheetAt(0).Cell("B1").DisplayText())
	// Output:
	// 42
}
