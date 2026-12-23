package spreadsheet

import (
	"context"
	"recursiveai.org/go/onedocument/internal/stop"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/textops"
)

// SearchOption configures [Workbook.Find] and [Workbook.Replace].
type SearchOption interface{ applySearch(*searchConfig) }

type searchConfig struct {
	sheets           []*Sheet
	values, formulas bool
}

type searchOption func(*searchConfig)

func (f searchOption) applySearch(c *searchConfig) { f(c) }

// SearchSheets limits a search to the given sheets; the default is every
// worksheet.
func SearchSheets(sheets ...*Sheet) SearchOption {
	return searchOption(func(c *searchConfig) { c.sheets = sheets })
}

// SearchFormulas searches the text of formulas, without the "=", as well as
// string values.
func SearchFormulas() SearchOption { return searchOption(func(c *searchConfig) { c.formulas = true }) }

// SkipValues leaves string values out, to search formulas alone.
func SkipValues() SearchOption { return searchOption(func(c *searchConfig) { c.values = false }) }

func (w *Workbook) searched(opts []SearchOption) (searchConfig, error) {
	c := searchConfig{values: true}
	for _, o := range opts {
		o.applySearch(&c)
	}
	if c.sheets == nil {
		c.sheets = w.sheets
	}
	for _, s := range c.sheets {
		if !slices.Contains(w.sheets, s) {
			return c, invalid("xlsx.no-sheet", "there is no such sheet")
		}
	}
	return c, nil
}

// searchCells calls visit for every cell that has a string or a formula, sheet
// by sheet in row order.
func (w *Workbook) searchCells(c searchConfig, visit func(cl Cell, value pooled, f formula, hasFormula bool) error) error {
	for _, s := range c.sheets {
		if s.kind != Worksheet {
			continue
		}
		if err := s.Load(); err != nil {
			return err
		}
		// The references are listed first: a change may move the cells.
		var refs []Ref
		for i := range s.data.rows {
			r := &s.data.rows[i]
			for j := range r.cells {
				if k := r.cells[j].kind; k == kShared || k == kStr || k == kInline || r.formulaAt(j) != 0 {
					refs = append(refs, Ref{int(r.num), int(r.cells[j].col)})
				}
			}
		}
		for _, ref := range refs {
			cl := Cell{s, ref}
			x, fid := cl.get()
			if x == nil {
				continue
			}
			var f formula
			var value pooled
			if fid != 0 {
				f = s.data.formula(fid)
			} else {
				value = cl.str(x)
			}
			if err := visit(cl, value, f, fid != 0); err != nil {
				return err
			}
		}
	}
	return nil
}

func cellHit(cl Cell, text string) textops.Hit {
	return textops.Hit{Text: text, Part: cl.s.part.Name(), Where: cl.s.name + "!" + cl.ref.String()}
}

// formulaText is the text a search sees for the formula of a cell.
func formulaText(cl Cell, f formula) string {
	if f.text != "" {
		return shownText(f.text)
	}
	got, _ := cl.Formula()
	return got.Text
}

// Find returns the matches of q in the string values of the worksheets and,
// with [SearchFormulas], in their formulas. Numbers, booleans, errors and the
// results of formulas are not text.
func (w *Workbook) Find(q textops.Query, opts ...SearchOption) ([]textops.Hit, error) {
	m, err := q.Compile()
	if err != nil {
		return nil, err
	}
	c, err := w.searched(opts)
	if err != nil {
		return nil, err
	}
	var out []textops.Hit
	err = w.searchCells(c, func(cl Cell, value pooled, f formula, hasFormula bool) error {
		text := value.text
		if hasFormula {
			if !c.formulas {
				return nil
			}
			text = formulaText(cl, f)
		} else if !c.values {
			return nil
		}
		for _, found := range m.Find(text) {
			out = append(out, cellHit(cl, text[found.Start:found.End]))
		}
		return nil
	})
	return out, err
}

// Replace replaces the matches of q with with. A string keeps its style and,
// when it has several formats, its runs. A formula that would no longer parse,
// and one that other cells share, is left as it was and listed in the report.
// Nothing is recalculated.
func (w *Workbook) Replace(q textops.Query, with string, opts ...SearchOption) (textops.Report, error) {
	return w.ReplaceContext(context.Background(), q, with, opts...)
}

