package xlsb

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/calc/tokens"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/numfmt"
)

func dateSerial(text string, system numfmt.DateSystem) (float64, bool) {
	text = strings.TrimSuffix(text, "Z")
	for _, layout := range [...]string{"2006-01-02T15:04:05.999999999", "2006-01-02T15:04", "2006-01-02"} {
		if t, err := time.Parse(layout, text); err == nil {
			return system.SerialDateTime(numfmt.DateTime{Year: t.Year(), Month: t.Month(), Day: t.Day(), Hour: t.Hour(),
				Minute: t.Minute(), Second: t.Second(), Millisecond: t.Nanosecond() / 1e6})
		}
	}
	return 0, false
}

func (e *exporter) sheetProperties(r *records, n markup.Node) {
	outline, setup := child(n, "outlinePr"), child(n, "pageSetUpPr")
	bits := 0x08 | 0x20000
	for _, f := range [...]struct {
		n    markup.Node
		name string
		def  bool
		mask int
	}{{setup, "autoPageBreaks", true, 0x01}, {outline, "applyStyles", false, 0x20}, {outline, "summaryBelow", true, 0x40},
		{outline, "summaryRight", true, 0x80}, {setup, "fitToPage", false, 0x100}, {outline, "showOutlineSymbols", true, 0x400},
		{n, "syncHorizontal", false, 0x1000}, {n, "syncVertical", false, 0x2000}, {n, "transitionEvaluation", false, 0x4000},
		{n, "transitionEntry", false, 0x8000}, {n, "filterMode", false, 0x10000}} {
		if attrBool(f.n, f.name, f.def) {
			bits |= f.mask
		}
	}
	var b body
	b.u16(bits)
	b.u8(bits >> 16)
	tab := child(n, "tabColor")
	if tab.IsZero() {
		// The automatic colour.
		b = append(b, 0x01, 0x40, 0, 0, 0, 0, 0, 0xFF)
	} else {
		b.color(tab)
	}
	b.u32(0xFFFFFFFF, 0xFFFFFFFF)
	b.wide(attr(n, "codeName"))
	r.put(rtWsProp, b)
}

func sheetViews(r *records, n markup.Node) {
	views := children(n, "sheetView")
	if len(views) == 0 {
		return
	}
	r.add(rtBeginWsViews)
	cell := func(name string) (int, int) {
		if at, ok := parseRFX(name); ok {
			return at.r1, at.c1
		}
		return 0, 0
	}
	for _, v := range views {
		flags := 0
		for _, f := range [...]struct {
			name string
			def  bool
			mask int
		}{{"windowProtection", false, 1}, {"showFormulas", false, 2}, {"showGridLines", true, 4}, {"showRowColHeaders", true, 8},
			{"showZeros", true, 0x10}, {"rightToLeft", false, 0x20}, {"tabSelected", false, 0x40}, {"showRuler", true, 0x80},
			{"showOutlineSymbols", true, 0x100}, {"defaultGridColor", true, 0x200}, {"showWhiteSpace", true, 0x400}} {
			if attrBool(v, f.name, f.def) {
				flags |= f.mask
			}
		}
		top, left := cell(attr(v, "topLeftCell"))
		var b body
		b.u16(flags)
		b.u32(numberOf([]string{"normal", "pageBreakPreview", "pageLayout"}, attr(v, "view"), 0), top, left)
		b.u8(attrInt(v, "colorId", 64), 0)
		b.u16(0, attrInt(v, "zoomScale", 100), attrInt(v, "zoomScaleNormal", 0), attrInt(v, "zoomScaleSheetLayoutView", 0),
			attrInt(v, "zoomScalePageLayoutView", 0))
		b.u32(attrInt(v, "workbookViewId", 0))
		r.put(rtBeginWsView, b)
		if p := child(v, "pane"); !p.IsZero() {
			top, left := cell(attr(p, "topLeftCell"))
			var b body
			b.f64(attrFloat(p, "xSplit", 0), attrFloat(p, "ySplit", 0))
			b.u32(top, left, numberOf(paneNames, attr(p, "activePane"), 3))
			b.u8(numberOf([]string{"split", "frozenSplit", "frozen"}, attr(p, "state"), 0))
			r.put(rtPane, b)
		}
		for _, s := range children(v, "selection") {
			row, col := cell(attr(s, "activeCell"))
			sqref := attr(s, "sqref")
			if sqref == "" {
				sqref = cellName(row, col)
			}
			var b body
			b.u32(numberOf(paneNames, attr(s, "pane"), 3), row, col, attrInt(s, "activeCellId", 0))
			b.sqref(sqref)
			r.put(rtSel, b)
		}
		r.add(rtEndWsView)
	}
	r.add(rtEndWsViews)
}

