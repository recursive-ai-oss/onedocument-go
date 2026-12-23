package sheets_test

import (
	"fmt"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/render"
	"recursiveai.org/go/onedocument/render/sheets"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func Example_sheetOptions() {
	w := spreadsheet.New()
	w.Sheet("Sheet1").Cell("A1").SetString("summary")
	notes, _ := w.AddSheet("Notes")
	notes.Cell("A1").SetString("working")

	fonts := layout.NewFonts()
	if err := fonts.Add(testFont("Calibri")); err != nil {
		fmt.Println(err)
		return
	}
	// One sheet, dated by a clock the caller chooses.
	painted, err := sheets.Paint(w, render.WithFonts(fonts), render.WithSheets("Sheet1"),
		render.WithTime(time.Date(2027, 2, 3, 9, 0, 0, 0, time.UTC)))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(len(painted.Pages))
	var svg strings.Builder
	if err := painted.WriteSVG(&svg, 0, render.SVGOptions{Title: "Summary", Language: "en", Precision: 1}); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(strings.Contains(svg.String(), "<title>Summary</title>"))
	// Output:
	// 1
	// true
}
