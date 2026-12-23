package sheetml

import (
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/xml2003/internal/common"
)

// windowState are the children of x:WorksheetOptions that say where the
// window stood or describe the printer.
var windowState = map[string]bool{"Selected": true, "Panes": true, "ActivePane": true, "TopRowBottomPane": true,
	"LeftColumnRightPane": true, "TopRowVisible": true, "LeftColumnVisible": true, "FrozenNoSplit": true,
	"PageLayoutZoom": true, "NoSummaryRowsBelowDetail": false, "Unsynced": true, "CodeName": true,
	"SplitHorizontal": true, "SplitVertical": true, "FreezePanes": true, "NoOutline": true, "Zoom": true,
	"Visible": true, "DoNotDisplayGridlines": true, "DoNotDisplayHeadings": true, "DisplayFormulas": true,
	"DisplayRightToLeft": true, "TabColorIndex": true, "PageSetup": true, "Print": true, "FitToPage": true,
	"ProtectObjects": true, "ProtectScenarios": true, "EnableSelection": true}

var allowed = map[string]func(*spreadsheet.Protection){
	"AllowFormatCells":      func(p *spreadsheet.Protection) { p.FormatCells = true },
	"AllowSizeCols":         func(p *spreadsheet.Protection) { p.FormatColumns = true },
	"AllowSizeRows":         func(p *spreadsheet.Protection) { p.FormatRows = true },
	"AllowInsertCols":       func(p *spreadsheet.Protection) { p.InsertColumns = true },
	"AllowInsertRows":       func(p *spreadsheet.Protection) { p.InsertRows = true },
	"AllowInsertHyperlinks": func(p *spreadsheet.Protection) { p.InsertHyperlinks = true },
	"AllowDeleteCols":       func(p *spreadsheet.Protection) { p.DeleteColumns = true },
	"AllowDeleteRows":       func(p *spreadsheet.Protection) { p.DeleteRows = true },
	"AllowSort":             func(p *spreadsheet.Protection) { p.Sort = true },
	"AllowFilter":           func(p *spreadsheet.Protection) { p.AutoFilter = true },
	"AllowUsePivotTables":   func(p *spreadsheet.Protection) { p.PivotTables = true },
}

// options applies x:WorksheetOptions and x:PageBreaks.
func (b *book) options(out *spreadsheet.Sheet, s *sheet, options, breaks markup.Node) {
	child := func(name string) markup.Node { return options.Child(nsExcel, name) }
	text := func(n markup.Node, name string) string { return strings.TrimSpace(n.Child(nsExcel, name).Text()) }
	has := func(name string) bool { return !child(name).IsZero() }
	whole := func(n markup.Node, name string, most int) int {
		v, _, ok := common.Int(text(n, name))
		if !ok || v < 0 {
			return 0
		}
		return int(min(v, int64(most)))
	}

	var protection spreadsheet.Protection
	for e := range options.Elements() {
		name := e.LocalName()
		if allow := allowed[name]; allow != nil {
			allow(&protection)
		} else if !windowState[name] && !strings.HasSuffix(name, "Resolution") && name != "ValidPrinterInfo" {
			b.c.Omit(e, "settings", "sheet settings with no counterpart are left out, such as "+common.Shorten(e.QName()))
		}
	}

	view := spreadsheet.View{HideGridLines: has("DoNotDisplayGridlines"), HideHeaders: has("DoNotDisplayHeadings"),
		ShowFormulas: has("DisplayFormulas"), RightToLeft: has("DisplayRightToLeft")}
	if has("FreezePanes") {
		view.FrozenRows = whole(options, "SplitHorizontal", maxRows-1)
		view.FrozenColumns = whole(options, "SplitVertical", maxCols-1)
	} else if has("SplitHorizontal") || has("SplitVertical") {
		b.c.Omit(options, "view", "split panes are left out")
	}
	if z := whole(options, "Zoom", 400); z >= 10 {
		view.ZoomPercent = z
	}
	if i := whole(options, "TabColorIndex", 64); has("TabColorIndex") && i >= 8 {
		view.TabColor = spreadsheet.Indexed(i)
	}
	if view != (spreadsheet.View{}) {
		if err := out.SetView(view); err != nil {
			b.c.Repaired(options, "bad-view", "the view of a sheet cannot be stored")
		}
	}

	visibility := map[string]spreadsheet.Visibility{"SheetHidden": spreadsheet.Hidden,
		"SheetVeryHidden": spreadsheet.VeryHidden}[text(options, "Visible")]
	if visibility != spreadsheet.Visible {
		if err := out.SetVisibility(visibility); err != nil {
			b.c.Repaired(options, "all-hidden", "a workbook needs a visible sheet; one stays visible")
		}
	}

	b.pageSetup(out, options, breaks)

	if v, _ := s.node.Attr(Namespace, "Protected"); v == "1" {
		protection.EditObjects = strings.EqualFold(text(options, "ProtectObjects"), "False")
		protection.EditScenarios = strings.EqualFold(text(options, "ProtectScenarios"), "False")
		switch text(options, "EnableSelection") {
		case "NoSelection":
			protection.NoSelectLocked, protection.NoSelectUnlocked = true, true
		case "UnlockedCells":
			protection.NoSelectLocked = true
		}
		if err := out.Protect("", protection); err != nil {
			b.c.Repaired(s.node, "bad-protection", "the protection of a sheet cannot be stored")
		}
	}
}

