package xlsb

import (
	"strconv"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/calc/tokens"
)

// filterReader turns the records of an autoFilter (2.4.3) into its element.
type filterReader struct {
	open []string
}

func (r *filterReader) push(w *xmlWriter, name string, attrs ...string) {
	w.open(name, attrs...)
	r.open = append(r.open, name)
}

func (r *filterReader) pop(w *xmlWriter) {
	if n := len(r.open); n > 0 {
		w.close(r.open[n-1])
		r.open = r.open[:n-1]
	}
}

// end closes what a damaged file left open.
func (r *filterReader) end(w *xmlWriter) {
	for len(r.open) > 0 {
		r.pop(w)
	}
}

func (r *filterReader) record(w *xmlWriter, typ int, f *fields) {
	switch typ {
	case rtBeginAFilter:
		r.end(w)
		r.push(w, "autoFilter", "ref", f.rfx().String())
	case rtBeginFltColumn:
		if len(r.open) == 1 {
			id, bits := f.u32(), f.u16()
			show := ""
			if bits&2 == 0 && bits != 0 {
				show = "0"
			}
			r.push(w, "filterColumn", "colId", itoa(id), "hiddenButton", flag(bits&1 != 0), "showButton", show)
		}
	case rtBeginFilters:
		if len(r.open) == 2 {
			r.push(w, "filters", "blank", flag(f.flag32()))
		}
	case rtFilter:
		if len(r.open) == 3 {
			w.empty("filter", "val", f.wide())
		}
	case rtBeginCustomFlts:
		if len(r.open) == 2 {
			r.push(w, "customFilters", "and", flag(!f.flag32()))
		}
	case rtCustomFilter:
		if len(r.open) != 3 {
			return
		}
		kind, sign := f.u8(), f.u8()
		value := ""
		switch kind {
		case 4:
			value = num(f.f64())
		case 6:
			f.take(8)
			value = f.wide()
		case 8:
			value = bit(f.u8() != 0)
		default:
			f.take(8)
		}
		op := nameAt(filterOps, sign)
		if op == "equal" {
			op = ""
		}
		w.empty("customFilter", "operator", op, "val", value)
	case rtTop10Filter:
		if len(r.open) == 2 {
			bits, v, cut := f.u8(), f.f64(), f.f64()
			filterValue := ""
			if cut != 0 {
				filterValue = num(cut)
			}
			w.empty("top10", "top", bit(bits&1 != 0), "percent", flag(bits&2 != 0), "val", num(v), "filterVal", filterValue)
		}
	case rtEndFilters, rtEndCustomFlts:
		if len(r.open) == 3 {
			r.pop(w)
		}
	case rtEndFltColumn:
		if len(r.open) == 2 {
			r.pop(w)
		}
	case rtEndAFilter:
		r.end(w)
	}
}

// cfReader turns conditional formatting records into their elements. A rule's
// colour scale, data bar or icon set is collected before it is written.
type cfReader struct {
	anchor          calc.Cell
	inBlock, inRule bool
	kind            string
	attrs           []string
	cfvo, colors    xmlWriter
}

func (c *cfReader) end(w *xmlWriter) {
	c.endRule(w)
	if c.inBlock {
		w.close("conditionalFormatting")
		c.inBlock = false
	}
}

func (c *cfReader) endRule(w *xmlWriter) {
	if !c.inRule {
		return
	}
	if c.kind != "" {
		w.open(c.kind, c.attrs...)
		w.b = append(append(w.b, c.cfvo.b...), c.colors.b...)
		w.close(c.kind)
	}
	w.close("cfRule")
	c.inRule, c.kind, c.attrs = false, "", nil
	c.cfvo.b, c.colors.b = c.cfvo.b[:0], c.colors.b[:0]
}

