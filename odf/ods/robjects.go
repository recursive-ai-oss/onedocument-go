package ods

import (
	"encoding/base64"
	"encoding/hex"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/spreadsheet"
)

const nsConfig = "urn:oasis:names:tc:opendocument:xmlns:config:1.0"

// features adds to the workbook everything that stands around the cells.
func (r *reader) features(wb *spreadsheet.Workbook, body markup.Node, sheets []*sheetState) error {
	validations := map[string]markup.Node{}
	for n := range body.Child(odf.NSTable, "content-validations").Elements() {
		validations[attr(n, odf.NSTable, "name")] = n
	}
	settings, err := r.viewSettings()
	if err != nil {
		return err
	}
	rules := 0
	visible := len(sheets)
	for _, s := range sheets {
		for _, c := range s.notes {
			author := c.author
			if err := s.out.SetComment(c.at, author, c.text); err != nil {
				r.lose("comments", "a comment cannot be stored")
			}
		}
		for _, c := range s.charts {
			r.addChart(wb, s, c)
		}
		for _, p := range s.pics {
			if err := s.out.AddPicture(p.at, p.picture); err != nil {
				r.lose("pictures", "a picture cannot be stored")
			}
		}
		for _, name := range slices.Sorted(mapKeys(s.validated)) {
			a := s.validated[name]
			n, ok := validations[name]
			if !ok {
				r.defect("validation-missing", "a validation that is not defined is left out")
				continue
			}
			if rules++; rules > maxItems {
				break
			}
			if a.full {
				r.lose("validations", "a validation over very many separate cells covers part of them")
			}
			v, ok := r.validation(n, a.ranges())
			if !ok {
				r.lose("validations", "a validation that cannot be read is left out")
				continue
			}
			if err := s.out.AddValidation(v); err != nil {
				r.lose("validations", "a validation cannot be stored")
			}
		}
		if err := r.conditionalFormats(s); err != nil {
			return err
		}
		if err := r.localNames(wb, s.node, s.name); err != nil {
			return err
		}
		if a := attr(s.node, odf.NSTable, "print-ranges"); a != "" {
			var ranges []spreadsheet.Range
			for _, one := range splitAddresses(a) {
				if p := parseAddress(one); p.valid && len(ranges) < maxItems {
					ranges = append(ranges, p.cells())
				}
			}
			if len(ranges) > 0 {
				if err := s.out.SetPrintArea(ranges...); err != nil {
					r.lose("print-ranges", "the print ranges cannot be stored")
				}
			}
		}
		if s.titleRows[0] > 0 || s.titleCols[0] > 0 {
			if err := s.out.SetPrintTitles(s.titleRows[0], s.titleRows[1], s.titleCols[0], s.titleCols[1]); err != nil {
				r.lose("print-titles", "the print titles cannot be stored")
			}
		}
		view := settings[attr(s.node, odf.NSTable, "name")]
		table, _ := r.set.Find("table", attr(s.node, odf.NSTable, "style-name"))
		properties := table.Node.Child(odf.NSStyle, "table-properties")
		for a := range properties.Attrs() {
			if a.Name.Local == "tab-color" {
				if c, ok := parseColor(a.Value); ok {
					view.TabColor = c
				}
			}
		}
		if view != (spreadsheet.View{}) {
			if err := s.out.SetView(view); err != nil {
				r.lose("views", "a sheet view cannot be stored")
			}
		}
		if err := r.pageSetup(s, table); err != nil {
			return err
		}
		if attr(s.node, odf.NSTable, "protected") == "true" {
			if err := s.out.Protect("", tableProtection(s.node)); err != nil {
				r.lose("protection", "the protection of a sheet cannot be stored")
			}
			r.password(s.node, "protection-key", s.out)
		}
		if attr(properties, odf.NSTable, "display") == "false" && visible > 1 {
			if err := s.out.SetVisibility(spreadsheet.Hidden); err != nil {
				r.lose("hidden-sheets", "a sheet cannot be hidden")
			} else {
				visible--
			}
		}
	}
	if attr(body, odf.NSTable, "structure-protected") == "true" {
		if err := wb.Protect("", spreadsheet.WorkbookProtection{LockStructure: true}); err != nil {
			r.lose("protection", "the protection of the workbook cannot be stored")
		}
		r.password(body, "protection-key", wb)
	}
	if err := r.localNames(wb, body, ""); err != nil {
		return err
	}
	r.databaseRanges(wb, body, sheets)
	return r.properties(wb)
}

func mapKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// sheetName gives the name in the workbook of a table of a file.
func (r *reader) sheetName(name string) string {
	if to, ok := r.renamed[fold(name)]; ok {
		return to
	}
	return name
}

