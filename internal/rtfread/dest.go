package rtfread

import (
	"bytes"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/internal/rtftext"
	"recursiveai.org/go/onedocument/rtf"
)

// quiet are destinations that hold only what an editor keeps for itself, so
// that leaving them out loses nothing of the document.
var quiet = map[string]bool{"generator": true, "rsidtbl": true, "userprops": true, "xmlnstbl": true, "themedata": true,
	"colorschememapping": true, "latentstyles": true, "datastore": true, "pgdsctbl": true, "mmathPr": true,
	"filetbl": true, "listpicture": true, "wgrffmtfilter": true, "ftnsep": true, "ftnsepc": true, "ftncn": true,
	"aftnsep": true, "aftnsepc": true, "aftncn": true, "private": true, "panose": true, "falt": true, "fname": true,
	"fontemb": true, "fontfile": true, "template": true, "defchp": true, "defpap": true, "nonshppict": true,
	"nonesttables": true, "pn": true, "pnseclvl": true, "picprop": true, "blipuid": true, "objclass": true,
	"objdata": true, "objname": true, "atnparent": true, "atntime": true, "atnicn": true, "passwordhash": true,
	"protusertbl": true, "writereservhash": true, "docvar": true, "hlinkbase": true, "htmltag": true, "mhtmltag": true,
	"htmlbase": true, "keycode": true, "liststylename": true, "listname": true, "ffdata": true, "datafield": true,
	"formfield": true, "do": true, "background": true, "mailmerge": true, "exptstyles": true, "lsdlockedexcept": true}

// group reads one group inside a story, according to what it opens.
func (r *reader) group(g *rtf.Group, outer *state) {
	st := *outer
	name, starred := g.Destination()
	switch name {
	case "fonttbl":
		r.fonts(g)
	case "colortbl":
		r.colors(g)
	case "stylesheet":
		r.stylesheet(g)
	case "listtable":
		r.listTable(g)
	case "listoverridetable":
		r.overrideTable(g)
	case "revtbl":
		for _, n := range g.Nodes {
			if n.Group != nil && len(r.doc.Authors) < maxEntries {
				r.doc.Authors = append(r.doc.Authors, strings.TrimSuffix(r.plain(n.Group.Nodes), ";"))
			}
		}
	case "info":
		r.info(g)
	case "header", "headerl", "headerr", "headerf", "footer", "footerl", "footerr", "footerf":
		list := &r.section.Headers
		if strings.HasPrefix(name, "footer") {
			list = &r.section.Footers
		}
		kind := DefaultHeader
		switch name[len(name)-1] {
		case 'f':
			kind = FirstHeader
		case 'l':
			kind = EvenHeader
		}
		list[kind] = &Note{Blocks: r.story(g, st, true)}
	case "footnote":
		note := &Note{}
		for _, n := range g.Nodes {
			if n.Group == nil && n.Token.Kind == rtf.ControlWord && n.Token.Name == "ftnalt" {
				note.Endnote = true
			}
		}
		mark := st
		note.Blocks = r.noteStory(g, st)
		r.add(&mark, Inline{Kind: NoteRef, Note: note})
	case "annotation":
		r.annotation(g, st)
	case "atnid":
		r.atnID = r.destinationText(g)
	case "atnauthor":
		r.atnName = r.destinationText(g)
	case "atrfstart":
		c := r.comment(r.destinationText(g))
		if c >= 0 && !r.doc.Comments[c].Started {
			r.doc.Comments[c].Started = true
			r.add(&st, Inline{Kind: CommentStart, Comment: c})
		}
	case "atrfend":
		c := r.comment(r.destinationText(g))
		if c >= 0 && r.doc.Comments[c].Started && !r.doc.Comments[c].Ended {
			r.doc.Comments[c].Ended = true
			r.add(&st, Inline{Kind: CommentEnd, Comment: c})
		}
	case "bkmkstart":
		r.add(&st, Inline{Kind: BookmarkStart, Text: r.destinationText(g)})
	case "bkmkend":
		r.add(&st, Inline{Kind: BookmarkEnd, Text: r.destinationText(g)})
	case "field":
		r.fieldGroup(g, st)
	case "pict":
		if p := r.picture(g); p != nil {
			r.add(&st, Inline{Kind: PictureItem, Picture: p})
		}
	case "shppict", "ud":
		// The words of \ud belong to the group around \upr.
		r.walkNodes(g.Nodes, &st, afterName(g))
	case "upr":
		for _, n := range g.Nodes {
			if n.Group != nil {
				if name, _ := n.Group.Destination(); name == "ud" {
					r.group(n.Group, &st)
				}
			}
		}
	case "shp", "shpgrp":
		r.shape(g, st)
	case "object":
		r.lose("rtf.ole-object", g.Offset, "an embedded object is read as what it shows")
		if result := child(g, "result"); result != nil {
			r.walkNodes(result.Nodes, &st, afterName(result))
		}
	case "do":
		r.lose("rtf.drawing-object", g.Offset, "a drawing object is not read")
	case "mmath":
		r.math(g, st)
	case "pntext", "listtext":
		if s := r.plain(g.Nodes[afterName(g):]); s != "" {
			r.add(&st, Inline{Kind: ListText, Text: s})
		}
	case "nesttableprops":
		row, cell := r.row, r.cell
		r.walkNodes(g.Nodes, &st, 0)
		r.row, r.cell = row, cell
	default:
		switch {
		case quiet[name]:
		case starred:
			r.lose("rtf.unknown-destination", g.Offset, "an extension this reader does not know is left out")
		default:
			r.walk(g, &st)
		}
	}
}

