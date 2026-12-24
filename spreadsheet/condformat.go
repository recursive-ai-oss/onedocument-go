package spreadsheet

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

// ConditionalFormat is a group of rules applied to ranges (ECMA-376 Part 1,
// 18.3.1.18).
type ConditionalFormat struct {
	Ranges []Range
	Rules  []ConditionalRule
	// Extended marks a group of the Excel 2010 extension. It is read and can
	// be removed.
	Extended bool
}

// ConditionalRule is one rule of a conditional format.
type ConditionalRule struct {
	// Type is a rule type of ECMA-376 Part 1, 18.18.12, such as "cellIs",
	// "expression", "colorScale", "dataBar", "iconSet", "top10",
	// "duplicateValues" or "containsText".
	Type string
	// Operator compares, for "cellIs": "lessThan", "between" and so on.
	Operator string
	// Priority orders the rules of a sheet, 1 first. A rule added with 0 gets
	// the next free one.
	Priority   int
	StopIfTrue bool
	// Formulas are written without "=", relative to the top left cell. A rule
	// about text, blanks or errors that is added without one is given it.
	Formulas []string
	Text     string
	// TimePeriod is, for "timePeriod", such as "today" or "lastWeek".
	TimePeriod string
	// Rank, Percent and Bottom are those of "top10".
	Rank    int
	Percent bool
	Bottom  bool
	// Below, OrEqual and StdDev are those of "aboveAverage".
	Below   bool
	OrEqual bool
	StdDev  int
	// Style is what the rule changes; nil for scales, bars and icons.
	Style      *DifferentialStyle
	ColorScale []ScaleStop
	DataBar    *DataBar
	IconSet    *IconSet
}

// Threshold is a point on a scale: Type is "min", "max", "num", "percent",
// "percentile" or "formula".
type Threshold struct {
	Type  string
	Value string
	// Exclusive makes an icon set start the next icon above the point, not at
	// it.
	Exclusive bool
}

// ScaleStop is a point of a colour scale.
type ScaleStop struct {
	At    Threshold
	Color Color
}

// DataBar draws a bar in each cell.
type DataBar struct {
	Min, Max  Threshold
	Color     Color
	HideValue bool
}

// IconSet draws an icon in each cell. Name is such as "3TrafficLights1".
type IconSet struct {
	Name      string
	Points    []Threshold
	Reverse   bool
	HideValue bool
}

type conditionalGroup struct {
	node     markup.Node
	extended bool
}

func (s *Sheet) conditionalGroups() []conditionalGroup {
	var out []conditionalGroup
	for n := range s.root().Elements() {
		if n.Is(nsMain, "conditionalFormatting") {
			out = append(out, conditionalGroup{n, false})
		}
	}
	for _, n := range s.extensions(nsX14, "conditionalFormattings", "conditionalFormatting") {
		out = append(out, conditionalGroup{n, true})
	}
	return out
}

// ConditionalFormats returns the groups of conditional formats of the sheet.
func (s *Sheet) ConditionalFormats() []ConditionalFormat {
	var out []ConditionalFormat
	for _, g := range s.conditionalGroups() {
		space := nsMain
		f := ConditionalFormat{Extended: g.extended}
		if g.extended {
			space = nsX14
			f.Ranges = parseList(textOf(g.node.Child(nsXM, "sqref")))
		} else {
			f.Ranges = parseList(attr(g.node, "sqref"))
		}
		for n := range g.node.Elements() {
			if n.Is(space, "cfRule") {
				f.Rules = append(f.Rules, s.rule(n, space))
			}
		}
		out = append(out, f)
	}
	return out
}

func threshold(n markup.Node, space string) Threshold {
	t := Threshold{Type: attr(n, "type"), Value: attr(n, "val"), Exclusive: !attrBool(n, "gte", true)}
	if space == nsX14 {
		t.Value = textOf(n.Child(nsXM, "f"))
	}
	t.Value = shownText(t.Value)
	return t
}

