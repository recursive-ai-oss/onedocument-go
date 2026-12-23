// Code in this file is the code of the pages and package comments, one
// function a block.

package docs_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/accessibility"
	"recursiveai.org/go/onedocument/biff"
	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/calc/tokens"
	"recursiveai.org/go/onedocument/chart"
	"recursiveai.org/go/onedocument/csv"
	"recursiveai.org/go/onedocument/databind"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docbin"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/equation"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/html"
	"recursiveai.org/go/onedocument/html/htmldoc"
	"recursiveai.org/go/onedocument/html/htmlsheet"
	"recursiveai.org/go/onedocument/html/htmlslides"
	"recursiveai.org/go/onedocument/inspect"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/layout/mathbox"
	"recursiveai.org/go/onedocument/layout/mathbox/mathtable"
	lpages "recursiveai.org/go/onedocument/layout/pages"
	lsheets "recursiveai.org/go/onedocument/layout/sheets"
	lslides "recursiveai.org/go/onedocument/layout/slides"
	"recursiveai.org/go/onedocument/mailmerge"
	"recursiveai.org/go/onedocument/markdown"
	"recursiveai.org/go/onedocument/markdown/mddoc"
	"recursiveai.org/go/onedocument/markdown/mdsheet"
	"recursiveai.org/go/onedocument/markdown/mdslides"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/odf/odp"
	"recursiveai.org/go/onedocument/odf/ods"
	"recursiveai.org/go/onedocument/odf/odt"
	"recursiveai.org/go/onedocument/officeart"
	"recursiveai.org/go/onedocument/officecrypt"
	"recursiveai.org/go/onedocument/ole"
	"recursiveai.org/go/onedocument/ole/propset"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/pptbin"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/redact"
	"recursiveai.org/go/onedocument/render"
	"recursiveai.org/go/onedocument/render/pages"
	"recursiveai.org/go/onedocument/render/shapes"
	"recursiveai.org/go/onedocument/render/sheets"
	"recursiveai.org/go/onedocument/render/slides"
	"recursiveai.org/go/onedocument/rtf"
	"recursiveai.org/go/onedocument/rtf/rtfdoc"
	"recursiveai.org/go/onedocument/rtf/rtfhtml"
	"recursiveai.org/go/onedocument/sign"
	"recursiveai.org/go/onedocument/smartart"
	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/template"
	"recursiveai.org/go/onedocument/textops"
	"recursiveai.org/go/onedocument/vba"
	"recursiveai.org/go/onedocument/xlsb"
	"recursiveai.org/go/onedocument/xml2003/sheetml"
	"recursiveai.org/go/onedocument/xml2003/wordml"
)

// pageDocuments1 is code block 1 of documents.md.
func pageDocuments1() error {
	doc, err := document.OpenFile("report.docx")
	if err != nil {
		return err
	}
	defer doc.Close()
	body, err := doc.Body()
	if err != nil {
		return err
	}
	for p := range body.Paragraphs() {
		label, _ := p.ListLabel() // "1." and the like, "" outside a list
		fmt.Println(p.Format().StyleID, label.Text, p.Text())
	}
	if _, err := doc.Replace(textops.Query{Find: "Draft"}, "Final"); err != nil {
		return err
	}
	if _, err := body.AddTable([][]string{{"Item", "Price"}, {"Tea", "3"}}); err != nil {
		return err
	}
	if err := doc.SaveFile("final.docx"); err != nil {
		return err
	}
	return nil
}

// pageDocuments2 is code block 2 of documents.md.
func pageDocuments2() error {
	doc := document.New()
	body, err := doc.Body()
	if err != nil {
		return err
	}
	p, err := body.AddParagraph("Hello old world")
	if err != nil {
		return err
	}
	track, err := doc.Track("Ann")
	if err != nil {
		return err
	}
	if err := track.ReplaceText(p, 6, 3, "new"); err != nil {
		return err
	}
	revisions, err := doc.Revisions()
	if err != nil {
		return err
	}
	for _, r := range revisions {
		fmt.Println(r.Kind, r.Text(), r.Author)
	}
	if err := doc.AcceptAll(); err != nil {
		return err
	}
	fmt.Println(p.Text())
	return nil
}

// pageDocuments3 is code block 3 of documents.md.
func pageDocuments3() error {
	doc := document.New()
	body, err := doc.Body()
	if err != nil {
		return err
	}
	for range 2 {
		p, err := body.AddParagraph("Figure ")
		if err != nil {
			return err
		}
		if _, err := p.AddField("SEQ Figure", "?"); err != nil {
			return err
		}
	}
	report, err := doc.UpdateFields(document.UpdateOptions{})
	if err != nil {
		return err
	}
	fmt.Println(report.Updated)
	return nil
}

// pageDocuments4 is code block 4 of documents.md.
func pageDocuments4() error {
	doc := document.New()
	body, err := doc.Body()
	if err != nil {
		return err
	}
	p, err := body.AddParagraph("Status: ")
	if err != nil {
		return err
	}
	if _, err := p.AddContentControl(document.ControlDefinition{
		Type: document.DropDownControl,
		Tag:  "status",
		Items: []document.ListItem{
			{Display: "Open", Value: "o"},
			{Display: "Closed", Value: "c"},
		},
	}, "Open"); err != nil {
		return err
	}
	controls, err := doc.ContentControls()
	if err != nil {
		return err
	}
	for _, c := range controls {
		if err := c.Select(1); err != nil {
			return err
		}
		fmt.Println(c.Tag(), c.Text())
	}
	return nil
}

// pageFormats1 is code block 1 of formats.md.
func pageFormats1() error {
	report, err := onedocument.Convert("report.docx", "report.odt")
	if err != nil {
		return err
	}
	for _, loss := range report.Losses() {
		fmt.Println(loss.Code, loss.Kind, loss.Message)
	}
	return nil
}

// pageFormats2 is code block 2 of formats.md.
func pageFormats2() error {
	wb, err := spreadsheet.OpenFile("book.xlsx")
	if err != nil {
		return err
	}
	defer wb.Close()
	var binary bytes.Buffer
	report, err := xlsb.Write(&binary, wb)
	if err != nil {
		return err
	}
	fmt.Println(report.Lossless())
	return nil
}