func (r *reader) localNames(wb *spreadsheet.Workbook, holder markup.Node, sheet string) error {
	for n := range holder.Child(odf.NSTable, "named-expressions").Elements() {
		d := spreadsheet.DefinedName{Name: attr(n, odf.NSTable, "name"), Sheet: sheet}
		switch {
		case n.Is(odf.NSTable, "named-range"):
			a := parseAddress(attr(n, odf.NSTable, "cell-range-address"))
			if a.valid {
				d.Formula = a.formula(r.sheetName(a.sheet))
			}
		case n.Is(odf.NSTable, "named-expression"):
			if f := r.formula(attr(n, odf.NSTable, "expression")); f.ok {
				d.Formula = f.text
			}
		}
		if d.Formula == "" {
			r.defect("bad-name", "a name that cannot be read is left out")
			continue
		}
		if !r.item() {
			return nil
		}
		if err := wb.DefineName(d); err != nil {
			r.defect("bad-name", "a name that a workbook cannot hold is left out")
		}
	}
	return nil
}

// databaseRanges gives a sheet its filter from the range with filter buttons,
// and keeps other named ranges as names.
func (r *reader) databaseRanges(wb *spreadsheet.Workbook, body markup.Node, sheets []*sheetState) {
	filtered := map[*spreadsheet.Sheet]bool{}
	for n := range body.Child(odf.NSTable, "database-ranges").Elements() {
		a := parseAddress(attr(n, odf.NSTable, "target-range-address"))
		if !n.Is(odf.NSTable, "database-range") || !a.valid {
			continue
		}
		name, sheet := attr(n, odf.NSTable, "name"), r.sheetName(a.sheet)
		i := slices.IndexFunc(sheets, func(s *sheetState) bool { return fold(s.name) == fold(sheet) })
		if i < 0 || !r.item() {
			continue
		}
		out := sheets[i].out
		if !n.Child(odf.NSTable, "filter").IsZero() || !n.Child(odf.NSTable, "sort").IsZero() {
			r.lose("filters", "filter and sort settings are left out; hidden rows stay hidden")
		}
		switch {
		case attr(n, odf.NSTable, "display-filter-buttons") == "true" && !filtered[out]:
			filtered[out] = true
			if err := out.SetAutoFilter(a.cells()); err != nil {
				r.lose("filters", "a filter cannot be stored")
			}
		case !strings.HasPrefix(name, "__"):
			a.abs = [4]bool{true, true, true, true}
			if err := wb.DefineName(spreadsheet.DefinedName{Name: name, Formula: a.formula(sheet)}); err != nil {
				r.lose("database-ranges", "a database range cannot be stored")
			}
		}
	}
}

// viewSettings reads how each table was shown from settings.xml, which is
// LibreOffice's vocabulary (Part 3, 3.10).
func (r *reader) viewSettings() (map[string]spreadsheet.View, error) {
	out := map[string]spreadsheet.View{}
	holders, err := r.p.Elements("settings")
	if err != nil {
		return nil, err
	}
	for _, h := range holders {
		grid := true
		for n := range h.Descendants() {
			if n.Is(nsConfig, "config-item") && attr(n, nsConfig, "name") == "ShowGrid" &&
				n.Parent().Parent().Is(nsConfig, "config-item-map-indexed") {
				grid = n.Text() != "false"
			}
		}
		for n := range h.Descendants() {
			if !n.Is(nsConfig, "config-item-map-named") || attr(n, nsConfig, "name") != "Tables" {
				continue
			}
			for e := range n.Elements() {
				items := map[string]string{}
				for i := range e.Elements() {
					items[attr(i, nsConfig, "name")] = i.Text()
				}
				number := func(name string) int {
					v, _ := strconv.Atoi(items[name])
					return max(0, v)
				}
				v := spreadsheet.View{HideGridLines: !grid}
				if g, ok := items["ShowGrid"]; ok {
					v.HideGridLines = g == "false"
				}
				// Split mode 2 freezes; the position is then a count of cells.
				if items["HorizontalSplitMode"] == "2" {
					v.FrozenColumns = min(number("HorizontalSplitPosition"), spreadsheet.MaxColumns-1)
				}
				if items["VerticalSplitMode"] == "2" {
					v.FrozenRows = min(number("VerticalSplitPosition"), spreadsheet.MaxRows-1)
				}
				if z := number("ZoomValue"); z >= 10 && z <= 400 && z != 100 {
					v.ZoomPercent = z
				}
				out[attr(e, nsConfig, "name")] = v
			}
		}
	}
	return out, nil
}

// condition is what a validation or a conditional format tests (Part 3,
// 19.600 and 19.472).
type condition struct {
	kind     string // whole, decimal, date, time, textLength, list, custom, or "" for the value of a cell
	operator string
	args     []string
}

// arguments splits at the separators that are outside quotes and brackets.
func arguments(s string) []string {
	var out []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')' || c == ']' || c == '}':
			depth--
		case (c == ',' || c == ';') && depth == 0:
			out = append(out, strings.TrimSpace(s[start:i]))
			start = i + 1
		}
	}
	return append(out, strings.TrimSpace(s[start:]))
}