func (c *cfReader) record(s *sheetReader, w *xmlWriter, typ int, f *fields) {
	switch typ {
	case rtBeginCF:
		c.end(w)
		f.u32()
		pivot := f.flag32()
		sqref, first := f.sqref()
		c.anchor, c.inBlock = first, true
		w.open("conditionalFormatting", "pivot", flag(pivot), "sqref", sqref)
	case rtBeginCFRule:
		c.endRule(w)
		if c.inBlock {
			c.rule(s, w, f)
		}
	case rtBeginColorScale:
		c.kind = "colorScale"
	case rtBeginDatabar:
		min, max, show := f.u8(), f.u8(), f.u8()
		c.kind = "dataBar"
		shown := ""
		if show == 0 {
			shown = "0"
		}
		c.attrs = []string{"minLength", opt(min, 10), "maxLength", opt(max, 90), "showValue", shown}
	case rtBeginIconSet:
		set, bits := f.u32(), f.u16()
		c.kind = "iconSet"
		shown := ""
		if bits&2 != 0 {
			shown = "0"
		}
		name := nameAt(iconSets, set)
		if name == "3TrafficLights1" {
			name = ""
		}
		c.attrs = []string{"iconSet", name, "showValue", shown, "reverse", flag(bits&4 != 0)}
	case rtCFVO:
		kind, v := f.u32(), f.f64()
		f.u32()
		gte := f.flag32()
		size := f.u32()
		value := ""
		if size > 0 {
			rgce := f.take(f.u32())
			extra := f.take(f.u32())
			text, err := s.im.formula(rgce, extra, tokens.RuleUse, c.anchor)
			if err != nil || f.bad {
				s.im.defect("xlsb.formula-unreadable", s.part, "a conditional format threshold cannot be read")
			}
			value = text
		} else if kind != 2 && kind != 3 {
			value = num(v)
		}
		at := ""
		if c.kind == "iconSet" && !gte {
			at = "0"
		}
		c.cfvo.empty("cfvo", "type", nameAt(cfvoTypes, kind), "val", value, "gte", at)
	case rtColor:
		f.colorElem(&c.colors, "color")
	case rtEndCFRule:
		c.endRule(w)
	case rtEndCF:
		c.end(w)
	}
}

// rule reads BrtBeginCFRule (2.4.23).
func (c *cfReader) rule(s *sheetReader, w *xmlWriter, f *fields) {
	shape, template, dxf, priority, parameter := f.u32(), f.u32(), f.u32(), f.u32(), f.u32()
	f.take(8)
	bits := f.u16()
	sizes := [3]int{f.u32(), f.u32(), f.u32()}
	text := f.nullable()
	var formulas []string
	for _, size := range sizes {
		if size == 0 {
			continue
		}
		rgce := f.take(f.u32())
		extra := f.take(f.u32())
		if f.bad {
			break
		}
		formula, err := s.im.formula(rgce, extra, tokens.RuleUse, c.anchor)
		if err != nil {
			s.im.defect("xlsb.formula-unreadable", s.part, "a conditional format formula cannot be read: "+err.Error())
			continue
		}
		formulas = append(formulas, formula)
	}
	if f.bad {
		return
	}
	kind, operator, period, rank, deviation := "expression", "", "", "", ""
	average, equal, bottom, percent := "", "", "", ""
	switch {
	case shape == 1:
		kind, operator = "cellIs", nameAt(cfOperators, parameter)
	case shape == 3:
		kind = "colorScale"
	case shape == 4:
		kind = "dataBar"
	case shape == 6:
		kind = "iconSet"
	case shape == 5:
		kind, rank = "top10", itoa(parameter)
		bottom, percent = flag(bits&8 != 0), flag(bits&16 != 0)
	case template == 7:
		kind = "uniqueValues"
	case template == 0x1B:
		kind = "duplicateValues"
	case template == 8:
		kind, operator = nameAt(textRules, parameter), nameAt(textOperators, parameter)
	case template >= 9 && template <= 12:
		kind = []string{"containsBlanks", "notContainsBlanks", "containsErrors", "notContainsErrors"}[template-9]
	case template >= 0x0F && template <= 0x18:
		kind = "timePeriod"
		for _, t := range cfTimePeriods {
			if t.template == template {
				period = t.name
			}
		}
	case template == 0x19 || template == 0x1A || template == 0x1D || template == 0x1E:
		kind = "aboveAverage"
		if template == 0x1A || template == 0x1E {
			average = "0"
		}
		equal = flag(template >= 0x1D)
		if parameter != 0 {
			deviation = itoa(parameter)
		}
	}
	if kind != "containsText" && kind != "notContainsText" && kind != "beginsWith" && kind != "endsWith" {
		text = ""
	}
	w.open("cfRule", "type", kind, "dxfId", dxfID(dxf), "priority", strconv.Itoa(priority), "stopIfTrue", flag(bits&2 != 0),
		"aboveAverage", average, "equalAverage", equal, "bottom", bottom, "percent", percent, "operator", operator,
		"text", text, "timePeriod", period, "rank", rank, "stdDev", deviation)
	c.inRule = true
	for _, formula := range formulas {
		w.elem("formula", formula)
	}
}
