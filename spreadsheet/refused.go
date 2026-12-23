package spreadsheet

import (
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

// Excel refuses some forms of formula that cells accept in validations and
// conditional formats. They are refused when added. A file that holds one
// reports it, unless Excel is known to open that file: it opens one whose
// list is made by a function.

// referenceFunctions are the functions whose call can be the source of a
// list: they may return a reference.
var referenceFunctions = []string{"CHOOSE", "DROP", "IF", "IFS", "INDEX", "INDIRECT", "OFFSET", "SWITCH", "TAKE", "TRIMRANGE", "XLOOKUP"}

// refusedInRule returns what Excel refuses in a formula of a validation or a
// conditional format, or "". tables holds the names of the workbook's tables.
func refusedInRule(text string, tables []string) string {
	f, err := calc.Parse(text)
	if err != nil {
		// Outside brackets, areas separated by commas are a union.
		parts := splitList(text)
		if len(parts) < 2 {
			return ""
		}
		for _, p := range parts {
			if _, err := calc.Parse(p); err != nil {
				return ""
			}
		}
		return "a union of ranges"
	}
	why := ""
	calc.Walk(f.Root, func(n calc.Node) bool {
		switch n := n.(type) {
		case *calc.BinaryNode:
			switch n.Op {
			case calc.OpUnion:
				why = "a union of ranges"
			case calc.OpIntersect:
				why = "an intersection of ranges"
			}
		case *calc.TableNode:
			why = "a reference to a table"
		case *calc.NameNode:
			if n.Sheet.IsZero() && slices.ContainsFunc(tables, func(t string) bool { return strings.EqualFold(t, n.Name) }) {
				why = "a reference to a table"
			}
		}
		return why == ""
	})
	return why
}

// refusedAsList returns what Excel refuses in the source of a list, which has
// to be a reference or written out, and whether it does so only when the
// source is typed. It returns "" for a source Excel accepts.
func refusedAsList(text string) (why string, typedOnly bool) {
	f, err := calc.Parse(text)
	if err != nil {
		return "", false
	}
	bare := func(n calc.Node) calc.Node {
		for p, ok := n.(*calc.ParenNode); ok; p, ok = n.(*calc.ParenNode) {
			n = p.X
		}
		return n
	}
	switch n := bare(f.Root).(type) {
	case *calc.CallNode:
		if !slices.Contains(referenceFunctions, strings.ToUpper(n.Name)) {
			return "a list made by " + strconv.Quote(strings.ToUpper(n.Name)), true
		}
	case *calc.BinaryNode:
		// A range with a function at one end, as in INDEX(A1:A3,1):A3.
		ends := []calc.Node{n}
		for len(ends) > 0 {
			end := bare(ends[len(ends)-1])
			ends = ends[:len(ends)-1]
			switch end := end.(type) {
			case *calc.CallNode:
				if n.Op == calc.OpRange {
					return "a list over a range built by a function", false
				}
			case *calc.BinaryNode:
				if end.Op == calc.OpRange {
					ends = append(ends, end.X, end.Y)
				}
			}
		}
	}
	return "", false
}

// tableNames returns the names of the tables of the workbook.
func (w *Workbook) tableNames() []string {
	names, _ := w.tableIdentity(nil)
	return names
}

// reportRefusedRules notes the validations and conditional formats of a sheet
// that Excel would refuse. They are kept as they are. It reads the frame
// alone, as the sheet is still being loaded.
func (s *Sheet) reportRefusedRules() {
	// inRule keeps other formulas of extensions, those of sparklines for one,
	// out of it.
	var visit func(n markup.Node, inRule, list bool, at Ref, depth int)
	visit = func(n markup.Node, inRule, list bool, at Ref, depth int) {
		var why string
		switch name := n.LocalName(); {
		case !inRule:
		case name == "cfvo":
			why = refusedInRule(attr(n, "val"), nil)
		case name == "formula" || name == "f" || n.Name().Space == nsMain && (name == "formula1" || name == "formula2"):
			text := textOf(n)
			if why = refusedInRule(text, nil); why == "" && list && (name == "formula1" || n.Parent().LocalName() == "formula1") {
				if listed, typedOnly := refusedAsList(text); !typedOnly {
					why = listed
				}
			}
		}
		if why != "" {
			s.defect("xlsx.refused-formula", diag.Repaired, "Excel refuses "+why+" here; it is kept as it is", at)
			return
		}
		if n.LocalName() == "dataValidation" || n.LocalName() == "conditionalFormatting" {
			inRule, list = true, attr(n, "type") == "list"
			areas := attr(n, "sqref")
			if areas == "" {
				areas = textOf(n.Child(nsXM, "sqref"))
			}
			if r := parseList(areas); len(r) > 0 {
				at = r[0].From
			}
		}
		// Rules lie a few elements deep, also inside extensions.
		if depth < 8 {
			for c := range n.Elements() {
				visit(c, inRule, list, at, depth+1)
			}
		}
	}
	for c := range s.frame.Root().Elements() {
		switch c.LocalName() {
		case "dataValidations", "conditionalFormatting", "extLst":
			visit(c, false, false, Ref{}, 0)
		}
	}
}

// thresholds returns the points of the scale, bar or icons of a rule.
func (r ConditionalRule) thresholds() []Threshold {
	var out []Threshold
	for _, p := range r.ColorScale {
		out = append(out, p.At)
	}
	if r.DataBar != nil {
		out = append(out, r.DataBar.Min, r.DataBar.Max)
	}
	if r.IconSet != nil {
		out = append(out, r.IconSet.Points...)
	}
	return out
}