var comparisons = []struct{ sign, name string }{{"<=", "lessThanOrEqual"}, {">=", "greaterThanOrEqual"},
	{"!=", "notEqual"}, {"<>", "notEqual"}, {"<", "lessThan"}, {">", "greaterThan"}, {"=", "equal"}}

// call returns what stands between the parentheses of name(...).
func call(s, name string) (string, bool) {
	rest, ok := strings.CutPrefix(s, name+"(")
	if !ok || !strings.HasSuffix(rest, ")") {
		return "", false
	}
	return rest[:len(rest)-1], true
}

func parseCondition(s string) (condition, bool) {
	var c condition
	s = strings.TrimSpace(s)
	if prefix, rest, ok := strings.Cut(s, ":"); ok && prefix != "" && strings.Trim(prefix, "abcdefghijklmnopqrstuvwxyz") == "" {
		s = rest
	}
	for name, kind := range map[string]string{"whole-number": "whole", "decimal-number": "decimal", "date": "date", "time": "time"} {
		if rest, ok := strings.CutPrefix(s, "cell-content-is-"+name+"()"); ok {
			c.kind = kind
			rest = strings.TrimSpace(rest)
			if s, ok = strings.CutPrefix(rest, "and "); !ok {
				return c, false
			}
			s = strings.TrimSpace(s)
			break
		}
	}
	if list, ok := call(s, "cell-content-is-in-list"); ok {
		c.kind, c.args = "list", arguments(list)
		return c, true
	}
	if f, ok := call(s, "is-true-formula"); ok {
		c.kind, c.args = "custom", []string{f}
		return c, true
	}
	subject := "cell-content"
	if strings.HasPrefix(s, "cell-content-text-length") {
		subject, c.kind = "cell-content-text-length", "textLength"
	}
	for _, between := range [...]struct{ name, operator string }{{"-is-between", "between"}, {"-is-not-between", "notBetween"}} {
		if a, ok := call(s, subject+between.name); ok {
			c.operator, c.args = between.operator, arguments(a)
			return c, len(c.args) == 2
		}
	}
	rest, ok := strings.CutPrefix(s, subject+"()")
	if !ok {
		return c, false
	}
	rest = strings.TrimSpace(rest)
	for _, op := range comparisons {
		if value, ok := strings.CutPrefix(rest, op.sign); ok {
			c.operator, c.args = op.name, []string{strings.TrimSpace(value)}
			return c, true
		}
	}
	return c, false
}

// operand translates a formula of a condition, whose relative references are
// read from base, to be read from anchor.
func (r *reader) operand(text string, base, anchor spreadsheet.Ref) (string, bool) {
	f, err := r.parseFormula(text)
	if err != nil {
		return "", false
	}
	if base.Valid() && base != anchor {
		f = f.Shift(anchor.Row-base.Row, anchor.Column-base.Column)
	}
	return f.Format(calc.Stored()), true
}

func baseCell(s string, fallback spreadsheet.Ref) spreadsheet.Ref {
	if a := parseAddress(s); a.valid && a.from.Valid() {
		return a.from
	}
	return fallback
}

func (r *reader) validation(n markup.Node, ranges []spreadsheet.Range) (spreadsheet.Validation, bool) {
	v := spreadsheet.Validation{Ranges: ranges, AllowBlank: attr(n, odf.NSTable, "allow-empty-cell") != "false",
		HideDropDown: attr(n, odf.NSTable, "display-list") == "none", ErrorStyle: "stop", Type: "none"}
	if len(ranges) == 0 {
		return v, false
	}
	if text := attr(n, odf.NSTable, "condition"); text != "" {
		c, ok := parseCondition(text)
		if !ok || len(c.args) == 0 {
			return v, false
		}
		v.Type, v.Operator = c.kind, c.operator
		anchor := ranges[0].From
		base := baseCell(attr(n, odf.NSTable, "base-cell-address"), anchor)
		literals := c.kind == "list"
		for _, a := range c.args {
			literals = literals && len(a) >= 2 && a[0] == '"' && a[len(a)-1] == '"'
		}
		switch {
		case literals:
			items := make([]string, len(c.args))
			for i, a := range c.args {
				items[i] = strings.ReplaceAll(a[1:len(a)-1], `""`, `"`)
			}
			v.Formula1 = `"` + strings.ReplaceAll(strings.Join(items, ","), `"`, `""`) + `"`
		default:
			if v.Formula1, ok = r.operand(c.args[0], base, anchor); !ok {
				return v, false
			}
			if len(c.args) > 1 {
				if v.Formula2, ok = r.operand(c.args[1], base, anchor); !ok {
					return v, false
				}
			}
		}
		if v.Type == "" {
			v.Type = "decimal"
		}
	}
	lines := func(m markup.Node) string {
		var out []string
		for p := range m.Elements() {
			if p.Is(odf.NSText, "p") && len(out) < 64 {
				t, _, err := r.text([]markup.Node{p}, nil)
				if err == nil {
					out = append(out, t)
				}
			}
		}
		return strings.Join(out, "\n")
	}
	if m := n.Child(odf.NSTable, "help-message"); !m.IsZero() {
		v.ShowPrompt = attr(m, odf.NSTable, "display") == "true"
		v.PromptTitle, v.Prompt = attr(m, odf.NSTable, "title"), lines(m)
	}
	if m := n.Child(odf.NSTable, "error-message"); !m.IsZero() {
		v.ShowError = attr(m, odf.NSTable, "display") == "true"
		v.ErrorTitle, v.Error = attr(m, odf.NSTable, "title"), lines(m)
		if t := attr(m, odf.NSTable, "message-type"); t == "warning" || t == "information" {
			v.ErrorStyle = t
		}
	}
	return v, true
}

