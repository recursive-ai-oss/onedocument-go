package docprops

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

// HeadingPair is one entry of the extended properties' list of headings: a
// kind of part and how many of the titles of parts belong to it.
type HeadingPair struct {
	Heading string
	Count   int
}

// vector returns the elements of the vt:vector inside an element of the
// extended properties.
func (p *Properties) vector(name string) []markup.Node {
	var out []markup.Node
	for n := range p.extended(name).FirstElement().Elements() {
		out = append(out, n)
	}
	return out
}

// TitlesOfParts returns the titles of the parts of the document (ECMA-376
// Part 1, 22.2.2.27), or nil when there are none.
func (p *Properties) TitlesOfParts() []string {
	var out []string
	for _, n := range p.vector("TitlesOfParts") {
		out = append(out, n.Text())
	}
	return out
}

// HeadingPairs returns the headings of the titles of parts (ECMA-376 Part 1,
// 22.2.2.8), or nil when there are none. A pair that is not a text and a number
// is left out.
func (p *Properties) HeadingPairs() []HeadingPair {
	var out []HeadingPair
	items := p.vector("HeadingPairs")
	for i := 0; i+1 < len(items); i += 2 {
		heading, count := items[i].FirstElement(), items[i+1].FirstElement()
		c, err := strconv.Atoi(strings.TrimSpace(count.Text()))
		if !heading.IsZero() && err == nil {
			out = append(out, HeadingPair{heading.Text(), c})
		}
	}
	return out
}

// SetTitlesOfParts writes the titles of the parts; none removes the element.
func (p *Properties) SetTitlesOfParts(titles []string) error {
	return p.setVector("TitlesOfParts", "lpstr", len(titles), func(b *strings.Builder, prefix string) {
		for _, t := range titles {
			b.WriteString("<" + prefix + ":lpstr>" + markup.Escape(t) + "</" + prefix + ":lpstr>")
		}
	})
}

// SetHeadingPairs writes the headings of the titles of parts; none removes the
// element.
func (p *Properties) SetHeadingPairs(pairs []HeadingPair) error {
	return p.setVector("HeadingPairs", "variant", 2*len(pairs), func(b *strings.Builder, prefix string) {
		variant := func(kind, text string) {
			b.WriteString("<" + prefix + ":variant><" + prefix + ":" + kind + ">" + markup.Escape(text) +
				"</" + prefix + ":" + kind + "></" + prefix + ":variant>")
		}
		for _, pair := range pairs {
			variant("lpstr", pair.Heading)
			variant("i4", strconv.Itoa(pair.Count))
		}
	})
}

func (p *Properties) setVector(name, base string, size int, items func(*strings.Builder, string)) error {
	old := p.extended(name)
	if size == 0 {
		if old.IsZero() {
			return p.parts[appKind].err
		}
		p.changed(appKind)
		return old.Remove()
	}
	root, err := p.root(appKind)
	if err != nil {
		return err
	}
	types := vtNS
	if strings.HasPrefix(root.NamespaceURI(), strictRoot) {
		types = strictRoot + "docPropsVTypes"
	}
	prefix, decl := bind(root, "vt", types)
	tag := qualified(root.Prefix(), name)
	var b strings.Builder
	b.WriteString("<" + tag + "><" + prefix + ":vector" + decl + ` size="` + strconv.Itoa(size) + `" baseType="` + base + `">`)
	items(&b, prefix)
	b.WriteString("</" + prefix + ":vector></" + tag + ">")
	p.changed(appKind)
	if !old.IsZero() {
		_, err = old.ReplaceXML(b.String())
	} else {
		_, err = root.AppendXML(b.String())
	}
	return err
}
