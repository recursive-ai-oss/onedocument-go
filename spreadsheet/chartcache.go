package spreadsheet

import (
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

// UpdateChartCaches rewrites, from the cells, the values that charts keep for
// the series that plot cells of the given sheets. A formula without a cached
// value gives no point until the workbook is calculated.
func (w *Workbook) UpdateChartCaches(sheets ...*Sheet) error {
	for _, x := range w.partsOfType(ctChart) {
		var refs []markup.Node
		for n := range x.root().Descendants() {
			if n.LocalName() == "numRef" || n.LocalName() == "strRef" {
				refs = append(refs, n)
			}
		}
		for _, n := range refs {
			if err := w.updateCache(x, n, sheets); err != nil {
				return err
			}
		}
	}
	return nil
}

func (w *Workbook) updateCache(x *xpart, ref markup.Node, sheets []*Sheet) error {
	space := ref.NamespaceURI()
	text := textOf(ref.Child(space, "f"))
	i := strings.LastIndexByte(text, '!')
	if i < 0 {
		return nil
	}
	name := text[:i]
	if len(name) > 1 && name[0] == '\'' {
		name = strings.ReplaceAll(strings.Trim(name, "'"), "''", "'")
	}
	s := w.Sheet(name)
	g, err := ParseRange(text[i+1:])
	if s == nil || !slices.Contains(sheets, s) || err != nil || !s.ok() {
		return nil
	}
	numbers := ref.LocalName() == "numRef"
	cacheName := "strCache"
	if numbers {
		cacheName = "numCache"
	}
	cols := g.To.Column - g.From.Column + 1
	count := (g.To.Row - g.From.Row + 1) * cols
	var points strings.Builder
	prefix := ref.Prefix()
	if prefix != "" {
		prefix += ":"
	}
	// Only cells that exist are visited: a range may be a whole column.
	for r := range s.Rows() {
		if r.Number() < g.From.Row || r.Number() > g.To.Row {
			continue
		}
		for c := range r.Cells() {
			at := c.Ref()
			if !g.Contains(at) {
				continue
			}
			value := ""
			if numbers {
				v, ok := c.Number()
				if !ok {
					continue
				}
				value = string(appendNumber(nil, v))
			} else if value = c.DisplayText(); value == "" {
				continue
			}
			n := (at.Row-g.From.Row)*cols + at.Column - g.From.Column
			points.WriteString("<" + prefix + `pt idx="` + strconv.Itoa(n) + `">` +
				el("v").withText(value).xml(strings.TrimSuffix(prefix, ":")) + "</" + prefix + "pt>")
		}
	}
	format := ""
	old := ref.Child(space, cacheName)
	if code := old.Child(space, "formatCode"); !code.IsZero() {
		format = string(code.XML())
	}
	fragment := "<" + prefix + cacheName + ">" + format + "<" + prefix + `ptCount val="` + strconv.Itoa(count) + `"/>` +
		points.String() + "</" + prefix + cacheName + ">"
	if old.IsZero() {
		_, err = ref.Child(space, "f").InsertXMLAfter(fragment)
	} else {
		_, err = old.ReplaceXML(fragment)
	}
	if err == nil {
		x.touch()
	}
	return err
}