func parseSqref(s string) []rfx {
	var out []rfx
	for _, part := range strings.Fields(s) {
		if r, ok := parseRFX(part); ok {
			out = append(out, r)
		}
	}
	return out
}

func (b *body) sqref(s string) {
	ranges := parseSqref(s)
	b.u32(len(ranges))
	for _, r := range ranges {
		b.rfx(r)
	}
}

func (e *exporter) sheetProtection(r *records, sheet string, n markup.Node) {
	if n.IsZero() {
		return
	}
	if attr(n, "hashValue") != "" {
		e.lose("xlsb.protection-hash", sheet, "", "the sheet's hashed password is not written")
	}
	var b body
	b.u16(hashOf(n, "password"))
	b.flag32(attrBool(n, "sheet", false))
	for _, a := range sheetActions {
		b.flag32(!attrBool(n, a.name, a.forbidden))
	}
	r.put(rtSheetProtection, b)
}

func (e *exporter) autoFilter(n markup.Node, sheet string) records {
	var r records
	if n.IsZero() {
		return nil
	}
	ref, ok := parseRFX(attr(n, "ref"))
	if !ok {
		return nil
	}
	lose := func(what string) { e.lose("xlsb.filter", sheet, "", what+" is not written") }
	var b body
	b.rfx(ref)
	r.put(rtBeginAFilter, b)
	for c := range n.Elements() {
		if !c.Is(nsMain, "filterColumn") {
			lose("the filter's " + c.LocalName())
			continue
		}
		var b body
		b.u32(attrInt(c, "colId", 0))
		flags := 0
		if attrBool(c, "hiddenButton", false) {
			flags |= 1
		}
		if !attrBool(c, "showButton", true) {
			flags = flags&^2 | 4
		}
		b.u16(flags)
		r.put(rtBeginFltColumn, b)
		for f := range c.Elements() {
			switch f.LocalName() {
			case "filters":
				var b body
				b.flag32(attrBool(f, "blank", false))
				b.u32(0)
				r.put(rtBeginFilters, b)
				for x := range f.Elements() {
					if !x.Is(nsMain, "filter") {
						lose("a date filter")
						continue
					}
					var b body
					b.wide(unescape(attr(x, "val")))
					r.put(rtFilter, b)
				}
				r.add(rtEndFilters)
			case "customFilters":
				var b body
				b.flag32(!attrBool(f, "and", false))
				r.put(rtBeginCustomFlts, b)
				for _, x := range children(f, "customFilter") {
					op := attr(x, "operator")
					if op == "" {
						op = "equal"
					}
					var b body
					text := unescape(attr(x, "val"))
					if v, err := strconv.ParseFloat(text, 64); err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
						b.u8(4, numberOf(filterOps, op, 2))
						b.f64(v)
					} else {
						b.u8(6, numberOf(filterOps, op, 2))
						b.u32(0, 0)
						b.wide(text)
					}
					r.put(rtCustomFilter, b)
				}
				r.add(rtEndCustomFlts)
			case "top10":
				var b body
				flags := 0
				if attrBool(f, "top", true) {
					flags |= 1
				}
				if attrBool(f, "percent", false) {
					flags |= 2
				}
				b.u8(flags)
				b.f64(attrFloat(f, "val", 10), attrFloat(f, "filterVal", 0))
				r.put(rtTop10Filter, b)
			default:
				lose("a " + f.LocalName())
			}
		}
		r.add(rtEndFltColumn)
	}
	r.add(rtEndAFilter)
	return r
}

