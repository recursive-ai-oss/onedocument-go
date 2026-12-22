package rtfdoc

import (
	"bytes"
	"fmt"
	"strings"
	"unicode"

	"recursiveai.org/go/onedocument/internal/rtfread"
)

// styleID makes the id of a style from its name, as Word does for its own:
// "heading 1" becomes Heading1.
func styleID(name string) string {
	var b strings.Builder
	start := true
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			start = true
			continue
		}
		if start {
			r, start = unicode.ToUpper(r), false
		}
		if b.Len() < 200 {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// styleBase is the formatting a style of the sheet starts from: that of the
// style it is based on.
func (x *builder) styleBase(s *rtfread.Style) (rtfread.ParaProps, rtfread.CharProps, string) {
	flag := 0
	if s.Character {
		flag = 1
	}
	if parent := x.styles[[2]int{flag, s.BasedOn}]; parent != nil {
		// A chain that comes back to the style is not followed.
		seen := map[*rtfread.Style]bool{s: true}
		for p := parent; p != nil && len(seen) < 32; p = x.styles[[2]int{flag, p.BasedOn}] {
			if seen[p] {
				if p == s {
					return rtfread.DefaultPara(), rtfread.DefaultChar(), ""
				}
				break
			}
			seen[p] = true
		}
		return parent.Para, parent.Char, x.styleIDs[[2]int{flag, s.BasedOn}]
	}
	return rtfread.DefaultPara(), rtfread.DefaultChar(), ""
}

func (x *builder) styleSheet() {
	used := map[string]bool{"normal": true, "defaultparagraphfont": true, "tablenormal": true, "nolist": true}
	var list []*rtfread.Style
	for _, s := range x.m.Styles {
		key := [2]int{0, s.ID}
		if s.Character {
			key[0] = 1
		}
		if x.styles[key] != nil {
			continue
		}
		x.styles[key] = s
		list = append(list, s)
		id := styleID(s.Name)
		if key == [2]int{0, 0} {
			x.styleIDs[key] = "Normal"
			continue
		}
		if id == "" {
			id = "Style"
		}
		for n, try := 1, id; ; n++ {
			if !used[strings.ToLower(try)] {
				used[strings.ToLower(try)] = true
				x.styleIDs[key] = try
				break
			}
			try = id + num(n)
		}
	}
	var b bytes.Buffer
	b.WriteString("<w:docDefaults><w:rPrDefault><w:rPr>")
	if name := x.m.FontName(-1); name != "" {
		x.fonts(&b, name)
	}
	// RTF's own default size is 12 point.
	b.WriteString(`<w:sz w:val="24"/><w:szCs w:val="24"/>`)
	if tag := language(x.m.Lang); tag != "" {
		val(&b, "lang", tag)
	}
	b.WriteString("</w:rPr></w:rPrDefault><w:pPrDefault/></w:docDefaults>")
	write := func(s *rtfread.Style, id string) {
		kind := "paragraph"
		if s.Character {
			kind = "character"
		}
		if id == "Normal" {
			tag(&b, "style", "type", kind, "default", "1", "styleId", id)
		} else {
			tag(&b, "style", "type", kind, "styleId", id)
		}
		b.WriteByte('>')
		val(&b, "name", s.Name)
		para, char, parent := x.styleBase(s)
		if parent != "" {
			val(&b, "basedOn", parent)
		}
		if next, ok := x.styleIDs[[2]int{0, s.Next}]; ok && !s.Character && next != id {
			val(&b, "next", next)
		}
		el(&b, "qFormat")
		if !s.Character {
			wrap(&b, "pPr", func() { x.paraProps(&b, s.Para, para, false) })
		}
		p := s.Char
		p.Style = -1
		wrap(&b, "rPr", func() { x.runProps(&b, p, charBase{p: char}) })
		b.WriteString("</w:style>")
	}
	if x.styles[[2]int{0, 0}] == nil {
		b.WriteString(`<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/><w:qFormat/></w:style>`)
	}
	b.WriteString(`<w:style w:type="character" w:default="1" w:styleId="DefaultParagraphFont"><w:name w:val="Default Paragraph Font"/><w:semiHidden/></w:style>` +
		`<w:style w:type="table" w:default="1" w:styleId="TableNormal"><w:name w:val="Normal Table"/><w:semiHidden/><w:tblPr><w:tblInd w:w="0" w:type="dxa"/>` +
		`<w:tblCellMar><w:top w:w="0" w:type="dxa"/><w:left w:w="108" w:type="dxa"/><w:bottom w:w="0" w:type="dxa"/><w:right w:w="108" w:type="dxa"/></w:tblCellMar></w:tblPr></w:style>` +
		`<w:style w:type="numbering" w:default="1" w:styleId="NoList"><w:name w:val="No List"/><w:semiHidden/></w:style>`)
	for _, s := range list {
		key := [2]int{0, s.ID}
		if s.Character {
			key[0] = 1
		}
		write(s, x.styleIDs[key])
	}
	x.secondary("styles", "styles", b.String())
}

func (x *builder) fontTable() {
	if len(x.m.Fonts) == 0 {
		return
	}
	var b bytes.Buffer
	seen := map[string]bool{}
	for _, f := range x.m.Fonts {
		if f.Name == "" || seen[f.Name] {
			continue
		}
		seen[f.Name] = true
		tag(&b, "font", "name", f.Name)
		b.WriteByte('>')
		if f.Alt != "" {
			val(&b, "altName", f.Alt)
		}
		if f.Charset >= 0 && f.Charset <= 255 {
			val(&b, "charset", fmt.Sprintf("%02X", f.Charset))
		}
		switch f.Family {
		case "roman", "swiss", "modern", "script":
			val(&b, "family", f.Family)
		case "decor":
			val(&b, "family", "decorative")
		}
		if f.Pitch != "" {
			val(&b, "pitch", f.Pitch)
		}
		b.WriteString("</w:font>")
	}
	p := x.add("/word/fontTable.xml", ctBase+"fontTable+xml", part("fonts", b.String()))
	x.relate(x.main, "fontTable", p)
}

func (x *builder) settings() {
	var b bytes.Buffer
	if x.m.MirrorMargins {
		el(&b, "mirrorMargins")
	}
	if x.m.TrackRevisions {
		el(&b, "trackRevisions")
	}
	val(&b, "defaultTabStop", num(x.m.DefaultTab))
	if x.m.FacingPages {
		el(&b, "evenAndOddHeaders")
	}
	b.WriteString(`<w:compat><w:compatSetting w:name="compatibilityMode" w:uri="http://schemas.microsoft.com/office/word" w:val="15"/></w:compat>`)
	x.secondary("settings", "settings", b.String())
}

// listed reports whether a paragraph's \ls names a list that exists.
func (x *builder) listed(p rtfread.ParaProps) bool {
	if p.List <= 0 {
		return false
	}
	o := x.m.Overrides[p.List]
	return o != nil && x.lists[o.List] != nil
}

func (x *builder) numbering() {
	if len(x.m.Lists) == 0 {
		return
	}
	var b bytes.Buffer
	index := map[*rtfread.List]int{}
	for i, l := range x.m.Lists {
		index[l] = i
		tag(&b, "abstractNum", "abstractNumId", num(i))
		b.WriteByte('>')
		for level, lv := range l.Levels {
			tag(&b, "lvl", "ilvl", num(level))
			b.WriteByte('>')
			val(&b, "start", num(lv.Start))
			val(&b, "numFmt", lv.Format)
			if lv.Follow != "tab" {
				val(&b, "suff", lv.Follow)
			}
			val(&b, "lvlText", lv.Text)
			if lv.Align == "" {
				val(&b, "lvlJc", "left")
			} else {
				val(&b, "lvlJc", lv.Align)
			}
			wrap(&b, "pPr", func() {
				if lv.First < 0 {
					el(&b, "ind", "left", num(lv.Left), "hanging", num(-lv.First))
				} else {
					el(&b, "ind", "left", num(lv.Left), "firstLine", num(lv.First))
				}
			})
			wrap(&b, "rPr", func() { x.runProps(&b, lv.Char, charBase{p: rtfread.DefaultChar()}) })
			b.WriteString("</w:lvl>")
		}
		b.WriteString("</w:abstractNum>")
	}
	for _, ls := range sortedKeys(x.m.Overrides) {
		o := x.m.Overrides[ls]
		l := x.lists[o.List]
		if l == nil {
			continue
		}
		tag(&b, "num", "numId", num(ls))
		b.WriteByte('>')
		val(&b, "abstractNumId", num(index[l]))
		for _, level := range sortedKeys(o.Start) {
			tag(&b, "lvlOverride", "ilvl", num(level))
			b.WriteByte('>')
			val(&b, "startOverride", num(o.Start[level]))
			b.WriteString("</w:lvlOverride>")
		}
		b.WriteString("</w:num>")
	}
	x.secondary("numbering", "numbering", b.String())
}