// child returns the first group inside g that opens the destination name.
func child(g *rtf.Group, name string) *rtf.Group {
	for _, n := range g.Nodes {
		if n.Group != nil {
			if got, _ := n.Group.Destination(); got == name {
				return n.Group
			}
		}
	}
	return nil
}

// plain is the text of nodes, groups included, without any formatting.
func (r *reader) plain(nodes []rtf.Node) string { return r.plainIn(nodes, r.ansi) }

func (r *reader) plainIn(nodes []rtf.Node, codePage int) string {
	var b rtftext.Buffer
	r.collect(&b, nodes, codePage, 1)
	return b.Flush()
}

func (r *reader) collect(b *rtftext.Buffer, nodes []rtf.Node, codePage, uc int) {
	for i := range nodes {
		if g := nodes[i].Group; g != nil {
			name, starred := g.Destination()
			switch {
			case name == "upr":
				if ud := child(g, "ud"); ud != nil {
					r.collect(b, ud.Nodes, codePage, uc)
				}
			case starred && name != "ud":
			default:
				b.Boundary()
				r.collect(b, g.Nodes, codePage, uc)
				b.Boundary()
			}
			continue
		}
		switch t := &nodes[i].Token; t.Kind {
		case rtf.Text:
			for line := range bytes.SplitSeq(t.Data, []byte{'\n'}) {
				if line = bytes.Trim(line, "\r\x00"); len(line) > 0 {
					b.Bytes(codePage, line)
				}
			}
		case rtf.HexByte:
			b.Bytes(codePage, []byte{byte(t.Param)})
		case rtf.ControlSymbol:
			if !b.Skip() {
				b.String(rtftext.Symbols[t.Name])
			}
		case rtf.ControlWord:
			if b.SkipWord(t.Name) {
				continue
			}
			switch t.Name {
			case "u":
				b.Unicode(int(t.Param), uc)
			case "uc":
				uc = max(int(t.Param), 0)
			default:
				b.String(rtftext.Words[t.Name])
			}
		}
	}
}

func (r *reader) destinationText(g *rtf.Group) string {
	return strings.TrimSpace(r.plain(g.Nodes[afterName(g):]))
}

// params returns the control words of a group itself, without its subgroups.
func params(g *rtf.Group) map[string]int {
	m := map[string]int{}
	for _, n := range g.Nodes {
		if n.Group == nil && n.Token.Kind == rtf.ControlWord {
			m[n.Token.Name] = int(n.Token.Param)
		}
	}
	return m
}

// ownNodes is the text of a group without its subgroups.
func ownNodes(g *rtf.Group) []rtf.Node {
	var out []rtf.Node
	for _, n := range g.Nodes {
		if n.Group == nil {
			out = append(out, n)
		}
	}
	return out
}

