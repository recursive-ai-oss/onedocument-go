package sheets

import (
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/spreadsheet"
)

const nsMain = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"

// pageSetup is how a sheet prints, with the defaults applied.
type pageSetup struct {
	width, height                                 layout.Length
	left, right, top, bottom, header, footer      layout.Length
	scale                                         int // percent
	fit                                           bool
	fitWidth, fitHeight                           int
	overThenDown, blackAndWhite                   bool
	useFirstNumber                                bool
	firstNumber                                   int
	errors, comments                              string
	rightToLeft                                   bool
	gridlines, headings, centreAcross, centreDown bool
	differentFirst, differentOddEven              bool
	scaleWithDoc, alignWithMargins                bool
	oddHeader, oddFooter, evenHeader, evenFooter  string
	firstHeader, firstFooter                      string
	rowBreaks, columnBreaks                       []int
}

// paperSizes are those of the paperSize attribute (ECMA-376 Part 1,
// 18.3.1.63), portrait, in millimetres or inches.
var paperSizes = map[int]struct {
	w, h float64
	mm   bool
}{
	1: {8.5, 11, false}, 2: {8.5, 11, false}, 3: {11, 17, false}, 4: {17, 11, false}, 5: {8.5, 14, false},
	6: {5.5, 8.5, false}, 7: {7.25, 10.5, false}, 8: {297, 420, true}, 9: {210, 297, true}, 10: {210, 297, true},
	11: {148, 210, true}, 12: {250, 353, true}, 13: {176, 250, true}, 14: {8.5, 13, false}, 15: {215, 275, true},
	16: {10, 14, false}, 17: {11, 17, false}, 18: {8.5, 11, false}, 19: {3.875, 8.875, false},
	20: {4.125, 9.5, false}, 27: {110, 220, true}, 28: {162, 229, true}, 29: {324, 458, true},
	66: {420, 594, true}, 70: {105, 148, true},
}

// maxPaper bounds the side of a page, some 3 metres.
const maxPaper = 120 * 72

// measure reads an ST_PositiveUniversalMeasure in points.
func measure(s string) (float64, bool) {
	if len(s) < 3 {
		return 0, false
	}
	unit := map[string]float64{"mm": 72 / 25.4, "cm": 72 / 2.54, "in": 72, "pt": 1, "pc": 12, "pi": 12}[s[len(s)-2:]]
	v, err := strconv.ParseFloat(s[:len(s)-2], 64)
	if err != nil || unit == 0 || !(v > 0) {
		return 0, false
	}
	return min(v*unit, maxPaper), true
}

func attr(n markup.Node, name string) string {
	v, _ := n.Attr("", name)
	return v
}

func flag(n markup.Node, name string, def bool) bool {
	switch attr(n, name) {
	case "1", "true":
		return true
	case "0", "false":
		return false
	}
	return def
}

func number(n markup.Node, name string, def float64) float64 {
	v, err := strconv.ParseFloat(attr(n, name), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return def
	}
	return v
}

func integer(n markup.Node, name string, def, lo, hi int) int {
	v, err := strconv.Atoi(attr(n, name))
	if err != nil {
		return def
	}
	return max(lo, min(v, hi))
}

func readSetup(root markup.Node, m spreadsheet.PageSetup) pageSetup {
	child := func(name string) markup.Node { return root.Child(nsMain, name) }
	setup, options, hf := child("pageSetup"), child("printOptions"), child("headerFooter")

	p := pageSetup{
		scale: 100, fit: m.FitToPage, fitWidth: max(0, min(m.FitToWidth, 32767)), fitHeight: max(0, min(m.FitToHeight, 32767)),
		overThenDown:  attr(setup, "pageOrder") == "overThenDown",
		blackAndWhite: flag(setup, "blackAndWhite", false), useFirstNumber: flag(setup, "useFirstPageNumber", false),
		firstNumber: integer(setup, "firstPageNumber", 1, -1<<30, 1<<30), errors: attr(setup, "errors"),
		gridlines: flag(options, "gridLines", false), headings: flag(options, "headings", false),
		centreAcross: flag(options, "horizontalCentered", false), centreDown: flag(options, "verticalCentered", false),
		differentFirst: flag(hf, "differentFirst", false), differentOddEven: flag(hf, "differentOddEven", false),
		scaleWithDoc: flag(hf, "scaleWithDoc", true), alignWithMargins: flag(hf, "alignWithMargins", true),
		rowBreaks: m.RowBreaks, columnBreaks: m.ColumnBreaks, comments: attr(setup, "cellComments"),
		rightToLeft: flag(child("sheetViews").Child(nsMain, "sheetView"), "rightToLeft", false),
	}
	if m.ScalePercent > 0 {
		p.scale = max(10, min(m.ScalePercent, 400))
	}
	for name, to := range map[string]*string{"oddHeader": &p.oddHeader, "oddFooter": &p.oddFooter,
		"evenHeader": &p.evenHeader, "evenFooter": &p.evenFooter, "firstHeader": &p.firstHeader, "firstFooter": &p.firstFooter} {
		*to = hf.Child(nsMain, name).Text()
	}

	size := paperSizes[1]
	if v, ok := paperSizes[m.PaperSize]; ok {
		size = v
	}
	w, h := size.w*72, size.h*72
	if size.mm {
		w, h = size.w*72/25.4, size.h*72/25.4
	}
	if v, ok := measure(attr(setup, "paperWidth")); ok {
		if u, ok := measure(attr(setup, "paperHeight")); ok {
			w, h = v, u
		}
	}
	if m.Orientation == "landscape" && w < h {
		w, h = h, w
	}
	p.width, p.height = layout.Pt(w), layout.Pt(h)

	margins := spreadsheet.PageMargins{Left: 0.7, Right: 0.7, Top: 0.75, Bottom: 0.75, Header: 0.3, Footer: 0.3}
	if m.Margins != nil {
		margins = *m.Margins
	}
	inches := func(v float64) layout.Length { return layout.Pt(max(0, min(v, 100)) * 72) }
	p.left, p.right, p.top = inches(margins.Left), inches(margins.Right), inches(margins.Top)
	p.bottom, p.header, p.footer = inches(margins.Bottom), inches(margins.Header), inches(margins.Footer)
	return p
}

// titles reads the rows and columns that repeat on every page from the
// built-in name _xlnm.Print_Titles (ECMA-376 Part 1, 18.2.5). Zero ranges are
// none.
func titles(s *spreadsheet.Sheet) (rows, columns [2]int) {
	d, ok := s.Workbook().LookupName("_xlnm.Print_Titles", s.Name())
	if !ok {
		return
	}
	for part := range strings.SplitSeq(d.Formula, ",") {
		ref := part[strings.LastIndexByte(part, '!')+1:]
		g, err := spreadsheet.ParseRange(ref)
		if err != nil {
			continue
		}
		switch {
		case g.From.Column == 1 && g.To.Column == spreadsheet.MaxColumns:
			rows = [2]int{g.From.Row, g.To.Row}
		case g.From.Row == 1 && g.To.Row == spreadsheet.MaxRows:
			columns = [2]int{g.From.Column, g.To.Column}
		}
	}
	return
}
