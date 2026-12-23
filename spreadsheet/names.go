package spreadsheet

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/markup"
)

// DefinedName is a name for a formula or a range (ECMA-376 Part 1, 18.2.5).
// Names that start with "_xlnm." are Excel's own, such as
// "_xlnm.Print_Area".
type DefinedName struct {
	Name string
	// Sheet is the sheet the name belongs to, "" for the whole workbook.
	Sheet string
	// Formula is what the name stands for, without "=".
	Formula string
	Comment string
	Hidden  bool
}

func (w *Workbook) nameNodes() []markup.Node {
	var out []markup.Node
	for n := range w.book.root().Child(nsMain, "definedNames").Elements() {
		if n.Is(nsMain, "definedName") {
			out = append(out, n)
		}
	}
	return out
}

func (w *Workbook) scopeOf(n markup.Node) string {
	if i := attrInt(n, "localSheetId", -1); i >= 0 && i < len(w.sheets) {
		return w.sheets[i].name
	}
	return ""
}

func (w *Workbook) definedName(n markup.Node) DefinedName {
	return DefinedName{Name: attr(n, "name"), Sheet: w.scopeOf(n), Formula: shownText(textOf(n)),
		Comment: attr(n, "comment"), Hidden: attrBool(n, "hidden", false)}
}

// Names returns the defined names in the order they are stored.
func (w *Workbook) Names() []DefinedName {
	var out []DefinedName
	for _, n := range w.nameNodes() {
		out = append(out, w.definedName(n))
	}
	return out
}

func (w *Workbook) findName(name, sheet string) markup.Node {
	for _, n := range w.nameNodes() {
		if strings.EqualFold(attr(n, "name"), name) && strings.EqualFold(w.scopeOf(n), sheet) {
			return n
		}
	}
	return markup.Node{}
}

// LookupName returns the name with the given scope, "" for the workbook's,
// without regard to case.
func (w *Workbook) LookupName(name, sheet string) (DefinedName, bool) {
	n := w.findName(name, sheet)
	if n.IsZero() {
		return DefinedName{}, false
	}
	return w.definedName(n), true
}

// looksLikeReference reports whether a name would be read as a cell, in either
// notation.
func looksLikeReference(name string) bool {
	if col, row, rest := parseAddress(name); col > 0 && row > 0 && rest == "" {
		return true
	}
	s := strings.ToUpper(name)
	for _, letter := range []string{"R", "C"} {
		if t, ok := strings.CutPrefix(s, letter); ok {
			s = strings.TrimLeft(t, "0123456789")
		}
	}
	return s == ""
}

func validName(name string) bool {
	if name == "" || utf8.RuneCountInString(name) > 255 || looksLikeReference(name) {
		return false
	}
	for i, r := range name {
		switch {
		case unicode.IsLetter(r), r == '_', r == '\\':
		case i > 0 && (unicode.IsDigit(r) || r == '.' || r == '?' || unicode.IsMark(r)):
		default:
			return false
		}
	}
	return true
}

// DefineName adds a name, or replaces the one with the same name and scope.
func (w *Workbook) DefineName(d DefinedName) error {
	if !validName(d.Name) {
		return invalid("xlsx.invalid-name", "not a valid name: "+strconv.Quote(d.Name))
	}
	formula := strings.TrimPrefix(d.Formula, "=")
	if formula == "" {
		return invalid("xlsx.empty-formula", "a name needs a formula")
	}
	e := textElem("definedName", storedText(formula))
	e.set("name", d.Name).opt("comment", d.Comment)
	if d.Sheet != "" {
		i := slices.Index(w.sheets, w.Sheet(d.Sheet))
		if i < 0 {
			return invalid("xlsx.no-sheet", "there is no sheet "+strconv.Quote(d.Sheet))
		}
		e.num("localSheetId", i)
	}
	e.flag("hidden", d.Hidden)
	if old := w.findName(d.Name, d.Sheet); !old.IsZero() {
		if _, err := old.ReplaceXML(e.xml(old.Parent().Prefix())); err != nil {
			return err
		}
	} else {
		list, err := ensure(w.book.root(), workbookOrder, "definedNames")
		if err != nil {
			return err
		}
		if _, err := appendElem(list, e); err != nil {
			return err
		}
	}
	w.book.touch()
	w.stale()
	return nil
}

// RenameName renames the name with the given scope, "" for the workbook's, and
// with it the formulas that use it.
func (w *Workbook) RenameName(name, sheet, to string) error {
	n := w.findName(name, sheet)
	if n.IsZero() {
		return invalid("xlsx.no-name", "there is no name "+strconv.Quote(name))
	}
	if !validName(to) {
		return invalid("xlsx.invalid-name", "not a valid name: "+strconv.Quote(to))
	}
	if other := w.findName(to, sheet); !other.IsZero() && other != n {
		return invalid("xlsx.invalid-name", "there is already a name "+strconv.Quote(to))
	}
	edit := calc.RenameName{Sheet: w.scopeOf(n), From: attr(n, "name"), To: to}
	if edit.Sheet == "" {
		for _, s := range w.sheets {
			if !w.findName(name, s.name).IsZero() {
				edit.Shadowed = append(edit.Shadowed, s.name)
			}
		}
	}
	w.adjust(w.loadAll(), edit)
	setAttr(n, "name", to)
	w.book.touch()
	w.stale()
	return nil
}

// RemoveName removes a name and reports whether it was there.
func (w *Workbook) RemoveName(name, sheet string) bool {
	n := w.findName(name, sheet)
	if n.IsZero() {
		return false
	}
	n.Remove()
	w.pruneNames()
	w.book.touch()
	w.stale()
	return true
}

// pruneNames removes an empty list of names, which the schema does not allow.
func (w *Workbook) pruneNames() {
	if list := w.book.root().Child(nsMain, "definedNames"); !list.IsZero() && list.FirstElement().IsZero() {
		list.Remove()
	}
}

// quoteSheet writes a sheet name as formulas do.
func quoteSheet(name string) string {
	plain := name != "" && !looksLikeReference(name)
	for i, r := range name {
		if !(unicode.IsLetter(r) || r == '_' || i > 0 && (unicode.IsDigit(r) || r == '.')) {
			plain = false
		}
	}
	if plain {
		return name
	}
	return "'" + strings.ReplaceAll(name, "'", "''") + "'"
}

// absolute writes a range as $A$1:$B$2, or $1:$2 and $A:$B for whole rows and
// columns.
func absolute(g Range) string {
	col := func(n int) string { return "$" + ColumnName(n) }
	row := func(n int) string { return "$" + strconv.Itoa(n) }
	switch {
	case g.From.Row == 1 && g.To.Row == MaxRows:
		return col(g.From.Column) + ":" + col(g.To.Column)
	case g.From.Column == 1 && g.To.Column == MaxColumns:
		return row(g.From.Row) + ":" + row(g.To.Row)
	case g.From == g.To:
		return col(g.From.Column) + row(g.From.Row)
	}
	return col(g.From.Column) + row(g.From.Row) + ":" + col(g.To.Column) + row(g.To.Row)
}
