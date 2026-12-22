package chart

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/numfmt"
)

// Source reads the cells that a chart refers to. *spreadsheet.Workbook is one.
type Source interface {
	// RangeValues returns the cells that a reference formula such as
	// 'Sheet 1'!$A$2:$A$9, a union or a defined name stands for, row by row,
	// the areas one after another. A cell is a float64, a string, a bool, an
	// error for an error value, or nil when it is empty. It reports false for
	// a formula it cannot resolve.
	RangeValues(formula string) ([][]any, bool)
}

// cacheRef is one cached copy of referenced cells: a list of data, a series
// name or a title.
type cacheRef struct {
	ref    string
	node   markup.Node // numRef, strRef, multiLvlStrRef, txData or a chartex dimension
	data   *Data
	series *Series
	title  *Title
}

// Refresh replaces every cached value that has a reference with what src reads
// now, both in c and in the part that [Chart.Bytes] returns. A reference that
// src cannot resolve keeps its cache, as do literal values. It returns the
// number of caches replaced.
//
// In a list of numbers an empty cell and an error value are missing points
// (NaN), and text counts as zero, as Excel plots it. Numbers that become
// categories or names are written in the General format.
func (c *Chart) Refresh(src Source) int {
	n, budget := 0, maxPoints
	for _, ref := range c.refs {
		rows, ok := src.RangeValues(ref.ref)
		if !ok {
			continue
		}
		var cells []any
		for _, row := range rows {
			if budget -= len(row); budget < 0 {
				return n
			}
			cells = append(cells, row...)
		}
		switch {
		case ref.data != nil:
			c.refreshData(ref, rows, cells)
		case ref.series != nil:
			ref.series.Name, ref.series.HasName = joined(cells), true
			c.writeName(ref.node, ref.series.Name)
		default:
			ref.title.Text = joined(cells)
			c.writeName(ref.node, ref.title.Text)
		}
		n++
	}
	return n
}

func joined(cells []any) string {
	parts := make([]string, 0, len(cells))
	for _, v := range cells {
		if s := cellText(v); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " ")
}

func cellText(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case float64:
		return general(v)
	case bool:
		return strings.ToUpper(strconv.FormatBool(v))
	case error:
		return v.Error()
	}
	return ""
}

var generalFormat, _ = numfmt.Parse("General")

func general(v float64) string {
	s, _ := generalFormat.FormatNumber(v, numfmt.Options{})
	return s
}

func (c *Chart) refreshData(ref *cacheRef, rows [][]any, cells []any) {
	d := ref.data
	if d.Numeric {
		d.Numbers = make([]float64, len(cells))
		for i, v := range cells {
			switch v := v.(type) {
			case float64:
				d.Numbers[i] = v
			case bool:
				d.Numbers[i] = 0
				if v {
					d.Numbers[i] = 1
				}
			case string:
				d.Numbers[i] = 0
			default:
				d.Numbers[i] = math.NaN()
			}
		}
		c.writeData(ref.node, d)
		return
	}
	texts := make([]string, len(cells))
	for i, v := range cells {
		texts[i] = cellText(v)
	}
	// Multi-level categories cover one column, or one row, for each level,
	// the outermost first.
	levels := len(d.Levels) + 1
	lists := [][]string{texts}
	switch {
	case levels == 1:
	case len(rows) > 0 && len(rows[0]) == levels:
		lists = make([][]string, levels)
		for _, row := range rows {
			if len(row) != levels {
				return
			}
			for i, v := range row {
				lists[levels-1-i] = append(lists[levels-1-i], cellText(v))
			}
		}
	case len(rows) == levels:
		lists = make([][]string, levels)
		for i, row := range rows {
			for _, v := range row {
				lists[levels-1-i] = append(lists[levels-1-i], cellText(v))
			}
		}
	default:
		return
	}
	d.Strings, d.Levels = lists[0], lists[1:]
	c.writeData(ref.node, d)
}

var escaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "\r", "&#13;")

