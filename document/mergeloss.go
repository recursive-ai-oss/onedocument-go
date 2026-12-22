package document

import (
	"bytes"
	"reflect"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

func (m *merger) lose(code string, kind diag.LossKind, part, msg string) {
	m.losses.Add("merge."+code, kind, diag.Location{Part: part}, msg)
}

// measureLosses records what the destination cannot take from the source: what
// belongs to a document as a whole stays the destination's, and a few things
// that content refers to are not copied. It looks at the copied content before
// that is rewritten.
func (m *merger) measureLosses(roots []mergeRoot) error {
	if len(roots) == 0 {
		return nil
	}
	srcMain := m.src.main.Name()
	themed, placeholder := false, false
	commented := map[string]bool{} // paragraph ids of the copied comments
	look := func(n markup.Node) {
		for a := range n.Attrs() {
			if strings.HasSuffix(a.Name.Local, "Theme") || strings.HasPrefix(a.Name.Local, "theme") {
				themed = true
			}
		}
		switch wName(n) {
		case "docPart":
			placeholder = placeholder || isW(n.Parent(), "placeholder")
		case "p":
			if isW(n.Parent(), "comment") {
				if id, ok := n.Attr(nsW14, "paraId"); ok {
					commented[strings.ToUpper(id)] = true
				}
			}
		}
	}
	for _, r := range roots {
		look(r.node)
		for n := range r.node.Descendants() {
			if n.Kind() == markup.ElementNode {
				look(n)
			}
		}
	}
	for n := range m.src.secondary("styles", "styles").Descendants() {
		if n.Kind() == markup.ElementNode {
			look(n)
		}
	}

	// Replies and resolved marks of comments are kept beside them.
	for c := range m.src.extension(relCommentsExtended).Elements() {
		id, _ := c.Attr(nsW15, "paraId")
		if !commented[strings.ToUpper(id)] {
			continue
		}
		_, reply := c.Attr(nsW15, "paraIdParent")
		if done, _ := c.Attr(nsW15, "done"); reply || done == "1" || done == "true" {
			m.lose("comment-thread", diag.Omitted, srcMain, "replies to comments and resolved marks were not kept")
		}
	}

	sp, sr := m.src.Styles().Defaults()
	dp, dr := m.dst.Styles().Defaults()
	if !reflect.DeepEqual(sp, dp) || !reflect.DeepEqual(sr, dr) {
		m.lose("document-defaults", diag.Approximated, srcMain, "text without formatting of its own takes the destination's document defaults")
	}
	if themed {
		from, err := themeData(m.src)
		if err != nil {
			return err
		}
		to, err := themeData(m.dst)
		if err != nil {
			return err
		}
		if from != nil && !bytes.Equal(from, to) {
			m.lose("theme", diag.Approximated, srcMain, "theme colours and fonts are those of the destination's theme")
		}
	}
	if m.src.DefaultTabStop() != m.dst.DefaultTabStop() {
		m.lose("settings", diag.Approximated, srcMain, "the destination's settings apply, such as the distance between tab stops")
	}
	if placeholder {
		m.lose("building-blocks", diag.Omitted, srcMain, "the placeholder texts of content controls were not copied")
	}
	rels, err := m.src.main.Relationships()
	if err != nil {
		return err
	}
	for rel := range rels.All() {
		if strings.HasSuffix(rel.Type, "/vbaProject") {
			m.lose("macros", diag.Omitted, srcMain, "the source's macro project was not copied")
		}
	}
	for n := range m.src.secondary("fontTable", "fonts").Descendants() {
		if strings.HasPrefix(wName(n), "embed") {
			m.lose("embedded-fonts", diag.Omitted, m.src.related("fontTable").Name(), "the fonts embedded in the source were not copied")
			break
		}
	}
	return nil
}

// themeData is the content of the theme part, nil for a document without one.
func themeData(d *Document) ([]byte, error) {
	var p *opc.Part
	if p = d.related("theme"); p == nil {
		return nil, nil
	}
	return p.Data()
}
