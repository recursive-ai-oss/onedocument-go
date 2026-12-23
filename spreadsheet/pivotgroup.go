package spreadsheet

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

// Grouped fields (ECMA-376 Part 1, 18.10.1.30 fieldGroup).

type pvGroup struct {
	base int // the field grouped; -1 when the file names none that exists
	// by is "range", a date part, or "discrete" for named groups of items.
	by                 string
	start, end         float64
	interval           float64
	autoStart, autoEnd bool
	items              []pvValue
	mapping            []int32 // base item to group item, -1 for none
}

func (g *pvGroup) clone() *pvGroup {
	if g == nil {
		return nil
	}
	out := *g
	out.items, out.mapping = slices.Clone(g.items), slices.Clone(g.mapping)
	return &out
}

// readGroup reads the fieldGroup of field i.
func (c *pvCache) readGroup(n markup.Node, i int) *pvGroup {
	g := &pvGroup{base: attrInt(n, "base", i), by: "range", interval: 1, autoStart: true, autoEnd: true}
	for item := range n.Child(nsMain, "groupItems").Elements() {
		v, ok := c.readItem(item)
		if !ok {
			v = pvValue{kind: pvBlank}
		}
		g.items = append(g.items, v)
	}
	if d := n.Child(nsMain, "discretePr"); !d.IsZero() {
		g.by = "discrete"
		for x := range d.Elements() {
			g.mapping = append(g.mapping, int32(attrInt(x, "v", -1)))
		}
		for j, at := range g.mapping {
			if int(at) >= len(g.items) {
				g.mapping[j] = -1
			}
		}
		return g
	}
	pr := n.Child(nsMain, "rangePr")
	if pr.IsZero() {
		return nil
	}
	if by := attr(pr, "groupBy"); by != "" {
		g.by = by
	}
	g.autoStart, g.autoEnd = attrBool(pr, "autoStart", true), attrBool(pr, "autoEnd", true)
	g.interval = attrFloat(pr, "groupInterval", 1)
	bound := func(number, date string) float64 {
		if s := attr(pr, date); s != "" {
			for _, layout := range isoLayouts[:3] {
				if t, err := time.Parse(layout, s); err == nil {
					return pivotSerial(t, c.ctx.Date1904)
				}
			}
		}
		return attrFloat(pr, number, 0)
	}
	g.start, g.end = bound("startNum", "startDate"), bound("endNum", "endDate")
	return g
}

var (
	monthNames   = []string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}
	quarterNames = []string{"Qtr1", "Qtr2", "Qtr3", "Qtr4"}
)