// conditionalFormats adds the formats LibreOffice lists with the table, or
// else those the maps of cell styles describe.
func (r *reader) conditionalFormats(s *sheetState) error {
	added := 0
	add := func(ranges []spreadsheet.Range, rules []spreadsheet.ConditionalRule) {
		if len(rules) == 0 || len(ranges) == 0 || added >= maxItems {
			return
		}
		added++
		if err := s.out.AddConditionalFormat(ranges, rules...); err != nil {
			r.lose("conditional-formats", "a conditional format cannot be stored")
		}
	}
	listed := s.node.Child(nsCalcext, "conditional-formats")
	for g := range listed.Elements() {
		var ranges []spreadsheet.Range
		for _, one := range splitAddresses(attr(g, nsCalcext, "target-range-address")) {
			if a := parseAddress(one); a.valid && len(ranges) < maxRects {
				ranges = append(ranges, a.cells())
			}
		}
		if len(ranges) == 0 {
			continue
		}
		var rules []spreadsheet.ConditionalRule
		for n := range g.Elements() {
			if len(rules) == 64 {
				break
			}
			rule, ok := r.extensionRule(n, ranges[0].From)
			if !ok {
				r.lose("conditional-formats", "a condition that cannot be read is left out")
				continue
			}
			rules = append(rules, rule)
		}
		add(ranges, rules)
	}
	if !listed.IsZero() {
		return nil
	}
	for _, name := range slices.Sorted(mapKeys(s.styled)) {
		a := s.styled[name]
		if a.full {
			r.lose("conditional-formats", "a condition over very many separate cells covers part of them")
		}
		ranges := a.ranges()
		st, _ := r.set.Find(cellFamily, name)
		var rules []spreadsheet.ConditionalRule
		for m := range st.Node.Elements() {
			if !m.Is(odf.NSStyle, "map") || len(rules) == 64 {
				continue
			}
			c, ok := parseCondition(attr(m, odf.NSStyle, "condition"))
			if !ok {
				r.lose("conditional-formats", "a condition that cannot be read is left out")
				continue
			}
			rule := spreadsheet.ConditionalRule{Type: "cellIs", Operator: c.operator}
			if c.kind == "custom" {
				rule.Type = "expression"
			}
			base := baseCell(attr(m, odf.NSStyle, "base-cell-address"), ranges[0].From)
			for _, arg := range c.args {
				f, ok := r.operand(arg, base, ranges[0].From)
				if !ok {
					break
				}
				rule.Formulas = append(rule.Formulas, f)
			}
			if d, ok := r.styles.differential(attr(m, odf.NSStyle, "apply-style-name")); ok && len(rule.Formulas) == len(c.args) {
				rule.Style = &d
				rules = append(rules, rule)
			} else {
				r.lose("conditional-formats", "a condition that cannot be read is left out")
			}
		}
		add(ranges, rules)
	}
	return nil
}

var thresholdTypes = map[string]string{"minimum": "min", "maximum": "max", "auto-minimum": "min", "auto-maximum": "max",
	"number": "num", "percent": "percent", "percentile": "percentile", "formula": "formula"}

func (r *reader) threshold(n markup.Node, anchor spreadsheet.Ref) (spreadsheet.Threshold, bool) {
	t := spreadsheet.Threshold{Type: thresholdTypes[attr(n, nsCalcext, "type")]}
	switch t.Type {
	case "":
		return t, false
	case "min", "max":
		return t, true
	}
	var ok bool
	t.Value, ok = r.operand(attr(n, nsCalcext, "value"), anchor, anchor)
	return t, ok
}

var periods = map[string]string{"today": "today", "yesterday": "yesterday", "tomorrow": "tomorrow",
	"last-7-days": "last7Days", "this-week": "thisWeek", "last-week": "lastWeek", "next-week": "nextWeek",
	"this-month": "thisMonth", "last-month": "lastMonth", "next-month": "nextMonth"}