func (r *reader) fonts(g *rtf.Group) {
	// Entries are groups, or follow each other in the table's own group.
	for _, n := range g.Nodes {
		if n.Group != nil {
			r.font(n.Group.Nodes)
		}
	}
	start := -1
	for i, n := range g.Nodes {
		if n.Group == nil && n.Token.Kind == rtf.ControlWord && n.Token.Name == "f" {
			if start >= 0 {
				r.font(g.Nodes[start:i])
			}
			start = i
		}
	}
	if start >= 0 {
		r.font(g.Nodes[start:])
	}
}

func (r *reader) font(nodes []rtf.Node) {
	f := &Font{ID: -1, Charset: -1}
	var name []rtf.Node
	for _, n := range nodes {
		if g := n.Group; g != nil {
			if dest, _ := g.Destination(); dest == "falt" {
				f.Alt = r.destinationText(g)
			}
			continue
		}
		t := n.Token
		if t.Kind != rtf.ControlWord {
			name = append(name, n)
			continue
		}
		switch t.Name {
		case "f":
			f.ID = int(t.Param)
		case "fcharset":
			f.Charset = int(t.Param)
		case "cpg":
			f.CodePage = int(t.Param)
		case "fnil", "froman", "fswiss", "fmodern", "fscript", "fdecor", "ftech", "fbidi":
			f.Family = t.Name[1:]
		case "fprq":
			f.Pitch = map[int]string{1: "fixed", 2: "variable"}[int(t.Param)]
		case "u", "uc":
			name = append(name, n)
		}
	}
	if f.ID < 0 || len(r.doc.Fonts) >= maxEntries || r.doc.FontByID[f.ID] != nil {
		return
	}
	if f.CodePage == 0 && f.Charset > 0 {
		f.CodePage, _ = rtftext.CharsetCodePage(f.Charset)
	}
	if f.CodePage != 0 {
		r.fontPages[f.ID] = f.CodePage
	}
	cp := r.ansi
	if f.CodePage != 0 {
		cp = f.CodePage
	}
	s := r.plainIn(name, cp)
	s, _, _ = strings.Cut(s, ";")
	f.Name = strings.TrimSpace(s)
	r.doc.Fonts = append(r.doc.Fonts, f)
	r.doc.FontByID[f.ID] = f
}

func (r *reader) colors(g *rtf.Group) {
	var c Color
	for _, n := range g.Nodes[afterName(g):] {
		if n.Group != nil {
			continue
		}
		switch t := n.Token; t.Kind {
		case rtf.ControlWord:
			v := uint8(clamp(int(t.Param), 0, 255))
			switch t.Name {
			case "red":
				c.R, c.Set = v, true
			case "green":
				c.G, c.Set = v, true
			case "blue":
				c.B, c.Set = v, true
			}
		case rtf.Text:
			for range bytes.Count(t.Data, []byte{';'}) {
				if len(r.doc.Colors) < maxEntries {
					r.doc.Colors = append(r.doc.Colors, c)
				}
				c = Color{}
			}
		}
	}
}

// formatting applies the property words among the nodes to a fresh state, as
// the style sheet and list levels use them.
func (r *reader) formatting(nodes []rtf.Node) state {
	st := state{char: defaultChar(), para: defaultPara(), uc: 1}
	row, cell := r.row, r.cell
	for _, n := range nodes {
		if n.Group != nil || n.Token.Kind != rtf.ControlWord {
			continue
		}
		t := n.Token
		if char(&st.char, t.Name, t.HasParam, int(t.Param)) || para(&st.para, &st.tab, t.Name, t.HasParam, int(t.Param)) {
			continue
		}
		if b, ok := borderWords[t.Name]; ok {
			st.border = b
		} else {
			r.borderWord(&st, t.Name, int(t.Param))
		}
	}
	r.row, r.cell = row, cell
	return st
}

