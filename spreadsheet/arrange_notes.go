package spreadsheet

import (
	"cmp"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

// noteCopy is an element of a comment part in its new place.
type noteCopy struct {
	at  Ref
	xml string
}

// placesOf returns where a cell went: one place for each copy of it.
func (a *arrangement) placesOf(at Ref) []Ref {
	var out []Ref
	for _, n := range a.all(a.along(at)) {
		out = append(out, a.move(at, n))
	}
	return out
}

// arrangeNotes repeats and moves comments with their cells.
func (s *Sheet) arrangeNotes(a *arrangement) {
	notes, _ := s.comments()
	if notes == nil {
		return
	}
	// The new ids of repeated threads, by cell and the old id.
	ids := map[Ref]map[string]string{}
	rewrite := func(x *xpart, parent markup.Node, nodes []markup.Node, change func(n markup.Node, at Ref, i int)) {
		var out []noteCopy
		for _, n := range nodes {
			at, err := ParseRef(attr(n, "ref"))
			if err != nil {
				continue
			}
			for i, to := range a.placesOf(at) {
				setAttr(n, "ref", to.String())
				if change != nil {
					change(n, to, i)
				}
				out = append(out, noteCopy{to, string(n.XML())})
			}
			n.Remove()
		}
		// Excel wants comments in row order.
		slices.SortStableFunc(out, func(x, y noteCopy) int {
			return cmp.Or(cmp.Compare(x.at.Row, y.at.Row), cmp.Compare(x.at.Column, y.at.Column))
		})
		for _, c := range out {
			parent.AppendXML(c.xml)
		}
		x.touch()
	}
	if x := notes.threads; x != nil {
		old := map[markup.Node][2]string{}
		rewrite(x, x.root(), slices.Collect(x.root().Elements()), func(n markup.Node, at Ref, i int) {
			first, ok := old[n]
			if !ok {
				first = [2]string{attr(n, "id"), attr(n, "parentId")}
				old[n] = first
			}
			if i == 0 {
				setAttr(n, "id", first[0])
				if first[1] != "" {
					setAttr(n, "parentId", first[1])
				}
				return
			}
			id := guid("copy", s.name, at.String(), first[0])
			setAttr(n, "id", id)
			if ids[at] == nil {
				ids[at] = map[string]string{}
			}
			ids[at][first[0]] = id
			if p := ids[at][first[1]]; p != "" {
				setAttr(n, "parentId", p)
			}
		})
	}
	if x := notes.legacy; x != nil {
		// The note of a thread names it as its author.
		authors := x.root().Child(nsMain, "authors")
		var names []string
		for n := range authors.Elements() {
			names = append(names, textOf(n))
		}
		original := map[markup.Node]int{}
		if list := x.root().Child(nsMain, "commentList"); !list.IsZero() {
			rewrite(x, list, commentNodes(x), func(n markup.Node, at Ref, i int) {
				author, ok := original[n]
				if !ok {
					author = attrInt(n, "authorId", -1)
					original[n] = author
				}
				if author < 0 || author >= len(names) {
					return
				}
				setAttr(n, "authorId", itoa(author))
				if old, ok := strings.CutPrefix(names[author], "tc="); ok && i > 0 && ids[at][old] != "" {
					if _, err := appendElem(authors, textElem("author", "tc="+ids[at][old])); err == nil {
						setAttr(n, "authorId", itoa(len(names)))
						names = append(names, "tc="+ids[at][old])
					}
				}
			})
		}
	}
	s.arrangeNoteShapes(a, notes)
}

// arrangeNoteShapes gives every copy of a note its box.
func (s *Sheet) arrangeNoteShapes(a *arrangement, notes *notes) {
	x := notes.drawing
	if x == nil {
		return
	}
	last := 0
	for _, shape := range slices.Collect(x.root().Elements()) {
		if n, ok := strings.CutPrefix(attr(shape, "id"), "_x0000_s"); ok {
			last = max(last, atoi(n))
		}
	}
	for _, shape := range slices.Collect(x.root().Elements()) {
		data := shape.Child(nsVMLx, "ClientData")
		if attr(data, "ObjectType") != "Note" {
			continue
		}
		at := Ref{vmlInt(data, "Row") + 1, vmlInt(data, "Column") + 1}
		if !at.Valid() {
			continue
		}
		anchor := strings.Split(textOf(data.Child(nsVMLx, "Anchor")), ",")
		for i, to := range a.placesOf(at) {
			data.Child(nsVMLx, "Row").SetText(itoa(to.Row - 1))
			data.Child(nsVMLx, "Column").SetText(itoa(to.Column - 1))
			// The box moves with its cell.
			if len(anchor) == 8 {
				moved := slices.Clone(anchor)
				for _, k := range []int{0, 4} {
					if a.rows {
						k += 2
					}
					v := atoi(strings.TrimSpace(anchor[k])) + a.along(to) - a.along(at)
					moved[k] = " " + itoa(max(v, 0))
				}
				data.Child(nsVMLx, "Anchor").SetText(strings.TrimSpace(strings.Join(moved, ",")))
			}
			if i > 0 {
				last++
				setAttr(shape, "id", "_x0000_s"+itoa(last))
			}
			shape.InsertXMLBefore(string(shape.XML()))
		}
		shape.Remove()
		x.touch()
	}
}