func (s *Sheet) rule(n markup.Node, space string) ConditionalRule {
	r := ConditionalRule{Type: attr(n, "type"), Operator: attr(n, "operator"), Priority: attrInt(n, "priority", 0),
		StopIfTrue: attrBool(n, "stopIfTrue", false), Text: attr(n, "text"), TimePeriod: attr(n, "timePeriod"),
		Rank: attrInt(n, "rank", 0), Percent: attrBool(n, "percent", false), Bottom: attrBool(n, "bottom", false),
		Below: !attrBool(n, "aboveAverage", true), OrEqual: attrBool(n, "equalAverage", false),
		StdDev: attrInt(n, "stdDev", 0)}
	if id := attrInt(n, "dxfId", -1); id >= 0 {
		if d, ok := s.wb.Styles().Differential(id); ok {
			r.Style = &d
		}
	}
	for c := range n.Elements() {
		switch {
		case c.Is(nsMain, "formula"), c.Is(nsXM, "f"):
			r.Formulas = append(r.Formulas, shownText(textOf(c)))
		case c.Is(space, "colorScale"):
			var points []Threshold
			var colors []Color
			for v := range c.Elements() {
				switch v.LocalName() {
				case "cfvo":
					points = append(points, threshold(v, space))
				case "color":
					colors = append(colors, parseColor(v))
				}
			}
			for i := range min(len(points), len(colors)) {
				r.ColorScale = append(r.ColorScale, ScaleStop{points[i], colors[i]})
			}
		case c.Is(space, "dataBar"):
			bar := &DataBar{HideValue: !attrBool(c, "showValue", true)}
			i := 0
			for v := range c.Elements() {
				switch v.LocalName() {
				case "cfvo":
					if i == 0 {
						bar.Min = threshold(v, space)
					} else {
						bar.Max = threshold(v, space)
					}
					i++
				case "color", "fillColor":
					bar.Color = parseColor(v)
				}
			}
			r.DataBar = bar
		case c.Is(space, "iconSet"):
			set := &IconSet{Name: attr(c, "iconSet"), Reverse: attrBool(c, "reverse", false),
				HideValue: !attrBool(c, "showValue", true)}
			if set.Name == "" {
				set.Name = "3TrafficLights1"
			}
			for v := range c.Elements() {
				if v.LocalName() == "cfvo" {
					set.Points = append(set.Points, threshold(v, space))
				}
			}
			r.IconSet = set
		}
	}
	return r
}

func thresholdElem(t Threshold) *elem {
	e := el("cfvo", "type", t.Type).opt("val", storedText(t.Value))
	if t.Exclusive {
		e.set("gte", "0")
	}
	return e
}

// defaultFormula is the formula Excel writes for the rules that are about one
// thing in the cell.
func defaultFormula(r ConditionalRule, at Ref) string {
	a := at.String()
	text := `"` + strings.ReplaceAll(r.Text, `"`, `""`) + `"`
	switch r.Type {
	case "containsText":
		return "NOT(ISERROR(SEARCH(" + text + "," + a + ")))"
	case "notContainsText":
		return "ISERROR(SEARCH(" + text + "," + a + "))"
	case "beginsWith":
		return "LEFT(" + a + ",LEN(" + text + "))=" + text
	case "endsWith":
		return "RIGHT(" + a + ",LEN(" + text + "))=" + text
	case "containsBlanks":
		return "LEN(TRIM(" + a + "))=0"
	case "notContainsBlanks":
		return "LEN(TRIM(" + a + "))>0"
	case "containsErrors":
		return "ISERROR(" + a + ")"
	case "notContainsErrors":
		return "NOT(ISERROR(" + a + "))"
	}
	return ""
}

var textOperators = map[string]string{"containsText": "containsText", "notContainsText": "notContains",
	"beginsWith": "beginsWith", "endsWith": "endsWith"}

