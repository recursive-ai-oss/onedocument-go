package spreadsheet

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
)

// The text of formulas is read and rewritten here alone.

// storedFormula checks a formula as typed and returns it as a file holds it.
// table is the table the cell lies in, or "".
func storedFormula(text, table string) (string, error) {
	f, err := calc.Parse(text)
	if err != nil || f.Array {
		return "", diag.NewError(diag.ErrInvalid, "xlsx.invalid-formula", diag.Location{}, "not a formula: "+strconv.Quote(text))
	}
	if table != "" {
		if g := f.Qualify(table); g != f {
			return g.Format(calc.Stored()), nil
		}
	}
	if stored := f.Format(calc.Stored()); stored != f.Format() {
		return stored, nil
	}
	return text, nil
}

func errNoScripts() error {
	return invalid("xlsx.python-formula", "PY calls a script of the workbook's Python part, which this workbook does not have")
}

// storedText returns the formula of a name, a validation or a conditional
// format as a file holds it, with the prefixes of newer functions
// ([MS-XLSX] 2.2.2). Text that needs none, or that cannot be read, is returned
// as it is.
func storedText(text string) string {
	return respell(text, func(f *calc.Formula) (string, bool) {
		stored := f.Format(calc.Stored())
		return stored, stored != f.Format()
	})
}

// shownText returns the formula of a file as a user reads it: without
// prefixes, and with @ and # for the functions that stand for them.
func shownText(text string) string {
	// Every prefix begins so; most formulas have none.
	if !strings.Contains(strings.ToLower(text), "_xl") {
		return text
	}
	return respell(text, func(f *calc.Formula) (string, bool) {
		shown := f.Format()
		return shown, shown != f.Format(calc.Stored()) || shown != text
	})
}

// respell rewrites a formula, or each area of a list of them, leaving alone
// what it cannot read and what f reports unchanged.
func respell(text string, f func(*calc.Formula) (string, bool)) string {
	if text == "" {
		return text
	}
	if parsed, err := calc.Parse(text); err == nil {
		if out, changed := f(parsed); changed && !parsed.Array {
			return out
		}
		return text
	}
	parts := splitList(text)
	if len(parts) < 2 {
		return text
	}
	for i, p := range parts {
		if _, err := calc.Parse(p); err != nil {
			return text
		}
		parts[i] = respell(p, f)
	}
	return strings.Join(parts, ",")
}

// shiftFormula returns a formula as it reads dRow rows down and dCol columns
// right of where it is written. It reports false for text it cannot read.
func shiftFormula(text string, dRow, dCol int) (string, bool) {
	if dRow == 0 && dCol == 0 {
		return text, true
	}
	f, err := calc.Parse(text)
	if err != nil {
		return "", false
	}
	g := f.Shift(dRow, dCol)
	if g == f {
		return text, true
	}
	return g.Format(calc.Stored()), true
}

// adjustFormula returns a formula of the sheet host as it reads after a change
// to the workbook, and whether it changed. Text it cannot read is left alone.
func adjustFormula(text, host string, e calc.Edit) (string, bool) {
	if text == "" {
		return text, false
	}
	if f, err := calc.Parse(text); err == nil {
		g, changed := f.Adjust(host, e)
		if !changed {
			return text, false
		}
		return g.Format(calc.Stored()), true
	}
	// A defined name may be a list of areas.
	parts := splitList(text)
	if len(parts) < 2 {
		return text, false
	}
	changed := false
	for i, p := range parts {
		if _, err := calc.Parse(p); err != nil {
			return text, false
		}
		var c bool
		parts[i], c = adjustFormula(p, host, e)
		changed = changed || c
	}
	if !changed {
		return text, false
	}
	return strings.Join(parts, ","), true
}

// splitList splits at the commas that are outside quotes and brackets.
func splitList(s string) []string {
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
		case c == '(' || c == '{' || c == '[':
			depth++
		case c == ')' || c == '}' || c == ']':
			depth--
		case c == ',' && depth == 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

// dropCalcChain removes the record of the order formulas were calculated in,
// which Excel rebuilds, and reports a damaged file over when it names a cell
// without a formula.
func (w *Workbook) dropCalcChain() {
	if w.chainDropped {
		return
	}
	w.chainDropped = true
	rels := w.main()
	if rel, ok := rels.First(relCalcChain); ok {
		part := rels.Part(rel)
		rels.Remove(rel.ID)
		if part != nil {
			w.pkg.Remove(part.Name())
		}
	}
}

// recalculateOnOpen asks the application that opens the file to calculate it,
// unless the workbook is set to manual calculation.
func (w *Workbook) recalculateOnOpen() {
	if w.recalcMarked {
		return
	}
	w.recalcMarked = true
	pr, err := ensure(w.book.root(), workbookOrder, "calcPr")
	if err != nil || attr(pr, "calcMode") == "manual" {
		return
	}
	setAttr(pr, "fullCalcOnLoad", "1")
	w.book.touch()
}

const (
	relMetadata = nsRel + "/sheetMetadata"
	ctMetadata  = ctPrefix + "sheetMetadata+xml"
	nsDynamic   = "http://schemas.microsoft.com/office/spreadsheetml/2017/dynamicarray"
)

// dynamicMetadata returns the number of the cell metadata that marks a dynamic
// array formula ([MS-XLSX] 2.6.1), adding the metadata part if there is none.
func (w *Workbook) dynamicMetadata() (int, error) {
	if part := w.relatedPart(relMetadata); part != nil {
		x, err := w.xml(part)
		if err != nil {
			return 0, err
		}
		kind, n := 0, 0
		for t := range x.root().Child(nsMain, "metadataTypes").Elements() {
			if n++; attr(t, "name") == "XLDAPR" {
				kind = n
			}
		}
		i := 0
		for bk := range x.root().Child(nsMain, "cellMetadata").Elements() {
			if i++; kind != 0 && attrInt(bk.Child(nsMain, "rc"), "t", 0) == kind {
				return i, nil
			}
		}
		return 0, diag.NewError(diag.ErrUnsupported, "xlsx.metadata", diag.Location{Part: part.Name()},
			"a dynamic array cannot be added to the metadata of this workbook")
	}
	root := el("metadata").add(
		el("metadataTypes", "count", "1").add(el("metadataType", "name", "XLDAPR", "minSupportedVersion", "120000",
			"copy", "1", "pasteAll", "1", "pasteValues", "1", "merge", "1", "splitFirst", "1", "rowColShift", "1",
			"clearFormats", "1", "clearComments", "1", "assign", "1", "coerce", "1", "cellMeta", "1")),
		el("futureMetadata", "name", "XLDAPR", "count", "1").add(el("bk").add(el("extLst").add(
			el("ext", "uri", "{bdbb8cdc-fa1e-496e-a857-3c3f30c029c3}").add(
				el("xda:dynamicArrayProperties", "fDynamic", "1", "fCollapsed", "0"))))),
		el("cellMetadata", "count", "1").add(el("bk").add(el("rc", "t", "1", "v", "0"))),
	).document("", w.space(), "xda", nsDynamic)
	part, err := w.newPart("metadata", ".xml", ctMetadata, root)
	if err != nil {
		return 0, err
	}
	w.main().Add(relType(w.pkg, relMetadata), part)
	return 1, nil
}