func (b *book) pageSetup(out *spreadsheet.Sheet, options, breaks markup.Node) {
	var p spreadsheet.PageSetup
	set := false
	setup, printing := options.Child(nsExcel, "PageSetup"), options.Child(nsExcel, "Print")
	whole := func(n markup.Node, name string, most int) int {
		v, _, ok := common.Int(n.Child(nsExcel, name).Text())
		if !ok || v < 0 {
			return 0
		}
		return int(min(v, int64(most)))
	}
	if !setup.IsZero() {
		set = true
		layout := setup.Child(nsExcel, "Layout")
		p.Orientation = map[string]string{"Portrait": "portrait", "Landscape": "landscape"}[xattr(layout, "Orientation")]
		p.CenterHorizontally, p.CenterVertically = flag(xattr(layout, "CenterHorizontal")), flag(xattr(layout, "CenterVertical"))
		header, footer := setup.Child(nsExcel, "Header"), setup.Child(nsExcel, "Footer")
		p.Header, p.Footer = clip(xattr(header, "Data"), 255), clip(xattr(footer, "Data"), 255)
		margins := spreadsheet.PageMargins{Left: 0.7, Right: 0.7, Top: 0.75, Bottom: 0.75, Header: 0.3, Footer: 0.3}
		given := false
		margin := func(n markup.Node, name string, into *float64) {
			if v, ok := common.Float(xattr(n, name)); ok && v >= 0 && v < 49 {
				*into, given = v, true
			}
		}
		page := setup.Child(nsExcel, "PageMargins")
		margin(page, "Left", &margins.Left)
		margin(page, "Right", &margins.Right)
		margin(page, "Top", &margins.Top)
		margin(page, "Bottom", &margins.Bottom)
		margin(header, "Margin", &margins.Header)
		margin(footer, "Margin", &margins.Footer)
		if given {
			p.Margins = &margins
		}
	}
	p.FitToPage = !options.Child(nsExcel, "FitToPage").IsZero()
	set = set || p.FitToPage
	if !printing.IsZero() {
		set = true
		p.PaperSize = whole(printing, "PaperSizeIndex", 1<<15)
		if v := whole(printing, "Scale", 400); v >= 10 {
			p.ScalePercent = v
		}
		p.PrintGridLines = !printing.Child(nsExcel, "Gridlines").IsZero()
		p.PrintHeadings = !printing.Child(nsExcel, "RowColHeadings").IsZero()
		if p.FitToPage {
			p.FitToWidth, p.FitToHeight = 1, 1
			if !printing.Child(nsExcel, "FitWidth").IsZero() {
				p.FitToWidth = whole(printing, "FitWidth", 32767)
			}
			if !printing.Child(nsExcel, "FitHeight").IsZero() {
				p.FitToHeight = whole(printing, "FitHeight", 32767)
			}
		}
	}
	list := func(group, item, index string, most int) []int {
		var out []int
		last := 0
		for e := range breaks.Child(nsExcel, group).Elements() {
			if v := whole(e, index, most-1); e.Is(nsExcel, item) && v > last && len(out) < 1026 {
				out, last, set = append(out, v), v, true
			}
		}
		return out
	}
	p.RowBreaks = list("RowBreaks", "RowBreak", "Row", maxRows)
	p.ColumnBreaks = list("ColBreaks", "ColBreak", "Column", maxCols)
	if set {
		if err := out.SetPageSetup(p); err != nil {
			b.c.Repaired(options, "bad-page-setup", "the page setup of a sheet cannot be stored")
		}
	}
}
