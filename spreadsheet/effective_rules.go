package spreadsheet

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/numfmt"
)

// effectiveRule is a conditional format rule ready to be asked.
type effectiveRule struct {
	ConditionalRule
	ranges []Range
	box    Range // around the ranges
	over   overlay
	// formula is the condition, written for the top left cell of the box.
	formula *calc.Formula
	bar     barSettings
	// icons replace those of the set, by their place in it.
	icons []CellIcon

	// Computed from the values of the ranges when first needed.
	counted bool
	numbers []float64 // sorted
	mean    float64
	stdDev  float64
	texts   map[string]int
	points  []float64
	pointed []bool
}

// barSettings are those of a data bar that the Excel 2010 extension adds, with
// the values a bar of ECMA-376 has without them.
type barSettings struct {
	minLength, maxLength int
	gradient             bool
	axis                 string // "automatic", "middle" or "none"
	negative             Color
	negativeSame         bool
	border, axisColor    Color
	min, max             Threshold
	linked               bool
}

func plainBar() barSettings {
	return barSettings{minLength: 10, maxLength: 90, gradient: true, axis: "none", negativeSame: true}
}

// extendedBar reads an x14:dataBar element.
func extendedBar(n markup.Node) barSettings {
	b := barSettings{
		minLength: attrInt(n, "minLength", 10), maxLength: attrInt(n, "maxLength", 90),
		gradient: attrBool(n, "gradient", true), axis: attr(n, "axisPosition"),
		negativeSame: attrBool(n, "negativeBarColorSameAsPositive", false), linked: true,
		negative: RGB(0xFF0000), axisColor: RGB(0),
	}
	if b.axis == "" {
		b.axis = "automatic"
	}
	i := 0
	for c := range n.Elements() {
		switch c.LocalName() {
		case "cfvo":
			if i == 0 {
				b.min = threshold(c, nsX14)
			} else {
				b.max = threshold(c, nsX14)
			}
			i++
		case "negativeFillColor":
			b.negative = parseColor(c)
		case "axisColor":
			b.axisColor = parseColor(c)
		case "borderColor":
			if attrBool(n, "border", false) {
				b.border = parseColor(c)
			}
		}
	}
	return b
}

// loadRules reads the rules of the sheet, those of the Excel 2010 extension
// included, in the order of their priority.
func (f *EffectiveFormats) loadRules() {
	s := f.s
	groups := s.conditionalGroups()
	if len(groups) == 0 {
		return
	}
	styles := s.wb.Styles()
	dxfs := styles.list("dxfs", "dxf")
	// A data bar of the extension belongs to the rule of the sheet that names
	// its id.
	extended := map[string]markup.Node{}
	for _, g := range groups {
		if !g.extended {
			continue
		}
		for n := range g.node.Elements() {
			if n.Is(nsX14, "cfRule") && attr(n, "id") != "" && attr(n, "type") == "dataBar" {
				extended[attr(n, "id")] = n
			}
		}
	}
	linked := map[string]bool{}
	ranges := 0
	for _, g := range groups {
		space := nsMain
		var sqref string
		if g.extended {
			space, sqref = nsX14, textOf(g.node.Child(nsXM, "sqref"))
		} else {
			sqref = attr(g.node, "sqref")
		}
		list := parseList(sqref)
		if len(list) == 0 {
			continue
		}
		for n := range g.node.Elements() {
			if !n.Is(space, "cfRule") || g.extended && linked[attr(n, "id")] {
				continue
			}
			if ranges += len(list); len(f.rules) == maxEffectiveRules || ranges > maxEffectiveRanges {
				f.fail(diag.NewError(diag.ErrLimit, "xlsx.conditional-format-count", diag.Location{},
					"the sheet has more conditional formats than the limit allows"))
				break
			}
			r := &effectiveRule{ConditionalRule: s.rule(n, space), ranges: list, box: list[0], bar: plainBar()}
			for _, g := range list[1:] {
				r.box.From.Row, r.box.From.Column = min(r.box.From.Row, g.From.Row), min(r.box.From.Column, g.From.Column)
				r.box.To.Row, r.box.To.Column = max(r.box.To.Row, g.To.Row), max(r.box.To.Column, g.To.Column)
			}
			if g.extended {
				r.over = parseOverlay(n.Child(nsX14, "dxf"))
				if bar := n.Child(nsX14, "dataBar"); !bar.IsZero() && r.DataBar != nil {
					r.bar = extendedBar(bar)
					r.DataBar.Min, r.DataBar.Max = r.bar.min, r.bar.max
				}
				for c := range n.Child(nsX14, "iconSet").Elements() {
					if c.Is(nsX14, "cfIcon") {
						r.icons = append(r.icons, CellIcon{Set: attr(c, "iconSet"), Index: attrInt(c, "iconId", 0)})
					}
				}
			} else {
				if id := attrInt(n, "dxfId", -1); id >= 0 && id < len(dxfs) {
					r.over = parseOverlay(dxfs[id])
				}
				for ext := range n.Child(nsMain, "extLst").Elements() {
					id := textOf(ext.Child(nsX14, "id"))
					if x, ok := extended[id]; ok && r.DataBar != nil {
						linked[id] = true
						r.bar = extendedBar(x.Child(nsX14, "dataBar"))
						// The extension says whether an end is automatic.
						if strings.HasPrefix(r.bar.min.Type, "auto") {
							r.DataBar.Min = r.bar.min
						}
						if strings.HasPrefix(r.bar.max.Type, "auto") {
							r.DataBar.Max = r.bar.max
						}
					}
				}
			}
			r.formula = f.condition(r)
			f.rules = append(f.rules, r)
		}
	}
	slices.SortStableFunc(f.rules, func(a, b *effectiveRule) int { return cmp.Compare(a.Priority, b.Priority) })
	f.reader = &ruleReader{Resolver: s.wb.Resolver(), f: f}
	options := []calc.EvalOption{calc.WithClock(func() time.Time {
		if f.now.IsZero() {
			f.reader.clockless = true
		}
		return f.now
	})}
	if s.wb.DateSystem() == numfmt.Date1904 {
		options = append(options, calc.WithDate1904())
	}
	options = append(options, calc.WithMaxRecursion(f.s.wb.lim.Recursion(calc.DefaultMaxRecursion)))
	f.eval = calc.NewEvaluator(f.reader, options...)
}