// ruleFormula encodes a formula of a conditional format or validation, which
// reads as it does in the first cell of its ranges.
func (e *exporter) ruleFormula(text string, at rfx) ([]byte, []byte, error) {
	return e.tokens(unescape(text), tokens.RuleUse, at.r1, at.c1)
}

func (e *exporter) conditionalFormat(r *records, sheet string, n markup.Node) {
	ranges := parseSqref(attr(n, "sqref"))
	if len(ranges) == 0 {
		return
	}
	rules := children(n, "cfRule")
	var list records
	count := 0
	for _, rule := range rules {
		if one := e.cfRule(sheet, rule, ranges[0]); one != nil {
			list = append(list, one...)
			count++
		}
	}
	if count == 0 {
		return
	}
	var b body
	b.u32(count)
	b.flag32(attrBool(n, "pivot", false))
	b.sqref(attr(n, "sqref"))
	r.put(rtBeginCF, b)
	*r = append(*r, list...)
	r.add(rtEndCF)
}

func (e *exporter) cfRule(sheet string, rule markup.Node, at rfx) records {
	kind := attr(rule, "type")
	shape, template, parameter, flags := 2, 1, 0, 0
	switch kind {
	case "cellIs":
		shape, template, parameter = 1, 0, numberOf(cfOperators, attr(rule, "operator"), 3)
	case "expression":
	case "colorScale":
		shape, template = 3, 2
	case "dataBar":
		shape, template = 4, 3
	case "iconSet":
		shape, template = 6, 4
	case "top10":
		shape, template, parameter = 5, 5, attrInt(rule, "rank", 10)
		if attrBool(rule, "bottom", false) {
			flags |= 8
		}
		if attrBool(rule, "percent", false) {
			flags |= 16
		}
	case "uniqueValues":
		template = 7
	case "duplicateValues":
		template = 0x1B
	case "containsText", "notContainsText", "beginsWith", "endsWith":
		template, parameter = 8, slices.Index(textRules, kind)
	case "containsBlanks", "notContainsBlanks", "containsErrors", "notContainsErrors":
		template = 9 + slices.Index([]string{"containsBlanks", "notContainsBlanks", "containsErrors", "notContainsErrors"}, kind)
	case "timePeriod":
		for _, t := range cfTimePeriods {
			if t.name == attr(rule, "timePeriod") {
				template, parameter = t.template, t.parameter
			}
		}
	case "aboveAverage":
		above, equal := attrBool(rule, "aboveAverage", true), attrBool(rule, "equalAverage", false)
		switch {
		case above && !equal:
			template = 0x19
		case !above && !equal:
			template = 0x1A
		case above:
			template = 0x1D
		default:
			template = 0x1E
		}
		if above {
			flags |= 4
		}
		parameter = attrInt(rule, "stdDev", 0)
	default:
		e.lose("xlsb.conditional-format", sheet, "", "a conditional format of an unknown type is not written")
		return nil
	}
	if attrBool(rule, "stopIfTrue", false) {
		flags |= 2
	}
	if !child(rule, "extLst").IsZero() {
		e.lose("xlsb.extension", sheet, "", "the extension of a conditional format is not written")
	}
	var sizes [3]int
	var formulas body
	for i, f := range children(rule, "formula") {
		if i >= 3 {
			break
		}
		rgce, extra, err := e.ruleFormula(f.Text(), at)
		if err != nil {
			e.lose("xlsb.formula", sheet, "", "a conditional format is not written: "+err.Error())
			return nil
		}
		sizes[i] = len(rgce)
		formulas.parsed(rgce, extra)
	}
	var r records
	var b body
	b.u32(shape, template, attrInt(rule, "dxfId", 0xFFFFFFFF), attrInt(rule, "priority", 1), parameter, 0, 0)
	b.u16(flags)
	b.u32(sizes[0], sizes[1], sizes[2])
	b.nullable(unescape(attr(rule, "text")))
	r.put(rtBeginCFRule, append(b, formulas...))

	cfvo := func(n markup.Node, icons bool) {
		var b body
		typ := numberOf(cfvoTypes, attr(n, "type"), 1)
		number := 0.0
		var rgce, extra []byte
		if v := attr(n, "val"); v != "" {
			if x, err := strconv.ParseFloat(v, 64); err == nil {
				number = x
			} else if rgce, extra, err = e.ruleFormula(v, at); err != nil {
				e.lose("xlsb.formula", sheet, "", "a threshold is not written: "+err.Error())
			}
		}
		b.u32(typ)
		b.f64(number)
		b.flag32(icons, attrBool(n, "gte", true))
		b.u32(len(rgce))
		if len(rgce) > 0 {
			b.parsed(rgce, extra)
		}
		r.put(rtCFVO, b)
	}
	color := func(n markup.Node) {
		var b body
		b.color(n)
		r.put(rtColor, b)
	}
	if s := child(rule, "colorScale"); !s.IsZero() {
		r.add(rtBeginColorScale)
		for _, n := range children(s, "cfvo") {
			cfvo(n, false)
		}
		for _, n := range children(s, "color") {
			color(n)
		}
		r.add(rtEndColorScale)
	}
	if s := child(rule, "dataBar"); !s.IsZero() {
		var b body
		b.u8(attrInt(s, "minLength", 10), attrInt(s, "maxLength", 90))
		if attrBool(s, "showValue", true) {
			b.u8(1)
		} else {
			b.u8(0)
		}
		r.put(rtBeginDatabar, b)
		for _, n := range children(s, "cfvo") {
			cfvo(n, false)
		}
		color(child(s, "color"))
		r.add(rtEndDatabar)
	}
	if s := child(rule, "iconSet"); !s.IsZero() {
		var b body
		bits := 0
		if !attrBool(s, "showValue", true) {
			bits |= 2
		}
		if attrBool(s, "reverse", false) {
			bits |= 4
		}
		b.u32(numberOf(iconSets, attr(s, "iconSet"), 3))
		b.u16(bits)
		r.put(rtBeginIconSet, b)
		for _, n := range children(s, "cfvo") {
			cfvo(n, true)
		}
		r.add(rtEndIconSet)
	}
	r.add(rtEndCFRule)
	return r
}

