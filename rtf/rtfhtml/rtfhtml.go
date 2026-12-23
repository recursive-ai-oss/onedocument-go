// Package rtfhtml shows RTF as HTML, as a mail program does for a message body
// that was written as RTF.
//
//	shown, err := rtfhtml.Convert([]byte(`{\rtf1 Hello}`), rtfhtml.Options{})
//	if err != nil {
//		return err
//	}
//	fmt.Println(shown)
//
// The HTML holds the text with its character formatting, paragraphs, headings,
// lists, tables, pictures, notes and links. It has no script, no event handler
// and no reference to anything outside itself; a link keeps its target only
// when the target is a fragment, a relative address or has one of the schemes
// http, https, mailto, ftp, ftps and tel. Headers, footers, comments, hidden
// text and tracked deletions are left out.
//
// RTF that only carries HTML ([MS-OXRTFEX]) is better read with
// rtf.Deencapsulate; what that returns is the sender's own markup, which must
// be treated as untrusted.
//
// The package does not depend on the document model.
package rtfhtml

import (
	"encoding/base64"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/rtfread"
	"recursiveai.org/go/onedocument/internal/safeout"
)

// ImageMode says how the HTML refers to pictures.
type ImageMode uint8

const (
	// DataURI puts each picture into the HTML as a data: address.
	DataURI ImageMode = iota
	// ContentID refers to each picture by a cid: address, for a mail that
	// carries the pictures as related parts ([RFC 2392]).
	ContentID
)

// Options configure [Convert]. The zero value gives the defaults.
type Options struct {
	Images ImageMode
	// MaxOutput is the largest HTML to produce, in bytes. Zero means 64 MiB.
	MaxOutput int
	// MaxPictureBytes bounds one picture and MaxTotalPictureBytes all of them
	// together. A picture over a bound is left out and listed as a defect.
	// Zero means 16 MiB and 64 MiB.
	MaxPictureBytes, MaxTotalPictureBytes int64
	// Limits bound the reading of the input.
	Limits diag.Limits
}

// Image is a picture of the input, with its bytes.
type Image struct {
	Data []byte
	// Type is the media type, such as "image/png".
	Type string
	// Width and Height are the size the picture is shown at, in CSS pixels.
	Width, Height int
	// ContentID is what the HTML refers to the picture by under [ContentID],
	// and empty under [DataURI].
	ContentID   string
	Description string
	// Displayable reports that browsers show the type; metafiles are listed
	// but are not put into the HTML.
	Displayable bool
}

// Result is the outcome of [Convert].
type Result struct {
	// HTML is a whole document in UTF-8.
	HTML string
	// Text is the same content as plain text.
	Text   string
	Images []Image
	// Placeholders counts the places where a mail message puts an attachment
	// (\objattph, [MS-OXRTFEX] 2.1.3.3).
	Placeholders int
	Defects      []diag.Defect
}

// Convert shows RTF as HTML. Input that is not RTF fails with an error
// matching [diag.ErrFormat], and input or output over a bound with one
// matching [diag.ErrLimit].
func Convert(data []byte, o Options) (Result, error) {
	if o.MaxOutput <= 0 {
		o.MaxOutput = 64 << 20
	}
	if o.MaxPictureBytes <= 0 {
		o.MaxPictureBytes = 16 << 20
	}
	if o.MaxTotalPictureBytes <= 0 {
		o.MaxTotalPictureBytes = 64 << 20
	}
	doc, err := rtfread.Read(data, rtfread.Options{Limits: o.Limits, MaxPicture: o.MaxPictureBytes, MaxPictures: o.MaxTotalPictureBytes})
	if err != nil {
		return Result{}, err
	}
	c := &converter{doc: doc, o: o, styles: map[int]*rtfread.Style{}, counts: map[[2]int]int{}}
	for _, s := range doc.Styles {
		if !s.Character {
			c.styles[s.ID] = s
		}
	}
	c.out.WriteString("<!DOCTYPE html>\n<html>\n<head>\n<meta charset=\"utf-8\">\n</head>\n<body>\n")
	for _, s := range doc.Sections {
		c.blocks(s.Blocks)
	}
	// Notes follow the text; a note may refer to further ones.
	for i := 0; i < len(c.notes) && c.err == nil; i++ {
		c.out.WriteString("<div id=\"note" + strconv.Itoa(i+1) + "\">\n<p><sup>" + strconv.Itoa(i+1) + "</sup></p>\n")
		c.blocks(c.notes[i].Blocks)
		c.out.WriteString("</div>\n")
	}
	c.out.WriteString("</body>\n</html>\n")
	c.check()
	if c.err != nil {
		return Result{}, c.err
	}
	c.res.HTML, c.res.Text, c.res.Defects = c.out.String(), c.text.String(), doc.Defects
	return c.res, nil
}