// ruleReader counts what the formulas of rules read.
type ruleReader struct {
	*Resolver
	f *EffectiveFormats
	// clockless says that a formula asked for the date when none was given.
	clockless bool
}

func (r *ruleReader) Read(_ calc.Cell, a calc.Area) {
	rows, cols := r.Extent(a.Sheet)
	r.f.spend(max(0, min(a.Row2, rows)-a.Row1+1) * max(0, min(a.Column2, cols)-a.Column1+1))
}

func (r *ruleReader) Volatile(calc.Cell) {}

// timePeriods are the conditions Excel writes for rules about dates, about the
// cell "A1".
var timePeriods = map[string]string{
	"today":     "FLOOR(A1,1)=TODAY()",
	"yesterday": "FLOOR(A1,1)=TODAY()-1",
	"tomorrow":  "FLOOR(A1,1)=TODAY()+1",
	"last7Days": "AND(TODAY()-FLOOR(A1,1)<=6,FLOOR(A1,1)<=TODAY())",
	"thisWeek":  "AND(TODAY()-ROUNDDOWN(A1,0)<=WEEKDAY(TODAY())-1,ROUNDDOWN(A1,0)-TODAY()<=7-WEEKDAY(TODAY()))",
	"lastWeek":  "AND(TODAY()-ROUNDDOWN(A1,0)>=WEEKDAY(TODAY()),TODAY()-ROUNDDOWN(A1,0)<WEEKDAY(TODAY())+7)",
	"nextWeek":  "AND(ROUNDDOWN(A1,0)-TODAY()>7-WEEKDAY(TODAY()),ROUNDDOWN(A1,0)-TODAY()<15-WEEKDAY(TODAY()))",
	"thisMonth": "AND(MONTH(A1)=MONTH(TODAY()),YEAR(A1)=YEAR(TODAY()))",
	"lastMonth": "AND(MONTH(A1)=MONTH(EDATE(TODAY(),-1)),YEAR(A1)=YEAR(EDATE(TODAY(),-1)))",
	"nextMonth": "AND(MONTH(A1)=MONTH(EDATE(TODAY(),1)),YEAR(A1)=YEAR(EDATE(TODAY(),1)))",
}

var comparisons = map[string]string{"lessThan": "<", "lessThanOrEqual": "<=", "equal": "=", "notEqual": "<>",
	"greaterThanOrEqual": ">=", "greaterThan": ">"}

