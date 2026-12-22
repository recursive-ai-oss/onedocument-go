package accessibility

import (
	"context"
	"fmt"
	"image/color"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/presentation"
)

const (
	nsP        = "http://schemas.openxmlformats.org/presentationml/2006/main"
	nsP14      = "http://schemas.microsoft.com/office/powerpoint/2010/main"
	nsTracks   = "http://schemas.microsoft.com/office/powerpoint/2017/3/main"
	slideTextS = 1800 // hundredths of a point where nothing sets a size
	maxBelow   = 256
)

// CheckPresentation checks the slides of a presentation, hidden ones included,
// and its sections. Notes, layouts and masters are not checked. It changes
// nothing.
func CheckPresentation(p *presentation.Presentation, opts ...Option) (*Report, error) {
	return CheckPresentationContext(context.Background(), p, opts...)
}

// CheckPresentationContext is [CheckPresentation], abandoned with the error of
// ctx when ctx is done.
func CheckPresentationContext(ctx context.Context, p *presentation.Presentation, opts ...Option) (*Report, error) {
	c := &slideCheck{checker: newChecker(ctx, opts), p: p, titles: map[string]bool{}}
	if err := c.titleCheck(p.Properties); err != nil {
		return nil, err
	}
	n := 0
	for s := range p.Slides() {
		n++
		if err := s.Load(); err != nil {
			return nil, err
		}
		c.slide(s, n)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if !c.language {
		c.addAbout(DocumentLanguage, "no language is set for the text")
	}
	c.sections()
	return c.done()
}

type slideCheck struct {
	*checker
	p        *presentation.Presentation
	titles   map[string]bool
	language bool

	// The slide being checked.
	surface *presentation.Slide
	res     *presentation.Resolution
	number  int
	below   []placed // the top-level shapes already walked
}

// placed is a shape that later ones may stand on.
type placed struct {
	shape *presentation.Shape
	at    drawing.Point
	size  drawing.Size
}

func (c *slideCheck) at(id uint32) Location { return Location{Slide: c.number, ShapeID: int(id)} }

func (c *slideCheck) slide(s *presentation.Slide, number int) {
	c.surface, c.res, c.number, c.below = s, nil, number, nil
	if c.wants(ContrastLow) {
		c.res = s.Resolve()
	}
	if !c.language {
		for n := range s.Node().Descendants() {
			if v, ok := n.Attr("", "lang"); ok && v != "" && n.Name().Space == nsA {
				c.language = true
				break
			}
		}
	}
	var title *presentation.Shape
	titleFirst, content := false, 0
	for shape := range s.Shapes() {
		ph, isPlaceholder := shape.Placeholder()
		if isPlaceholder {
			switch ph.Type {
			case presentation.PlaceholderTitle, presentation.PlaceholderCenterTitle:
				if title == nil && strings.TrimSpace(shape.Text()) != "" {
					title, titleFirst = shape, content == 0
				}
			}
			switch ph.Type {
			case presentation.PlaceholderDate, presentation.PlaceholderFooter, presentation.PlaceholderSlideNumber:
				continue
			}
		}
		content++
	}
	if title == nil {
		c.add(SlideTitleMissing, Location{Slide: number}, "", "the slide has no title")
	} else {
		key := normalTitle(title.Text())
		if c.titles[key] {
			c.add(SlideTitleDuplicate, c.at(title.ID()), title.Name(),
				fmt.Sprintf("an earlier slide is also titled %q", strings.TrimSpace(title.Text())))
		}
		c.titles[key] = true
		if !titleFirst {
			c.add(SlideReadingOrder, c.at(title.ID()), title.Name(), "the title is not the first thing read on the slide")
		}
	}
	for shape := range s.Shapes() {
		c.shape(shape, true, true)
	}
}

// shape judges a shape and what it holds. needsAlt is false inside a group,
// whose own text describes its members.
func (c *slideCheck) shape(s *presentation.Shape, needsAlt, top bool) {
	if s.Hidden() {
		return
	}
	at := c.at(s.ID())
	kind := s.Kind()
	table, isTable := s.Table()
	if needsAlt {
		c.altText(s, at)
	}
	if kind == presentation.KindPicture {
		c.captions(s, at)
	}
	switch {
	case isTable:
		c.table(table, s, at)
	case kind == presentation.KindGroup:
		for member := range s.Shapes() {
			c.shape(member, false, false)
		}
	default:
		c.links(s, at)
		c.shapeContrast(s, at, top)
	}
	if top {
		if t, ok := s.Transform(); ok {
			if t.Offset.Set && t.Extent.Set {
				c.below = append(c.below, placed{s, t.Offset.Value, t.Extent.Value})
				// Each later shape is matched with these, so their number is bounded.
				if len(c.below) > maxBelow {
					c.below = c.below[1:]
				}
			}
		}
	}
}

func (c *slideCheck) altText(s *presentation.Shape, at Location) {
	switch s.Kind() {
	case presentation.KindConnector, presentation.KindTable:
		return
	case presentation.KindShape:
		if _, ok := s.Placeholder(); ok || strings.TrimSpace(s.Text()) != "" {
			// Still judged where someone did describe it.
			if descr, title := s.AltText(); strings.TrimSpace(descr+title) == "" {
				return
			}
		}
	}
	props := nonVisual(s.Node())
	if props.IsZero() || isDecorative(props) {
		return
	}
	descr, title := s.AltText()
	c.altTextRules(at, s.Name(), descr, title, true, altFixes(onNode(props), c.p.Package().Strict()))
}

// nonVisual returns the p:cNvPr of a shape.
func nonVisual(shape markup.Node) markup.Node {
	if shape.Name().Space == nsMC {
		choice := shape.Child(nsMC, "Choice")
		if choice.IsZero() {
			choice = shape.Child(nsMC, "Fallback")
		}
		shape = choice.FirstElement()
	}
	for e := range shape.Elements() {
		if strings.HasPrefix(e.LocalName(), "nv") {
			return e.Child(nsP, "cNvPr")
		}
	}
	return markup.Node{}
}

// captions judges the audio or video a picture stands for ([MS-PPTX] 2.2.4.1).
func (c *slideCheck) captions(s *presentation.Shape, at Location) {
	media, tracked := false, false
	for n := range s.Node().Descendants() {
		name := n.Name()
		switch {
		case name.Space == nsA && (name.Local == "videoFile" || name.Local == "audioFile" ||
			name.Local == "wavAudioFile" || name.Local == "quickTimeFile" || name.Local == "audioCd"):
			media = true
		case name.Space == nsP14 && name.Local == "media":
			media = true
		case name.Space == nsTracks && name.Local == "track":
			tracked = true
		}
	}
	if media && !tracked {
		c.add(MediaCaptions, at, s.Name(), "the audio or video has no caption track")
	}
}

func (c *slideCheck) table(t *presentation.Table, s *presentation.Shape, at Location) {
	pr := t.Node().Child(nsA, "tblPr")
	if v, _ := pr.Attr("", "firstRow"); v != "1" && v != "true" && t.Rows() > 0 {
		c.add(TableHeaderRow, at, s.Name(), "the table has no header row", fixer{FixHeaderRow, func(string) error {
			return setFirstRow(t.Node(), c.p.Package().Strict())
		}})
	}
	var empty [][]bool
	var widths []int
	merged := false
	for row := range t.Node().Elements() {
		if !row.Is(nsA, "tr") {
			continue
		}
		var blank []bool
		for cell := range row.Elements() {
			if !cell.Is(nsA, "tc") {
				continue
			}
			for _, a := range []string{"gridSpan", "rowSpan", "hMerge", "vMerge"} {
				v, ok := cell.Attr("", a)
				if ok && (strings.HasSuffix(a, "Merge") && (v == "1" || v == "true") || strings.HasSuffix(a, "Span") && v != "1") {
					merged = true
				}
			}
			covered := false
			for _, a := range []string{"hMerge", "vMerge"} {
				v, _ := cell.Attr("", a)
				covered = covered || v == "1" || v == "true"
			}
			blank = append(blank, !covered && !hasDrawingText(cell))
		}
		empty, widths = append(empty, blank), append(widths, len(blank))
	}
	columns := t.Columns()
	if merged {
		c.add(TableMergedCells, at, s.Name(), "the table has merged cells")
	} else {
		for _, width := range widths {
			if width != columns {
				c.add(TableIrregularGrid, at, s.Name(), "the rows of the table differ in their number of columns")
				break
			}
		}
	}
	widest := 0
	for _, row := range empty {
		widest = max(widest, len(row))
	}
	if blankLine(empty, widest) {
		c.add(TableBlankCells, at, s.Name(), "the table has an empty row or column")
	}
	c.tableContrast(t, at)
}

func hasDrawingText(n markup.Node) bool {
	for t := range n.Descendants() {
		if t.Is(nsA, "t") && strings.TrimSpace(t.Text()) != "" {
			return true
		}
	}
	return false
}

func setFirstRow(table markup.Node, strict bool) error {
	if pr := table.Child(nsA, "tblPr"); !pr.IsZero() {
		return pr.SetAttr("", "firstRow", "1")
	}
	space := nsA
	if strict {
		space = strictA
	}
	_, err := table.PrependXML(`<a:tblPr xmlns:a="` + space + `" firstRow="1"/>`)
	return err
}

// links judges the text of the links in a shape, gathering the runs of one
// link.
func (c *slideCheck) links(s *presentation.Shape, at Location) {
	if !c.wants(HyperlinkText) {
		return
	}
	for p := range s.TextBody().Paragraphs() {
		var current markup.Node // the a:hlinkClick of the link being gathered
		var key string
		var text strings.Builder
		flush := func() {
			if key != "" {
				url := c.p.ResolveLink(c.surface, current).URL
				if vagueLink(text.String(), url) {
					c.add(HyperlinkText, at, s.Name(),
						fmt.Sprintf("the link text %q does not say where the link goes", text.String()))
				}
			}
			key = ""
			text.Reset()
		}
		for run := range p.Runs() {
			link := run.Node.Child(nsA, "rPr").Child(nsA, "hlinkClick")
			id, _ := link.Attr(nsR, "id")
			action, _ := link.Attr("", "action")
			next := ""
			if !link.IsZero() && id+action != "" {
				next = id + " " + action
			}
			if next != key {
				flush()
				key, current = next, link
			}
			if key != "" {
				text.WriteString(run.Text())
			}
		}
		flush()
	}
}

// behind is what stands under a shape without a fill: the nearest earlier shape
// that covers it, else the background of the slide.
func (c *slideCheck) behind(s *presentation.Shape) backdrop {
	if t, ok := s.Transform(); ok {
		at, size := t.Offset.Value, t.Extent.Value
		for i := len(c.below) - 1; t.Offset.Set && t.Extent.Set && i >= 0; i-- {
			b := c.below[i]
			if at.X < b.at.X || at.Y < b.at.Y || at.X+size.CX > b.at.X+b.size.CX || at.Y+size.CY > b.at.Y+b.size.CY {
				continue
			}
			switch b.shape.Kind() {
			case presentation.KindPicture, presentation.KindChart, presentation.KindDiagram, presentation.KindGroup:
				return backdrop{unknown: true}
			case presentation.KindShape:
				if back, ok := c.filled(c.res.Shape(b.shape).Fill, c.slideBackdrop()); ok {
					return back
				}
			}
		}
	}
	return c.slideBackdrop()
}

func (c *slideCheck) slideBackdrop() backdrop {
	fill, _ := c.res.Background()
	white := backdrop{color: 0xFFFFFF}
	if back, ok := c.filled(fill, white); ok {
		return back
	}
	return white
}

// filled is what text stands on over a fill, and false where there is no fill.
func (c *slideCheck) filled(f drawing.Fill, under backdrop) (backdrop, bool) {
	switch f.Kind {
	case drawing.FillUnset, drawing.NoFill:
		return under, false
	case drawing.SolidFill:
		if v, ok := c.rgb(f.Color); ok {
			return backdrop{color: blend(packed(v), under.color, v.A), unknown: under.unknown && v.A < 255}, true
		}
	}
	return backdrop{unknown: true}, true
}

func (c *slideCheck) rgb(v drawing.Color) (color.NRGBA, bool) {
	return v.Resolve(c.res.Drawing().Colors(drawing.Color{}))
}

func packed(c color.NRGBA) uint32 { return uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B) }