type converter struct {
	doc    *rtfread.Document
	o      Options
	res    Result
	out    strings.Builder
	text   strings.Builder
	notes  []*rtfread.Note
	styles map[int]*rtfread.Style
	counts map[[2]int]int // items so far of an ordered list level
	lists  []openList
	err    error
}

type openList struct {
	tag string
	ls  int
}

func (c *converter) check() bool {
	if c.err == nil && c.out.Len() > c.o.MaxOutput {
		c.err = &diag.LimitError{Limit: "MaxOutput", Max: int64(c.o.MaxOutput)}
	}
	return c.err == nil
}

func (c *converter) level(p *rtfread.Paragraph) (rtfread.Level, bool) {
	ov := c.doc.Overrides[p.Props.List]
	if p.Props.List <= 0 || ov == nil {
		return rtfread.Level{}, false
	}
	for _, l := range c.doc.Lists {
		if l.ID == ov.List && p.Props.Level < len(l.Levels) {
			return l.Levels[p.Props.Level], true
		}
	}
	return rtfread.Level{}, false
}

// closeLists ends the open lists deeper than n.
func (c *converter) closeLists(n int) {
	for len(c.lists) > n {
		c.out.WriteString("</li></" + c.lists[len(c.lists)-1].tag + ">\n")
		c.lists = c.lists[:len(c.lists)-1]
	}
}

func (c *converter) blocks(blocks []rtfread.Block) {
	outer := c.lists
	c.lists = nil
	for _, b := range blocks {
		if !c.check() {
			break
		}
		if b.Table != nil {
			c.closeLists(0)
			c.table(b.Table)
			continue
		}
		c.paragraph(b.Para)
	}
	c.closeLists(0)
	c.lists = outer
}

func (c *converter) paragraph(p *rtfread.Paragraph) {
	tag := "p"
	if s := c.styles[p.Props.Style]; s != nil {
		if n, ok := strings.CutPrefix(strings.ToLower(s.Name), "heading "); ok && len(n) == 1 && n[0] >= '1' && n[0] <= '6' {
			tag = "h" + n
		}
	}
	var css []string
	switch p.Props.Align {
	case "center", "right":
		css = append(css, "text-align:"+p.Props.Align)
	case "both", "distribute":
		css = append(css, "text-align:justify")
	}
	if keepsSpace(p.Inlines) {
		css = append(css, "white-space:pre-wrap")
	}
	lv, listed := c.level(p)
	if listed {
		tag = "li"
		list := "ol"
		if lv.Format == "bullet" || lv.Format == "none" {
			list = "ul"
		}
		depth := p.Props.Level + 1
		c.closeLists(depth)
		if len(c.lists) == depth && (c.lists[depth-1].tag != list || c.lists[depth-1].ls != p.Props.List) {
			c.closeLists(depth - 1)
		}
		key := [2]int{p.Props.List, p.Props.Level}
		if len(c.lists) == depth {
			c.out.WriteString("</li>\n")
		} else {
			for len(c.lists) < depth {
				if len(c.lists) > 0 && len(c.lists) < depth-1 {
					c.out.WriteString("<" + list + "><li>")
				} else {
					c.out.WriteString("<" + list)
					if list == "ol" && len(c.lists) == depth-1 {
						if start := lv.Start + c.counts[key]; start != 1 {
							c.out.WriteString(` start="` + strconv.Itoa(start) + `"`)
						}
					}
					c.out.WriteString(">\n")
					if len(c.lists) < depth-1 {
						c.out.WriteString("<li>")
					}
				}
				c.lists = append(c.lists, openList{list, p.Props.List})
			}
		}
		c.counts[key]++
	} else {
		c.closeLists(0)
	}
	c.out.WriteString("<" + tag)
	if len(css) > 0 {
		c.out.WriteString(` style="` + strings.Join(css, ";") + `"`)
	}
	c.out.WriteString(">")
	before := c.out.Len()
	c.inlines(p.Inlines)
	if c.out.Len() == before {
		c.out.WriteString("<br>")
	}
	// A list item stays open for the items below it.
	if tag != "li" {
		c.out.WriteString("</" + tag + ">\n")
	}
	c.text.WriteByte('\n')
}