// condition is the formula of a rule that has one, written for the top left
// cell of its ranges, or nil.
func (f *EffectiveFormats) condition(r *effectiveRule) *calc.Formula {
	at := r.box.From.String()
	first := func() string {
		if len(r.Formulas) > 0 {
			return r.Formulas[0]
		}
		return ""
	}
	text := ""
	switch r.Type {
	case "expression":
		text = first()
	case "cellIs":
		a := first()
		if a == "" {
			return nil
		}
		if op, ok := comparisons[r.Operator]; ok {
			text = at + op + "(" + a + ")"
		} else if len(r.Formulas) > 1 {
			b := r.Formulas[1]
			// The bounds may be given in either order.
			text = "OR(AND(" + at + ">=(" + a + ")," + at + "<=(" + b + ")),AND(" + at + ">=(" + b + ")," + at + "<=(" + a + ")))"
			switch r.Operator {
			case "between":
			case "notBetween":
				text = "NOT(" + text + ")"
			default:
				return nil
			}
		}
	case "containsText", "notContainsText", "beginsWith", "endsWith",
		"containsBlanks", "notContainsBlanks", "containsErrors", "notContainsErrors":
		if text = first(); text == "" {
			text = defaultFormula(r.ConditionalRule, r.box.From)
		}
	case "timePeriod":
		if text = first(); text == "" {
			if pattern, ok := timePeriods[r.TimePeriod]; ok {
				text, _ = shiftFormula(pattern, r.box.From.Row-1, r.box.From.Column-1)
			}
		}
	}
	if text == "" {
		return nil
	}
	formula, err := calc.Parse(text, calc.WithMaxDepth(f.s.wb.lim.MaxFormulaDepth))
	if err != nil {
		return nil
	}
	return formula
}

func (r *effectiveRule) covers(f *EffectiveFormats, ref Ref) bool {
	if !f.spend(1) || !r.box.Contains(ref) {
		return false
	}
	f.spend(len(r.ranges))
	return contains(r.ranges, ref)
}

// evaluate computes a formula of a rule in the cell at ref, shifted from the
// cell it is written for. It reports false when there is no usable answer.
func (f *EffectiveFormats) evaluate(formula *calc.Formula, from, ref Ref) (calc.Value, bool) {
	if f.err != nil || !f.spend(evaluationWork) {
		return calc.Value{}, false
	}
	f.reader.clockless = false
	v, err := f.eval.EvalShifted(f.ctx, formula,
		calc.Cell{Sheet: f.s.name, Row: ref.Row, Column: ref.Column},
		ref.Row-from.Row, ref.Column-from.Column)
	if err != nil {
		if e := f.ctx.Err(); e != nil {
			f.fail(e)
		}
		return calc.Value{}, false
	}
	return element(v, 0, 0), !f.reader.clockless
}

// count gathers the values of a rule's ranges.
func (f *EffectiveFormats) count(r *effectiveRule) {
	if r.counted {
		return
	}
	r.counted = true
	r.texts = map[string]int{}
	for _, g := range r.ranges {
		f.reader.Cells(calc.Area{Sheet: f.s.name, Row1: g.From.Row, Column1: g.From.Column, Row2: g.To.Row, Column2: g.To.Column},
			func(_, _ int, v calc.Value) bool {
				if v.Kind() == calc.KindNumber {
					r.numbers = append(r.numbers, v.Num())
				}
				if key, ok := valueKey(v); ok {
					r.texts[key]++
				}
				return f.spend(1)
			})
	}
	slices.Sort(r.numbers)
	if n := float64(len(r.numbers)); n > 0 {
		sum := 0.0
		for _, v := range r.numbers {
			sum += v
		}
		r.mean = sum / n
		squares := 0.0
		for _, v := range r.numbers {
			squares += float64((v - r.mean) * (v - r.mean))
		}
		r.stdDev = math.Sqrt(squares / n)
	}
}

// valueKey is what two cells with the same value share; text is compared
// without regard to case.
func valueKey(v calc.Value) (string, bool) {
	switch v.Kind() {
	case calc.KindNumber:
		return "n" + strconv.FormatFloat(v.Num(), 'g', -1, 64), true
	case calc.KindText:
		return "s" + strings.ToUpper(v.Str()), v.Str() != ""
	case calc.KindBool:
		return "b" + strconv.FormatBool(v.Bool()), true
	}
	return "", false
}

