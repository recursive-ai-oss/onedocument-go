package template

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/markup"
)

// idSeeds are the largest identifiers of the template, above which copies are
// numbered.
type idSeeds struct {
	drawing, mark, para, control, footnote, endnote, comment int64
	names                                                    map[string]bool // of bookmarks
}

func intValue(s string, base int) int64 {
	v, err := strconv.ParseInt(s, base, 64)
	if err != nil {
		return 0
	}
	return v
}

// marks are the elements of the body text whose w:id is a number of one
// sequence: bookmarks and tracked changes.
func isRevision(local string) bool {
	switch local {
	case "ins", "del", "moveFrom", "moveTo", "rPrChange", "pPrChange", "tblPrChange", "trPrChange", "tcPrChange", "sectPrChange":
		return true
	}
	return false
}

func (s *idSeeds) scan(root markup.Node) {
	if s.names == nil {
		s.names = map[string]bool{}
	}
	for n := range root.Descendants() {
		if n.Kind() != markup.ElementNode {
			continue
		}
		if v, ok := n.Attr(nsW14, "paraId"); ok {
			s.para = max(s.para, intValue(v, 16))
		}
		name := n.Name()
		id, _ := n.Attr(name.Space, "id")
		switch {
		case name.Space == nsWP && name.Local == "docPr":
			v, _ := n.Attr("", "id")
			s.drawing = max(s.drawing, intValue(v, 10))
		case name.Space != nsW:
		case name.Local == "bookmarkStart":
			v, _ := n.Attr(nsW, "name")
			s.names[v] = true
			s.mark = max(s.mark, intValue(id, 10))
		case isRevision(name.Local):
			s.mark = max(s.mark, intValue(id, 10))
		case name.Local == "comment":
			s.comment = max(s.comment, intValue(id, 10))
		case name.Local == "footnote":
			s.footnote = max(s.footnote, intValue(id, 10))
		case name.Local == "endnote":
			s.endnote = max(s.endnote, intValue(id, 10))
		case name.Local == "sdtPr":
			if c := n.Child(nsW, "id"); !c.IsZero() {
				v, _ := c.Attr(nsW, "val")
				s.control = max(s.control, intValue(v, 10))
			}
		}
	}
}

// idFixer gives the second and later copies of anything new identifiers. The
// first keeps its own.
type idFixer struct {
	idSeeds
	used map[string]bool
	// bookmarks and ranges map a template id to the id of the latest copy.
	bookmarks, ranges map[string]string
	suffix            map[string]int // the next suffix to try for a bookmark name
	// notes lists the ids of each note's references, in document order.
	notes map[noteKey][]string
}

func newIDFixer(seeds idSeeds) *idFixer {
	names := map[string]bool{}
	for k := range seeds.names {
		names[k] = true
	}
	seeds.names = names
	return &idFixer{idSeeds: seeds, used: map[string]bool{}, bookmarks: map[string]string{},
		ranges: map[string]string{}, suffix: map[string]int{}, notes: map[noteKey][]string{}}
}

// take reports whether id is free in a space of identifiers, and takes it.
func (f *idFixer) take(space, id string) bool {
	k := space + " " + id
	if f.used[k] {
		return false
	}
	f.used[k] = true
	return true
}

func next(v *int64) string {
	*v++
	return strconv.FormatInt(*v, 10)
}

func (f *idFixer) bookmarkName(name string) string {
	for i := max(f.suffix[name], 2); ; i++ {
		suffix := "_" + strconv.Itoa(i)
		// Word limits bookmark names to 40 characters.
		base := name
		for utf8.RuneCountInString(base)+len(suffix) > 40 {
			_, n := utf8.DecodeLastRuneInString(base)
			base = base[:len(base)-n]
		}
		if !f.names[base+suffix] {
			f.names[base+suffix] = true
			f.suffix[name] = i + 1
			return base + suffix
		}
	}
}

type marker struct {
	n  markup.Node
	id string
}

