// Package slideflow reads a presentation as the block tree of package flow: for
// each slide its title, the text of its shapes in shape order, its tables and
// pictures, and its speaker notes.
package slideflow

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/internal/stop"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/docflow"
	"recursiveai.org/go/onedocument/internal/flow"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/presentation"
)

type converter struct {
	p      *presentation.Presentation
	loss   *diag.LossReport
	format string
	hidden bool
	lists  int
	stop   *stop.Check
	// The pictures read, each once however often it is shown.
	data map[*opc.Part][]byte
}

// Convert reads the slides of p, hidden slides and shapes too if hidden is
// set. Losses are named format+".name". numbered puts "Slide n: " before each
// title.
func Convert(p *presentation.Presentation, format string, hidden, numbered bool, loss *diag.LossReport, check *stop.Check) (*flow.Document, error) {
	c := &converter{p: p, stop: check, loss: loss, format: format, hidden: hidden}
	out := &flow.Document{}
	props, err := p.Properties()
	if err != nil {
		return nil, err
	}
	out.Title, _ = props.Get(docprops.Title)
	out.Author, _ = props.Get(docprops.Creator)
	out.Subject, _ = props.Get(docprops.Subject)
	out.Keywords, _ = props.Get(docprops.Keywords)
	out.Description, _ = props.Get(docprops.Description)
	number := 0
	for s := range p.Slides() {
		number++
		if s.Hidden() && !hidden {
			c.lose("hidden-slides", diag.Omitted, "hidden slides are not written")
			continue
		}
		if err := s.Load(); err != nil {
			return nil, err
		}
		section, err := c.slide(s)
		if err != nil {
			return nil, err
		}
		title := section.Blocks[0]
		if numbered {
			prefix := "Slide " + strconv.Itoa(number)
			if !title.Empty() {
				prefix += ": "
			}
			title.Inlines = append([]*flow.Inline{{Kind: flow.Text, Text: prefix}}, title.Inlines...)
		} else if title.Empty() {
			section.Blocks = section.Blocks[1:]
		}
		out.Blocks = append(out.Blocks, section)
	}
	return out, nil
}

func (c *converter) lose(name string, kind diag.LossKind, message string) {
	c.loss.Add(c.format+"."+name, kind, diag.Location{}, message)
}