// holds reports whether the rule is true of the cell at ref, whose value is v.
func (f *EffectiveFormats) holds(r *effectiveRule, ref Ref, v calc.Value) bool {
	switch r.Type {
	case "top10":
		f.count(r)
		n := len(r.numbers)
		if v.Kind() != calc.KindNumber || n == 0 {
			return false
		}
		rank := r.Rank
		if r.Percent {
			rank = n * min(rank, 100) / 100
		}
		rank = max(1, min(rank, n))
		if r.Bottom {
			return v.Num() <= r.numbers[rank-1]
		}
		return v.Num() >= r.numbers[n-rank]
	case "aboveAverage":
		f.count(r)
		if v.Kind() != calc.KindNumber || len(r.numbers) == 0 {
			return false
		}
		x, edge := v.Num(), r.mean
		if r.Below {
			edge -= float64(float64(r.StdDev) * r.stdDev)
			return x < edge || r.OrEqual && x == edge
		}
		edge += float64(float64(r.StdDev) * r.stdDev)
		return x > edge || r.OrEqual && x == edge
	case "duplicateValues", "uniqueValues":
		f.count(r)
		key, ok := valueKey(v)
		return ok && (r.texts[key] > 1) == (r.Type == "duplicateValues")
	}
	if r.formula == nil || r.Type == "timePeriod" && f.now.IsZero() {
		return false
	}
	out, ok := f.evaluate(r.formula, r.box.From, ref)
	switch {
	case !ok:
		return false
	case out.Kind() == calc.KindBool, out.Kind() == calc.KindNumber:
		return out.Bool()
	}
	return false
}

// point is where threshold i of a rule lies among its values.
func (f *EffectiveFormats) point(r *effectiveRule, i int, t Threshold) (float64, bool) {
	f.count(r)
	for len(r.points) <= i {
		r.points, r.pointed = append(r.points, math.NaN()), append(r.pointed, false)
	}
	if !r.pointed[i] {
		r.pointed[i] = true
		if x := f.threshold(r, t); !math.IsInf(x, 0) {
			r.points[i] = x
		}
	}
	return r.points[i], !math.IsNaN(r.points[i])
}

func (f *EffectiveFormats) threshold(r *effectiveRule, t Threshold) float64 {
	n := len(r.numbers)
	if n == 0 {
		return math.NaN()
	}
	lo, hi := r.numbers[0], r.numbers[n-1]
	switch t.Type {
	case "min":
		return lo
	case "max":
		return hi
	case "autoMin":
		return min(0, lo)
	case "autoMax":
		return max(0, hi)
	}
	x, err := strconv.ParseFloat(t.Value, 64)
	if err != nil {
		formula, err := calc.Parse(t.Value, calc.WithMaxDepth(f.s.wb.lim.MaxFormulaDepth))
		if err != nil {
			return math.NaN()
		}
		v, ok := f.evaluate(formula, r.box.From, r.box.From)
		if !ok || v.Kind() != calc.KindNumber {
			return math.NaN()
		}
		x = v.Num()
	}
	switch t.Type {
	case "percent":
		return lo + float64((hi-lo)*x/100)
	case "percentile":
		// As PERCENTILE.INC.
		at := max(0, min(x/100, 1)) * float64(n-1)
		if math.IsNaN(at) {
			return at
		}
		i := int(at)
		if i >= n-1 {
			return hi
		}
		return r.numbers[i] + float64((at-float64(i))*(r.numbers[i+1]-r.numbers[i]))
	}
	return x
}

// scale is the colour of x on a colour scale.
func (f *EffectiveFormats) scale(r *effectiveRule, x float64) (Color, bool) {
	styles := f.s.wb.Styles()
	var at []float64
	var colors []uint32
	for i, stop := range r.ColorScale[:min(len(r.ColorScale), maxPoints)] {
		p, ok := f.point(r, i, stop.At)
		c, found := styles.ResolveColor(stop.Color)
		if !ok || !found {
			return Color{}, false
		}
		at, colors = append(at, p), append(colors, c)
	}
	if len(at) == 0 {
		return Color{}, false
	}
	i := 0
	for i+2 < len(at) && x > at[i+1] {
		i++
	}
	j := min(i+1, len(at)-1)
	share := 0.0
	switch {
	case x >= at[j]:
		share = 1
	case x > at[i] && at[j] > at[i]:
		share = fraction((x - at[i]) / (at[j] - at[i]))
	}
	out := uint32(0xFF000000)
	for shift := 0; shift <= 16; shift += 8 {
		a, b := float64(colors[i]>>shift&255), float64(colors[j]>>shift&255)
		out |= uint32(math.Round(a+float64((b-a)*share))) << shift
	}
	return Color{Kind: RGBColor, Value: out}, true
}