func (e *exporter) validations(r *records, sheet string, n markup.Node) {
	var list []body
	for _, v := range children(n, "dataValidation") {
		sqref := attr(v, "sqref")
		ranges := parseSqref(sqref)
		if len(ranges) == 0 {
			continue
		}
		flags := numberOf(dvTypes, attr(v, "type"), 0) | numberOf(errorStyles, attr(v, "errorStyle"), 0)<<4 |
			max(0, numberOf(imeModes, attr(v, "imeMode"), 0))<<10 | numberOf(dvOperators, attr(v, "operator"), 0)<<20
		for _, f := range [...]struct {
			name string
			mask int
		}{{"allowBlank", 0x100}, {"showDropDown", 0x200}, {"showInputMessage", 0x40000}, {"showErrorMessage", 0x80000}} {
			if attrBool(v, f.name, false) {
				flags |= f.mask
			}
		}
		var formulas body
		failed := false
		for _, name := range [...]string{"formula1", "formula2"} {
			f := child(v, name)
			if f.IsZero() || f.Text() == "" {
				formulas.u32(0, 0)
				continue
			}
			if name == "formula1" && attr(v, "type") == "list" && strings.HasPrefix(f.Text(), `"`) {
				flags |= 0x80
			}
			rgce, extra, err := e.ruleFormula(f.Text(), ranges[0])
			if err != nil {
				e.lose("xlsb.formula", sheet, "", "a validation is not written: "+err.Error())
				failed = true
				break
			}
			formulas.parsed(rgce, extra)
		}
		if failed {
			continue
		}
		var b body
		b.u32(flags)
		b.sqref(sqref)
		for _, name := range [...]string{"errorTitle", "error", "promptTitle", "prompt"} {
			b.nullable(unescape(attr(v, name)))
		}
		list = append(list, append(b, formulas...))
	}
	if len(list) == 0 {
		return
	}
	var b body
	b.u16(0)
	b.u32(0, 0, 0, len(list))
	r.put(rtBeginDVals, b)
	for _, item := range list {
		r.put(rtDVal, item)
	}
	r.add(rtEndDVals)
}

