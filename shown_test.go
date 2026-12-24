package onedocument_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// Every format says for itself that a formula has no value, or that its value
// is an empty text.
func TestShownFormulasInEveryFormat(t *testing.T) {
	wb := spreadsheet.New()
	s := wb.SheetAt(0)
	s.Cell("B1").SetFormula(`""&A1`)
	if _, err := wb.Recalculate(); err != nil {
		t.Fatal(err)
	}
	// B1 stores an empty text, stale from here on; C1 to E1 have no value.
	s.Cell("A1").SetNumber(7)
	s.Cell("C1").SetFormula("A1*3")
	s.Cell("D1").SetFormula(`"no. "&A1`)
	s.Cell("E1").SetFormula("A1>0")
	dir := t.TempDir()
	source := filepath.Join(dir, "in.xlsx")
	if err := wb.SaveFile(source); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.xlsx", "a.xlsb", "a.xls", "a.ods", "a.xml"} {
		path := source
		if name == "a.xml" {
			// SpreadsheetML 2003 is read, not written.
			path = filepath.Join(dir, name)
			if err := os.WriteFile(path, []byte(xml2003Workbook), 0o600); err != nil {
				t.Fatal(err)
			}
		} else if name != "a.xlsx" {
			path = filepath.Join(dir, name)
			if _, err := onedocument.Convert(source, path); err != nil {
				t.Fatal(name, err)
			}
		}
		out := filepath.Join(dir, name+".csv")
		if _, err := onedocument.Convert(path, out); err != nil {
			t.Fatal(name, err)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(name, err)
		}
		if got := strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff")); got != "7,,21,no. 7,TRUE" {
			t.Errorf("%s: %q", name, got)
		}
		text, err := onedocument.ExtractText(path)
		if err != nil || !strings.Contains(text, "no. 7") {
			t.Errorf("%s: text %q, %v", name, text, err)
		}
	}
}

const xml2003Workbook = `<?xml version="1.0"?>
<?mso-application progid="Excel.Sheet"?>
<Workbook xmlns="urn:schemas-microsoft-com:office:spreadsheet" xmlns:ss="urn:schemas-microsoft-com:office:spreadsheet">
<Worksheet ss:Name="Sheet1"><Table><Row>
<Cell><Data ss:Type="Number">7</Data></Cell>
<Cell ss:Formula="=&quot;x&quot;"><Data ss:Type="String"></Data></Cell>
<Cell ss:Formula="=RC1*3"/>
<Cell ss:Formula="=&quot;no. &quot;&amp;RC1"/>
<Cell ss:Formula="=RC1&gt;0"/>
</Row></Table></Worksheet></Workbook>`