// dataBar is the bar of a cell with the value x.
func (f *EffectiveFormats) dataBar(r *effectiveRule, x float64) *CellBar {
	lo, ok := f.point(r, 0, r.DataBar.Min)
	hi, found := f.point(r, 1, r.DataBar.Max)
	if !ok || !found {
		return nil
	}
	b := r.bar
	out := &CellBar{Axis: -1, Color: r.DataBar.Color, AxisColor: b.axisColor, Border: b.border, Gradient: b.gradient}
	x = max(min(x, max(lo, hi)), min(lo, hi))
	if x < 0 && !b.negativeSame {
		out.Color = b.negative
	}
	out.Negative = x < 0 && b.axis != "none"
	// Without values of both signs an automatic axis is not drawn.
	axis := -1.0
	switch b.axis {
	case "middle":
		axis = 0.5
	case "automatic":
		if lo < 0 && hi > 0 {
			axis = fraction(-lo / (hi - lo))
		} else if hi <= 0 && lo < 0 {
			axis = 1
		}
	}
	short, long := float64(max(0, min(b.minLength, 100)))/100, float64(max(0, min(b.maxLength, 100)))/100
	if axis < 0 {
		share := 1.0
		if hi > lo {
			share = fraction((x - lo) / (hi - lo))
		}
		out.End, out.Negative = short+float64(share*(long-short)), false
		return out
	}
	room, span := 1-axis, hi
	if x < 0 {
		room, span = axis, -lo
	}
	if b.axis == "middle" {
		span = max(math.Abs(lo), math.Abs(hi))
	}
	length := 0.0
	if span > 0 {
		length = fraction(math.Abs(x)/span) * room
	}
	out.Axis = axis
	if axis == 1 && b.axis == "automatic" || axis == 0 {
		out.Axis = -1
	}
	out.Start, out.End = axis, axis+length
	if x < 0 {
		out.Start, out.End = axis-length, axis
	}
	return out
}

// icon is the icon of a cell with the value x.
func (f *EffectiveFormats) icon(r *effectiveRule, x float64) *CellIcon {
	set := r.IconSet
	n := len(set.Points)
	// The largest sets have five icons.
	if n == 0 || n > maxPoints {
		return nil
	}
	index := 0
	for i := 1; i < n; i++ {
		p, ok := f.point(r, i, set.Points[i])
		if !ok {
			return nil
		}
		if x > p || x == p && !set.Points[i].Exclusive {
			index = i
		}
	}
	if set.Reverse {
		index = n - 1 - index
	}
	if index < len(r.icons) {
		if c := r.icons[index]; c.Set != "NoIcons" {
			return &c
		}
		return nil
	}
	return &CellIcon{Set: set.Name, Index: index}
}

// applyRules applies the conditional formats of the cell at ref over out.
func (f *EffectiveFormats) applyRules(out *EffectiveFormat, ref Ref) {
	var over overlay
	var v calc.Value
	read, scaled := false, false
	for _, r := range f.rules {
		if f.err != nil {
			break
		}
		if !r.covers(f, ref) {
			continue
		}
		if !read {
			v, read = calcValue(f.s.CellAt(ref.Row, ref.Column).Value()), true
		}
		number := v.Kind() == calc.KindNumber
		switch {
		case r.ColorScale != nil:
			if number && !scaled && over.fill == nil {
				if c, ok := f.scale(r, v.Num()); ok {
					over.fill, scaled = &Fill{Pattern: "solid", Foreground: c}, true
				}
			}
		case r.DataBar != nil:
			if number && out.DataBar == nil {
				if out.DataBar = f.dataBar(r, v.Num()); out.DataBar != nil {
					out.HideValue = out.HideValue || r.DataBar.HideValue
				}
			}
		case r.IconSet != nil:
			if number && out.Icon == nil {
				if out.Icon = f.icon(r, v.Num()); out.Icon != nil {
					out.HideValue = out.HideValue || r.IconSet.HideValue
				}
			}
		default:
			if f.holds(r, ref, v) {
				over.under(r.over)
				if r.StopIfTrue {
					over.over(&out.Style)
					return
				}
			}
		}
	}
	over.over(&out.Style)
}
