package pptbin

import (
	"slices"
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/internal/lcid"
)

// body is what a text body is made from.
type body struct {
	page  *page
	block *textBlock // nil for a shape without text
	ruler ruler
	// kind is the type whose margins the paragraphs inherit.
	kind int
}

// paragraphsXML writes the paragraphs of a text body.
func (c *conversion) paragraphsXML(out *strings.Builder, t body) error {
	if t.block == nil {
		out.WriteString("<a:p/>")
		return nil
	}
	block := t.block
	text := block.text
	n := len(text)
	paragraphs, runs, ok := styleRuns(block.style, n)
	if !ok {
		c.defect("ppt.text-style", "the formatting of a text does not fit the text")
	}
	if block.style == nil {
		paragraphs = masterLevels(block.levels, n)
	}
	numbers := autoNumbers(block.style9, runs)
	langLengths, langs := langRuns(block.spec, n)

	// Where the text is cut into runs: at every change of formatting,
	// language or link, and around line breaks and computed characters.
	cuts := []int{0, n}
	at := 0
	for _, r := range runs {
		at += r.length
		cuts = append(cuts, min(at, n))
	}
	at = 0
	for _, l := range langLengths {
		at += l
		cuts = append(cuts, min(at, n))
	}
	clampAt := func(v int) int { return max(min(v, n), 0) }
	links := slices.Clone(block.links)
	slices.SortStableFunc(links, func(a, b textLink) int { return a.start - b.start })
	for _, l := range links {
		cuts = append(cuts, clampAt(l.start), clampAt(l.end))
	}
	meta := map[int]metaChar{}
	for _, m := range block.meta {
		if m.position >= 0 && m.position < n {
			meta[m.position] = m
			cuts = append(cuts, m.position, m.position+1)
		}
	}
	for i, u := range text {
		if u == 0x0B || u == 0x0D {
			cuts = append(cuts, i, i+1)
		}
	}
	cuts = sortedUnique(cuts)

	pi, pEnd := -1, 0
	ri, rEnd := -1, 0
	li, lEnd := -1, 0
	next := 0 // of the links
	var click, hover *textLink
	// advance moves to the run of each kind that holds the character.
	advance := func(pos int) {
		for pos >= pEnd && pi+1 < len(paragraphs) {
			pi++
			pEnd += paragraphs[pi].length
		}
		for pos >= rEnd && ri+1 < len(runs) {
			ri++
			rEnd += runs[ri].length
		}
		for pos >= lEnd && li+1 < len(langs) {
			li++
			lEnd += langLengths[li]
		}
		for next < len(links) && links[next].start <= pos {
			if l := &links[next]; l.over {
				hover = l
			} else {
				click = l
			}
			next++
		}
	}
	properties := func(pos int) (string, error) {
		var cf cfProps
		if ri >= 0 {
			cf = runs[ri].cf
		}
		attrs := ""
		id := c.language
		if li >= 0 && langs[li].lid != 0 {
			id = langs[li]
		}
		if tag := lcid.Tag(int(id.lid)); tag != "" {
			attrs = ` lang="` + tag + `"`
		}
		linked := ""
		if pos < n {
			for _, l := range []struct {
				link *textLink
				name string
			}{{click, "hlinkClick"}, {hover, "hlinkMouseOver"}} {
				if l.link != nil && pos < l.link.end {
					x, err := c.linkXML(t.page, l.name, l.link.action)
					if err != nil {
						return "", err
					}
					linked += x
				}
			}
		}
		var b strings.Builder
		c.characterXML(&b, "rPr", cf, attrs, "", linked)
		return b.String(), nil
	}

	start, cut := 0, 0
	for {
		end := start
		for end < n && text[end] != 0x0D {
			end++
		}
		advance(start)
		var p paragraphProps
		if pi >= 0 {
			p = paragraphs[pi]
		}
		var number autoNumber
		if len(numbers) > 0 && ri >= 0 {
			number = numbers[ri]
		}
		out.WriteString("<a:p>")
		var at *margins
		level := p.level
		if t.ruler.hasLeft[level] || t.ruler.hasIndent[level] || p.pf.mask&(pfLeftMargin|pfIndent) != 0 {
			inherited := c.styleMargins(c.levelStyleOf(t.page.master, t.kind, level).pf, level)
			if p.pf.mask&pfLeftMargin != 0 {
				inherited.left = int(p.pf.left)
			}
			if p.pf.mask&pfIndent != 0 {
				inherited.indent = int(p.pf.indent)
			}
			if t.ruler.hasLeft[level] {
				inherited.left = int(t.ruler.left[level])
			}
			if t.ruler.hasIndent[level] {
				inherited.indent = int(t.ruler.indent[level])
			}
			at = &inherited
		}
		if p.pf.mask&pfTabStops == 0 && len(t.ruler.tabs) > 0 {
			p.pf.mask |= pfTabStops
			p.pf.tabs = t.ruler.tabs
		}
		c.paragraphXML(out, "pPr", p.pf, level, at, number, "")
		for cut < len(cuts) && cuts[cut] < start {
			cut++
		}
		for ; cut+1 < len(cuts) && cuts[cut] < end; cut++ {
			from, to := cuts[cut], min(cuts[cut+1], end)
			advance(from)
			rPr, err := properties(from)
			if err != nil {
				return err
			}
			switch m, computed := meta[from]; {
			case computed:
				c.metaXML(out, t.page, m, rPr)
			case text[from] == 0x0B:
				out.WriteString("<a:br>" + rPr + "</a:br>")
			default:
				out.WriteString("<a:r>" + rPr + "<a:t>" + esc(string(utf16.Decode(text[from:to]))) + "</a:t></a:r>")
			}
			// Each character of a long run is written once.
			if err := c.grow(len(rPr) + 3*(to-from)); err != nil {
				return err
			}
		}
		// The paragraph mark carries the formatting of what would follow.
		advance(end)
		rPr, err := properties(n)
		if err != nil {
			return err
		}
		out.WriteString(strings.Replace(strings.Replace(rPr, "<a:rPr", "<a:endParaRPr", 1), "</a:rPr>", "</a:endParaRPr>", 1))
		out.WriteString("</a:p>")
		if err := c.grow(len(rPr) + 16); err != nil {
			return err
		}
		if end >= n {
			return nil
		}
		start = end + 1
	}
}