// shapeContrast judges the text of a shape. The members of a group have their
// own coordinates, so only a top-level shape is matched with what lies under it.
func (c *slideCheck) shapeContrast(s *presentation.Shape, at Location, top bool) {
	if c.res == nil || strings.TrimSpace(s.Text()) == "" {
		return
	}
	text, ok := c.res.Text(s)
	if !ok {
		return
	}
	back, filled := c.filled(c.res.Shape(s).Fill, backdrop{color: 0xFFFFFF})
	switch {
	case filled:
	case top:
		back = c.behind(s)
	default:
		back = c.slideBackdrop()
	}
	if message, unknown := c.faint(text, back); message != "" {
		c.add(ContrastLow, at, s.Name(), message)
	} else if unknown {
		c.skip(ContrastLow, at, "the text stands on a picture, gradient or pattern")
	}
}

func (c *slideCheck) tableContrast(t *presentation.Table, at Location) {
	if c.res == nil {
		return
	}
	// A table style that is written nowhere, as the built-in ones may be,
	// cannot say what a cell is filled with.
	styled := t.Style() != ""
	skipped := false
	for row := range t.Rows() {
		for column := range t.Columns() {
			cell := t.Cell(row, column)
			if cell == nil || strings.TrimSpace(cell.Text()) == "" {
				continue
			}
			fill := c.res.Cell(cell).Fill
			back, filled := c.filled(fill, backdrop{color: 0xFFFFFF})
			if !filled {
				back = c.slideBackdrop()
				back.unknown = back.unknown || styled && fill.Kind == drawing.FillUnset
			}
			if message, unknown := c.faint(c.res.CellText(cell), back); message != "" {
				c.add(ContrastLow, at, "", message)
				return
			} else if unknown && !skipped {
				c.skip(ContrastLow, at, "what a cell of the table stands on cannot be told")
				skipped = true
			}
		}
	}
}