func (r *reader) stylesheet(g *rtf.Group) {
	for _, n := range g.Nodes {
		if n.Group == nil || len(r.doc.Styles) >= maxEntries {
			continue
		}
		w := params(n.Group)
		if _, ok := w["ts"]; ok {
			continue
		}
		if _, ok := w["ds"]; ok {
			continue
		}
		s := &Style{ID: w["s"], BasedOn: -1, Next: -1}
		if id, ok := w["cs"]; ok {
			s.ID, s.Character = id, true
			delete(w, "cs")
		}
		if v, ok := w["sbasedon"]; ok && v != 222 {
			s.BasedOn = v
		}
		if v, ok := w["snext"]; ok {
			s.Next = v
		}
		var words, name []rtf.Node
		for _, c := range ownNodes(n.Group) {
			switch {
			case c.Token.Kind == rtf.ControlWord && c.Token.Name != "u":
				if c.Token.Name != "cs" {
					words = append(words, c)
				}
			case c.Token.Kind == rtf.ControlSymbol && c.Token.Name == "*":
			default:
				name = append(name, c)
			}
		}
		st := r.formatting(words)
		s.Para, s.Char = st.para, st.char
		full, _, _ := strings.Cut(r.plain(name), ";")
		s.Name = strings.TrimSpace(full)
		if s.Name == "" {
			s.Name = "Style " + strconv.Itoa(s.ID)
		}
		r.doc.Styles = append(r.doc.Styles, s)
	}
}

func (r *reader) listTable(g *rtf.Group) {
	for _, n := range g.Nodes {
		if n.Group == nil || len(r.doc.Lists) >= maxEntries {
			continue
		}
		if name, _ := n.Group.Destination(); name != "list" {
			continue
		}
		l := &List{ID: params(n.Group)["listid"]}
		for _, c := range n.Group.Nodes {
			if c.Group == nil {
				continue
			}
			if name, _ := c.Group.Destination(); name == "listlevel" && len(l.Levels) < 9 {
				l.Levels = append(l.Levels, r.level(c.Group))
			}
		}
		r.doc.Lists = append(r.doc.Lists, l)
	}
}

func (r *reader) level(g *rtf.Group) Level {
	w := params(g)
	st := r.formatting(ownNodes(g))
	lv := Level{Start: 1, Follow: "tab", Left: st.para.Left, First: st.para.First, Char: st.char}
	if v, ok := w["levelstartat"]; ok {
		lv.Start = clamp(v, 0, 32767)
	}
	nfc, ok := w["levelnfcn"]
	if !ok {
		nfc = w["levelnfc"]
	}
	if lv.Format = numberFormats[nfc]; lv.Format == "" {
		lv.Format = "decimal"
	}
	jc, ok := w["leveljcn"]
	if !ok {
		jc = w["leveljc"]
	}
	lv.Align = map[int]string{1: "center", 2: "right"}[jc]
	switch w["levelfollow"] {
	case 1:
		lv.Follow = "space"
	case 2:
		lv.Follow = "nothing"
	}
	if t := child(g, "leveltext"); t != nil {
		// The first character is the length; those below 9 stand for the
		// number of that level (RTF 1.9.1, "List Level").
		s := []rune(r.plainIn(t.Nodes[afterName(t):], r.ansi))
		if len(s) > 0 {
			n := int(s[0])
			s = s[1:]
			if n < len(s) {
				s = s[:n]
			} else if len(s) > 0 && s[len(s)-1] == ';' {
				s = s[:len(s)-1]
			}
		}
		var b strings.Builder
		for _, c := range s[:min(len(s), 64)] {
			if c < 9 {
				b.WriteByte('%')
				b.WriteByte(byte('1' + c))
			} else {
				b.WriteRune(c)
			}
		}
		lv.Text = b.String()
	}
	return lv
}

func (r *reader) overrideTable(g *rtf.Group) {
	for _, n := range g.Nodes {
		if n.Group == nil || len(r.doc.Overrides) >= maxEntries {
			continue
		}
		w := params(n.Group)
		o := &Override{LS: w["ls"], List: w["listid"], Start: map[int]int{}}
		level := 0
		for _, c := range n.Group.Nodes {
			if c.Group == nil {
				continue
			}
			if name, _ := c.Group.Destination(); name != "lfolevel" || level > 8 {
				continue
			}
			p := params(c.Group)
			if _, ok := p["listoverridestartat"]; ok {
				if v, ok := p["levelstartat"]; ok {
					o.Start[level] = clamp(v, 0, 32767)
				} else if l := child(c.Group, "listlevel"); l != nil {
					o.Start[level] = r.level(l).Start
				}
			}
			level++
		}
		if o.LS > 0 {
			r.doc.Overrides[o.LS] = o
		}
	}
}