// slide is the section of a slide; its first block is the title, which may be
// empty.
func (c *converter) slide(s *presentation.Slide) (*flow.Block, error) {
	title := &flow.Block{Kind: flow.Paragraph, Heading: 2}
	section := &flow.Block{Kind: flow.Section, Blocks: []*flow.Block{title}, Hidden: s.Hidden()}
	res := s.Resolve()
	titled := false
	var walk func(sh *presentation.Shape, depth int)
	walk = func(sh *presentation.Shape, depth int) {
		if c.stop.Stopped() {
			return
		}
		if sh.Hidden() && !c.hidden {
			c.lose("hidden", diag.Omitted, "hidden shapes are not written")
			return
		}
		switch sh.Kind() {
		case presentation.KindGroup:
			if depth < 32 {
				for child := range sh.Shapes() {
					walk(child, depth+1)
				}
			}
		case presentation.KindPicture:
			c.picture(section, sh)
		case presentation.KindTable:
			if t, ok := sh.Table(); ok {
				c.table(section, s, res, t)
			}
		case presentation.KindGraphicFrame, presentation.KindContentPart, presentation.KindChart, presentation.KindDiagram:
			c.lose("graphic-frames", diag.Omitted, "charts, diagrams and other graphic frames are not written")
		case presentation.KindOLEObject:
			// The picture that stands for the object is what a slide shows.
			if sh.Picture() != nil {
				c.picture(section, sh)
			}
			c.lose("embedded-objects", diag.Omitted, "embedded objects are not written")
		default:
			if part := res.FillPicture(sh); part != nil {
				c.image(section, sh, part)
			}
			text, ok := res.Text(sh)
			if !ok {
				return
			}
			ph, placed := sh.Placeholder()
			kind := ph.Type
			if placed {
				switch kind {
				case "dt", "ftr", "sldNum", "hdr":
					return
				case presentation.PlaceholderTitle, presentation.PlaceholderCenterTitle:
					if !titled {
						titled = true
						for _, para := range text.Paragraphs {
							b := c.paragraph(s, para)
							if b.Empty() {
								continue
							}
							if !title.Empty() {
								title.Inlines = append(title.Inlines, &flow.Inline{Kind: flow.Break})
							}
							for _, in := range b.Inlines {
								in.Bold, in.Size, in.Font, in.Color = false, 0, "", ""
							}
							title.Inlines = append(title.Inlines, b.Inlines...)
						}
						return
					}
				}
			}
			c.lists++
			numbers := map[int]int{}
			outline := placed && (kind == presentation.PlaceholderBody || kind == presentation.PlaceholderObject)
			for _, para := range text.Paragraphs {
				b := c.paragraph(s, para)
				if b.Empty() {
					continue
				}
				pp := para.Properties
				level := min(max(pp.Level.Value, 0), 8)
				bullet, set := pp.Bullet.Value, pp.Bullet.Set
				if set && bullet.Kind == drawing.BulletPicture {
					c.lose("picture-bullets", diag.Approximated, "a picture used as a bullet becomes a plain bullet")
				}
				switch {
				case set && bullet.Kind == drawing.BulletNumber:
					start := 1
					if bullet.StartAt.Set {
						start = bullet.StartAt.Value
					}
					if numbers[level] == 0 {
						numbers[level] = start
					} else {
						numbers[level]++
					}
					b.List = &flow.Item{List: c.lists, Level: level, Ordered: true, Number: numbers[level], Type: numberType(bullet.Numbers)}
				case set && bullet.Kind != drawing.BulletNone, outline && !set:
					b.List = &flow.Item{List: c.lists, Level: level, Type: "disc", Number: 1}
				default:
					b.Props.IndentLeft = level * 720
				}
				section.Blocks = append(section.Blocks, b)
			}
		}
	}
	for sh := range s.Shapes() {
		walk(sh, 0)
	}
	if res.BackgroundPicture() != nil {
		c.lose("backgrounds", diag.Omitted, "background pictures are not written")
	}
	if len(s.Comments()) > 0 {
		c.lose("comments", diag.Omitted, "comments are not written")
	}
	if s.HasAnimations() || s.HasTransition() {
		c.lose("animations", diag.Omitted, "animations and transitions are not written")
	}
	if notes := s.NotesText(); strings.TrimSpace(notes) != "" {
		aside := &flow.Block{Kind: flow.Aside}
		head := &flow.Block{Kind: flow.Paragraph, Heading: 3}
		head.AddText("Notes", flow.Format{}, nil)
		aside.Blocks = append(aside.Blocks, head)
		for _, line := range strings.Split(strings.ReplaceAll(notes, "\v", "\n"), "\n") {
			if strings.TrimSpace(line) != "" {
				p := &flow.Block{Kind: flow.Paragraph}
				p.AddText(line, flow.Format{}, nil)
				aside.Blocks = append(aside.Blocks, p)
			}
		}
		section.Blocks = append(section.Blocks, aside)
	}
	return section, s.Load()
}

func numberType(scheme string) string {
	for _, t := range []struct{ prefix, typ string }{{"alphaLc", "a"}, {"alphaUc", "A"}, {"romanLc", "i"}, {"romanUc", "I"}} {
		if strings.HasPrefix(scheme, t.prefix) {
			return t.typ
		}
	}
	return "1"
}

func child(n markup.Node, local string) markup.Node {
	for e := range n.Elements() {
		if e.LocalName() == local {
			return e
		}
	}
	return markup.Node{}
}

func attr(n markup.Node, name string) string {
	for a := range n.Attrs() {
		if a.Name.Local == name && a.Name.Space == "" {
			return a.Value
		}
	}
	return ""
}