// faint describes the first run that is too close to what it stands on, or
// reports that there are runs which cannot be judged.
func (c *slideCheck) faint(text presentation.Text, back backdrop) (message string, unknown bool) {
	for _, p := range text.Paragraphs {
		for _, run := range p.Runs {
			if strings.TrimSpace(run.Text) == "" {
				continue
			}
			props := run.Properties
			under := back
			if props.Highlight.IsSet() {
				if v, ok := c.rgb(props.Highlight); ok {
					under = backdrop{color: packed(v)}
				}
			}
			value := drawing.ThemeColorRef("tx1")
			switch {
			case props.Fill.Kind == drawing.SolidFill:
				value = props.Fill.Color
			case props.Fill.Kind != drawing.FillUnset:
				continue // no fill, or one of no single colour
			default:
				if props.Link.Set {
					value = drawing.ThemeColorRef("hlink")
				}
			}
			fg, ok := c.rgb(value)
			if !ok || fg.A == 0 {
				continue
			}
			if under.unknown {
				unknown = true
				continue
			}
			size := float64(slideTextS)
			if props.Size.Set {
				size = float64(props.Size.Value)
			}
			bold := props.Bold.Value
			ratio := ContrastRatio(blend(packed(fg), under.color, fg.A), under.color)
			if !ContrastPasses(ratio, size/100, bold) {
				return fmt.Sprintf("the text has a contrast of %.2f to 1", ratio), false
			}
		}
	}
	return "", unknown
}

func (c *slideCheck) sections() {
	seen := map[string]bool{}
	for s := range c.p.Sections() {
		name := s.Name()
		at := Location{Section: name}
		rename := fixer{FixName, s.SetName}
		if name == "Default Section" || name == "Untitled Section" || defaultName(name, "Section ") {
			c.add(SectionDefaultName, at, name, "the section keeps a default name", rename)
		}
		key := strings.ToLower(name)
		if seen[key] {
			c.add(SectionDuplicateName, at, name, "an earlier section has the same name", rename)
		}
		seen[key] = true
	}
}