// escape makes s safe to write as XML text, dropping what XML cannot hold.
func escape(s string) string {
	s = strings.ToValidUTF8(s, "�")
	s = strings.Map(func(r rune) rune {
		if r < ' ' && r != '\t' && r != '\n' && r != '\r' || r == 0xFFFE || r == 0xFFFF || r == utf8.RuneError {
			return -1
		}
		return r
	}, s)
	return escaper.Replace(s)
}

func numberText(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }

// points returns the point elements of a list of data. Missing points are left
// out.
func (d *Data) points(prefix string, level []string, classic bool) string {
	var b strings.Builder
	write := func(i int, s string) {
		idx := strconv.Itoa(i)
		if classic {
			b.WriteString("<" + prefix + `pt idx="` + idx + `"><` + prefix + "v>" + escape(s) + "</" + prefix + "v></" + prefix + "pt>")
		} else {
			b.WriteString("<" + prefix + `pt idx="` + idx + `">` + escape(s) + "</" + prefix + "pt>")
		}
	}
	if level == nil {
		for i, v := range d.Numbers {
			if !math.IsNaN(v) && !math.IsInf(v, 0) {
				write(i, numberText(v))
			}
		}
	}
	for i, s := range level {
		if s != "" {
			write(i, s)
		}
	}
	return b.String()
}

func prefixOf(n markup.Node) string {
	if p := n.Prefix(); p != "" {
		return p + ":"
	}
	return ""
}

// The writes below cannot fail: the fragments are well formed and use a
// prefix in scope where they go.

func (c *Chart) writeData(node markup.Node, d *Data) {
	p := prefixOf(node)
	levels := append([][]string{d.Strings}, d.Levels...)
	if d.Numeric {
		levels = [][]string{nil}
	}
	if c.Extended {
		var b strings.Builder
		for _, level := range levels {
			count := len(level)
			format := ""
			if d.Numeric {
				count = len(d.Numbers)
				if d.FormatCode != "" {
					format = ` formatCode="` + escape(d.FormatCode) + `"`
				}
			}
			b.WriteString("<" + p + `lvl ptCount="` + strconv.Itoa(count) + `"` + format + ">" + d.points(p, level, false) + "</" + p + "lvl>")
		}
		var old []markup.Node
		for e := range node.Elements() {
			if e.Is(nsCX, "lvl") {
				old = append(old, e)
			}
		}
		if after := xc(node, "extLst"); !after.IsZero() {
			after.InsertXMLBefore(b.String())
		} else {
			node.AppendXML(b.String())
		}
		for _, e := range old {
			e.Remove()
		}
		return
	}
	name, count := "strCache", len(d.Strings)
	switch node.LocalName() {
	case "numRef":
		name, count = "numCache", len(d.Numbers)
	case "multiLvlStrRef":
		name = "multiLvlStrCache"
	}
	var b strings.Builder
	b.WriteString("<" + p + name + ">")
	if name == "numCache" && d.FormatCode != "" {
		b.WriteString("<" + p + "formatCode>" + escape(d.FormatCode) + "</" + p + "formatCode>")
	}
	b.WriteString("<" + p + `ptCount val="` + strconv.Itoa(count) + `"/>`)
	for _, level := range levels {
		if name == "multiLvlStrCache" {
			b.WriteString("<" + p + "lvl>" + d.points(p, level, true) + "</" + p + "lvl>")
		} else {
			b.WriteString(d.points(p, level, true))
		}
	}
	old := cc(node, name)
	if ext := cc(old, "extLst"); !ext.IsZero() {
		b.Write(ext.XML())
	}
	b.WriteString("</" + p + name + ">")
	replaceOrAppend(node, old, b.String())
}

func replaceOrAppend(parent, old markup.Node, fragment string) {
	if old.IsZero() {
		parent.AppendXML(fragment)
	} else {
		old.ReplaceXML(fragment)
	}
}

// writeName replaces the cache of a series name or a title.
func (c *Chart) writeName(node markup.Node, name string) {
	p := prefixOf(node)
	if c.Extended {
		if v := xc(node, "v"); !v.IsZero() {
			v.SetText(name)
		} else {
			node.AppendXML("<" + p + "v>" + escape(name) + "</" + p + "v>")
		}
		return
	}
	c.writeData(node, &Data{Strings: []string{name}})
}