// build makes the group items for the items of the base field.
func (g *pvGroup) build(base []pvValue, ctx calc.NumberContext) error {
	switch g.by {
	case "discrete":
		return nil // the groups are named, not computed: see remapDiscrete
	case "range", "years", "quarters", "months", "days", "hours", "minutes", "seconds":
	default:
		return pivotInvalid("a field is grouped by " + strconv.Quote(g.by) + ", which is not known")
	}
	lo, hi := math.Inf(1), math.Inf(-1)
	whole := true
	for _, v := range base {
		if v.kind == pvNumber || v.kind == pvDate {
			lo, hi = min(lo, v.num), max(hi, v.num)
			whole = whole && v.num == math.Trunc(v.num)
		}
	}
	if lo > hi {
		lo, hi = 0, 0
	}
	if g.autoStart {
		g.start = lo
	}
	if g.autoEnd {
		g.end = hi
	}
	interval := g.interval
	if !(interval > 0) {
		interval = 1
	}
	tooMany := &diag.LimitError{Limit: "PivotGroups", Max: maxPivotGroups}
	var labels []string
	var place func(x float64) int
	date := func(x float64) string {
		return pvValue{kind: pvDate, num: x}.label(ctx)
	}
	switch g.by {
	case "range":
		// An end that falls on a boundary belongs to the group before it, as
		// in Excel: 0 to 20 by 10 is 0-9 and 10-20.
		n := max(math.Ceil((g.end-g.start)/interval), 1)
		if !(n >= 0 && n < maxPivotGroups) {
			return tooMany
		}
		integral := whole && interval == math.Trunc(interval)
		text := func(x float64) string { return strconv.FormatFloat(x, 'g', 15, 64) }
		for i := range int(n) {
			from := g.start + float64(float64(i)*interval)
			to := from + interval
			if integral && to != g.end {
				to--
			}
			labels = append(labels, text(from)+"-"+text(to))
		}
		after := g.start + float64(n*interval)
		labels = append(append([]string{"<" + text(g.start)}, labels...), ">"+text(after))
		place = func(x float64) int {
			switch {
			case x < g.start:
				return 0
			case x > g.end:
				return int(n) + 1
			}
			return 1 + int(min(math.Floor((x-g.start)/interval), n-1))
		}
	default:
		var inside []string
		var part func(t time.Time) int
		switch g.by {
		case "years":
			first, last := pivotTime(g.start, ctx.Date1904).Year(), pivotTime(g.end, ctx.Date1904).Year()
			if last-first >= maxPivotGroups || first < 0 || last > 10000 {
				return tooMany
			}
			for y := first; y <= last; y++ {
				inside = append(inside, strconv.Itoa(y))
			}
			part = func(t time.Time) int { return t.Year() - first }
		case "quarters":
			inside, part = quarterNames, func(t time.Time) int { return (int(t.Month()) - 1) / 3 }
		case "months":
			inside, part = monthNames, func(t time.Time) int { return int(t.Month()) - 1 }
		case "days":
			if interval > 1 {
				n := math.Floor((g.end-g.start)/interval) + 1
				if !(n >= 0 && n < maxPivotGroups) {
					return tooMany
				}
				for i := range int(n) {
					from := g.start + float64(float64(i)*interval)
					inside = append(inside, date(from)+" - "+date(min(from+interval-1, g.end)))
				}
				part = func(t time.Time) int { return int((pivotSerial(t, ctx.Date1904) - g.start) / interval) }
				break
			}
			// A leap year, so that 29 February has its place.
			for d := range 366 {
				inside = append(inside, time.Date(2000, 1, 1+d, 0, 0, 0, 0, time.UTC).Format("2-Jan"))
			}
			part = func(t time.Time) int {
				return time.Date(2000, t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).YearDay() - 1
			}
		case "hours", "minutes", "seconds":
			n := map[string]int{"hours": 24, "minutes": 60, "seconds": 60}[g.by]
			for i := range n {
				inside = append(inside, strconv.Itoa(i))
			}
			part = map[string]func(time.Time) int{"hours": time.Time.Hour, "minutes": time.Time.Minute,
				"seconds": time.Time.Second}[g.by]
		}
		labels = append(append([]string{"<" + date(g.start)}, inside...), ">"+date(g.end))
		place = func(x float64) int {
			switch {
			case x < g.start:
				return 0
			case x >= math.Floor(g.end)+1:
				return len(labels) - 1
			}
			return 1 + min(max(part(pivotTime(x, ctx.Date1904)), 0), len(inside)-1)
		}
	}
	g.items = g.items[:0]
	for _, l := range labels {
		g.items = append(g.items, pvValue{kind: pvText, text: l})
	}
	g.mapping = make([]int32, len(base))
	for i, v := range base {
		g.mapping[i] = -1
		if v.kind == pvNumber || v.kind == pvDate {
			g.mapping[i] = int32(place(v.num))
		}
	}
	return nil
}

// remapDiscrete keeps each value of the base field in the named group it was
// in; a new value gets a group of its own.
func (g *pvGroup) remapDiscrete(oldBase, newBase []pvValue, ctx calc.NumberContext) {
	was := map[pvValue]int32{}
	for i, v := range oldBase {
		if i < len(g.mapping) {
			was[v.key()] = g.mapping[i]
		}
	}
	mapping := make([]int32, len(newBase))
	for i, v := range newBase {
		at, ok := was[v.key()]
		if !ok {
			label := v.label(ctx)
			j := slices.IndexFunc(g.items, func(o pvValue) bool { return strings.EqualFold(o.text, label) })
			if j < 0 {
				j = len(g.items)
				g.items = append(g.items, pvValue{kind: pvText, text: label})
			}
			at = int32(j)
		}
		mapping[i] = at
	}
	g.mapping = mapping
}

// element renders the fieldGroup of field i.
func (c *pvCache) groupElem(g *pvGroup, i int) *elem {
	e := el("fieldGroup")
	// A field grouped in place names the field that groups it further.
	if g.base == i {
		for j, f := range c.fields {
			if j != i && f.group != nil && f.group.base == i {
				e.num("par", j)
				break
			}
		}
	}
	if g.base >= 0 {
		e.num("base", g.base)
	}
	if g.by == "discrete" {
		d := el("discretePr").num("count", len(g.mapping))
		for _, at := range g.mapping {
			d.add(el("x", "v", strconv.Itoa(int(max(at, 0)))))
		}
		e.add(d)
	} else {
		pr := el("rangePr")
		if !g.autoStart {
			pr.set("autoStart", "0")
		}
		if !g.autoEnd {
			pr.set("autoEnd", "0")
		}
		if g.by == "range" {
			pr.set("startNum", formatFloat(g.start)).set("endNum", formatFloat(g.end))
		} else {
			pr.set("groupBy", g.by).set("startDate", pivotISO(g.start, c.ctx.Date1904)).
				set("endDate", pivotISO(g.end, c.ctx.Date1904))
		}
		if g.interval != 1 {
			pr.set("groupInterval", formatFloat(g.interval))
		}
		e.add(pr)
	}
	if len(g.items) > 0 {
		list := el("groupItems").num("count", len(g.items))
		for _, v := range g.items {
			list.add(c.itemElem(v))
		}
		e.add(list)
	}
	return e
}