// keepsSpace reports whether a paragraph has white space that HTML would
// collapse: a tab, two spaces together, or one at its start.
func keepsSpace(list []rtfread.Inline) bool {
	space := true
	for _, in := range list {
		switch in.Kind {
		case rtfread.TabChar:
			return true
		case rtfread.Text:
			if space && strings.HasPrefix(in.Text, " ") || strings.Contains(in.Text, "  ") {
				return true
			}
			space = strings.HasSuffix(in.Text, " ")
		}
	}
	return false
}

type runTags struct{ open, close string }

// tags returns the markup around text of a formatting.
func (c *converter) tags(p rtfread.CharProps) runTags {
	var open, end []string
	add := func(name, attr string) {
		open = append(open, "<"+name+attr+">")
		end = append(end, "</"+name+">")
	}
	var css []string
	if col := c.doc.Color(p.Color); col != "" {
		css = append(css, "color:#"+col)
	}
	if col := c.doc.Color(p.Highlight); col != "" {
		css = append(css, "background-color:#"+col)
	} else if col := c.doc.Color(p.Back); col != "" {
		css = append(css, "background-color:#"+col)
	}
	if name := c.doc.FontName(p.Font); name != "" && len(name) <= 100 {
		css = append(css, "font-family:"+safeout.CSSString(name))
	}
	if p.Size != 24 {
		css = append(css, "font-size:"+strconv.FormatFloat(float64(p.Size)/2, 'f', -1, 64)+"pt")
	}
	if p.Caps {
		css = append(css, "text-transform:uppercase")
	}
	if p.SmallCaps {
		css = append(css, "font-variant:small-caps")
	}
	if len(css) > 0 {
		add("span", ` style="`+safeout.Attr(strings.Join(css, ";"))+`"`)
	}
	if p.Bold {
		add("b", "")
	}
	if p.Italic {
		add("i", "")
	}
	if p.Underline != "" {
		add("u", "")
	}
	if p.Strike || p.DoubleStrike {
		add("s", "")
	}
	if p.Vertical > 0 {
		add("sup", "")
	} else if p.Vertical < 0 {
		add("sub", "")
	}
	var t runTags
	t.open = strings.Join(open, "")
	for i := len(end) - 1; i >= 0; i-- {
		t.close += end[i]
	}
	return t
}

// linkTarget returns the address of a HYPERLINK field's instruction, when it
// may be written.
func linkTarget(instr string) (string, bool) {
	target, anchor, ok := rtfread.Hyperlink(instr)
	if !ok {
		return "", false
	}
	if anchor != "" {
		target += "#" + anchor
	}
	return safeout.Clean(target)
}

type openField struct {
	instr  strings.Builder
	result bool
	href   string
}

