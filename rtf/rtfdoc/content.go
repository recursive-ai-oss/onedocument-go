package rtfdoc

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/internal/rtfread"
	"recursiveai.org/go/onedocument/opc"
)

func sortedKeys[V any](m map[int]V) []int { return slices.Sorted(maps.Keys(m)) }

// revision is the tracked change a run belongs to.
type revision struct {
	inserted, deleted    bool
	insAuthor, delAuthor int
	insTime, delTime     uint32
}

func revisionOf(p rtfread.CharProps) revision {
	var r revision
	if p.Inserted {
		r.inserted, r.insAuthor, r.insTime = true, p.InsAuthor, p.InsTime
	}
	if p.Deleted {
		r.deleted, r.delAuthor, r.delTime = true, p.DelAuthor, p.DelTime
	}
	return r
}

// date returns a DTTM value (RTF 1.9.1, "Revision Marks") as XML, or "".
func date(v uint32) string {
	minute, hour := int(v&63), int(v>>6&31)
	day, month, year := int(v>>11&31), int(v>>16&15), int(v>>20&511)+1900
	if day == 0 || month == 0 || month > 12 || minute > 59 || hour > 23 {
		return ""
	}
	return time.Date(year, time.Month(month), day, hour, minute, 0, 0, time.UTC).Format("2006-01-02T15:04:05Z")
}

func (x *builder) change(b *bytes.Buffer, name string, author int, when uint32, empty bool) {
	who := "Unknown"
	if author >= 0 && author < len(x.m.Authors) && x.m.Authors[author] != "" {
		who = x.m.Authors[author]
	}
	x.changes++
	attrs := []string{"id", num(x.changes), "author", who}
	if d := date(when); d != "" {
		attrs = append(attrs, "date", d)
	}
	tag(b, name, attrs...)
	if empty {
		b.WriteString("/>")
	} else {
		b.WriteByte('>')
	}
}

func (x *builder) paragraph(b *bytes.Buffer, p *rtfread.Paragraph, rels *partRels, sect string) {
	para, char := rtfread.DefaultPara(), rtfread.DefaultChar()
	id := ""
	if s := x.styles[[2]int{0, p.Props.Style}]; s != nil {
		para, char, id = s.Para, s.Char, x.styleIDs[[2]int{0, p.Props.Style}]
	}
	b.WriteString("<w:p>")
	wrap(b, "pPr", func() {
		if id != "" && id != "Normal" {
			val(b, "pStyle", id)
		}
		x.paraProps(b, p.Props, para, x.listed(p.Props))
		wrap(b, "rPr", func() {
			r := revisionOf(p.Mark)
			if r.inserted {
				x.change(b, "ins", r.insAuthor, r.insTime, true)
			}
			if r.deleted {
				x.change(b, "del", r.delAuthor, r.delTime, true)
			}
			x.runProps(b, p.Mark, x.charBase(p.Mark, char))
		})
		b.WriteString(sect)
	})
	x.inlines(b, p.Inlines, char, rels)
	b.WriteString("</w:p>")
}

// charBase lays the character style of a run over the paragraph style's
// formatting.
func (x *builder) charBase(p rtfread.CharProps, para rtfread.CharProps) charBase {
	base := charBase{p: para}
	s := x.styles[[2]int{1, p.Style}]
	if p.Style < 0 || s == nil {
		return base
	}
	base.styled = true
	c, d, o := s.Char, rtfread.DefaultChar(), &base.p
	pick := func(set bool, apply func()) {
		if set {
			apply()
		}
	}
	pick(c.Bold, func() { o.Bold = true })
	pick(c.Italic, func() { o.Italic = true })
	pick(c.Caps, func() { o.Caps = true })
	pick(c.SmallCaps, func() { o.SmallCaps = true })
	pick(c.Strike, func() { o.Strike = true })
	pick(c.Font != d.Font, func() { o.Font = c.Font })
	pick(c.Size != d.Size, func() { o.Size = c.Size })
	pick(c.Color != d.Color, func() { o.Color = c.Color })
	pick(c.Underline != d.Underline, func() { o.Underline = c.Underline })
	pick(c.Vertical != d.Vertical, func() { o.Vertical = c.Vertical })
	return base
}

