package spreadsheet

import (
	"strconv"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/markup"
)

// Validation restricts what may be typed into ranges (ECMA-376 Part 1,
// 18.3.1.32).
type Validation struct {
	Ranges []Range
	// Type is "" (any value), "whole", "decimal", "list", "date", "time",
	// "textLength" or "custom".
	Type string
	// Operator is "" (between), "notBetween", "equal", "notEqual",
	// "lessThan", "lessThanOrEqual", "greaterThan" or "greaterThanOrEqual".
	Operator string
	// ErrorStyle is "" (stop), "warning" or "information".
	ErrorStyle string
	// Formula1 and Formula2 are formulas without "="; a list written out is
	// quoted, as in `"yes,no"`.
	Formula1, Formula2 string
	AllowBlank         bool
	// HideDropDown leaves a list without its button.
	HideDropDown bool
	ShowPrompt   bool
	ShowError    bool
	PromptTitle  string
	Prompt       string
	ErrorTitle   string
	Error        string
	// Extended marks one stored in the Excel 2010 extension.
	Extended bool
}

// extensions returns the elements of the given name below the extLst of the
// sheet.
func (s *Sheet) extensions(space, list, item string) []markup.Node {
	var out []markup.Node
	for ext := range s.root().Child(nsMain, "extLst").Elements() {
		for l := range ext.Elements() {
			if !l.Is(space, list) {
				continue
			}
			for n := range l.Elements() {
				if n.Is(space, item) {
					out = append(out, n)
				}
			}
		}
	}
	return out
}

func (s *Sheet) validationNodes() []markup.Node {
	return append(s.listed("dataValidations", "dataValidation"),
		s.extensions(nsX14, "dataValidations", "dataValidation")...)
}

// Validations returns the data validations of the sheet.
func (s *Sheet) Validations() []Validation {
	var out []Validation
	for _, n := range s.validationNodes() {
		v := Validation{Type: attr(n, "type"), Operator: attr(n, "operator"), ErrorStyle: attr(n, "errorStyle"),
			AllowBlank: attrBool(n, "allowBlank", false), HideDropDown: attrBool(n, "showDropDown", false),
			ShowPrompt: attrBool(n, "showInputMessage", false), ShowError: attrBool(n, "showErrorMessage", false),
			PromptTitle: decodeText(attr(n, "promptTitle")), Prompt: decodeText(attr(n, "prompt")),
			ErrorTitle: decodeText(attr(n, "errorTitle")), Error: decodeText(attr(n, "error"))}
		space, list := nsMain, attr(n, "sqref")
		formula := func(name string) string { return textOf(n.Child(space, name)) }
		if n.Parent().Is(nsX14, "dataValidations") {
			v.Extended = true
			space, list = nsX14, textOf(n.Child(nsXM, "sqref"))
			formula = func(name string) string { return textOf(n.Child(space, name).Child(nsXM, "f")) }
		}
		v.Ranges = parseList(list)
		v.Formula1, v.Formula2 = shownText(formula("formula1")), shownText(formula("formula2"))
		out = append(out, v)
	}
	return out
}

// AddValidation adds a data validation. Excel's limits apply: titles of 32
// characters, messages and written-out lists of 255. So do its refusals: no
// union or intersection of ranges, no reference to a table, and as the source
// of a list only what can be a reference or a written-out list (not UNIQUE,
// FILTER or IFNA, nor a range with a function at one end).
func (s *Sheet) AddValidation(v Validation) error {
	if err := s.Load(); err != nil {
		return err
	}
	if len(v.Ranges) == 0 {
		return invalid("xlsx.invalid-range", "a validation needs a range")
	}
	for _, g := range v.Ranges {
		if !g.Valid() {
			return invalid("xlsx.invalid-range", "not a range")
		}
	}
	long := func(s string, n int) bool { return len(utf16.Encode([]rune(s))) > n }
	if long(v.PromptTitle, 32) || long(v.ErrorTitle, 32) || long(v.Prompt, 255) || long(v.Error, 255) ||
		len(v.Formula1) > 0 && v.Formula1[0] == '"' && long(v.Formula1, 257) {
		return invalid("xlsx.validation-too-long", "a validation text is longer than Excel allows")
	}
	tables := s.wb.tableNames()
	for _, f := range []string{v.Formula1, v.Formula2} {
		why := refusedInRule(f, tables)
		if why == "" && v.Type == "list" {
			why, _ = refusedAsList(v.Formula1)
		}
		if why != "" {
			return invalid("xlsx.validation-formula", "Excel refuses "+why+" in a validation")
		}
	}
	e := el("dataValidation").opt("type", v.Type).opt("errorStyle", v.ErrorStyle).opt("operator", v.Operator)
	e.flag("allowBlank", v.AllowBlank).flag("showDropDown", v.HideDropDown)
	e.flag("showInputMessage", v.ShowPrompt).flag("showErrorMessage", v.ShowError)
	e.opt("errorTitle", encodeText(v.ErrorTitle)).opt("error", encodeText(v.Error))
	e.opt("promptTitle", encodeText(v.PromptTitle)).opt("prompt", encodeText(v.Prompt))
	e.set("sqref", formatList(v.Ranges))
	if v.Formula1 != "" {
		e.add(textElem("formula1", storedText(v.Formula1)))
	}
	if v.Formula2 != "" {
		e.add(textElem("formula2", storedText(v.Formula2)))
	}
	return s.addListed("dataValidations", true, e)
}

// RemoveValidation removes validation i of [Sheet.Validations].
func (s *Sheet) RemoveValidation(i int) error {
	if s == nil {
		return noSheet()
	}
	nodes := s.validationNodes()
	if i < 0 || i >= len(nodes) {
		return invalid("xlsx.no-validation", "there is no validation "+strconv.Itoa(i))
	}
	s.removeExtensible(nodes[i])
	return nil
}

// removeExtensible removes an item of a list, and what becomes empty around
// it, up to the extLst.
func (s *Sheet) removeExtensible(n markup.Node) {
	root := s.frame.Root()
	parent := n.Parent()
	n.Remove()
	for parent != root && parent.FirstElement().IsZero() {
		next := parent.Parent()
		parent.Remove()
		parent = next
	}
	if parent != root {
		if _, ok := parent.Attr("", "count"); ok {
			recount(parent)
		}
	}
	s.changed()
}
