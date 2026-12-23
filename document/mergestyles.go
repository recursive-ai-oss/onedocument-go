package document

import (
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

// styleTable is the styles of a document by id and by name.
type styleTable struct {
	byID   map[string]markup.Node
	byName map[string]markup.Node
}

func stylesOf(root markup.Node) styleTable {
	t := styleTable{map[string]markup.Node{}, map[string]markup.Node{}}
	for s := range kids(root) {
		if !isW(s, "style") {
			continue
		}
		t.byID[attrS(s, "styleId")] = s
		t.byName[styleKeyOf(s)] = s
	}
	return t
}

func styleKeyOf(s markup.Node) string {
	name, _ := childVal(s, "name")
	if name == "" {
		name = attrS(s, "styleId")
	}
	return attrS(s, "type") + "\x00" + strings.ToLower(name)
}

// definition writes an element so that two equal definitions read alike:
// without prefixes, white space, revision ids and nsid, with references to
// styles by name.
func definition(b *strings.Builder, n markup.Node, styles styleTable) {
	b.WriteString("<" + n.NamespaceURI() + " " + n.LocalName())
	var attrs []string
	for a := range n.Attrs() {
		local := a.Name.Local
		if a.Prefix == "xmlns" || local == "xmlns" || strings.HasPrefix(local, "rsid") || local == "styleId" || local == "default" || local == "abstractNumId" || local == "durableId" || local == "restartNumberingAfterBreak" {
			continue
		}
		attrs = append(attrs, local+"="+a.Value)
	}
	slices.Sort(attrs)
	switch wName(n) {
	case "pStyle", "basedOn", "next", "link", "numStyleLink", "styleLink":
		if s, ok := styles.byID[val(n)]; ok {
			attrs = []string{styleKeyOf(s)}
		}
	}
	b.WriteString(" " + strings.Join(attrs, " ") + ">")
	for c := range n.Elements() {
		switch wName(c) {
		case "rsid", "nsid", "tmpl", "name", "aliases", "numId":
		default:
			definition(b, c, styles)
		}
	}
	b.WriteString("</>")
}

func definitionOf(n markup.Node, styles styleTable) string {
	var b strings.Builder
	definition(&b, n, styles)
	return b.String()
}

// mapStyles brings the styles the roots use into the destination and records
// which id each has there.
func (m *merger) mapStyles(roots []mergeRoot) error {
	from := stylesOf(m.src.secondary("styles", "styles"))
	var used []string
	seen := map[string]bool{}
	use := func(n markup.Node) {
		switch wName(n) {
		case "pStyle", "rStyle", "tblStyle", "basedOn", "next", "link", "numStyleLink", "styleLink":
			if id := val(n); !seen[id] && !from.byID[id].IsZero() {
				seen[id] = true
				used = append(used, id)
			}
		}
	}
	for _, r := range roots {
		for n := range r.node.Descendants() {
			use(n)
		}
	}
	// What a style is based on, and the styles of its list, come with it.
	numbering := m.src.secondary("numbering", "numbering")
	for i := 0; i < len(used); i++ {
		s := from.byID[used[i]]
		for n := range s.Descendants() {
			use(n)
			if isW(n, "numId") {
				_, abstract := findNum(numbering, val(n))
				for c := range abstract.Descendants() {
					use(c)
				}
			}
		}
	}
	if len(used) == 0 {
		return nil
	}
	dstRoot, err := m.dst.ensurePart("styles", "")
	if err != nil {
		return err
	}
	to := stylesOf(dstRoot)
	type addition struct {
		source  markup.Node
		id      string
		name    string
		replace markup.Node
	}
	var add []addition
	taken := map[string]bool{}
	for id := range to.byID {
		taken[id] = true
	}
	free := func(id string) string {
		out := id
		for i := 2; taken[out]; i++ {
			out = id + strconv.Itoa(i)
		}
		taken[out] = true
		return out
	}
	for _, id := range used {
		s := from.byID[id]
		have, ok := to.byName[styleKeyOf(s)]
		if ok && definitionOf(s, from) != definitionOf(have, to) {
			name, _ := childVal(s, "name")
			if name == "" {
				name = id
			}
			m.resolve("style-conflict", name, [...]string{"kept destination", "used source", "kept both"}[min(m.opts.Styles, KeepBothStyles)])
		}
		switch {
		case !ok:
			n := free(id)
			m.styles[id] = n
			add = append(add, addition{source: s, id: n})
		case definitionOf(s, from) == definitionOf(have, to) || m.opts.Styles == KeepDestinationStyles:
			m.styles[id] = attrS(have, "styleId")
		case m.opts.Styles == UseSourceStyles:
			m.styles[id] = attrS(have, "styleId")
			add = append(add, addition{source: s, id: attrS(have, "styleId"), replace: have})
		default:
			name, _ := childVal(s, "name")
			if name == "" {
				name = id
			}
			i := 2
			for !to.byName[attrS(s, "type")+"\x00"+strings.ToLower(name+" ("+strconv.Itoa(i)+")")].IsZero() {
				i++
			}
			n := free(id)
			m.styles[id] = n
			add = append(add, addition{source: s, id: n, name: name + " (" + strconv.Itoa(i) + ")"})
		}
	}
	m.report.Copied.Styles = len(add)
	m.pendingStyles = func() error {
		for _, a := range add {
			s := a.source
			if err := setW(s, "styleId", a.id); err != nil {
				return err
			}
			s.RemoveAttr(nsW, "default")
			if a.name != "" {
				if err := setW(s.Child(nsW, "name"), "val", a.name); err != nil {
					return err
				}
			}
			if err := m.rewrite(s); err != nil {
				return err
			}
			var err error
			if a.replace.IsZero() {
				_, err = dstRoot.AppendXML(m.fragment(s, dstRoot))
			} else {
				if attrS(a.replace, "default") != "" {
					err = setW(s, "default", attrS(a.replace, "default"))
				}
				if err == nil {
					_, err = a.replace.ReplaceXML(m.fragment(s, dstRoot))
				}
			}
			if err != nil {
				return err
			}
		}
		return nil
	}
	return nil
}

// findNum returns a list instance and the definition it names.
func findNum(numbering markup.Node, id string) (num, abstract markup.Node) {
	for n := range kids(numbering) {
		if isW(n, "num") && attrS(n, "numId") == id {
			num = n
			break
		}
	}
	ref, ok := childVal(num, "abstractNumId")
	if !ok {
		return num, abstract
	}
	for n := range kids(numbering) {
		if isW(n, "abstractNum") && attrS(n, "abstractNumId") == ref {
			return num, n
		}
	}
	return num, abstract
}

func overrides(num markup.Node, styles styleTable) string {
	var b strings.Builder
	for c := range num.Elements() {
		if isW(c, "lvlOverride") {
			definition(&b, c, styles)
		}
	}
	return b.String()
}

// mapNumbering brings the lists the roots and copied styles use into the
// destination.
func (m *merger) mapNumbering(roots []mergeRoot) error {
	numbering := m.src.secondary("numbering", "numbering")
	srcStyles := stylesOf(m.src.secondary("styles", "styles"))
	var used []string
	use := func(n markup.Node) {
		if id := val(n); isW(n, "numId") && isW(n.Parent(), "numPr") && id != "0" && !slices.Contains(used, id) {
			used = append(used, id)
		}
	}
	for _, r := range roots {
		for n := range r.node.Descendants() {
			use(n)
		}
	}
	for _, id := range sortedKeys(m.styles) {
		for n := range srcStyles.byID[id].Descendants() {
			use(n)
		}
	}
	abstracts := map[string]string{} // source abstractNumId to destination's
	added := map[string]bool{}       // destination definitions this merge added
	for _, id := range used {
		num, abstract := findNum(numbering, id)
		if num.IsZero() || abstract.IsZero() {
			// Left as written it could join one of the destination's lists.
			m.problem("numbering-missing", m.src.main.Name(), "a list that is not defined was dropped")
			m.nums[id] = ""
			continue
		}
		root, err := m.dst.ensurePart("numbering", "")
		if err != nil {
			return err
		}
		dstStyles := stylesOf(m.dst.secondary("styles", "styles"))
		want := definitionOf(abstract, srcStyles)
		match := ""
		for n := range kids(root) {
			if isW(n, "abstractNum") && definitionOf(n, dstStyles) == want {
				match = attrS(n, "abstractNumId")
				break
			}
		}
		if done, ok := abstracts[attrS(abstract, "abstractNumId")]; ok {
			match = done
		}
		nextNum, nextAbstract := 1, 0
		var existing string
		var firstNum, tail markup.Node
		for n := range kids(root) {
			switch wName(n) {
			case "abstractNum":
				if i, ok := intAttr(n, "abstractNumId"); ok {
					nextAbstract = max(nextAbstract, i+1)
				}
			case "num":
				if firstNum.IsZero() {
					firstNum = n
				}
				if i, ok := intAttr(n, "numId"); ok {
					nextNum = max(nextNum, i+1)
				}
				if ref, _ := childVal(n, "abstractNumId"); existing == "" && ref == match && overrides(n, dstStyles) == overrides(num, srcStyles) {
					existing = attrS(n, "numId")
				}
			case "numIdMacAtCleanup":
				tail = n
			}
		}
		copied := false
		if match == "" {
			match = strconv.Itoa(nextAbstract)
			c := abstract
			old := attrS(c, "abstractNumId")
			if err := setW(c, "abstractNumId", match); err != nil {
				return err
			}
			if nsid := c.Child(nsW, "nsid"); !nsid.IsZero() {
				if err := nsid.Remove(); err != nil {
					return err
				}
			}
			if err := m.rewrite(c); err != nil {
				return err
			}
			xml := m.fragment(c, root)
			switch {
			case !firstNum.IsZero():
				_, err = firstNum.InsertXMLBefore(xml)
			case !tail.IsZero():
				_, err = tail.InsertXMLBefore(xml)
			default:
				_, err = root.AppendXML(xml)
			}
			if err != nil {
				return err
			}
			abstracts[old], added[match] = match, true
			copied, existing = true, ""
			m.report.Copied.Lists++
		}
		if !copied && !added[match] {
			switch {
			case m.opts.RestartNumbering:
				m.resolve("list-restarted", id, strconv.Itoa(nextNum))
			case existing != "":
				m.resolve("list-continued", id, existing)
			}
		}
		if existing != "" && !m.opts.RestartNumbering {
			m.nums[id] = existing
			continue
		}
		w := writer(root)
		var inner strings.Builder
		inner.WriteString(w.el("abstractNumId", "", "val", match))
		if m.opts.RestartNumbering && !copied {
			for lvl := range abstract.Elements() {
				if !isW(lvl, "lvl") {
					continue
				}
				start, ok := childVal(lvl, "start")
				if !ok {
					start = "0"
				}
				inner.WriteString(w.el("lvlOverride", w.el("startOverride", "", "val", start), "ilvl", attrS(lvl, "ilvl")))
			}
		} else {
			for c := range num.Elements() {
				if isW(c, "lvlOverride") {
					inner.WriteString(string(c.XML()))
				}
			}
		}
		n := strconv.Itoa(nextNum)
		xml := w.el("num", inner.String(), "numId", n)
		if tail.IsZero() {
			_, err = root.AppendXML(xml)
		} else {
			_, err = tail.InsertXMLBefore(xml)
		}
		if err != nil {
			return err
		}
		m.nums[id] = n
	}
	if m.pendingStyles != nil {
		return m.pendingStyles()
	}
	return nil
}