// textContent writes text, giving the characters that are elements of their
// own their elements.
func textContent(b *bytes.Buffer, name, s string) {
	for s != "" {
		i := strings.IndexAny(s, "\t\n\f\v\r")
		run := s
		if i >= 0 {
			run = s[:i]
		}
		if run != "" {
			b.WriteString("<w:" + name + ` xml:space="preserve">`)
			escape(b, run)
			b.WriteString("</w:" + name + ">")
		}
		if i < 0 {
			return
		}
		switch s[i] {
		case '\t':
			el(b, "tab")
		case '\f':
			el(b, "br", "type", "page")
		case '\v':
			el(b, "br", "type", "column")
		default:
			el(b, "br")
		}
		s = s[i+1:]
	}
}

func (x *builder) inlines(b *bytes.Buffer, list []rtfread.Inline, para rtfread.CharProps, rels *partRels) {
	var (
		chars rtfread.CharProps
		rev   revision
		inRun bool
	)
	closeRun := func() {
		if inRun {
			b.WriteString("</w:r>")
			inRun = false
		}
	}
	// shut ends the run and the change around it.
	shut := func() {
		closeRun()
		if rev.deleted {
			b.WriteString("</w:del>")
		}
		if rev.inserted {
			b.WriteString("</w:ins>")
		}
		rev = revision{}
	}
	open := func(p rtfread.CharProps) {
		if r := revisionOf(p); r != rev {
			shut()
			rev = r
			if r.inserted {
				x.change(b, "ins", r.insAuthor, r.insTime, false)
			}
			if r.deleted {
				x.change(b, "del", r.delAuthor, r.delTime, false)
			}
		}
		if inRun && p == chars {
			return
		}
		closeRun()
		b.WriteString("<w:r>")
		wrap(b, "rPr", func() { x.runProps(b, p, x.charBase(p, para)) })
		chars, inRun = p, true
	}
	textName := func() string {
		if rev.deleted {
			return "delText"
		}
		return "t"
	}
	for i := range list {
		in := &list[i]
		switch in.Kind {
		case rtfread.Text, rtfread.ListText:
			open(in.Props)
			textContent(b, textName(), in.Text)
		case rtfread.TabChar:
			open(in.Props)
			el(b, "tab")
		case rtfread.LineBreak:
			open(in.Props)
			el(b, "br")
		case rtfread.PageBreak:
			open(in.Props)
			el(b, "br", "type", "page")
		case rtfread.ColumnBreak:
			open(in.Props)
			el(b, "br", "type", "column")
		case rtfread.NoBreakHyphen:
			open(in.Props)
			el(b, "noBreakHyphen")
		case rtfread.SoftHyphen:
			open(in.Props)
			el(b, "softHyphen")
		case rtfread.FieldBegin:
			open(in.Props)
			attrs := []string{"fldCharType", "begin"}
			if in.Locked {
				attrs = append(attrs, "fldLock", "1")
			}
			if in.Dirty {
				attrs = append(attrs, "dirty", "1")
			}
			el(b, "fldChar", attrs...)
		case rtfread.InstrText:
			open(in.Props)
			name := "instrText"
			if rev.deleted {
				name = "delInstrText"
			}
			b.WriteString("<w:" + name + ` xml:space="preserve">`)
			escape(b, in.Text)
			b.WriteString("</w:" + name + ">")
		case rtfread.FieldSeparate:
			open(in.Props)
			el(b, "fldChar", "fldCharType", "separate")
		case rtfread.FieldEnd:
			open(in.Props)
			el(b, "fldChar", "fldCharType", "end")
		case rtfread.PictureItem:
			open(in.Props)
			x.picture(b, in.Picture, rels)
		case rtfread.NoteRef:
			x.note(b, in, open)
		case rtfread.NoteMark:
			open(in.Props)
			if rels.part == x.noteRels[1].part {
				el(b, "endnoteRef")
			} else if rels.part == x.noteRels[0].part {
				el(b, "footnoteRef")
			}
		case rtfread.BookmarkStart:
			shut()
			if _, ok := x.marks[in.Text]; ok || in.Text == "" {
				continue
			}
			x.changes++
			x.marks[in.Text] = x.changes
			el(b, "bookmarkStart", "id", num(x.changes), "name", in.Text)
			if !x.markEnds[in.Text] {
				el(b, "bookmarkEnd", "id", num(x.changes))
			}
		case rtfread.BookmarkEnd:
			shut()
			if id := x.marks[in.Text]; id > 0 && x.markEnds[in.Text] {
				el(b, "bookmarkEnd", "id", num(id))
				x.marks[in.Text] = -1
			}
		case rtfread.CommentStart, rtfread.CommentEnd:
			shut()
			if c := x.m.Comments[in.Comment]; c.Blocks != nil && c.Ended {
				name := "commentRangeStart"
				if in.Kind == rtfread.CommentEnd {
					name = "commentRangeEnd"
				}
				el(b, name, "id", num(in.Comment))
			}
		case rtfread.CommentRef:
			if x.comDone[in.Comment] {
				continue
			}
			x.comDone[in.Comment] = true
			x.comment(in.Comment)
			open(in.Props)
			el(b, "commentReference", "id", num(in.Comment))
		case rtfread.Math:
			shut()
			b.WriteString(in.Text)
		}
	}
	shut()
}