// ReplaceContext is [Workbook.Replace], abandoned with the error of ctx when
// ctx is done. The cells dealt with by then stay replaced, each of them
// completely, and the report lists them; the others are as they were.
func (w *Workbook) ReplaceContext(ctx context.Context, q textops.Query, with string, opts ...SearchOption) (textops.Report, error) {
	var report textops.Report
	check := stop.New(ctx)
	if err := check.Err(); err != nil {
		return report, err
	}
	m, err := q.Compile()
	if err != nil {
		return report, err
	}
	if err := m.CheckReplacement(with); err != nil {
		return report, err
	}
	c, err := w.searched(opts)
	if err != nil {
		return report, err
	}
	err = w.searchCells(c, func(cl Cell, value pooled, f formula, hasFormula bool) error {
		if err := check.Step(); err != nil {
			return err
		}
		text := value.text
		if hasFormula {
			if !c.formulas {
				return nil
			}
			text = formulaText(cl, f)
		} else if !c.values {
			return nil
		}
		matches := m.Find(text)
		if len(matches) == 0 {
			return nil
		}
		var items []textops.Replacement
		var b strings.Builder
		end := 0
		for _, found := range matches {
			repl := m.Replacement(text, found, with)
			b.WriteString(text[end:found.Start] + repl)
			end = found.End
			items = append(items, textops.Replacement{Hit: cellHit(cl, text[found.Start:found.End]), New: repl})
		}
		b.WriteString(text[end:])
		issue := func(code string) error {
			for _, it := range items {
				report.Issues = append(report.Issues, textops.Issue{Hit: it.Hit, Code: code})
			}
			return nil
		}
		switch {
		case hasFormula && f.si >= 0:
			return issue(textops.IssueFormulaShared)
		case hasFormula:
			if _, err := calc.Parse(b.String()); err != nil {
				return issue(textops.IssueFormulaBad)
			}
			f.text = b.String()
			if err := cl.setFormula(f, cl.ref); err != nil {
				return issue(textops.IssueFormulaBad)
			}
		case value.rich == "":
			if err := cl.setString(pooled{text: b.String()}); err != nil {
				return err
			}
		default:
			rich, ok := replaceRich(value.rich, matches, items)
			if !ok {
				return issue(textops.IssueRichText)
			}
			if err := cl.setString(pooled{text: b.String(), rich: rich}); err != nil {
				return err
			}
		}
		report.Items = append(report.Items, items...)
		return nil
	})
	if err == nil {
		err = check.Err()
	}
	return report, err
}

// replaceRich changes the runs of a formatted string: the new text goes into
// the run where its match begins, and later runs lose their part of the match.
func replaceRich(rich string, matches []textops.Match, items []textops.Replacement) (string, bool) {
	const open = `<is xmlns="` + nsMain + `">`
	doc, err := markup.Parse([]byte(open + rich + `</is>`))
	if err != nil {
		return "", false
	}
	var nodes []markup.Node
	var texts []string
	for n := range doc.Root().Elements() {
		switch {
		case n.Is(nsMain, "t"):
			nodes = append(nodes, n)
		case n.Is(nsMain, "r"):
			if t := n.Child(nsMain, "t"); !t.IsZero() {
				nodes = append(nodes, t)
			}
		default:
			continue
		}
		if len(texts) < len(nodes) {
			texts = append(texts, decodeText(nodes[len(nodes)-1].Text()))
		}
	}
	starts := make([]int, len(texts))
	at := 0
	for i, s := range texts {
		starts[i] = at
		at += len(s)
	}
	// From the end, so that the positions before a change still hold.
	for i := len(matches) - 1; i >= 0; i-- {
		start, end, written := matches[i].Start, matches[i].End, false
		for j := range texts {
			from, to := starts[j], starts[j]+len(texts[j])
			if from >= end || to <= start {
				continue
			}
			a, b := max(start-from, 0), min(end-from, len(texts[j]))
			repl := ""
			if from <= start {
				repl, written = items[i].New, true
			}
			texts[j] = texts[j][:a] + repl + texts[j][b:]
		}
		if !written {
			return "", false
		}
	}
	for i, n := range nodes {
		if texts[i] == "" {
			if p := n.Parent(); p.Is(nsMain, "r") {
				if p.Remove() != nil {
					return "", false
				}
				continue
			}
		}
		s := encodeText(texts[i])
		if err := n.SetText(s); err != nil {
			return "", false
		}
		if strings.TrimSpace(s) != s {
			if err := n.SetAttr(markup.XMLNamespace, "space", "preserve"); err != nil {
				return "", false
			}
		}
	}
	out := string(doc.Bytes())
	if !strings.HasPrefix(out, open) {
		return "", false
	}
	return strings.TrimSuffix(strings.TrimPrefix(out, open), "</is>"), true
}