func (c *converter) inlines(list []rtfread.Inline) {
	var fields []*openField
	var pending runTags
	opened := false
	close := func() {
		if opened {
			c.out.WriteString(pending.close)
			opened = false
		}
	}
	// put writes markup in the formatting of an inline, joining neighbours
	// that share it.
	put := func(in *rtfread.Inline, markup, plain string) {
		if t := c.tags(in.Props); !opened || t != pending {
			close()
			c.out.WriteString(t.open)
			pending, opened = t, true
		}
		c.out.WriteString(markup)
		c.text.WriteString(plain)
	}
	href := ""
	for i := range list {
		if !c.check() {
			break
		}
		in := &list[i]
		inInstr := false
		for _, f := range fields {
			inInstr = inInstr || !f.result
		}
		switch in.Kind {
		case rtfread.FieldBegin:
			fields = append(fields, &openField{})
			continue
		case rtfread.InstrText:
			if n := len(fields); n > 0 {
				fields[n-1].instr.WriteString(in.Text)
			}
			continue
		case rtfread.FieldSeparate:
			if n := len(fields); n > 0 {
				f := fields[n-1]
				f.result = true
				if to, ok := linkTarget(f.instr.String()); ok && href == "" {
					close()
					f.href, href = to, to
					c.out.WriteString(`<a href="` + safeout.Attr(to) + `">`)
				}
			}
			continue
		case rtfread.FieldEnd:
			if n := len(fields); n > 0 {
				if fields[n-1].href != "" {
					close()
					c.out.WriteString("</a>")
					href = ""
				}
				fields = fields[:n-1]
			}
			continue
		}
		if inInstr || in.Props.Hidden || in.Props.Deleted {
			continue
		}
		switch in.Kind {
		case rtfread.Text:
			put(in, safeout.Text(in.Text), in.Text)
		case rtfread.Math:
			put(in, safeout.Text(in.Plain), in.Plain)
		case rtfread.TabChar:
			put(in, "\t", "\t")
		case rtfread.LineBreak, rtfread.PageBreak, rtfread.ColumnBreak:
			put(in, "<br>", "\n")
		case rtfread.NoBreakHyphen:
			put(in, "\u2011", "\u2011")
		case rtfread.SoftHyphen:
			put(in, "\u00ad", "\u00ad")
		case rtfread.ListText:
			// A label written by a program that knew no lists.
			put(in, safeout.Text(in.Text), in.Text)
		case rtfread.Placeholder:
			c.res.Placeholders++
		case rtfread.BookmarkStart:
			close()
			c.out.WriteString(`<a id="` + safeout.Attr(in.Text) + `"></a>`)
		case rtfread.NoteRef:
			c.notes = append(c.notes, in.Note)
			n := strconv.Itoa(len(c.notes))
			close()
			if href == "" {
				c.out.WriteString(`<sup><a href="#note` + n + `">` + n + "</a></sup>")
			} else {
				c.out.WriteString("<sup>" + n + "</sup>")
			}
		case rtfread.PictureItem:
			close()
			c.picture(in.Picture)
		}
	}
	close()
	// A field may go on in the next paragraph; its link ends with this one.
	if href != "" {
		c.out.WriteString("</a>")
	}
}

func (c *converter) picture(p *rtfread.Picture) {
	img := Image{Data: p.Data, Width: int(p.Width / 9525), Height: int(p.Height / 9525), Description: p.Description}
	switch p.Format {
	case "png", "jpeg", "bmp":
		img.Type, img.Displayable = "image/"+p.Format, true
	default:
		img.Type = "image/" + p.Format
	}
	if c.o.Images == ContentID {
		img.ContentID = "image" + strconv.Itoa(len(c.res.Images)+1) + "@rtf"
	}
	c.res.Images = append(c.res.Images, img)
	if !img.Displayable {
		return
	}
	// The size of the address is known before it is built.
	if c.o.Images == DataURI && base64.StdEncoding.EncodedLen(len(p.Data)) > c.o.MaxOutput-c.out.Len() {
		c.err = &diag.LimitError{Limit: "MaxOutput", Max: int64(c.o.MaxOutput)}
		return
	}
	c.out.WriteString(`<img src="`)
	if c.o.Images == ContentID {
		c.out.WriteString("cid:" + img.ContentID)
	} else {
		c.out.WriteString("data:" + img.Type + ";base64," + base64.StdEncoding.EncodeToString(p.Data))
	}
	c.out.WriteString(`" width="` + strconv.Itoa(img.Width) + `" height="` + strconv.Itoa(img.Height) + `" alt="` +
		safeout.Attr(p.Description) + `">`)
}

func (c *converter) table(t *rtfread.Table) {
	c.out.WriteString("<table>\n")
	for _, row := range rtfread.Grid(t).Rows {
		if !c.check() {
			break
		}
		c.out.WriteString("<tr>")
		for _, cell := range row {
			if cell.VContinue {
				continue
			}
			c.out.WriteString("<td")
			if cell.Span > 1 {
				c.out.WriteString(` colspan="` + strconv.Itoa(cell.Span) + `"`)
			}
			if cell.RowSpan > 1 {
				c.out.WriteString(` rowspan="` + strconv.Itoa(cell.RowSpan) + `"`)
			}
			if col := c.doc.Color(cell.Def.Fill); col != "" {
				c.out.WriteString(` style="background-color:#` + col + `"`)
			}
			c.out.WriteString(">")
			c.blocks(cell.Blocks)
			c.out.WriteString("</td>")
		}
		c.out.WriteString("</tr>\n")
	}
	c.out.WriteString("</table>\n")
}
