package odt

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/odf"
)

// lists turns list styles into numbering definitions and each OpenDocument list
// into the numbering instance that counts the way it does. It also holds the
// ids of the ranges that are open.
type lists struct {
	comment, bookmark map[string]string

	abstracts []string
	byStyle   map[markup.Node]int // definition of a list style
	nums      []string
	last      map[string]int // the instance that numbered a style last
	byID      map[string]int // the instance of a list with an xml:id
	outlined  int
}

func (l *lists) init() {
	l.comment, l.bookmark = map[string]string{}, map[string]string{}
	l.byStyle, l.last, l.byID = map[markup.Node]int{}, map[string]int{}, map[string]int{}
}

// listTop is one outermost text:list.
type listTop struct {
	nums             map[string]int
	continues        bool
	id, continueList string
}

type listItem struct {
	done  bool // its first paragraph has been numbered, or none is
	start int  // text:start-value, -1 when there is none
}

type listAt struct {
	top   *listTop
	name  string
	level int
	item  *listItem
}

func (s *story) list(n markup.Node, outer *listAt, depth int) error {
	at := listAt{level: 1}
	if outer != nil {
		at.top, at.name, at.level = outer.top, outer.name, outer.level+1
	} else {
		at.top = &listTop{nums: map[string]int{}, continues: attr(n, odf.NSText, "continue-numbering") == "true",
			id: attr(n, odf.NSXML, "id"), continueList: attr(n, odf.NSText, "continue-list")}
	}
	if name := attr(n, odf.NSText, "style-name"); name != "" {
		at.name = name
	}
	for c := range n.Elements() {
		header := c.Is(odf.NSText, "list-header")
		if !header && !c.Is(odf.NSText, "list-item") {
			continue
		}
		at.item = &listItem{done: header, start: -1}
		if v, err := strconv.Atoi(attr(c, odf.NSText, "start-value")); err == nil && v >= 0 {
			at.item.start = v
		}
		if err := s.blocksOf(c, &at, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func (l *lists) newNum(abstract int, start map[int]int) int {
	id := len(l.nums) + 1
	var b strings.Builder
	b.WriteString(`<w:num w:numId="` + strconv.Itoa(id) + `">` + element("w:abstractNumId", "w:val", strconv.Itoa(abstract)))
	for level := range 9 {
		if v, ok := start[level]; ok {
			b.WriteString(`<w:lvlOverride w:ilvl="` + strconv.Itoa(level) + `">` +
				element("w:startOverride", "w:val", strconv.Itoa(v)) + "</w:lvlOverride>")
		}
	}
	b.WriteString("</w:num>")
	l.nums = append(l.nums, b.String())
	return id
}

// instance returns the numbering instance for an item of a list of the style,
// 0 when there is no such style.
func (r *reader) instance(at *listAt, name string, master bool) int {
	find := r.styles.Find
	if master {
		find = r.styles.FindMaster
	}
	style, ok := find(odf.ListFamily, name)
	if !ok {
		r.defect("missing-style", "there is no list style "+name)
		return 0
	}
	l := &r.lists
	abstract, known := l.byStyle[style.Node]
	if !known {
		abstract = r.definition(style.Node)
		l.byStyle[style.Node] = abstract
	}
	num := at.top.nums[name]
	if num == 0 {
		switch {
		case at.top.continueList != "" && l.byID[at.top.continueList] != 0:
			num = l.byID[at.top.continueList]
		case at.top.continues && l.last[name] != 0:
			num = l.last[name]
		case l.last[name] == 0:
			num = l.newNum(abstract, nil)
		default:
			// Numbering starts again, which Word needs to be told.
			starts := map[int]int{}
			for i := range 9 {
				starts[i] = levelStart(levelOf(style.Node, i+1))
			}
			num = l.newNum(abstract, starts)
		}
	}
	if at.item.start >= 0 {
		num = l.newNum(abstract, map[int]int{at.level - 1: at.item.start})
		at.item.start = -1
	}
	at.top.nums[name], l.last[name] = num, num
	if at.top.id != "" {
		l.byID[at.top.id] = num
	}
	return num
}

// outline returns the instance that numbers headings of the level outside
// lists, 0 when the outline style does not number them.
func (r *reader) outline(level int) int {
	style, ok := r.styles.Outline()
	if !ok || attr(levelOf(style, level), odf.NSStyle, "num-format") == "" {
		return 0
	}
	if r.lists.outlined == 0 {
		r.lists.outlined = r.lists.newNum(r.definition(style), nil)
	}
	return r.lists.outlined
}

func levelOf(style markup.Node, level int) markup.Node {
	want := strconv.Itoa(level)
	for c := range style.Elements() {
		if c.NamespaceURI() == odf.NSText && attr(c, odf.NSText, "level") == want {
			return c
		}
	}
	return markup.Node{}
}

func levelStart(level markup.Node) int {
	if v, err := strconv.Atoi(attr(level, odf.NSText, "start-value")); err == nil && v >= 0 {
		return v
	}
	return 1
}

var numberFormats = map[string]string{
	"1": "decimal", "a": "lowerLetter", "A": "upperLetter", "i": "lowerRoman", "I": "upperRoman",
}

// definition writes w:abstractNum for a list style or the outline style.
func (r *reader) definition(style markup.Node) int {
	id := len(r.lists.abstracts)
	var b strings.Builder
	b.WriteString(`<w:abstractNum w:abstractNumId="` + strconv.Itoa(id) + `">`)
	b.WriteString(element("w:multiLevelType", "w:val", "multilevel"))
	for i := range 9 {
		n := levelOf(style, i+1)
		if n.IsZero() {
			continue
		}
		format, text := "none", ""
		var rpr string
		switch n.LocalName() {
		case "list-level-style-bullet":
			format, text = "bullet", attr(n, odf.NSText, "bullet-char")
		case "list-level-style-image":
			r.approximate("picture-bullets", "a picture bullet is written as a character")
			format, text = "bullet", "•"
		default:
			if f := numberFormats[attr(n, odf.NSStyle, "num-format")]; f != "" {
				format = f
			} else if attr(n, odf.NSStyle, "num-format") != "" {
				r.approximate("number-format", "a number format is written as decimal")
				format = "decimal"
			}
			shown, _ := strconv.Atoi(attr(n, odf.NSText, "display-levels"))
			var parts []string
			for k := max(0, i+1-max(1, shown)); k <= i; k++ {
				if attr(levelOf(style, k+1), odf.NSStyle, "num-format") != "" {
					parts = append(parts, "%"+strconv.Itoa(k+1))
				}
			}
			text = attr(n, odf.NSStyle, "num-prefix") + strings.Join(parts, ".") + attr(n, odf.NSStyle, "num-suffix")
		}
		if name := attr(n, odf.NSText, "style-name"); name != "" {
			if st, ok := r.styles.Find("text", name); ok {
				p := props{}
				r.styleProps(r.chain(st), p, nil)
				rpr = runProps(p, r.faces)
			}
		}
		lp := n.Child(odf.NSStyle, "list-level-properties")
		align := lp.Child(odf.NSStyle, "list-level-label-alignment")
		suffix, left, hanging := "", 0, 0
		if !align.IsZero() {
			left, _ = twips(attr(align, odf.NSFO, "margin-left"))
			indent, _ := twips(attr(align, odf.NSFO, "text-indent"))
			hanging = -indent
			switch attr(align, odf.NSText, "label-followed-by") {
			case "space":
				suffix = "space"
			case "nothing":
				suffix = "nothing"
			}
		} else {
			before, _ := twips(attr(lp, odf.NSText, "space-before"))
			width, _ := twips(attr(lp, odf.NSText, "min-label-width"))
			left, hanging = before+width, width
		}
		b.WriteString(`<w:lvl w:ilvl="` + strconv.Itoa(i) + `">`)
		b.WriteString(element("w:start", "w:val", strconv.Itoa(levelStart(n))))
		b.WriteString(element("w:numFmt", "w:val", format))
		if suffix != "" {
			b.WriteString(element("w:suff", "w:val", suffix))
		}
		b.WriteString(element("w:lvlText", "w:val", text))
		b.WriteString(`<w:lvlJc w:val="left"/><w:pPr>`)
		if left != 0 || hanging != 0 {
			attrs := []string{"w:left", strconv.Itoa(left), "w:hanging", strconv.Itoa(hanging)}
			if hanging < 0 {
				attrs = []string{"w:left", strconv.Itoa(left), "w:firstLine", strconv.Itoa(-hanging)}
			}
			b.WriteString(element("w:ind", attrs...))
		}
		b.WriteString("</w:pPr>")
		if rpr != "" {
			b.WriteString("<w:rPr>" + rpr + "</w:rPr>")
		}
		b.WriteString("</w:lvl>")
	}
	b.WriteString("</w:abstractNum>")
	r.lists.abstracts = append(r.lists.abstracts, b.String())
	return id
}