// AddConditionalFormat adds a group of rules to the ranges.
func (s *Sheet) AddConditionalFormat(ranges []Range, rules ...ConditionalRule) error {
	if err := s.Load(); err != nil {
		return err
	}
	if len(ranges) == 0 || len(rules) == 0 {
		return invalid("xlsx.conditional-format", "a conditional format needs a range and a rule")
	}
	for _, g := range ranges {
		if !g.Valid() {
			return invalid("xlsx.invalid-range", "not a range")
		}
	}
	tables := s.wb.tableNames()
	for _, r := range rules {
		formulas := slices.Clone(r.Formulas)
		for _, v := range r.thresholds() {
			formulas = append(formulas, v.Value)
		}
		for _, f := range formulas {
			if why := refusedInRule(f, tables); why != "" {
				return invalid("xlsx.conditional-format", "Excel refuses "+why+" in a conditional format")
			}
		}
	}
	// The priority after those there are. Reading them all for every rule
	// added would take the square of their number, so it is kept while
	// nothing else changes the sheet.
	next := s.priority.next
	if next == 0 || s.priority.version != s.frame.Root().Document().Version() {
		next = 1
		for _, f := range s.ConditionalFormats() {
			for _, r := range f.Rules {
				next = max(next, r.Priority+1)
			}
		}
	}
	e := el("conditionalFormatting", "sqref", formatList(ranges))
	for _, r := range rules {
		if r.Type == "" {
			return invalid("xlsx.conditional-format", "a rule needs a type")
		}
		x := el("cfRule", "type", r.Type)
		if r.Style != nil {
			id, err := s.wb.Styles().AddDifferential(*r.Style)
			if err != nil {
				return err
			}
			x.num("dxfId", id)
		}
		priority := r.Priority
		if priority <= 0 {
			priority, next = next, next+1
		}
		x.num("priority", priority).flag("stopIfTrue", r.StopIfTrue)
		next = max(next, priority+1)
		if r.Below {
			x.set("aboveAverage", "0")
		}
		x.flag("percent", r.Percent).flag("bottom", r.Bottom)
		operator := r.Operator
		if operator == "" {
			operator = textOperators[r.Type]
		}
		x.opt("operator", operator).opt("text", r.Text).opt("timePeriod", r.TimePeriod)
		if r.Rank > 0 {
			x.num("rank", r.Rank)
		}
		if r.StdDev > 0 {
			x.num("stdDev", r.StdDev)
		}
		x.flag("equalAverage", r.OrEqual)
		formulas := r.Formulas
		if len(formulas) == 0 {
			if f := defaultFormula(r, ranges[0].From); f != "" {
				formulas = []string{f}
			}
		}
		for _, f := range formulas {
			x.add(textElem("formula", storedText(f)))
		}
		switch {
		case r.ColorScale != nil:
			scale := el("colorScale")
			for _, p := range r.ColorScale {
				scale.add(thresholdElem(p.At))
			}
			for _, p := range r.ColorScale {
				scale.add(colorElem("color", p.Color))
			}
			x.add(scale)
		case r.DataBar != nil:
			bar := el("dataBar")
			if r.DataBar.HideValue {
				bar.set("showValue", "0")
			}
			x.add(bar.add(thresholdElem(r.DataBar.Min), thresholdElem(r.DataBar.Max), colorElem("color", r.DataBar.Color)))
		case r.IconSet != nil:
			set := el("iconSet", "iconSet", r.IconSet.Name).flag("reverse", r.IconSet.Reverse)
			if r.IconSet.HideValue {
				set.set("showValue", "0")
			}
			for _, p := range r.IconSet.Points {
				set.add(thresholdElem(p))
			}
			x.add(set)
		}
		e.add(x)
	}
	// Groups stand together, so a new one follows the last.
	root := s.frame.Root()
	if _, err := insert(root, worksheetOrder, e); err != nil {
		return err
	}
	s.priority.next, s.priority.version = next, root.Document().Version()
	s.changed()
	return nil
}

// SetConditionalPriority gives rule number rule of conditional format number
// format, both counted from 0 as [Sheet.ConditionalFormats] lists them, the
// priority it has among the rules of the sheet, 1 first. A rule that has that
// priority already, and those after it, move down by one. The rules are
// otherwise left as they are stored.
func (s *Sheet) SetConditionalPriority(format, rule, priority int) error {
	if err := s.Load(); err != nil {
		return err
	}
	var rules []markup.Node
	var target markup.Node
	for i, g := range s.conditionalGroups() {
		space := nsMain
		if g.extended {
			space = nsX14
		}
		n := 0
		for e := range g.node.Elements() {
			if !e.Is(space, "cfRule") {
				continue
			}
			if i == format && n == rule {
				target = e
			} else {
				rules = append(rules, e)
			}
			n++
		}
	}
	if target.IsZero() || priority < 1 || priority > math.MaxInt32-len(rules) {
		return invalid("xlsx.conditional-format", "there is no such rule or priority")
	}
	if slices.ContainsFunc(rules, func(n markup.Node) bool { return attrInt(n, "priority", 0) == priority }) {
		for _, n := range rules {
			if p := attrInt(n, "priority", 0); p >= priority && p < math.MaxInt32 {
				if err := n.SetAttr("", "priority", strconv.Itoa(p+1)); err != nil {
					return err
				}
			}
		}
	}
	if err := target.SetAttr("", "priority", strconv.Itoa(priority)); err != nil {
		return err
	}
	s.changed()
	return nil
}

// RemoveConditionalFormat removes group i of [Sheet.ConditionalFormats].
func (s *Sheet) RemoveConditionalFormat(i int) error {
	if s == nil {
		return noSheet()
	}
	groups := s.conditionalGroups()
	if i < 0 || i >= len(groups) {
		return invalid("xlsx.conditional-format", "there is no conditional format "+strconv.Itoa(i))
	}
	s.removeExtensible(groups[i].node)
	return nil
}