func pageRecords(r *records, root markup.Node) {
	if o := child(root, "printOptions"); !o.IsZero() {
		bits := 0
		for i, name := range [...]string{"horizontalCentered", "verticalCentered", "headings", "gridLines"} {
			if attrBool(o, name, false) {
				bits |= 1 << i
			}
		}
		var b body
		b.u16(bits)
		r.put(rtPrintOptions, b)
	}
	if m := child(root, "pageMargins"); !m.IsZero() {
		r.put(rtMargins, margins(m))
	}
	if p := child(root, "pageSetup"); !p.IsZero() {
		bits := 0
		switch attr(p, "orientation") {
		case "landscape":
			bits = 2
		case "portrait":
		default:
			bits = 0x40
		}
		if attr(p, "pageOrder") == "overThenDown" {
			bits |= 1
		}
		if attrBool(p, "blackAndWhite", false) {
			bits |= 8
		}
		if attrBool(p, "draft", false) {
			bits |= 0x10
		}
		switch attr(p, "cellComments") {
		case "asDisplayed":
			bits |= 0x20
		case "atEnd":
			bits |= 0x120
		}
		if attrBool(p, "useFirstPageNumber", false) {
			bits |= 0x80
		}
		bits |= numberOf([]string{"displayed", "blank", "dash", "NA"}, attr(p, "errors"), 0) << 9
		var b body
		b.u32(attrInt(p, "paperSize", 1), attrInt(p, "scale", 100), attrInt(p, "horizontalDpi", 600),
			attrInt(p, "verticalDpi", 600), attrInt(p, "copies", 1), attrInt(p, "firstPageNumber", 1),
			attrInt(p, "fitToWidth", 1), attrInt(p, "fitToHeight", 1))
		b.u16(bits)
		b.nullable(relID(p))
		r.put(rtPageSetup, b)
	}
	if h := child(root, "headerFooter"); !h.IsZero() {
		bits := 0
		for i, f := range [...]struct {
			name string
			def  bool
		}{{"differentOddEven", false}, {"differentFirst", false}, {"scaleWithDoc", true}, {"alignWithMargins", true}} {
			if attrBool(h, f.name, f.def) {
				bits |= 1 << i
			}
		}
		var b body
		b.u16(bits)
		for _, name := range headerNames {
			text := ""
			if c := child(h, name); !c.IsZero() {
				text = unescape(c.Text())
			}
			b.nullable(text)
		}
		r.put(rtBeginHeadFoot, b)
		r.add(rtEndHeadFoot)
	}
	for _, k := range [...]struct {
		name       string
		begin, end int
	}{{"rowBreaks", rtBeginRwBrk, rtEndRwBrk}, {"colBreaks", rtBeginColBrk, rtEndColBrk}} {
		breaks := children(child(root, k.name), "brk")
		if len(breaks) == 0 {
			continue
		}
		manual := 0
		for _, n := range breaks {
			if attrBool(n, "man", false) {
				manual++
			}
		}
		var b body
		b.u32(len(breaks), manual)
		r.put(k.begin, b)
		for _, n := range breaks {
			var b body
			b.u32(attrInt(n, "id", 0), attrInt(n, "min", 0), attrInt(n, "max", 0))
			b.flag32(attrBool(n, "man", false), attrBool(n, "pt", false))
			r.put(rtBrk, b)
		}
		r.add(k.end)
	}
}
