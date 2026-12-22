package accessibility_test

import (
	"fmt"
	"os"
	"path/filepath"

	"recursiveai.org/go/onedocument/accessibility"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func ExampleCheckDocument() {
	d := document.New()
	body, _ := d.Body()
	body.AddTable([][]string{{"Region", "Sales"}, {"North", "3"}})

	report, err := accessibility.CheckDocument(d, accessibility.Except(accessibility.DocumentLanguage))
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, f := range report.Findings {
		fmt.Printf("%s %s: %s (%s)\n", f.Severity, f.Rule, f.Message, f.Location)
	}
	// Output:
	// tip document.title: the file has no title (the file)
	// error table.header-row: the table has no header row (table 1)
}

func ExampleFinding_Apply() {
	d := document.New()
	body, _ := d.Body()
	body.AddTable([][]string{{"Region", "Sales"}, {"North", "3"}})

	report, _ := accessibility.CheckDocument(d)
	for _, f := range report.Findings {
		for _, kind := range f.Fixes() {
			switch kind {
			case accessibility.FixHeaderRow:
				f.Apply(accessibility.SetHeaderRow())
			case accessibility.FixTitle:
				// The words are the caller's.
				f.Apply(accessibility.SetTitle("Sales by region"))
			case accessibility.FixLanguage:
				f.Apply(accessibility.SetLanguage("en-GB"))
			}
		}
	}
	report, _ = accessibility.CheckDocument(d)
	fmt.Println(len(report.Findings), "findings left")
	// Output:
	// 0 findings left
}

func ExampleContrastRatio() {
	ratio := accessibility.ContrastRatio(0x777777, 0xFFFFFF)
	fmt.Printf("%.2f %v %v\n", ratio,
		accessibility.ContrastPasses(ratio, 11, false), accessibility.ContrastPasses(ratio, 18, false))
	// Output:
	// 4.48 false true
}

func ExampleRules() {
	for _, r := range accessibility.Rules()[:2] {
		fmt.Println(r.Rule, r.Severity, r.Kinds)
	}
	// Output:
	// alt-text.missing error [word spreadsheet presentation]
	// alt-text.file-name error [word spreadsheet presentation]
}

func ExampleCheckWorkbook() {
	w := spreadsheet.New()
	w.SheetAt(0).Cell("A1").SetString("Total")

	report, _ := accessibility.CheckWorkbook(w, accessibility.Except(accessibility.DocumentTitle))
	for _, f := range report.Findings {
		fmt.Println(f.Rule, f.Location)
		// A new name is the caller's to choose.
		f.Apply(accessibility.SetName("Totals"))
	}
	fmt.Println(w.SheetAt(0).Name())
	// Output:
	// sheet.default-name sheet "Sheet1"
	// Totals
}

func ExampleCheckPresentation() {
	p, _ := presentation.New()
	for m := range p.Masters() {
		for l := range m.Layouts() {
			p.AddSlide(l)
			break
		}
	}
	report, _ := accessibility.CheckPresentation(p, accessibility.Only(accessibility.SlideTitleMissing))
	for _, f := range report.Findings {
		fmt.Println(f.Message, "on", f.Location)
	}
	// Output:
	// the slide has no title on slide 1
}

func ExampleCheckFile() {
	dir, _ := os.MkdirTemp("", "accessibility")
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "notes.docx")
	if err := document.New().SaveFile(path); err != nil {
		fmt.Println(err)
		return
	}
	report, err := accessibility.CheckFile(path, accessibility.Only(accessibility.DocumentTitle))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(report.Findings[0].Message)
	// Output:
	// the file has no title
}