// fix walks a rendered part in document order.
func (f *idFixer) fix(root markup.Node) error {
	var err error
	starts, ends := map[string][]markup.Node{}, map[string][]markup.Node{}
	refs := map[string]bool{}
	var ranges []marker
	set := func(n markup.Node, space, local, value string) {
		if e := n.SetAttr(space, local, value); e != nil && err == nil {
			err = e
		}
	}
	var walk func(markup.Node)
	walk = func(n markup.Node) {
		name := n.Name()
		if name.Space == nsMC && name.Local == "Fallback" {
			return
		}
		space := n.NamespaceURI() // of the element's own attributes
		if v, ok := n.Attr(nsW14, "paraId"); ok && !f.take("para", strings.ToUpper(v)) {
			f.para++
			id := strings.ToUpper(strconv.FormatInt(f.para%0x7fffffff+1, 16))
			set(n, nsW14, "paraId", strings.Repeat("0", max(8-len(id), 0))+id)
		}
		if name.Space == nsWP && name.Local == "docPr" {
			if v, _ := n.Attr("", "id"); !f.take("drawing", v) {
				set(n, "", "id", next(&f.drawing))
			}
		}
		if name.Space == nsW {
			id, _ := n.Attr(nsW, "id")
			switch name.Local {
			case "bookmarkStart":
				old := id
				if !f.take("mark", id) {
					id = next(&f.mark)
					set(n, space, "id", id)
					if v, ok := n.Attr(nsW, "name"); ok {
						set(n, space, "name", f.bookmarkName(v))
					}
					f.bookmarks[old] = id
				} else {
					delete(f.bookmarks, old)
				}
				starts["b"+id] = append(starts["b"+id], n)
			case "bookmarkEnd":
				if v, ok := f.bookmarks[id]; ok {
					id = v
					set(n, space, "id", id)
				}
				ends["b"+id] = append(ends["b"+id], n)
			case "commentRangeStart":
				old := id
				delete(f.ranges, old)
				if f.used["comment "+id] {
					id = next(&f.comment)
					set(n, space, "id", id)
					f.ranges[old] = id
				}
				ranges = append(ranges, marker{n, id})
			case "commentRangeEnd":
				if v, ok := f.ranges[id]; ok {
					id = v
					set(n, space, "id", id)
				}
				ranges = append(ranges, marker{n, id})
			case "commentReference", "footnoteReference", "endnoteReference":
				kind := noteKinds[name.Local]
				old := id
				noteSpace, seed := "comment", &f.comment
				if kind == footnotesPart {
					noteSpace, seed = "footnote", &f.footnote
				} else if kind == endnotesPart {
					noteSpace, seed = "endnote", &f.endnote
				}
				if v, ok := f.ranges[old]; ok && kind == commentsPart {
					id = v
					delete(f.ranges, old)
					f.take(noteSpace, id)
					set(n, space, "id", id)
				} else if !f.take(noteSpace, id) {
					id = next(seed)
					f.take(noteSpace, id)
					set(n, space, "id", id)
				}
				if kind == commentsPart {
					refs[id] = true
				}
				key := noteKey{kind, old}
				f.notes[key] = append(f.notes[key], id)
			case "ins", "del", "moveFrom", "moveTo", "rPrChange", "pPrChange", "tblPrChange", "trPrChange", "tcPrChange", "sectPrChange":
				if _, ok := n.Attr(nsW, "id"); ok && !f.take("mark", id) {
					set(n, space, "id", next(&f.mark))
				}
				// What was deleted is not read, its references included.
				if name.Local == "del" || name.Local == "moveFrom" {
					return
				}
			case "sdtPr":
				if c := n.Child(nsW, "id"); !c.IsZero() {
					if v, _ := c.Attr(nsW, "val"); !f.take("control", v) {
						set(c, space, "val", next(&f.control))
					}
				}
			case "delText", "t", "instrText":
				return
			}
		}
		for c := range n.Elements() {
			walk(c)
		}
	}
	walk(root)
	// A mark whose other end, or whose comment, went with a block goes too.
	remove := func(n markup.Node) {
		if e := n.Remove(); e != nil && err == nil {
			err = e
		}
	}
	for id, list := range starts {
		if len(ends[id]) == 0 {
			for _, n := range list {
				remove(n)
			}
		}
	}
	for id, list := range ends {
		if len(starts[id]) == 0 {
			for _, n := range list {
				remove(n)
			}
		}
	}
	for _, m := range ranges {
		if !refs[m.id] {
			remove(m.n)
		}
	}
	return err
}