func (r *reader) extensionRule(n markup.Node, anchor spreadsheet.Ref) (spreadsheet.ConditionalRule, bool) {
	var rule spreadsheet.ConditionalRule
	if n.NamespaceURI() != nsCalcext {
		return rule, false
	}
	style := func(local string) bool {
		d, ok := r.styles.differential(attr(n, nsCalcext, local))
		rule.Style = &d
		return ok
	}
	base := baseCell(attr(n, nsCalcext, "base-cell-address"), anchor)
	switch n.LocalName() {
	case "condition":
		if !style("apply-style-name") {
			return rule, false
		}
		return rule, r.extensionCondition(&rule, attr(n, nsCalcext, "value"), base, anchor)
	case "date-is":
		rule.Type, rule.TimePeriod = "timePeriod", periods[attr(n, nsCalcext, "date")]
		return rule, style("style") && rule.TimePeriod != ""
	case "color-scale":
		rule.Type = "colorScale"
		for e := range n.Elements() {
			at, ok := r.threshold(e, anchor)
			c, colored := parseColor(attr(e, nsCalcext, "color"))
			if !ok || !colored || len(rule.ColorScale) == 3 {
				return rule, false
			}
			rule.ColorScale = append(rule.ColorScale, spreadsheet.ScaleStop{At: at, Color: c})
		}
		return rule, len(rule.ColorScale) >= 2
	case "data-bar":
		bar := &spreadsheet.DataBar{}
		bar.Color, _ = parseColor(attr(n, nsCalcext, "positive-color"))
		var ends []spreadsheet.Threshold
		for e := range n.Elements() {
			if at, ok := r.threshold(e, anchor); ok && len(ends) < 2 {
				ends = append(ends, at)
			}
		}
		if len(ends) != 2 {
			return rule, false
		}
		bar.Min, bar.Max = ends[0], ends[1]
		rule.Type, rule.DataBar = "dataBar", bar
		return rule, true
	case "icon-set":
		set := &spreadsheet.IconSet{Name: attr(n, nsCalcext, "icon-set-type")}
		for e := range n.Elements() {
			at, ok := r.threshold(e, anchor)
			if !ok || len(set.Points) == 5 {
				return rule, false
			}
			set.Points = append(set.Points, at)
		}
		rule.Type, rule.IconSet = "iconSet", set
		return rule, len(set.Points) >= 3
	}
	return rule, false
}

// extensionCondition reads calcext:value, LibreOffice's way to write a test.
func (r *reader) extensionCondition(rule *spreadsheet.ConditionalRule, s string, base, anchor spreadsheet.Ref) bool {
	operands := func(args ...string) bool {
		for _, a := range args {
			f, ok := r.operand(a, base, anchor)
			if !ok {
				return false
			}
			rule.Formulas = append(rule.Formulas, f)
		}
		return true
	}
	rule.Type = "cellIs"
	for _, op := range comparisons {
		if v, ok := strings.CutPrefix(s, op.sign); ok {
			rule.Operator = op.name
			return operands(v)
		}
	}
	for _, between := range [...]struct{ name, operator string }{{"between", "between"}, {"not-between", "notBetween"}} {
		if a, ok := call(s, between.name); ok {
			rule.Operator = between.operator
			args := arguments(a)
			return len(args) == 2 && operands(args...)
		}
	}
	if f, ok := call(s, "formula-is"); ok {
		rule.Type = "expression"
		return operands(f)
	}
	switch s {
	case "unique":
		rule.Type = "uniqueValues"
		return true
	case "duplicate":
		rule.Type = "duplicateValues"
		return true
	case "above-average", "below-average", "above-equal-average", "below-equal-average":
		rule.Type, rule.Below, rule.OrEqual = "aboveAverage", strings.HasPrefix(s, "below"), strings.Contains(s, "equal")
		return true
	}
	for _, top := range [...]struct {
		name            string
		percent, bottom bool
	}{{"top-elements", false, false}, {"bottom-elements", false, true}, {"top-percent", true, false}, {"bottom-percent", true, true}} {
		if a, ok := call(s, top.name); ok {
			n, err := strconv.Atoi(strings.TrimSpace(a))
			rule.Type, rule.Rank, rule.Percent, rule.Bottom = "top10", n, top.percent, top.bottom
			return err == nil && n > 0
		}
	}
	cell := anchor.String()
	for _, t := range [...]struct{ name, kind, operator, formula string }{
		{"begins-with", "beginsWith", "beginsWith", "LEFT(%c,LEN(%t))=%t"},
		{"ends-with", "endsWith", "endsWith", "RIGHT(%c,LEN(%t))=%t"},
		{"contains-text", "containsText", "containsText", "NOT(ISERROR(SEARCH(%t,%c)))"},
		{"not-contains-text", "notContainsText", "notContains", "ISERROR(SEARCH(%t,%c))"},
	} {
		if a, ok := call(s, t.name); ok && len(a) >= 2 && a[0] == '"' && a[len(a)-1] == '"' {
			rule.Type, rule.Operator = t.kind, t.operator
			rule.Text = strings.ReplaceAll(a[1:len(a)-1], `""`, `"`)
			rule.Formulas = []string{strings.NewReplacer("%c", cell, "%t", a).Replace(t.formula)}
			return true
		}
	}
	return false
}