// metaXML writes what a metacharacter stands for.
func (c *conversion) metaXML(out *strings.Builder, p *page, m metaChar, rPr string) {
	field := func(kind, shown string) {
		c.fields++
		id := "{00000000-0000-4000-8000-" + leftPad(itoa(c.fields), 12) + "}"
		out.WriteString(`<a:fld id="` + id + `" type="` + kind + `">` + rPr + "<a:t>" + esc(shown) + "</a:t></a:fld>")
	}
	plain := func(s string) {
		if s != "" {
			out.WriteString("<a:r>" + rPr + "<a:t>" + esc(s) + "</a:t></a:r>")
		}
	}
	switch m.kind {
	case rtSlideNumberMC:
		field("slidenum", p.shown)
	case rtDateMC:
		field("datetime"+itoa(min(m.format, 12)+1), p.footers.date)
	case rtGenericDateMC:
		if p.footers.flags&hfUserDate != 0 {
			plain(p.footers.date)
		} else {
			field("datetime"+itoa(min(p.footers.format, 12)+1), "")
		}
	case rtRtfDateMC:
		c.approximate("ppt.headerFooter", "a date with a format of its own takes the default date format")
		field("datetime1", "")
	case rtHeaderMC:
		plain(p.footers.header)
	case rtFooterMC:
		plain(p.footers.footer)
	}
}

func leftPad(s string, n int) string {
	if len(s) >= n {
		return s[len(s)-n:]
	}
	return strings.Repeat("0", n-len(s)) + s
}