// pagePresentations1 is code block 1 of presentations.md.
func pagePresentations1() error {
	deck := presentation.New()
	slide, err := deck.AddSlide(deck.Layout("Title and Content"))
	if err != nil {
		return err
	}
	if err := slide.SetTitle("Results"); err != nil {
		return err
	}
	if err := slide.SetNotesText("Thank the team."); err != nil {
		return err
	}
	table, err := slide.AddTable(2, 2, presentation.Rect{X: 838200, Y: 3000000, Width: 4000000, Height: 800000})
	if err != nil {
		return err
	}
	cells, _ := table.Table()
	cells.Cell(0, 0).SetText("Region")
	cells.Cell(0, 1).SetText("Sales")
	if err := deck.SaveFile("results.pptx"); err != nil {
		return err
	}
	return nil
}

// pagePresentations2 is code block 2 of presentations.md.
func pagePresentations2() error {
	deck, err := presentation.OpenFile("deck.pptx")
	if err != nil {
		return err
	}
	defer deck.Close()
	for slide := range deck.Slides() {
		fmt.Println(slide.Index()+1, slide.Title())
		for shape := range slide.Shapes() {
			fmt.Println(shape.Name(), shape.Text())
		}
		fmt.Println(slide.NotesText())
	}
	return nil
}

// pageRendering1 is code block 1 of rendering.md.
func pageRendering1() error {
	fonts := layout.NewFonts()
	if err := fonts.AddDir("fonts"); err != nil {
		return err
	}
	if _, err := onedocument.Convert("report.docx", "report.pdf", onedocument.WithFonts(fonts)); err != nil {
		return err
	}
	return nil
}

// pageRendering2 is code block 2 of rendering.md.
func pageRendering2() error {
	doc, err := document.OpenFile("report.docx")
	if err != nil {
		return err
	}
	defer doc.Close()
	fonts := layout.NewFonts()
	if err := fonts.AddDir("fonts"); err != nil {
		return err
	}
	result, err := pages.Paint(doc, render.WithFonts(fonts))
	if err != nil {
		return err
	}
	for i := range result.Pages {
		out, err := os.Create(fmt.Sprintf("page-%d.png", i+1))
		if err != nil {
			return err
		}
		err = result.WritePNG(out, i, 144)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	}
	fmt.Println(result.Notes) // what was left out or approximated
	return nil
}

// pageRendering3 is code block 3 of rendering.md.
func pageRendering3() error {
	deck, err := presentation.OpenFile("deck.pptx")
	if err != nil {
		return err
	}
	defer deck.Close()
	fonts := layout.NewFonts()
	if err := fonts.AddDir("fonts"); err != nil {
		return err
	}
	result, err := slides.Paint(deck, render.WithFonts(fonts))
	if err != nil {
		return err
	}
	out, err := os.Create("deck.pdf")
	if err != nil {
		return err
	}
	err = result.WritePDF(out, render.PDFOptions{Title: "Quarterly results", Profile: render.PDFUA1})
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return nil
}

// pageSecurity1 is code block 1 of security.md.
func pageSecurity1() error {
	_, err := document.OpenFile("report.docx", document.WithLimits(diag.Limits{
		MaxTotalSize: 64 << 20,
		MaxParts:     2000,
	}))
	if errors.Is(err, diag.ErrLimit) {
		fmt.Println("the file is too large")
	} else if err != nil {
		return err
	}
	return nil
}

// pageSecurity2 is code block 2 of security.md.
func pageSecurity2() error {
	doc, err := document.OpenFile("report.docx")
	if err != nil {
		return err
	}
	defer doc.Close()
	if err := doc.SaveFile("sealed.docx", officecrypt.WithEncryption("correct horse")); err != nil {
		return err
	}
	sealed, err := document.OpenFile("sealed.docx", document.WithPassword("correct horse"))
	if err != nil {
		return err
	}
	defer sealed.Close()
	return nil
}

// pageSecurity3 is code block 3 of security.md.
func pageSecurity3() error {
	if err := sign.SignFile("report.docx", "signed.docx", key, cert, sign.WithXAdES()); err != nil {
		return err
	}
	report, err := sign.VerifyFile("signed.docx", sign.WithRoots(root), sign.WithCRLs(crl))
	if err != nil {
		return err // not signed as a whole by someone under this root
	}
	fmt.Println(report.Signatures[0].Signer.Subject.CommonName)
	return nil
}

// pageSecurity4 is code block 4 of security.md.
func pageSecurity4() error {
	plan := redact.Plan{Matches: []redact.Match{{Literal: "Quillfeather"}}}
	if _, err := redact.RedactFile("memo.docx", "public.docx", plan); err != nil {
		return err
	}
	return nil
}

// pageSecurity5 is code block 5 of security.md.
func pageSecurity5() error {
	found, err := inspect.InspectFile("memo.docx")
	if err != nil {
		return err
	}
	for _, f := range found.Findings {
		fmt.Println(f.Category)
	}
	if _, err := inspect.SanitizeFile("memo.docx", "clean.docx"); err != nil {
		return err
	}
	return nil
}

// pageSpreadsheets1 is code block 1 of spreadsheets.md.
func pageSpreadsheets1() error {
	wb, err := spreadsheet.OpenFile("book.xlsx")
	if err != nil {
		return err
	}
	defer wb.Close()
	sheet := wb.Sheet("Sales")
	if sheet == nil {
		return errors.New("no sheet of that name")
	}
	for c := range sheet.Cells() {
		fmt.Println(c.Address(), c.DisplayText())
	}
	if err := sheet.Err(); err != nil {
		return err
	}
	sheet.Cell("B2").SetNumber(1200)
	if err := wb.SaveFile("book.xlsx"); err != nil {
		return err
	}
	return nil
}