// emu is a length in the units of drawings, 12700 to the point.
func emu(s string) int64 {
	v, ok := odf.ParseLength(s)
	if !ok || v <= 0 {
		return 0
	}
	return int64(math.Round(min(v, 1e6) * 12700))
}

var pictureTypes = map[string]string{"png": "image/png", "jpg": "image/jpeg", "jpeg": "image/jpeg", "gif": "image/gif",
	"bmp": "image/bmp", "tif": "image/tiff", "tiff": "image/tiff", "svg": "image/svg+xml", "emf": "image/x-emf",
	"wmf": "image/x-wmf"}

// picture takes a frame anchored at a cell.
func (r *reader) picture(s *sheetState, frame markup.Node, at spreadsheet.Ref) {
	image := frame.Child(odf.NSDraw, "image")
	if object := frame.Child(odf.NSDraw, "object"); !object.IsZero() {
		r.chart(s, frame, object, at)
		return
	}
	if image.IsZero() {
		r.lose("charts", "charts and embedded objects are left out")
		return
	}
	href := strings.TrimPrefix(attr(image, odf.NSXLink, "href"), "./")
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(href), "."))
	contentType := pictureTypes[ext]
	if contentType == "" || !r.p.Has(href) {
		r.lose("pictures", "a picture that is linked or of an unknown type is left out")
		return
	}
	data, err := r.p.Read(href)
	if err != nil {
		r.lose("pictures", "a picture cannot be read")
		return
	}
	if !r.item() {
		return
	}
	p := spreadsheet.Picture{Data: data, ContentType: contentType, Extension: ext,
		Width: drawing.EMU(emu(attr(frame, odf.NSSVG, "width"))), Height: drawing.EMU(emu(attr(frame, odf.NSSVG, "height")))}
	p.Description = frame.Child(odf.NSSVG, "desc").Text()
	if p.Description == "" {
		p.Description = frame.Child(odf.NSSVG, "title").Text()
	}
	if p.Width > 0 && p.Height > 0 {
		s.pics = append(s.pics, picture{at, p})
	}
}

// floating takes the frames that are placed on the sheet and not in a cell.
// Their cell follows from standard column widths and row heights.
func (r *reader) floating(s *sheetState) {
	for n := range s.node.Child(odf.NSTable, "shapes").Elements() {
		if !n.Is(odf.NSDraw, "frame") {
			r.lose("shapes", "drawn shapes are left out")
			continue
		}
		x, _ := odf.ParseLength(attr(n, odf.NSSVG, "x"))
		y, _ := odf.ParseLength(attr(n, odf.NSSVG, "y"))
		at := spreadsheet.Ref{Row: 1 + int(min(max(y, 0)/15, spreadsheet.MaxRows-1)),
			Column: 1 + int(min(max(x, 0)/48, spreadsheet.MaxColumns-1))}
		if x > 0 || y > 0 {
			r.approximate("picture-positions", "a picture or chart placed on the sheet starts at a cell")
		}
		r.picture(s, n, at)
	}
}

// tableProtection reads what a protected table lets its reader do, which
// OpenDocument 1.3 has in LibreOffice's element.
func tableProtection(table markup.Node) spreadsheet.Protection {
	var p spreadsheet.Protection
	for e := range table.Elements() {
		if e.LocalName() != "table-protection" {
			continue
		}
		for a := range e.Attrs() {
			switch a.Name.Local {
			case "select-protected-cells":
				p.NoSelectLocked = a.Value == "false"
			case "select-unprotected-cells":
				p.NoSelectUnlocked = a.Value == "false"
			}
		}
	}
	return p
}

// pageBreak reports a row or column style that starts a page.
func (r *reader) pageBreak(family string, n markup.Node) bool {
	st, ok := r.set.Find(family, attr(n, odf.NSTable, "style-name"))
	if !ok {
		return false
	}
	v, _ := r.set.Property(st, family+"-properties", odf.NSFO, "break-before")
	return v == "page"
}

var paperSizes = []struct {
	code          int
	width, height float64
}{{1, 612, 792}, {5, 612, 1008}, {8, 842, 1191}, {9, 595, 842}, {11, 420, 595}}

