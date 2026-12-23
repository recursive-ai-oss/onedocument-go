// Command report fills the Word template invoice.docx with the lines of the
// order in order.xlsx, and writes the invoice as a Word file and as a PDF.
// Run it in its directory:
//
//	go run .
//
// The PDF is painted with the fonts installed on the machine; the template
// names Liberation Sans and Liberation Serif. The input files are made by
// ./maketemplate, and "go test -update" writes the picture of the first page,
// docs/img/report.png.
package main

import (
	"log"
	"time"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/spreadsheet"
)

type line struct {
	Item     string
	Quantity int
	Price    float64
}

func main() {
	if err := run("invoice.docx", "order.xlsx", "report"); err != nil {
		log.Fatal(err)
	}
}

func run(template, order, out string) error {
	lines, err := spreadsheet.ReadFile[line](order)
	if err != nil {
		return err
	}
	data := map[string]any{"number": "Q-2026-0147", "date": time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC),
		"customer": "Marrowby Primary School", "address": "4 Orchard Row, Marrowby MB3 7XY", "lines": lines}
	for _, name := range []string{out + ".docx", out + ".pdf"} {
		if _, err := onedocument.RenderTemplate(template, data, name); err != nil {
			return err
		}
	}
	return nil
}