func (r *reader) info(g *rtf.Group) {
	i := &r.doc.Info
	fields := map[string]*string{"title": &i.Title, "subject": &i.Subject, "author": &i.Author, "keywords": &i.Keywords,
		"doccomm": &i.Comment, "operator": &i.Operator, "category": &i.Category, "company": &i.Company,
		"manager": &i.Manager}
	for _, n := range g.Nodes {
		c := n.Group
		if c == nil {
			continue
		}
		name, _ := c.Destination()
		if name == "upr" {
			if ud := child(c, "ud"); ud != nil {
				for _, u := range ud.Nodes {
					if u.Group != nil {
						c = u.Group
						name, _ = c.Destination()
					}
				}
			}
		}
		if f := fields[name]; f != nil {
			*f = r.destinationText(c)
		}
		if name == "creatim" || name == "revtim" {
			w := params(c)
			v := [5]int{w["yr"], w["mo"], w["dy"], w["hr"], w["min"]}
			if name == "creatim" {
				i.Created = v
			} else {
				i.Revised = v
			}
		}
	}
}

// noteStory reads a footnote with the formatting it starts in.
func (r *reader) noteStory(g *rtf.Group, st state) []Block {
	was := r.inNote
	r.inNote = true
	blocks := r.story(g, st, true)
	r.inNote = was
	if blocks == nil {
		blocks = []Block{{Para: &Paragraph{Props: defaultPara(), Mark: defaultChar()}}}
	}
	return blocks
}

// comment returns the index of the comment a reference names, or -1.
func (r *reader) comment(ref string) int {
	if ref == "" {
		return -1
	}
	if i, ok := r.commentsByRef[ref]; ok {
		return i
	}
	if len(r.doc.Comments) >= maxEntries {
		return -1
	}
	r.doc.Comments = append(r.doc.Comments, &Comment{Ref: ref})
	r.commentsByRef[ref] = len(r.doc.Comments) - 1
	return len(r.doc.Comments) - 1
}

func (r *reader) annotation(g *rtf.Group, st state) {
	ref, date := "", 0
	for _, n := range g.Nodes {
		if c := n.Group; c != nil {
			switch name, _ := c.Destination(); name {
			case "atnref":
				ref = r.destinationText(c)
				if ref == "" {
					ref = strconv.Itoa(params(c)["atnref"])
				}
			case "atndate":
				date, _ = strconv.Atoi(r.destinationText(c))
				if date == 0 {
					date = params(c)["atndate"]
				}
			}
		}
	}
	var i int
	if ref == "" {
		if len(r.doc.Comments) >= maxEntries {
			return
		}
		r.doc.Comments = append(r.doc.Comments, &Comment{})
		i = len(r.doc.Comments) - 1
	} else if i = r.comment(ref); i < 0 {
		return
	}
	c := r.doc.Comments[i]
	if c.Blocks != nil {
		return
	}
	c.Author, c.Initials, c.Time = r.atnName, r.atnID, uint32(date)
	r.atnName, r.atnID = "", ""
	mark := st
	was := r.inNote
	r.inNote = true
	c.Blocks = r.story(g, st, true)
	r.inNote = was
	if c.Blocks == nil {
		c.Blocks = []Block{{Para: &Paragraph{Props: defaultPara(), Mark: defaultChar()}}}
	}
	r.add(&mark, Inline{Kind: CommentRef, Comment: i})
}

func (r *reader) fieldGroup(g *rtf.Group, st state) {
	begin := Inline{Kind: FieldBegin}
	for name := range params(g) {
		switch name {
		case "fldlock":
			begin.Locked = true
		case "flddirty":
			begin.Dirty = true
		}
	}
	instr := ""
	if c := child(g, "fldinst"); c != nil {
		instr = strings.TrimSpace(r.plain(c.Nodes[afterName(c):]))
	}
	result := child(g, "fldrslt")
	if instr != "" {
		r.add(&st, begin)
		r.add(&st, Inline{Kind: InstrText, Text: " " + instr + " "})
		r.add(&st, Inline{Kind: FieldSeparate})
	}
	if result != nil {
		inner := st
		r.walkNodes(result.Nodes, &inner, afterName(result))
	}
	if instr != "" {
		r.add(&st, Inline{Kind: FieldEnd})
	}
}