// pageSetup follows a table's style to its master page and page layout.
func (r *reader) pageSetup(s *sheetState, table odf.Style) error {
	if table.Node.IsZero() {
		return nil
	}
	master, ok := r.set.FindMaster(odf.MasterPageFamily, attr(table.Node, odf.NSStyle, "master-page-name"))
	if !ok {
		return nil
	}
	layout, ok := r.set.FindMaster(odf.PageLayoutFamily, attr(master.Node, odf.NSStyle, "page-layout-name"))
	if !ok {
		return nil
	}
	properties := layout.Node.Child(odf.NSStyle, "page-layout-properties")
	length := func(local string) (float64, bool) {
		v, ok := odf.ParseLength(attr(properties, odf.NSFO, local))
		return v, ok
	}
	var p spreadsheet.PageSetup
	switch attr(properties, odf.NSStyle, "print-orientation") {
	case "landscape":
		p.Orientation = "landscape"
	case "portrait":
		p.Orientation = "portrait"
	}
	width, wok := length("page-width")
	height, hok := length("page-height")
	if wok && hok {
		if p.Orientation == "" && width != height {
			p.Orientation = "portrait"
			if width > height {
				p.Orientation = "landscape"
			}
		}
		for _, size := range paperSizes {
			if math.Abs(min(width, height)-size.width) < 2 && math.Abs(max(width, height)-size.height) < 2 {
				p.PaperSize = size.code
			}
		}
	}
	number := func(local string) int {
		v, _ := strconv.Atoi(strings.TrimSuffix(attr(properties, odf.NSStyle, local), "%"))
		return max(0, min(v, 32767))
	}
	if v := number("scale-to"); v >= 10 && v <= 400 && v != 100 {
		p.ScalePercent = v
	}
	if x, y := number("scale-to-X"), number("scale-to-Y"); x > 0 || y > 0 {
		p.FitToPage, p.FitToWidth, p.FitToHeight = true, x, y
	} else if number("scale-to-pages") == 1 {
		p.FitToPage, p.FitToWidth, p.FitToHeight = true, 1, 1
	}
	centering := attr(properties, odf.NSStyle, "table-centering")
	p.CenterHorizontally = centering == "horizontal" || centering == "both"
	p.CenterVertically = centering == "vertical" || centering == "both"
	print := strings.Fields(attr(properties, odf.NSStyle, "print"))
	p.PrintGridLines, p.PrintHeadings = slices.Contains(print, "grid"), slices.Contains(print, "headers")

	margins := spreadsheet.PageMargins{Left: 0.7, Right: 0.7, Top: 0.75, Bottom: 0.75, Header: 0.3, Footer: 0.3}
	stated := false
	inches := func(local string, to *float64) {
		v, ok := length(local)
		if !ok {
			v, ok = length("margin")
		}
		if ok && v >= 0 && v < 3000 {
			*to, stated = math.Round(v/72*10000)/10000, true
		}
	}
	inches("margin-left", &margins.Left)
	inches("margin-right", &margins.Right)
	inches("margin-top", &margins.Top)
	inches("margin-bottom", &margins.Bottom)
	// A header stands in the page's margin and takes its height from the body.
	for _, band := range [...]struct {
		local, style  string
		margin, inner *float64
		code          *string
	}{{"header", "header-style", &margins.Top, &margins.Header, &p.Header},
		{"footer", "footer-style", &margins.Bottom, &margins.Footer, &p.Footer}} {
		n := master.Node.Child(odf.NSStyle, band.local)
		if n.IsZero() || attr(n, odf.NSStyle, "display") == "false" {
			continue
		}
		text, err := r.headerText(n)
		if err != nil {
			return err
		}
		*band.code = text
		box := layout.Node.Child(odf.NSStyle, band.style).Child(odf.NSStyle, "header-footer-properties")
		height, ok := odf.ParseLength(attr(box, odf.NSSVG, "height"))
		if !ok {
			height, ok = odf.ParseLength(attr(box, odf.NSFO, "min-height"))
		}
		if ok && stated && height >= 0 && height < 3000 {
			*band.inner = *band.margin
			*band.margin = math.Round((*band.margin+height/72)*10000) / 10000
		}
	}
	if stated {
		p.Margins = &margins
	}
	p.RowBreaks, p.ColumnBreaks = s.rowBreaks, s.colBreaks
	if len(p.RowBreaks)+len(p.ColumnBreaks) == 0 && p.Orientation == "" && p.PaperSize == 0 && !stated && p.Header == "" && p.Footer == "" && p.ScalePercent == 0 && !p.FitToPage {
		return nil
	}
	if err := s.out.SetPageSetup(p); err != nil {
		r.lose("page-setup", "a page setup cannot be stored")
	}
	return nil
}

var headerFields = map[string]string{"page-number": "&P", "page-count": "&N", "date": "&D", "time": "&T",
	"file-name": "&F", "sheet-name": "&A"}

