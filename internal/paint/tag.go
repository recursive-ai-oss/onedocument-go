package paint

import (
	"strings"

	"recursiveai.org/go/onerender"

	"recursiveai.org/go/onedocument/internal/safeout"
	"recursiveai.org/go/onedocument/layout"
)

// Link returns the address to write for a link of a file, and false when no
// link may be made of it. Kept are http, https, mailto, ftp, ftps and tel
// addresses, places inside the document ("#name") and relative addresses;
// scripts, data addresses and every other scheme are refused, and so are file
// addresses and network paths (\\host\share) unless the painter has
// [WithLocalLinks]. A network path is returned as a file address.
func (p *Painter) Link(url string) (string, bool) { return Link(url, p.cfg.LocalLinks) }

// Link is [Painter.Link].
func Link(url string, local bool) (string, bool) {
	if to, ok := safeout.Clean(url); ok {
		return to, true
	}
	if !local {
		return "", false
	}
	url = strings.TrimFunc(url, func(r rune) bool { return r <= ' ' })
	if strings.IndexFunc(url, func(r rune) bool { return r < ' ' || r >= 0x7f && r <= 0x9f }) >= 0 {
		return "", false
	}
	if len(url) > 5 && strings.EqualFold(url[:5], "file:") {
		return url, true
	}
	slashed := strings.ReplaceAll(url, `\`, "/")
	if len(slashed) > 2 && strings.HasPrefix(slashed, "//") && slashed[2] != '/' {
		return "file:" + slashed, true
	}
	return "", false
}

// Tag runs paint inside one element of the structure of the document, which
// tagged PDF and SVG keep. Calls with the same key, under the same parent
// element and with the same role, add to one element, also across pages; with
// a nil key each call makes its own. A key must be comparable. What is painted
// outside every element is decoration, which assistive technology passes over.
// A link that [Painter.Link] refuses is left out and its text is kept.
func (p *Painter) Tag(t onerender.TagData, key any, paint func()) {
	if p.list == nil {
		return
	}
	if t.Link != "" {
		t.Link, _ = p.Link(t.Link)
	}
	var owner uint32
	if key != nil {
		if owner = p.owners[key]; owner == 0 {
			owner = uint32(len(p.owners) + 1)
			p.owners[key] = owner
		}
	}
	p.tags++
	if err := p.list.BeginTag(onerender.MakeItemID(owner, 0xFFFF, p.tags), t); err != nil {
		paint()
		return
	}
	p.depth++
	paint()
	p.depth--
	if err := p.list.EndTag(); err != nil && p.err == nil {
		p.err = listError(err)
	}
}

// Report returns the counts that painting keeps, for the painters of each
// kind of document to fill in.
func (p *Painter) Counts() *Report { return &p.doc.Report }

// Turned runs paint with everything it paints turned as t says.
func (p *Painter) Turned(t layout.Turn, paint func()) {
	if t.Angle == 0 {
		paint()
	} else if p.list != nil {
		p.within(mul(translate(Px(t.X), Px(t.Y)), turning(t.Angle), translate(-Px(t.X), -Px(t.Y))), paint)
	}
}

// Scaled runs paint with everything it paints scaled by scale and moved by x,
// y.
func (p *Painter) Scaled(x, y layout.Length, scale float64, paint func()) {
	if p.list != nil {
		p.within(mul(translate(Px(x), Px(y)), scaling(scale, scale)), paint)
	}
}

// Fail makes [Painter.Finish] return err.
func (p *Painter) Fail(err error) {
	if p.err == nil {
		p.err = err
	}
}

// Describe sets the title and the language (a BCP 47 tag) of the document,
// which the files written from it state.
func (p *Painter) Describe(title, language string) { p.doc.Title, p.doc.Language = title, language }

// Heading adds an entry to the outline: a heading of the given level, 1 being
// the highest, at y on the current page.
func (p *Painter) Heading(level int, title string, y layout.Length) {
	if n := len(p.doc.Pages); n > 0 && title != "" {
		page := p.doc.Pages[n-1]
		page.Headings = append(page.Headings, Heading{max(1, min(level, 9)), title, max(0, Px(y))})
	}
}

// Anchor names a place at y on the current page, which a link to "#name"
// leads to. The first use of a name counts.
func (p *Painter) Anchor(name string, y layout.Length) {
	if n := len(p.doc.Pages); n > 0 && name != "" && !p.anchored[name] {
		p.anchored[name] = true
		page := p.doc.Pages[n-1]
		page.Anchors = append(page.Anchors, Anchor{name, max(0, Px(y))})
	}
}
