// The short examples that introduce the library, each as it is shown, and a test
// that runs them.

package docs_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/textops"
)

func convertToPDF() error {
	_, err := onedocument.Convert("invoice.docx", "invoice.pdf")
	return err
}

type orderLine struct {
	Item     string
	Quantity int
	Price    float64
}

func readRows() error {
	lines, err := spreadsheet.ReadFile[orderLine]("order.xlsx")
	if err != nil {
		return err
	}
	for _, l := range lines {
		fmt.Println(l.Item, l.Quantity, l.Price)
	}
	return nil
}

func editAndRecalculate() error {
	wb, err := spreadsheet.OpenFile("sales.xlsx")
	if err != nil {
		return err
	}
	defer wb.Close()
	sales := wb.Sheet("Sales") // nil when there is no such sheet
	if err := sales.Cell("B2").SetNumber(1200); err != nil {
		return err
	}
	if _, err := wb.Recalculate(); err != nil {
		return err
	}
	fmt.Println(sales.Cell("B4").Value().Number)
	return wb.SaveFile("sales.xlsx")
}

func fillTemplate() error {
	data := map[string]any{"customer": "Ada", "items": []map[string]any{
		{"name": "Pen", "qty": 2, "price": 1.5},
		{"name": "Ink", "qty": 1, "price": 4.0},
	}}
	_, err := onedocument.RenderTemplate("template.docx", data, "filled.pdf")
	return err
}

func editWordFile() error {
	doc, err := document.OpenFile("contract.docx")
	if err != nil {
		return err
	}
	defer doc.Close()
	if _, err := doc.Replace(textops.Query{Find: "Acme Ltd"}, "Example Ltd"); err != nil {
		return err
	}
	// Everything that was not edited is written back as it was read.
	return doc.SaveFile("contract.docx")
}

func TestFrontPage(t *testing.T) {
	example, err := filepath.Abs(filepath.Join("..", "examples", "report"))
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"invoice.docx", "order.xlsx"} {
		data, err := os.ReadFile(filepath.Join(example, name))
		check(err)
		check(os.WriteFile(name, data, 0o600))
	}
	paragraphs := func(path string, texts ...string) {
		d := document.New()
		body, err := d.Body()
		check(err)
		for _, text := range texts {
			_, err := body.AddParagraph(text)
			check(err)
		}
		check(d.SaveFile(path))
	}
	paragraphs("template.docx", "Dear {{ customer }},", "{% for i in items %}", "{{ i.name }}", "{% endfor %}", `Total {{ SUM(items.qty * items.price) }}`)
	paragraphs("contract.docx", "Between Acme Ltd and you.")
	wb := spreadsheet.New()
	sheet := wb.SheetAt(0)
	check(sheet.SetName("Sales"))
	check(sheet.Cell("B2").SetNumber(1))
	check(sheet.Cell("B3").SetNumber(34))
	check(sheet.Cell("B4").SetFormula("SUM(B2:B3)"))
	check(wb.SaveFile("sales.xlsx"))

	check(readRows())
	check(editAndRecalculate())
	check(editWordFile())
	for _, run := range []func() error{convertToPDF, fillTemplate} {
		if err := run(); err != nil {
			if errors.Is(err, diag.ErrUnsupported) {
				t.Skip("no fonts on this machine to lay out pages with:", err)
			}
			t.Fatal(err)
		}
	}

	saved, err := spreadsheet.OpenFile("sales.xlsx")
	check(err)
	defer saved.Close()
	if got := saved.Sheet("Sales").Cell("B4").Value().Number; got != 1234 {
		t.Errorf("the saved total is %v", got)
	}
	for path, want := range map[string]string{"contract.docx": "Example Ltd", "filled.pdf": "%PDF", "invoice.pdf": "%PDF"} {
		got := ""
		if strings.HasSuffix(path, ".docx") {
			var b strings.Builder
			d, err := document.OpenFile(path)
			check(err)
			check(d.WriteText(&b))
			check(d.Close())
			got = b.String()
		} else {
			data, err := os.ReadFile(path)
			check(err)
			got = string(data)
		}
		if !strings.Contains(got, want) {
			t.Errorf("%s does not hold %q", path, want)
		}
	}
}
