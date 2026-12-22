package document

import (
	"slices"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// release is called before content is removed, with the elements that are
// about to go. It keeps the document whole: a range marker whose other end
// stays is moved out of the way, a field that only partly goes is replaced by
// its result, and the notes and comments that only the content referred to go
// with it.
func (d *Document) release(part *opc.Part, nodes []markup.Node) error {
	type key struct{ family, id string }
	type mark struct {
		node, root markup.Node
	}
	markers := map[key][]mark{}
	var order []key
	var comments []string
	notes := map[string][]string{}
	var chars []markup.Node
	for _, root := range nodes {
		visit := func(n markup.Node) {
			name := wName(n)
			switch name {
			case "bookmarkStart", "bookmarkEnd", "permStart", "permEnd":
				family := "bookmark"
				if name[0] == 'p' {
					family = "perm"
				}
				k := key{family, attrS(n, "id")}
				if markers[k] == nil {
					order = append(order, k)
				}
				markers[k] = append(markers[k], mark{n, root})
			case "commentReference":
				comments = append(comments, attrS(n, "id"))
			case "footnoteReference", "endnoteReference":
				kind := name[:len(name)-len("Reference")]
				notes[kind] = append(notes[kind], attrS(n, "id"))
			case "fldChar":
				chars = append(chars, n)
			}
		}
		visit(root)
		for n := range root.Descendants() {
			visit(n)
		}
	}
	for _, k := range order {
		if m := markers[k]; len(m) == 1 && m[0].node != m[0].root {
			if err := m[0].root.InsertBefore(m[0].node); err != nil {
				return err
			}
		}
	}
	if err := d.unlinkCut(part, chars); err != nil {
		return err
	}
	if len(comments) > 0 {
		if err := d.dropComments(comments, nodes); err != nil {
			return err
		}
	}
	for _, kind := range []string{"footnote", "endnote"} {
		if ids := notes[kind]; len(ids) > 0 {
			if err := d.dropNotes(kind, ids, nodes); err != nil {
				return err
			}
		}
	}
	return nil
}

// within reports whether n is one of the nodes or stands below one.
func within(n markup.Node, nodes []markup.Node) bool {
	for ; !n.IsZero(); n = n.Parent() {
		if slices.Contains(nodes, n) {
			return true
		}
	}
	return false
}

// unlinkCut replaces by their results the fields whose field characters are
// only partly among chars.
func (d *Document) unlinkCut(part *opc.Part, chars []markup.Node) error {
	depth, cut := 0, false
	for _, c := range chars {
		switch attrS(c, "fldCharType") {
		case "begin":
			depth++
		case "end":
			depth--
			cut = cut || depth < 0
		}
	}
	if !cut && depth == 0 {
		return nil
	}
	story := d.storyOf(d.paragraphOf(part, chars[0]))
	for _, f := range d.fields(story) {
		if f.Simple() || f.end.IsZero() {
			continue
		}
		inside := 0
		for _, c := range []markup.Node{f.begin, f.end} {
			if slices.Contains(chars, c) {
				inside++
			}
		}
		if inside != 1 {
			continue
		}
		code, err := f.code()
		if err != nil {
			return err
		}
		drop := append(code, f.begin, f.end)
		if !f.sep.IsZero() {
			drop = append(drop, f.sep)
		}
		// What is about to be removed anyway stays for the caller.
		drop = slices.DeleteFunc(drop, func(n markup.Node) bool { return slices.Contains(chars, n) })
		if err := dropItems(drop); err != nil {
			return err
		}
	}
	return nil
}

// removeNode removes a block or run level element with what belongs to it.
func (d *Document) removeNode(part *opc.Part, n markup.Node) error {
	if err := d.release(part, []markup.Node{n}); err != nil {
		return err
	}
	return n.Remove()
}