func (x *builder) note(b *bytes.Buffer, in *rtfread.Inline, open func(rtfread.CharProps)) {
	k, kind := 0, "footnote"
	if in.Note.Endnote {
		k, kind = 1, "endnote"
	}
	if x.noteRels[k].part == nil {
		x.noteRels[k] = partRels{part: x.secondary(kind+"s", kind+"s", "")}
	}
	x.noteID[k]++
	id := num(x.noteID[k])
	var content bytes.Buffer
	x.findMarks(in.Note.Blocks)
	x.blocks(&content, in.Note.Blocks, &x.noteRels[k], "", false)
	tag(&x.notes[k], kind, "id", id)
	x.notes[k].WriteString(">" + content.String() + "</w:" + kind + ">")
	open(in.Props)
	el(b, kind+"Reference", "id", id)
}

func (x *builder) comment(i int) {
	c := x.m.Comments[i]
	var content bytes.Buffer
	x.findMarks(c.Blocks)
	x.blocks(&content, c.Blocks, &x.comRels, "", false)
	attrs := []string{"id", num(i), "author", c.Author}
	if d := date(c.Time); d != "" {
		attrs = append(attrs, "date", d)
	}
	if c.Initials != "" {
		attrs = append(attrs, "initials", c.Initials)
	}
	tag(&x.comments, "comment", attrs...)
	x.comments.WriteString(">" + content.String() + "</w:comment>")
}

var imageTypes = map[string]string{"png": "image/png", "jpeg": "image/jpeg", "emf": "image/x-emf",
	"wmf": "image/x-wmf", "bmp": "image/bmp"}

func (x *builder) picture(b *bytes.Buffer, p *rtfread.Picture, rels *partRels) {
	sum := sha256.Sum256(p.Data)
	media := x.media[sum]
	if media == nil {
		media = x.add("/word/media/image"+num(len(x.media)+1)+"."+p.Format, imageTypes[p.Format], p.Data)
		if media == nil {
			return
		}
		x.media[sum] = media
	}
	if rels.ids == nil {
		rels.ids = map[*opc.Part]string{}
	}
	id := rels.ids[media]
	if id == "" {
		id = x.relate(rels.part, "image", media)
		rels.ids[media] = id
	}
	x.drawings++
	cx, cy := p.Width, p.Height
	fmt.Fprintf(b, `<w:drawing><wp:inline distT="0" distB="0" distL="0" distR="0"><wp:extent cx="%d" cy="%d"/><wp:docPr id="%d" name="Picture %d"`,
		cx, cy, x.drawings, x.drawings)
	if p.Description != "" {
		b.WriteString(` descr="` + escaped(p.Description) + `"`)
	}
	fmt.Fprintf(b, `/><a:graphic><a:graphicData uri="%s"><pic:pic><pic:nvPicPr><pic:cNvPr id="0" name="image.%s"/><pic:cNvPicPr/></pic:nvPicPr>`+
		`<pic:blipFill><a:blip r:embed="%s"/>`, nsPic, p.Format, id)
	if p.Crop != [4]int{} {
		fmt.Fprintf(b, `<a:srcRect l="%d" t="%d" r="%d" b="%d"/>`, p.Crop[0], p.Crop[1], p.Crop[2], p.Crop[3])
	}
	fmt.Fprintf(b, `<a:stretch><a:fillRect/></a:stretch></pic:blipFill><pic:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="%d" cy="%d"/></a:xfrm>`+
		`<a:prstGeom prst="rect"><a:avLst/></a:prstGeom></pic:spPr></pic:pic></a:graphicData></a:graphic></wp:inline></w:drawing>`, cx, cy)
}