// headerText writes a header as SpreadsheetML's codes (ECMA-376 Part 1,
// 18.3.1.46 and following).
func (r *reader) headerText(n markup.Node) (string, error) {
	var out strings.Builder
	var walk func(markup.Node, int)
	walk = func(p markup.Node, depth int) {
		for e := p.FirstChild(); !e.IsZero() && out.Len() < 255; e = e.Next() {
			switch {
			case e.Kind() == markup.TextNode || e.Kind() == markup.CDATANode:
				out.WriteString(strings.ReplaceAll(e.Text(), "&", "&&"))
			case e.Kind() != markup.ElementNode || depth > 16:
			case e.NamespaceURI() == odf.NSText && headerFields[e.LocalName()] != "":
				out.WriteString(headerFields[e.LocalName()])
			case e.Is(odf.NSText, "s"):
				out.WriteByte(' ')
			default:
				walk(e, depth+1)
			}
		}
	}
	lines := func(holder markup.Node) {
		first := true
		for p := range holder.Elements() {
			if p.Is(odf.NSText, "p") {
				if !first {
					out.WriteByte('\n')
				}
				first = false
				walk(p, 0)
			}
		}
	}
	regions := false
	for _, region := range [...]struct{ local, code string }{{"region-left", "&L"}, {"region-center", "&C"}, {"region-right", "&R"}} {
		if g := n.Child(odf.NSStyle, region.local); !g.IsZero() {
			regions = true
			out.WriteString(region.code)
			lines(g)
		}
	}
	if !regions {
		out.WriteString("&C")
		lines(n)
	}
	if s := out.String(); s != "&C" && s != "&L&C&R" {
		return s, nil
	}
	return "", nil
}

func (r *reader) properties(wb *spreadsheet.Workbook) error {
	m, err := r.p.Metadata()
	if err != nil {
		return err
	}
	props, err := wb.Properties()
	if err != nil {
		return err
	}
	for _, f := range [...]struct {
		field docprops.Field
		value string
	}{{docprops.Title, m.Title}, {docprops.Subject, m.Subject}, {docprops.Description, m.Description},
		{docprops.Creator, m.InitialCreator}, {docprops.LastModifiedBy, m.Creator}, {docprops.Language, m.Language},
		{docprops.Keywords, strings.Join(m.Keywords, ", ")}} {
		if f.value != "" {
			if err := props.Set(f.field, f.value); err != nil {
				r.lose("properties", "a property cannot be stored")
			}
		}
	}
	for _, f := range [...]struct {
		field docprops.Field
		value string
	}{{docprops.Created, m.Created}, {docprops.Modified, m.Modified}} {
		if t, ok := parseDate(f.value); ok {
			if err := props.SetTime(f.field, t); err != nil {
				r.lose("properties", "a property cannot be stored")
			}
		}
	}
	for _, u := range m.UserDefined {
		var value any = u.Value
		switch u.Type {
		case "boolean":
			value = u.Value == "true"
		case "float":
			if v, err := strconv.ParseFloat(u.Value, 64); err == nil {
				value = v
			}
		case "date":
			if t, ok := parseDate(u.Value); ok {
				value = t
			}
		}
		if err := props.SetCustom(u.Name, value); err != nil {
			r.lose("properties", "a property cannot be stored")
		}
	}
	return nil
}

// nsLOExt is the namespace of LibreOffice's extensions.
const nsLOExt = "urn:org:documentfoundation:names:experimental:office:xmlns:loext:1.0"

// legacyKey is how LibreOffice names the 16-bit verifier of Excel.
const legacyKey = "http://docs.oasis-open.org/office/ns/table/legacy-hash-excel"

// password moves the key of a protected table or workbook over (Part 3,
// 19.702). Excel cannot use a digest of UTF-8, so only its own old verifier
// survives saving as Excel.
func (r *reader) password(n markup.Node, name string, target any) {
	text := attr(n, odf.NSTable, name)
	if text == "" {
		return
	}
	digest, err := base64.StdEncoding.DecodeString(text)
	algorithm := attr(n, odf.NSTable, name+"-digest-algorithm")
	switch {
	case err != nil || attr(n, nsLOExt, name+"-digest-algorithm-2") != "":
	case algorithm == "" || algorithm == "http://www.w3.org/2000/09/xmldsig#sha1":
		r.lose("passwords", "the password of a protection cannot be stored in an Excel file")
		bridge.SetPasswordKey(target, bridge.PasswordKey{Algorithm: "SHA-1", Digest: digest})
		return
	case algorithm == "http://www.w3.org/2001/04/xmlenc#sha256":
		r.lose("passwords", "the password of a protection cannot be stored in an Excel file")
		bridge.SetPasswordKey(target, bridge.PasswordKey{Algorithm: "SHA-256", Digest: digest})
		return
	case algorithm == legacyKey && len(digest) == 2:
		if bridge.SetLegacyPassword(target, strings.ToUpper(hex.EncodeToString(digest))) == nil {
			return
		}
	}
	r.lose("passwords", "protection is kept without its password")
}
