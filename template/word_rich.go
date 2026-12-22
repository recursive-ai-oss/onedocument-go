package template

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/richtext"
	"recursiveai.org/go/onedocument/markup"
)

// split ends the current paragraph, and puts block after it when it is not
// empty.
func (w *paragraphWriter) split(block string) {
	w.openTo(nil)
	w.done = append(w.done, fragment{xml: w.buf.String()})
	w.buf.Reset()
	if block != "" {
		w.done = append(w.done, fragment{xml: block, block: true})
	}
}

// style returns the id of one of Word's built-in styles, adding it to the
// document when it is not there.
func (c *composer) style(name string) string {
	if id, ok := c.lists[name]; ok {
		return id
	}
	s, err := c.d.Styles().AddBuiltIn(name)
	if err != nil {
		c.fail(err)
		return ""
	}
	id, _ := s.Node().Attr(nsW, "styleId")
	c.lists[name] = id
	return id
}

// rich replaces an html or markdown tag by the paragraphs of its value.
func (w *paragraphWriter) rich(n *node, chain []markup.Node, p piece) {
	s := p.value.printed(0)
	if s == "" {
		return
	}
	options := richtext.Options{Link: linkAllowed, MaxBytes: 4 << 20}
	var res richtext.Result
	if p.kind == pieceHTML {
		res = richtext.HTML(s, options)
	} else {
		res = richtext.Markdown(s, options)
	}
	if len(res.Dropped) > 0 {
		w.c.drop(n, codeMarkupDropped, "left out: "+strings.Join(res.Dropped, ", "))
	}
	var b strings.Builder
	lists := w.lists(res.Blocks)
	for _, block := range res.Blocks {
		w.block(&b, runOf(chain), block, lists)
		if b.Len() > w.c.r.t.cfg.lim.MaxOutputCharacters {
			w.c.fail(limitError("MaxOutputCharacters", int64(w.c.r.t.cfg.lim.MaxOutputCharacters)))
			return
		}
	}
	w.c.r.grow(b.Len())
	w.split(b.String())
}

// lists adds a numbering definition for every outermost list.
func (w *paragraphWriter) lists(blocks []richtext.Block) []int {
	var ordered []map[int]bool
	for _, b := range blocks {
		if it := b.List; it != nil {
			for len(ordered) <= it.List {
				ordered = append(ordered, map[int]bool{})
			}
			if _, ok := ordered[it.List][it.Level]; !ok {
				ordered[it.List][it.Level] = it.Ordered
			}
		}
	}
	ids := make([]int, len(ordered))
	for i, levels := range ordered {
		var def document.ListDefinition
		numbered, bullets := document.NumberedList(), document.BulletList()
		last := false
		for level := range 9 {
			o, ok := levels[level]
			if !ok {
				o = last
			}
			last = o
			if o {
				def.Levels = append(def.Levels, numbered.Levels[level])
			} else {
				def.Levels = append(def.Levels, bullets.Levels[level])
			}
		}
		id, err := w.c.d.Numbering().AddList(def)
		if err != nil {
			w.c.fail(err)
		}
		ids[i] = id
	}
	return ids
}

// block writes one paragraph of a fragment. Its runs keep the formatting of the
// run the tag stood in.
func (w *paragraphWriter) block(b *strings.Builder, run markup.Node, block richtext.Block, lists []int) {
	p := w.p
	val := func(name, v string) string { return "<" + p + name + " " + p + `val="` + markup.Escape(v) + `"/>` }
	b.WriteString("<" + p + "p>")
	switch {
	case block.List != nil:
		b.WriteString("<" + p + "pPr>" + val("pStyle", w.c.style("List Paragraph")) + "<" + p + "numPr>" +
			val("ilvl", strconv.Itoa(block.List.Level)) + val("numId", strconv.Itoa(lists[block.List.List])) +
			"</" + p + "numPr></" + p + "pPr>")
	case block.Heading > 0:
		b.WriteString("<" + p + "pPr>" + val("pStyle", w.c.style("heading "+strconv.Itoa(block.Heading))) + "</" + p + "pPr>")
	case block.Quote:
		b.WriteString("<" + p + "pPr>" + val("pStyle", w.c.style("Quote")) + "</" + p + "pPr>")
	default:
		// A plain paragraph is set as the one that held the tag.
		if pPr := w.el.Child(nsW, "pPr"); !pPr.IsZero() {
			var keep strings.Builder
			for c := range pPr.Elements() {
				if !isW(c, "pStyle") && !isW(c, "numPr") && !isW(c, "sectPr") && !isW(c, "pPrChange") {
					keep.Write(c.XML())
				}
			}
			if keep.Len() > 0 {
				openTag(b, pPr)
				b.WriteString(keep.String())
				closeTag(b, pPr)
			}
		}
	}
	for i := 0; i < len(block.Runs); {
		link := block.Runs[i].Link
		var runs strings.Builder
		for ; i < len(block.Runs) && block.Runs[i].Link == link; i++ {
			r := block.Runs[i]
			var add []property
			set := func(on bool, name, attr string) {
				if on {
					add = append(add, property{name, attr})
				}
			}
			if r.Link != "" {
				set(true, "rStyle", " "+p+`val="`+markup.Escape(w.c.style("Hyperlink"))+`"`)
			}
			set(r.Code, "rFonts", " "+p+`ascii="Courier New" `+p+`hAnsi="Courier New" `+p+`cs="Courier New"`)
			set(r.Bold, "b", "")
			set(r.Italic, "i", "")
			set(r.Strike, "strike", "")
			set(r.Underline, "u", " "+p+`val="single"`)
			runs.WriteString("<" + p + "r>" + runProperties(p, run, add))
			writeText(&runs, p, r.Text)
			runs.WriteString("</" + p + "r>")
		}
		if link != "" {
			w.hyperlink(b, link, runs.String())
		} else {
			b.WriteString(runs.String())
		}
	}
	b.WriteString("</" + p + "p>")
}