func (x *builder) table(b *bytes.Buffer, t *rtfread.Table, rels *partRels) {
	l := rtfread.Grid(t)
	if len(l.Widths) == 0 || len(t.Rows) == 0 {
		return
	}
	first := t.Rows[0].Def
	b.WriteString("<w:tbl><w:tblPr>")
	if first.RTL {
		el(b, "bidiVisual")
	}
	el(b, "tblW", "w", "0", "type", "auto")
	if first.Align != "" {
		val(b, "jc", first.Align)
	}
	if ind := l.Left + first.Gap; ind != 0 {
		el(b, "tblInd", "w", num(ind), "type", "dxa")
	}
	wrap(b, "tblBorders", func() {
		x.border(b, "top", first.Borders.Top)
		x.border(b, "left", first.Borders.Left)
		x.border(b, "bottom", first.Borders.Bottom)
		x.border(b, "right", first.Borders.Right)
		x.border(b, "insideH", first.Borders.InsideH)
		x.border(b, "insideV", first.Borders.InsideV)
	})
	if first.Gap > 0 {
		wrap(b, "tblCellMar", func() {
			el(b, "left", "w", num(first.Gap), "type", "dxa")
			el(b, "right", "w", num(first.Gap), "type", "dxa")
		})
	}
	b.WriteString("</w:tblPr><w:tblGrid>")
	for _, w := range l.Widths {
		el(b, "gridCol", "w", num(w))
	}
	b.WriteString("</w:tblGrid>")
	for i, cells := range l.Rows {
		def := t.Rows[i].Def
		b.WriteString("<w:tr>")
		wrap(b, "trPr", func() {
			if l.Before[i] > 0 {
				val(b, "gridBefore", num(l.Before[i]))
			}
			if l.After[i] > 0 {
				val(b, "gridAfter", num(l.After[i]))
			}
			if def.CantSplit {
				el(b, "cantSplit")
			}
			if def.Height > 0 {
				el(b, "trHeight", "val", num(def.Height), "hRule", "atLeast")
			} else if def.Height < 0 {
				el(b, "trHeight", "val", num(-def.Height), "hRule", "exact")
			}
			if def.Header {
				el(b, "tblHeader")
			}
		})
		for _, c := range cells {
			b.WriteString("<w:tc><w:tcPr>")
			width := 0
			for _, w := range l.Widths[min(c.Column, len(l.Widths)):min(c.Column+c.Span, len(l.Widths))] {
				width += w
			}
			el(b, "tcW", "w", num(width), "type", "dxa")
			if c.Span > 1 {
				val(b, "gridSpan", num(c.Span))
			}
			if c.VContinue {
				el(b, "vMerge")
			} else if c.VFirst {
				val(b, "vMerge", "restart")
			}
			wrap(b, "tcBorders", func() {
				x.border(b, "top", c.Def.Borders.Top)
				x.border(b, "left", c.Def.Borders.Left)
				x.border(b, "bottom", c.Def.Borders.Bottom)
				x.border(b, "right", c.Def.Borders.Right)
			})
			if fill := x.m.Color(c.Def.Fill); fill != "" {
				x.shading(b, fill)
			}
			if c.Def.VAlign != "" {
				val(b, "vAlign", c.Def.VAlign)
			}
			b.WriteString("</w:tcPr>")
			x.blocks(b, c.Blocks, rels, "", false)
			b.WriteString("</w:tc>")
		}
		b.WriteString("</w:tr>")
	}
	b.WriteString("</w:tbl>")
}
