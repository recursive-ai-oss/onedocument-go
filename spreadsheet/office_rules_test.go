package spreadsheet_test

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/ole"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func zipParts(t *testing.T, data []byte) map[string]string {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		out[f.Name] = string(b)
	}
	return out
}

// withPart returns the package with one part edited.
func withPart(t *testing.T, data []byte, part string, edit func(string) string) []byte {
	t.Helper()
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	for name, body := range zipParts(t, data) {
		if name == part {
			body = edit(body)
		}
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func fileOf(t *testing.T, w *spreadsheet.Workbook) []byte {
	t.Helper()
	var out bytes.Buffer
	if _, err := w.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// Excel refuses a workbook in which a table's header cell does not hold the
// name of its column.
func TestMissingTableHeaderCellsAreWritten(t *testing.T) {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	if err := s.Cell("A2").SetNumber(1); err != nil {
		t.Fatal(err)
	}
	area, err := spreadsheet.ParseRange("A1:B2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddTable("Data", area, spreadsheet.TableOptions{}); err != nil {
		t.Fatal(err)
	}
	damaged := withPart(t, fileOf(t, w), "xl/worksheets/sheet1.xml", func(x string) string {
		from, to := strings.Index(x, `<row r="1"`), strings.Index(x, `<row r="2"`)
		return x[:from] + x[to:]
	})
	r, err := spreadsheet.OpenBytes(damaged)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SheetAt(0).Load(); err != nil {
		t.Fatal(err)
	}
	out := fileOf(t, r)
	again, err := spreadsheet.OpenBytes(out)
	if err != nil {
		t.Fatal(err)
	}
	for cell, want := range map[string]string{"A1": "Column1", "B1": "Column2"} {
		if got := again.SheetAt(0).Cell(cell).Value().Text; got != want {
			t.Errorf("%s holds %q, want %q", cell, got, want)
		}
	}
	found := 0
	for _, d := range r.Defects() {
		if d.Code == "xlsx.table-header" && d.Location.Cell != "" {
			found++
		}
	}
	if found != 2 {
		t.Errorf("%d header defects, want 2: %v", found, r.Defects())
	}
}

// What desktop Excel refuses in validations and conditional formats, typed or
// in a file.
func TestRefusedRuleFormulas(t *testing.T) {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	area, err := spreadsheet.ParseRange("C1")
	if err != nil {
		t.Fatal(err)
	}
	for source, refused := range map[string]bool{
		"INDEX($A$1:$A$4,1):$A$4":                   true,
		"(XLOOKUP(1,$A$1:$A$4,$A$1:$A$4):$A$4)":     true,
		"$A$1:INDEX($A$1:$A$4,3)":                   true,
		"UNIQUE($A$1:$A$4)":                         true,
		"_xlfn._xlws.FILTER($A$1:$A$4,$A$1:$A$4>0)": true,
		"IFNA($A$1:$A$4,1)":                         true,
		"($A$1,$A$3)":                               true,
		"$A$1,$A$3":                                 true,
		"$A$1:$B$4 $B$1:$C$4":                       true,
		"Sales[Item]":                               true,
		"XLOOKUP(1,$A$1:$A$4,$A$1:$A$4)":            false,
		"OFFSET($A$1,0,0,2,1)":                      false,
		"INDEX($A$1:$B$4,0,1)":                      false,
		"INDIRECT($B$1)":                            false,
		"$A$1:$A$4":                                 false,
		`"a,b c"`:                                   false,
	} {
		err := s.AddValidation(spreadsheet.Validation{Ranges: []spreadsheet.Range{area}, Type: "list", Formula1: source})
		if (err != nil) != refused {
			t.Errorf("list %s: %v, want refused %v", source, err, refused)
		}
	}
	for formula, refused := range map[string]bool{
		"SUM(($A$1,$A$3))>0":                  true,
		"SUM(Sales[Item])>0":                  true,
		"IFNA(Other!A1,0)>0":                  false,
		"IFERROR(Other!A1,0)>0":               false,
		"MAXIFS(Other!A1:A3,Other!B1:B3,1)>0": false,
		"EDATE(Other!A1,1)>0":                 false,
		"SUM($A$1,$A$3)>0":                    false,
	} {
		err := s.AddConditionalFormat([]spreadsheet.Range{area}, spreadsheet.ConditionalRule{Type: "expression", Formulas: []string{formula}})
		if (err != nil) != refused {
			t.Errorf("format %s: %v, want refused %v", formula, err, refused)
		}
		err = s.AddValidation(spreadsheet.Validation{Ranges: []spreadsheet.Range{area}, Type: "custom", Formula1: formula})
		if (err != nil) != refused {
			t.Errorf("validation %s: %v, want refused %v", formula, err, refused)
		}
	}
}

// A file that holds a refused form keeps it and says so.
func TestRefusedRuleInAFileIsKeptAndReported(t *testing.T) {
	w := spreadsheet.New()
	area, err := spreadsheet.ParseRange("C2:C3")
	if err != nil {
		t.Fatal(err)
	}
	if err := w.SheetAt(0).AddValidation(spreadsheet.Validation{Ranges: []spreadsheet.Range{area}, Type: "list", Formula1: "$A$1:$A$4"}); err != nil {
		t.Fatal(err)
	}
	data := withPart(t, fileOf(t, w), "xl/worksheets/sheet1.xml", func(x string) string {
		return strings.Replace(x, "$A$1:$A$4", "INDEX($A$1:$A$4,1):$A$4", 1)
	})
	r, err := spreadsheet.OpenBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SheetAt(0).Cell("A1").SetNumber(1); err != nil {
		t.Fatal(err)
	}
	if sheet := zipParts(t, fileOf(t, r))["xl/worksheets/sheet1.xml"]; !strings.Contains(sheet, "INDEX($A$1:$A$4,1):$A$4") {
		t.Errorf("the formula was not kept: %s", sheet)
	}
	for _, d := range r.Defects() {
		if d.Code == "xlsx.refused-formula" && d.Location.Cell == "C2" {
			return
		}
	}
	t.Errorf("no defect: %v", r.Defects())
}

// What Excel needs of a Strict workbook with a note, and of an embedded
// object in any.
func TestStrictNoteUsesTheTransitionalDrawing(t *testing.T) {
	w := spreadsheet.New()
	if err := w.SheetAt(0).Cell("A1").SetNumber(1); err != nil {
		t.Fatal(err)
	}
	strict := fileOf(t, w)
	for _, part := range []string{"_rels/.rels", "xl/_rels/workbook.xml.rels", "xl/workbook.xml", "xl/worksheets/sheet1.xml", "xl/styles.xml"} {
		strict = withPart(t, strict, part, strings.NewReplacer(
			"http://schemas.openxmlformats.org/officeDocument/2006/relationships", "http://purl.oclc.org/ooxml/officeDocument/relationships",
			"http://schemas.openxmlformats.org/spreadsheetml/2006/main", "http://purl.oclc.org/ooxml/spreadsheetml/main").Replace)
	}
	r, err := spreadsheet.OpenBytes(strict)
	if err != nil {
		t.Fatal(err)
	}
	note := func(cell string) map[string]string {
		at, err := spreadsheet.ParseRef(cell)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.SheetAt(0).SetComment(at, "Ada", "a note"); err != nil {
			t.Fatal(err)
		}
		out := fileOf(t, r)
		if r, err = spreadsheet.OpenBytes(out); err != nil {
			t.Fatal(err)
		}
		return zipParts(t, out)
	}
	note("A1")
	// The second note finds the drawing named inside the AlternateContent.
	parts := note("B2")
	rels := parts["xl/worksheets/_rels/sheet1.xml.rels"]
	if !strings.Contains(rels, "http://schemas.openxmlformats.org/officeDocument/2006/relationships/vmlDrawing") {
		t.Errorf("the drawing is not related by the Transitional type: %s", rels)
	}
	sheet := parts["xl/worksheets/sheet1.xml"]
	if strings.Count(sheet, "legacyDrawing ") != 1 || !strings.Contains(sheet, `Requires="v"`) {
		t.Errorf("the sheet does not name its drawing once, for consumers of VML: %s", sheet)
	}
}

// Excel refuses an object whose anchor names its corners xdr:from and xdr:to.
func TestObjectAnchorCorners(t *testing.T) {
	w := spreadsheet.New()
	at, err := spreadsheet.ParseRef("B2")
	if err != nil {
		t.Fatal(err)
	}
	if err := w.SheetAt(0).AddObject(at, ole.Embedding{ProgID: "Package", Data: []byte("data")}, 914400, 914400); err != nil {
		t.Fatal(err)
	}
	sheet := zipParts(t, fileOf(t, w))["xl/worksheets/sheet1.xml"]
	for _, want := range []string{"<from><xdr:col>1</xdr:col>", "<to><xdr:col>", `Requires="x14"`, "<mc:Fallback><oleObject "} {
		if !strings.Contains(sheet, want) {
			t.Errorf("the sheet does not hold %s: %s", want, sheet)
		}
	}
}

// Excel refuses a list made by a function when it is typed, but opens a file
// that holds one, so only adding it is refused.
func TestListMadeByAFunctionInAFileIsNotADefect(t *testing.T) {
	w := spreadsheet.New()
	area, err := spreadsheet.ParseRange("C2")
	if err != nil {
		t.Fatal(err)
	}
	rule := spreadsheet.Validation{Ranges: []spreadsheet.Range{area}, Type: "list", Formula1: "$A$1:$A$4"}
	if err := w.SheetAt(0).AddValidation(rule); err != nil {
		t.Fatal(err)
	}
	data := fileOf(t, w)
	for _, made := range []string{"SUM", "_xlfn.UNIQUE", "_xlfn._xlws.SORT", "_xlfn.IFNA", "MAX", "_xlfn._xlws.FILTER"} {
		rule.Formula1 = made + "($A$1:$A$4)"
		if err := w.SheetAt(0).AddValidation(rule); err == nil {
			t.Errorf("a list made by %s was added", made)
		}
		r, err := spreadsheet.OpenBytes(withPart(t, data, "xl/worksheets/sheet1.xml", func(x string) string {
			return strings.Replace(x, "$A$1:$A$4", rule.Formula1, 1)
		}))
		if err != nil {
			t.Fatal(err)
		}
		if err := r.SheetAt(0).Cell("A1").SetNumber(1); err != nil {
			t.Fatal(err)
		}
		for _, d := range r.Defects() {
			if d.Code == "xlsx.refused-formula" {
				t.Errorf("%s: defect: %v", made, d)
			}
		}
	}
}

// PY numbers a script of the workbook, so a workbook without scripts takes no
// call of it.
func TestPythonFormulaNeedsItsScript(t *testing.T) {
	c := spreadsheet.New().SheetAt(0).Cell("A1")
	for _, formula := range []string{"PY(0,0)", "=_xlfn._xlws.PY(0,1)+1", "SUM(py(0,0))"} {
		if err := c.SetFormula(formula); err == nil {
			t.Errorf("%s was set", formula)
		}
	}
	if err := c.SetFormula(`"PY("&A2`); err != nil {
		t.Error(err)
	}
}