// paragraph reads a paragraph. Emphasis is what applies after inheritance;
// font, size and colour are written only where the run states them.
func (c *converter) paragraph(s *presentation.Slide, para presentation.ResolvedParagraph) *flow.Block {
	b := &flow.Block{Kind: flow.Paragraph, Props: flow.Props{RTL: para.Properties.RightToLeft.Value}}
	switch para.Properties.Align.Value {
	case "ctr":
		b.Props.Align = "center"
	case "r":
		b.Props.Align = "right"
	case "just":
		b.Props.Align = "justify"
	}
	var last *flow.Link
	for _, r := range para.Runs {
		p := r.Properties
		f := flow.Format{Bold: p.Bold.Value, Italic: p.Italic.Value, Lang: "",
			Underline: p.Underline.Set && p.Underline.Value != "none",
			Strike:    p.Strike.Set && p.Strike.Value != "noStrike"}
		if v := p.Baseline.Value; v > 0 {
			f.Vert = 1
		} else if v < 0 {
			f.Vert = -1
		}
		direct := child(r.Node, "rPr")
		if !direct.IsZero() {
			f.Lang = attr(direct, "lang")
			if v, err := strconv.Atoi(attr(direct, "sz")); err == nil && v > 0 && v < 1_000_000 {
				f.Size = (v + 25) / 50
			}
			if latin := child(direct, "latin"); !latin.IsZero() {
				if face := attr(latin, "typeface"); !strings.HasPrefix(face, "+") {
					f.Font = face
				}
			}
			if solid := child(direct, "solidFill"); !solid.IsZero() {
				if rgb := child(solid, "srgbClr"); !rgb.IsZero() {
					f.Color = attr(rgb, "val")
				}
			}
		}
		var link *flow.Link
		if click := child(direct, "hlinkClick"); !click.IsZero() {
			l := c.p.ResolveLink(s, click)
			if l.URL != "" {
				link = &flow.Link{URL: l.URL, Title: l.Tooltip}
				if last != nil && *last == *link {
					link = last
				}
			} else {
				c.lose("links", diag.Omitted, "a link to a slide or an action is written as its text")
			}
		}
		last = link
		if r.Kind == drawing.BreakRun {
			b.Inlines = append(b.Inlines, &flow.Inline{Kind: flow.Break, Format: f, Link: link})
			continue
		}
		b.AddText(r.Text, f, link)
	}
	return b
}

func (c *converter) picture(section *flow.Block, sh *presentation.Shape) {
	c.image(section, sh, sh.Picture())
}

// image writes the picture in part, shown where sh is.
func (c *converter) image(section *flow.Block, sh *presentation.Shape, part *opc.Part) {
	alt, _ := sh.AltText()
	if part == nil {
		c.lose("pictures", diag.Omitted, "a linked or missing picture is not written")
		return
	}
	data, ok := c.data[part]
	var err error
	if !ok {
		if data, err = part.Data(); err == nil {
			if c.data == nil {
				c.data = map[*opc.Part][]byte{}
			}
			c.data[part] = data
		}
	}
	if err != nil {
		c.lose("pictures", diag.Omitted, "a picture that cannot be read is not written")
		return
	}
	img := &flow.Image{Alt: alt}
	if box, ok := sh.SlideBounds(); ok && box.Width > 0 && box.Height > 0 {
		img.Width, img.Height = int(box.Width/9525), int(box.Height/9525)
	}
	docflow.Fill(img, data)
	section.Blocks = append(section.Blocks, &flow.Block{Kind: flow.Paragraph, Inlines: []*flow.Inline{{Kind: flow.Picture, Image: img}}})
}

func (c *converter) table(section *flow.Block, s *presentation.Slide, res *presentation.Resolution, t *presentation.Table) {
	g := &flow.Grid{Border: flow.Border{Width: 8}}
	rows, columns := t.Rows(), t.Columns()
	if rows <= 0 || columns <= 0 || rows > 100_000 || columns > 1000 || rows*columns > 200_000 {
		c.lose("table-size", diag.Omitted, "a very large table is not written")
		return
	}
	covered := map[[2]int]bool{}
	for r := range rows {
		row := &flow.Row{}
		g.Rows = append(g.Rows, row)
		for col := range columns {
			cell := t.Cell(r, col)
			if cell == nil || covered[[2]int{r, col}] {
				continue
			}
			rs, cs := cell.Span()
			rs, cs = min(max(rs, 1), rows-r), min(max(cs, 1), columns-col)
			for i := range rs {
				for j := range cs {
					if len(covered) < 200_000 {
						covered[[2]int{r + i, col + j}] = true
					}
				}
			}
			out := &flow.Cell{Column: col, RowSpan: rs, ColSpan: cs}
			for _, para := range res.CellText(cell).Paragraphs {
				b := c.paragraph(s, para)
				if !b.Empty() {
					out.Blocks = append(out.Blocks, b)
				}
			}
			row.Cells = append(row.Cells, out)
		}
	}
	section.Blocks = append(section.Blocks, &flow.Block{Kind: flow.Table, Table: g})
}