// pageSpreadsheetsFormats is the code of "Number formats" in spreadsheets.md.
func pageSpreadsheetsFormats() error {
	wb := spreadsheet.New()
	sheet := wb.SheetAt(0)
	sheet.Cell("B2").SetNumber(1234.5)
	prices, err := spreadsheet.ParseRange("B2:B100")
	if err != nil {
		return err
	}
	if err := sheet.RestyleRange(prices, func(st *spreadsheet.Style) {
		st.NumberFormat = "#,##0.00"
	}); err != nil {
		return err
	}
	fmt.Println(sheet.Cell("B2").DisplayText()) // 1,234.50
	return nil
}

// pageSpreadsheets2 is code block 2 of spreadsheets.md.
func pageSpreadsheets2() error {
	wb, err := spreadsheet.OpenFile("book.xlsx")
	if err != nil {
		return err
	}
	defer wb.Close()
	rows, err := wb.Sheet("Sales").Stream()
	if err != nil {
		return err
	}
	defer rows.Close()
	for row, err := range rows.Rows() {
		if err != nil {
			return err
		}
		for _, c := range row.Cells {
			fmt.Println(c.Ref(), c.Text(), c.Number)
		}
	}
	return nil
}

// pageSpreadsheets3 is code block 3 of spreadsheets.md.
func pageSpreadsheets3() error {
	err := spreadsheet.WriteStreamFile("large.xlsx", func(sw *spreadsheet.StreamWriter) error {
		sheet, err := sw.NewSheet("Numbers", spreadsheet.SheetOptions{FreezeRows: 1})
		if err != nil {
			return err
		}
		if err := sheet.WriteRow("N", "Square"); err != nil {
			return err
		}
		for n := range 1000 {
			if err := sheet.WriteRow(n, n*n); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return nil
}

// pageSpreadsheets4 is code block 4 of spreadsheets.md.
func pageSpreadsheets4() error {
	type Order struct {
		ID    int     `col:"Order ID"`
		Total float64 `col:",format=#,##0.00"`
	}
	if err := spreadsheet.WriteFile("orders.xlsx", []Order{{7, 1200.5}, {8, 42}}); err != nil {
		return err
	}
	orders, err := spreadsheet.ReadFile[Order]("orders.xlsx")
	if err != nil {
		return err
	}
	fmt.Println(orders)
	return nil
}

// pageSpreadsheets5 is code block 5 of spreadsheets.md.
func pageSpreadsheets5() error {
	wb := spreadsheet.New()
	sheet := wb.SheetAt(0)
	sheet.Cell("A1").SetNumber(1200)
	sheet.Cell("A2").SetNumber(800)
	sheet.Cell("B1").SetFormula("SUM(A1:A2)")
	if _, err := wb.Recalculate(); err != nil {
		return err
	}
	v, _ := sheet.Cell("B1").Number()
	fmt.Println(v)
	return nil
}

// pageSpreadsheets6 is code block 6 of spreadsheets.md.
func pageSpreadsheets6() error {
	wb := spreadsheet.New()
	data := wb.SheetAt(0)
	if err := data.SetName("Data"); err != nil {
		return err
	}
	for i, row := range []struct {
		region string
		sales  float64
	}{{"East", 100}, {"West", 300}, {"East", 200}} {
		data.CellAt(i+2, 1).SetString(row.region)
		data.CellAt(i+2, 2).SetNumber(row.sales)
	}
	data.Cell("A1").SetString("Region")
	data.Cell("B1").SetString("Sales")
	summary, err := wb.AddSheet("Summary")
	if err != nil {
		return err
	}
	_, err = summary.AddPivotTable(spreadsheet.Ref{Row: 1, Column: 1}, spreadsheet.PivotOptions{
		Source: spreadsheet.PivotSource{Sheet: "Data", Range: "A1:B4"},
		PivotLayout: spreadsheet.PivotLayout{
			Rows: []spreadsheet.PivotField{{Name: "Region"}},
			Data: []spreadsheet.PivotData{{Field: "Sales"}},
		},
	})
	if err != nil {
		return err
	}
	fmt.Println(summary.Cell("A2").DisplayText(), summary.Cell("B2").DisplayText())
	return nil
}

// pageTemplates1 is code block 1 of templates.md.
func pageTemplates1() error {
	t, err := template.Open("invoice-template.docx")
	if err != nil {
		return err
	}
	report, err := t.RenderFile("invoice.docx", map[string]any{
		"customer": "Ada",
		"items": []map[string]any{
			{"name": "Pen", "qty": 2, "price": 1.5},
			{"name": "Ink", "qty": 1, "price": 4},
		},
	})
	if err != nil {
		return err
	}
	for _, d := range report.Defects {
		fmt.Println(d.Code, d.Message) // such as a name the data does not have
	}
	return nil
}

// pageTemplates2 is code block 3 of templates.md.
func pageTemplates2() error {
	letter, err := document.OpenFile("letter.docx")
	if err != nil {
		return err
	}
	defer letter.Close()
	people := []map[string]any{{"Name": "Ada"}, {"Name": "Alan"}}
	result, err := mailmerge.Merge(letter, people)
	if err != nil {
		return err
	}
	for i, file := range result.Documents {
		if err := os.WriteFile(fmt.Sprintf("letter-%d.docx", i+1), file, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// pageTemplates3 is code block 2 of templates.md.
func pageTemplates3() error {
	t, err := template.Open("invoice-template.docx")
	if err != nil {
		return err
	}
	var filled bytes.Buffer
	report, err := t.Render(&filled, map[string]any{"customer": "Ada"})
	if err != nil {
		return err
	}
	for _, d := range report.Defects {
		fmt.Println(d.Code, d.Message)
	}
	f, err := onedocument.OpenBytes(filled.Bytes())
	if err != nil {
		return err
	}
	defer f.Close()
	for _, name := range []string{"invoice.docx", "invoice.pdf"} {
		losses, err := f.SaveFile(name)
		if err != nil {
			return err
		}
		for _, l := range losses.Losses() {
			fmt.Println(name, l.Code, l.Message)
		}
	}
	return nil
}

// pageReadme1 is code block 1 of README.md.
func pageReadme1() error {
	losses, err := onedocument.Convert("report.docx", "report.pdf")
	if err != nil {
		return err // nothing was written
	}
	for _, l := range losses.Losses() {
		fmt.Println(l.Kind, l.Code, l.Count, l.Message)
	}

	filled, err := onedocument.RenderTemplate("invoice-template.docx",
		map[string]any{"customer": "Ada"}, "invoice.pdf")
	if err != nil {
		return err
	}
	for _, d := range filled.Defects {
		fmt.Println(d.Severity, d.Code, d.Message)
	}
	return nil
}

// pkgRoot is the code in the documentation of the root package.
func pkgRoot() error {
	f, err := onedocument.Open("report.docx")
	if err != nil {
		return err
	}
	defer f.Close()
	fmt.Println(f.Format(), f.Kind())
	if _, err := f.SaveFile("report.odt"); err != nil {
		return err
	}
	return nil
}

// pkgDocument is the code in the documentation of document.
func pkgDocument() error {
	doc, err := document.OpenFile("report.docx")
	if err != nil {
		return err
	}
	defer doc.Close()
	body, err := doc.Body()
	if err != nil {
		return err
	}
	for p := range body.Paragraphs() {
		fmt.Println(p.Text())
	}
	return nil
}

// pkgSpreadsheet is the code in the documentation of spreadsheet.
func pkgSpreadsheet() error {
	wb, err := spreadsheet.OpenFile("book.xlsx")
	if err != nil {
		return err
	}
	defer wb.Close()
	wb.Sheet("Sales").Cell("B2").SetNumber(1200)
	if _, err := wb.Recalculate(); err != nil {
		return err
	}
	if err := wb.SaveFile("book.xlsx"); err != nil {
		return err
	}
	return nil
}

// pkgPresentation is the code in the documentation of presentation.
func pkgPresentation() error {
	deck, err := presentation.OpenFile("deck.pptx")
	if err != nil {
		return err
	}
	defer deck.Close()
	for slide := range deck.Slides() {
		fmt.Println(slide.Title())
	}
	return nil
}

// pkgTemplate is the code in the documentation of template.
func pkgTemplate() error {
	t, err := template.Open("invoice-template.docx")
	if err != nil {
		return err
	}
	if _, err := t.RenderFile("invoice.docx", map[string]any{"customer": "Ada"}); err != nil {
		return err
	}
	return nil
}

// pkgMailmerge is the code in the documentation of mailmerge.
func pkgMailmerge() error {
	letter, err := document.OpenFile("letter.docx")
	if err != nil {
		return err
	}
	defer letter.Close()
	result, err := mailmerge.Merge(letter, []map[string]any{{"Name": "Ada"}})
	if err != nil {
		return err
	}
	fmt.Println(len(result.Documents))
	return nil
}

// pkgAccessibility is the code in the documentation of accessibility.
func pkgAccessibility() error {
	report, err := accessibility.CheckFile("report.docx")
	if err != nil {
		return err
	}
	for _, f := range report.Findings {
		fmt.Println(f.Severity, f.Rule, f.Message)
	}
	return nil
}

// pkgBiff is the code in the documentation of biff.
func pkgBiff() error {
	wb, report, err := biff.ReadFile("old.xls")
	if err != nil {
		return err
	}
	fmt.Println(report.Losses())
	if err := wb.SaveFile("new.xlsx"); err != nil {
		return err
	}
	return nil
}

// pkgXlsb is the code in the documentation of xlsb.
func pkgXlsb() error {
	wb, _, err := xlsb.ReadFile("book.xlsb")
	if err != nil {
		return err
	}
	defer wb.Close()
	wb.SheetAt(0).Cell("A1").SetString("Updated")
	if _, err := xlsb.WriteFile("updated.xlsb", wb); err != nil {
		return err
	}
	return nil
}

// pkgCsv is the code in the documentation of csv.
func pkgCsv() error {
	wb, _, err := csv.ReadFile("data.csv")
	if err != nil {
		return err
	}
	if _, err := csv.WriteFile("copy.csv", wb); err != nil {
		return err
	}
	return nil
}

// pkgDocbin is the code in the documentation of docbin.
func pkgDocbin() error {
	doc, report, err := docbin.ReadFile("old.doc")
	if err != nil {
		return err
	}
	fmt.Println(report.Losses())
	if err := doc.SaveFile("new.docx"); err != nil {
		return err
	}
	return nil
}

// pkgPptbin is the code in the documentation of pptbin.
func pkgPptbin() error {
	deck, report, err := pptbin.ReadFile("old.ppt")
	if err != nil {
		return err
	}
	fmt.Println(report.Losses())
	if err := deck.SaveFile("new.pptx"); err != nil {
		return err
	}
	return nil
}

// pkgOdt is the code in the documentation of odf/odt.
func pkgOdt() error {
	m, lost, err := odt.ReadFile("in.odt")
	if err != nil {
		return err
	}
	fmt.Println(lost.Losses())
	if _, err := odt.WriteFile("out.odt", m); err != nil {
		return err
	}
	return nil
}

// pkgOds is the code in the documentation of odf/ods.
func pkgOds() error {
	m, lost, err := ods.ReadFile("in.ods")
	if err != nil {
		return err
	}
	fmt.Println(lost.Losses())
	if _, err := ods.WriteFile("out.ods", m); err != nil {
		return err
	}
	return nil
}

// pkgOdp is the code in the documentation of odf/odp.
func pkgOdp() error {
	m, lost, err := odp.ReadFile("in.odp")
	if err != nil {
		return err
	}
	fmt.Println(lost.Losses())
	if _, err := odp.WriteFile("out.odp", m); err != nil {
		return err
	}
	return nil
}

// pkgOdf is the code in the documentation of odf.
func pkgOdf() error {
	pkg, err := odf.OpenFile("in.odt")
	if err != nil {
		return err
	}
	defer pkg.Close()
	if err := pkg.SaveFile("copy.odt"); err != nil {
		return err
	}
	return nil
}

// pkgRtfdoc is the code in the documentation of rtf/rtfdoc.
func pkgRtfdoc() error {
	doc, lost, err := rtfdoc.ReadFile("in.rtf")
	if err != nil {
		return err
	}
	fmt.Println(lost.Losses())
	if _, err := rtfdoc.WriteFile("out.rtf", doc); err != nil {
		return err
	}
	return nil
}

// pkgRtfhtml is the code in the documentation of rtf/rtfhtml.
func pkgRtfhtml() error {
	shown, err := rtfhtml.Convert([]byte(`{\rtf1 Hello}`), rtfhtml.Options{})
	if err != nil {
		return err
	}
	fmt.Println(shown)
	return nil
}

// pkgRtf is the code in the documentation of rtf.
func pkgRtf() error {
	file, err := rtf.Parse([]byte(`{\rtf1 Hello}`))
	if err != nil {
		return err
	}
	fmt.Println(len(file.Bytes()))
	return nil
}

// pkgHtmldoc is the code in the documentation of html/htmldoc.
func pkgHtmldoc() error {
	m, err := document.OpenFile("report.docx")
	if err != nil {
		return err
	}
	defer m.Close()
	lost, err := htmldoc.WriteFile("out.html", m)
	if err != nil {
		return err
	}
	fmt.Println(lost.Losses())
	return nil
}

// pkgHtmlsheet is the code in the documentation of html/htmlsheet.
func pkgHtmlsheet() error {
	m, err := spreadsheet.OpenFile("book.xlsx")
	if err != nil {
		return err
	}
	defer m.Close()
	lost, err := htmlsheet.WriteFile("out.html", m)
	if err != nil {
		return err
	}
	fmt.Println(lost.Losses())
	return nil
}

// pkgHtmlslides is the code in the documentation of html/htmlslides.
func pkgHtmlslides() error {
	m, err := presentation.OpenFile("deck.pptx")
	if err != nil {
		return err
	}
	defer m.Close()
	lost, err := htmlslides.WriteFile("out.html", m)
	if err != nil {
		return err
	}
	fmt.Println(lost.Losses())
	return nil
}

// pkgMddoc is the code in the documentation of markdown/mddoc.
func pkgMddoc() error {
	m, err := document.OpenFile("report.docx")
	if err != nil {
		return err
	}
	defer m.Close()
	lost, err := mddoc.WriteFile("out.md", m)
	if err != nil {
		return err
	}
	fmt.Println(lost.Losses())
	return nil
}

// pkgMdsheet is the code in the documentation of markdown/mdsheet.
func pkgMdsheet() error {
	m, err := spreadsheet.OpenFile("book.xlsx")
	if err != nil {
		return err
	}
	defer m.Close()
	lost, err := mdsheet.WriteFile("out.md", m)
	if err != nil {
		return err
	}
	fmt.Println(lost.Losses())
	return nil
}

// pkgMdslides is the code in the documentation of markdown/mdslides.
func pkgMdslides() error {
	m, err := presentation.OpenFile("deck.pptx")
	if err != nil {
		return err
	}
	defer m.Close()
	lost, err := mdslides.WriteFile("out.md", m)
	if err != nil {
		return err
	}
	fmt.Println(lost.Losses())
	return nil
}

// pkgHtml is the code in the documentation of html.
func pkgHtml() error {
	doc := document.New()
	if _, err := htmldoc.Write(os.Stdout, doc, html.Fragment()); err != nil {
		return err
	}
	return nil
}

// pkgMarkdown is the code in the documentation of markdown.
func pkgMarkdown() error {
	file, err := markdown.Parse([]byte("# Title"))
	if err != nil {
		return err
	}
	fmt.Println(file != nil)
	return nil
}

// pkgWordml is the code in the documentation of xml2003/wordml.
func pkgWordml() error {
	doc, lost, err := wordml.ReadFile("old-word.xml")
	if err != nil {
		return err
	}
	fmt.Println(lost.Losses())
	if err := doc.SaveFile("word.docx"); err != nil {
		return err
	}
	return nil
}

// pkgSheetml is the code in the documentation of xml2003/sheetml.
func pkgSheetml() error {
	wb, lost, err := sheetml.ReadFile("old-excel.xml")
	if err != nil {
		return err
	}
	fmt.Println(lost.Losses())
	if err := wb.SaveFile("excel.xlsx"); err != nil {
		return err
	}
	return nil
}

// pkgOfficecrypt is the code in the documentation of officecrypt.
func pkgOfficecrypt() error {
	plain, err := os.ReadFile("report.docx")
	if err != nil {
		return err
	}
	sealed, err := officecrypt.EncryptBytes(plain, "correct horse")
	if err != nil {
		return err
	}
	opened, err := officecrypt.DecryptBytes(sealed, "correct horse")
	if err != nil {
		return err
	}
	fmt.Println(bytes.Equal(plain, opened))
	return nil
}

// pkgInspect is the code in the documentation of inspect.
func pkgInspect() error {
	found, err := inspect.InspectFile("report.docx")
	if err != nil {
		return err
	}
	fmt.Println(len(found.Findings))
	if _, err := inspect.SanitizeFile("report.docx", "clean.docx"); err != nil {
		return err
	}
	return nil
}

// pkgRedact is the code in the documentation of redact.
func pkgRedact() error {
	plan := redact.Plan{Matches: []redact.Match{{Literal: "Quillfeather"}}}
	if _, err := redact.RedactFile("memo.docx", "public.docx", plan); err != nil {
		return err
	}
	return nil
}

// pkgVba is the code in the documentation of vba.
func pkgVba() error {
	file, err := vba.OpenFile("report.docx")
	if err != nil {
		return err
	}
	if project := file.Project(); project != nil {
		for _, m := range project.Modules {
			fmt.Println(m.Name)
		}
	}
	return nil
}

// pkgOle is the code in the documentation of ole.
func pkgOle() error {
	file, err := ole.OpenFile("old.doc")
	if err != nil {
		return err
	}
	defer file.Close()
	for entry := range file.Entries() {
		fmt.Println(entry.Path)
	}
	return nil
}

// pkgPropset is the code in the documentation of ole/propset.
func pkgPropset() error {
	file, err := ole.OpenFile("old.doc")
	if err != nil {
		return err
	}
	defer file.Close()
	stream, err := file.ReadFile("\x05SummaryInformation")
	if err != nil {
		return err
	}
	read, _, err := propset.Read(stream)
	if err != nil {
		return err
	}
	fmt.Println(len(read.Sets))
	return nil
}

// pkgOpc is the code in the documentation of opc.
func pkgOpc() error {
	pkg, err := opc.OpenFile("report.docx")
	if err != nil {
		return err
	}
	defer pkg.Close()
	for part := range pkg.Parts() {
		fmt.Println(part.Name(), part.ContentType())
	}
	return nil
}

// pkgMarkup is the code in the documentation of markup.
func pkgMarkup() error {
	tree, err := markup.Parse([]byte(`<a x="1"/>`))
	if err != nil {
		return err
	}
	fmt.Println(string(tree.Bytes()))
	return nil
}

// pkgFormat is the code in the documentation of format.
func pkgFormat() error {
	data, err := os.ReadFile("report.docx")
	if err != nil {
		return err
	}
	info, err := format.DetectBytes(data)
	if err != nil {
		return err
	}
	fmt.Println(info.Format)
	return nil
}

// pkgDiag is the code in the documentation of diag.
func pkgDiag() error {
	_, err := document.OpenFile("report.docx", document.WithLimits(diag.Limits{MaxParts: 1}))
	var limit *diag.LimitError
	if errors.As(err, &limit) {
		fmt.Println(limit.Limit, errors.Is(err, diag.ErrLimit))
	}
	return nil
}

// pkgDatabind is the code in the documentation of databind.
func pkgDatabind() error {
	data, err := databind.XML([]byte(`<order><customer>Ada</customer></order>`))
	if err != nil {
		return err
	}
	t, err := template.ParseText("Dear {{ customer }}")
	if err != nil {
		return err
	}
	if _, err := t.Render(os.Stdout, data); err != nil {
		return err
	}
	return nil
}

// pkgTextops is the code in the documentation of textops.
func pkgTextops() error {
	doc := document.New()
	text, err := doc.ExtractText(textops.WithListLabels())
	if err != nil {
		return err
	}
	fmt.Println(text)
	return nil
}

// pkgDocprops is the code in the documentation of docprops.
func pkgDocprops() error {
	pkg, err := opc.OpenFile("report.docx")
	if err != nil {
		return err
	}
	defer pkg.Close()
	props, err := docprops.FromPackage(pkg)
	if err != nil {
		return err
	}
	title, ok := props.Get(docprops.Title)
	fmt.Println(title, ok)
	return nil
}

// pkgDrawing is the code in the documentation of drawing.
func pkgDrawing() error {
	fmt.Println(len(drawing.PresetNames()))
	return nil
}

// pkgEquation is the code in the documentation of equation.
func pkgEquation() error {
	body, err := document.New().Body()
	if err != nil {
		return err
	}
	p, err := body.AddParagraph("")
	if err != nil {
		return err
	}
	eq, err := p.AppendEquation("x=(a+b)/2")
	if err != nil {
		return err
	}
	fmt.Println(eq.Linear())
	return nil
}

// pkgChart is the code in the documentation of chart.
func pkgChart() error {
	pkg, err := opc.OpenFile("report.docx")
	if err != nil {
		return err
	}
	defer pkg.Close()
	charts, err := chart.Find(pkg)
	if err != nil {
		return err
	}
	for _, c := range charts {
		fmt.Println(c.Part.Name(), c.Description)
	}
	return nil
}

// pkgSmartart is the code in the documentation of smartart.
func pkgSmartart() error {
	pkg, err := opc.OpenFile("deck.pptx")
	if err != nil {
		return err
	}
	defer pkg.Close()
	frames, err := smartart.Find(pkg)
	if err != nil {
		return err
	}
	for _, f := range frames {
		fmt.Println(f.Host, f.DataPart)
	}
	return nil
}

// pkgNumfmt is the code in the documentation of numfmt.
func pkgNumfmt() error {
	f, err := numfmt.Parse(`#,##0.00`)
	if err != nil {
		return err
	}
	text, _ := f.FormatNumber(1234.5, numfmt.Options{})
	fmt.Println(text)
	return nil
}

// pkgOfficeart is the code in the documentation of officeart.
func pkgOfficeart() error {
	records, defects, err := officeart.Parse(nil)
	if err != nil {
		return err
	}
	fmt.Println(len(records), len(defects))
	return nil
}

// pkgTokens is the code in the documentation of calc/tokens.
func pkgTokens() error {
	node, err := tokens.Decode([]byte{0x1E, 2, 0, 0x1E, 3, 0, 0x03}, nil, tokens.Context{})
	if err != nil {
		return err
	}
	fmt.Println((&calc.Formula{Root: node}).String())
	return nil
}

// pkgLpages is the code in the documentation of layout/pages.
func pkgLpages() error {
	m, err := document.OpenFile("report.docx")
	if err != nil {
		return err
	}
	defer m.Close()
	result, err := lpages.Layout(m)
	if err != nil {
		return err
	}
	fmt.Println(len(result.Pages))
	return nil
}

// pkgLslides is the code in the documentation of layout/slides.
func pkgLslides() error {
	m, err := presentation.OpenFile("deck.pptx")
	if err != nil {
		return err
	}
	defer m.Close()
	result, err := lslides.Layout(m)
	if err != nil {
		return err
	}
	fmt.Println(len(result.Pages))
	return nil
}

// pkgLsheets is the code in the documentation of layout/sheets.
func pkgLsheets() error {
	m, err := spreadsheet.OpenFile("book.xlsx")
	if err != nil {
		return err
	}
	defer m.Close()
	result, err := lsheets.Layout(m)
	if err != nil {
		return err
	}
	fmt.Println(len(result.Pages))
	return nil
}

// pkgRpages is the code in the documentation of render/pages.
func pkgRpages() error {
	m, err := document.OpenFile("report.docx")
	if err != nil {
		return err
	}
	defer m.Close()
	result, err := pages.Paint(m)
	if err != nil {
		return err
	}
	if err := result.WritePNG(os.Stdout, 0, 96); err != nil {
		return err
	}
	return nil
}

// pkgRslides is the code in the documentation of render/slides.
func pkgRslides() error {
	m, err := presentation.OpenFile("deck.pptx")
	if err != nil {
		return err
	}
	defer m.Close()
	result, err := slides.Paint(m)
	if err != nil {
		return err
	}
	if err := result.WritePNG(os.Stdout, 0, 96); err != nil {
		return err
	}
	return nil
}

// pkgRsheets is the code in the documentation of render/sheets.
func pkgRsheets() error {
	m, err := spreadsheet.OpenFile("book.xlsx")
	if err != nil {
		return err
	}
	defer m.Close()
	result, err := sheets.Paint(m)
	if err != nil {
		return err
	}
	if err := result.WritePNG(os.Stdout, 0, 96); err != nil {
		return err
	}
	return nil
}

// pkgRender is the code in the documentation of render.
func pkgRender() error {
	doc, err := document.OpenFile("report.docx")
	if err != nil {
		return err
	}
	defer doc.Close()
	result, err := pages.Paint(doc)
	if err != nil {
		return err
	}
	if err := result.WritePDF(os.Stdout, render.PDFOptions{}); err != nil {
		return err
	}
	return nil
}

// pkgShapes is the code in the documentation of render/shapes.
func pkgShapes() error {
	object, err := markup.Parse([]byte(`<p:sp xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">` +
		`<p:spPr><a:prstGeom prst="ellipse"/><a:solidFill><a:srgbClr val="FF0000"/></a:solidFill></p:spPr></p:sp>`))
	if err != nil {
		return err
	}
	result, err := shapes.Paint(shapes.Source{}, object.Root(), layout.Pt(100), layout.Pt(50))
	if err != nil {
		return err
	}
	if err := result.WritePNG(os.Stdout, 0, 96); err != nil {
		return err
	}
	return nil
}

// pkgLayout is the code in the documentation of layout.
func pkgLayout() error {
	fonts := layout.NewFonts()
	if err := fonts.AddDir("fonts"); err != nil {
		return err
	}
	shaped, err := fonts.Shape(layout.Paragraph{Spans: []layout.Span{{Text: "Hello"}}})
	if err != nil {
		return err
	}
	fmt.Println(shaped.Widths())
	return nil
}

// pkgMathbox is the code in the documentation of layout/mathbox.
func pkgMathbox() error {
	fonts := layout.NewFonts()
	if err := fonts.AddDir("fonts"); err != nil {
		return err
	}
	box, err := mathbox.Layout(equation.Equation{}, mathbox.Options{Fonts: fonts.MathFonts()})
	if err != nil {
		return err
	}
	fmt.Println(box.Width)
	return nil
}

// pkgMathtable is the code in the documentation of layout/mathbox/mathtable.
func pkgMathtable() error {
	data, err := os.ReadFile("fonts/math.ttf")
	if err != nil {
		return err
	}
	table, err := mathtable.Parse(data)
	if err != nil {
		return err
	}
	fmt.Println(table != nil)
	return nil
}

// pkgSign is the code in the documentation of sign.
func pkgSign() error {
	ca := root
	report, err := sign.VerifyFile("contract.docx", sign.WithRoots(ca), sign.WithCRLs(crl))
	if err != nil {
		return err // not a document signed as a whole by someone you trust
	}
	who := report.Signatures[0].Signer
	fmt.Println(who.Subject.CommonName)
	return nil
}

// pkgCalc is the code in the documentation of calc.
func pkgCalc() error {
	ctx, grid := context.Background(), column{}
	f, err := calc.Parse("=SUM(A1:A3)*2")
	if err != nil {
		return err
	}
	v, err := calc.NewEvaluator(grid).Eval(ctx, f, calc.Cell{Row: 5, Column: 1})
	fmt.Println(v)
	if err != nil {
		return err
	}
	return nil
}

var snippets = []struct {
	name string
	run  func() error
}{
	{"pageCharts1", pageCharts1},
	{"pageCharts2", pageCharts2},
	{"pageCharts3", pageCharts3},
	{"pageDocuments1", pageDocuments1},
	{"pageDocuments2", pageDocuments2},
	{"pageDocuments3", pageDocuments3},
	{"pageDocuments4", pageDocuments4},
	{"pageFormats1", pageFormats1},
	{"pageFormats2", pageFormats2},
	{"pagePresentations1", pagePresentations1},
	{"pagePresentations2", pagePresentations2},
	{"pageRendering1", pageRendering1},
	{"pageRendering2", pageRendering2},
	{"pageRendering3", pageRendering3},
	{"pageSecurity1", pageSecurity1},
	{"pageSecurity2", pageSecurity2},
	{"pageSecurity3", pageSecurity3},
	{"pageSecurity4", pageSecurity4},
	{"pageSecurity5", pageSecurity5},
	{"pageSpreadsheets1", pageSpreadsheets1},
	{"pageSpreadsheetsFormats", pageSpreadsheetsFormats},
	{"pageSpreadsheets2", pageSpreadsheets2},
	{"pageSpreadsheets3", pageSpreadsheets3},
	{"pageSpreadsheets4", pageSpreadsheets4},
	{"pageSpreadsheets5", pageSpreadsheets5},
	{"pageSpreadsheets6", pageSpreadsheets6},
	{"pageTemplates1", pageTemplates1},
	{"pageTemplates2", pageTemplates2},
	{"pageTemplates3", pageTemplates3},
	{"pageReadme1", pageReadme1},
	{"pkgRoot", pkgRoot},
	{"pkgDocument", pkgDocument},
	{"pkgSpreadsheet", pkgSpreadsheet},
	{"pkgPresentation", pkgPresentation},
	{"pkgTemplate", pkgTemplate},
	{"pkgMailmerge", pkgMailmerge},
	{"pkgAccessibility", pkgAccessibility},
	{"pkgBiff", pkgBiff},
	{"pkgXlsb", pkgXlsb},
	{"pkgCsv", pkgCsv},
	{"pkgDocbin", pkgDocbin},
	{"pkgPptbin", pkgPptbin},
	{"pkgOdt", pkgOdt},
	{"pkgOds", pkgOds},
	{"pkgOdp", pkgOdp},
	{"pkgOdf", pkgOdf},
	{"pkgRtfdoc", pkgRtfdoc},
	{"pkgRtfhtml", pkgRtfhtml},
	{"pkgRtf", pkgRtf},
	{"pkgHtmldoc", pkgHtmldoc},
	{"pkgHtmlsheet", pkgHtmlsheet},
	{"pkgHtmlslides", pkgHtmlslides},
	{"pkgMddoc", pkgMddoc},
	{"pkgMdsheet", pkgMdsheet},
	{"pkgMdslides", pkgMdslides},
	{"pkgHtml", pkgHtml},
	{"pkgMarkdown", pkgMarkdown},
	{"pkgWordml", pkgWordml},
	{"pkgSheetml", pkgSheetml},
	{"pkgOfficecrypt", pkgOfficecrypt},
	{"pkgInspect", pkgInspect},
	{"pkgRedact", pkgRedact},
	{"pkgVba", pkgVba},
	{"pkgOle", pkgOle},
	{"pkgPropset", pkgPropset},
	{"pkgOpc", pkgOpc},
	{"pkgMarkup", pkgMarkup},
	{"pkgFormat", pkgFormat},
	{"pkgDiag", pkgDiag},
	{"pkgDatabind", pkgDatabind},
	{"pkgTextops", pkgTextops},
	{"pkgDocprops", pkgDocprops},
	{"pkgDrawing", pkgDrawing},
	{"pkgEquation", pkgEquation},
	{"pkgChart", pkgChart},
	{"pkgSmartart", pkgSmartart},
	{"pkgNumfmt", pkgNumfmt},
	{"pkgOfficeart", pkgOfficeart},
	{"pkgTokens", pkgTokens},
	{"pkgLpages", pkgLpages},
	{"pkgLslides", pkgLslides},
	{"pkgLsheets", pkgLsheets},
	{"pkgRpages", pkgRpages},
	{"pkgRslides", pkgRslides},
	{"pkgRsheets", pkgRsheets},
	{"pkgRender", pkgRender},
	{"pkgShapes", pkgShapes},
	{"pkgLayout", pkgLayout},
	{"pkgMathbox", pkgMathbox},
	{"pkgMathtable", pkgMathtable},
	{"pkgSign", pkgSign},
	{"pkgCalc", pkgCalc},
}

// pageCharts1 is code block 1 of charts.md.
func pageCharts1() error {
	wb := spreadsheet.New()
	s := wb.SheetAt(0)
	for i, row := range []struct {
		region       string
		units, share float64
	}{{"North", 12, 0.31}, {"South", 7, 0.45}, {"East", 15, 0.28}} {
		s.CellAt(i+2, 1).SetString(row.region)
		s.CellAt(i+2, 2).SetNumber(row.units)
		s.CellAt(i+2, 3).SetNumber(row.share)
	}
	s.Cell("B1").SetString("Units")
	s.Cell("C1").SetString("Share")

	// Columns, with a line against a second axis.
	_, err := s.AddChart(s.Cell("E2").Ref(), chart.Spec{
		Title:      "Sales",
		Categories: chart.Ref("A2:A4"),
		Series: []chart.SeriesSpec{
			{NameRef: "B1", Values: chart.Ref("B2:B4")},
			{NameRef: "C1", Values: chart.Ref("C2:C4"), Type: chart.Line, Secondary: true},
		},
		SecondaryYAxis: chart.AxisSpec{FormatCode: drawing.Set("0%")},
	})
	if err != nil {
		return err
	}
	// A chart on a sheet of its own.
	_, err = wb.AddChartSheet("Units", chart.Spec{
		Type:       chart.Bar,
		Categories: chart.Ref("Sheet1!A2:A4"),
		Series:     []chart.SeriesSpec{{Values: chart.Ref("Sheet1!B2:B4")}},
		Labels:     &chart.Labels{},
	})
	if err != nil {
		return err
	}
	return wb.SaveFile("sales.xlsx")
}

// pageCharts2 is code block 2 of charts.md.
func pageCharts2() error {
	spec := chart.Spec{
		Type:       chart.Doughnut,
		Title:      "Where orders come from",
		Categories: chart.Texts("Online", "Shops", "Phone"),
		Series:     []chart.SeriesSpec{{Name: "Share", Values: chart.Numbers(60, 30, 10)}},
		Labels:     &chart.Labels{Percent: true},
	}

	doc := document.New()
	body, err := doc.Body()
	if err != nil {
		return err
	}
	paragraph, err := body.AddParagraph("")
	if err != nil {
		return err
	}
	if _, err := paragraph.AddChart(spec); err != nil {
		return err
	}

	deck := presentation.New()
	slide, err := deck.AddSlide(deck.Layout("Blank"))
	if err != nil {
		return err
	}
	box := presentation.Rect{X: 914400, Y: 914400, Width: 7315200, Height: 4114800}
	if _, err := slide.AddChart(spec, box); err != nil {
		return err
	}
	if err := doc.SaveFile("orders.docx"); err != nil {
		return err
	}
	return deck.SaveFile("orders.pptx")
}

// pageCharts3 is code block 3 of charts.md.
func pageCharts3() error {
	wb, err := spreadsheet.OpenFile("sales.xlsx")
	if err != nil {
		return err
	}
	defer wb.Close()
	charts, err := wb.SheetAt(0).Charts()
	if err != nil {
		return err
	}
	err = charts[0].Edit(func(e *chart.Editor) error {
		if err := e.SetTitle("Sales, first half"); err != nil {
			return err
		}
		if err := e.SetSeries(0, chart.SeriesSpec{Color: drawing.ThemeColorRef("accent6")}); err != nil {
			return err
		}
		if err := e.RemoveSeries(1); err != nil {
			return err
		}
		// A set value of 0 or "" turns a thing off: here the number format,
		// which then follows the cells again.
		return e.SetAxis(chart.YAxis, chart.AxisSpec{Title: drawing.Set("Units"), Max: drawing.Set(20.0),
			FormatCode: drawing.Set("")})
	})
	if err != nil {
		return err
	}
	return wb.SaveFile("sales.xlsx")
}
