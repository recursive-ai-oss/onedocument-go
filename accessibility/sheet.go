package accessibility

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/spreadsheet"
)

const (
	nsXDR       = "http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing"
	strictXDR   = "http://purl.oclc.org/ooxml/drawingml/spreadsheetDrawing"
	defaultSize = 11
)

// CheckWorkbook checks a workbook: its sheets, their tables, links, cell
// colours and number formats, and the objects drawn on them. Conditional
// formats are not applied and nothing is recalculated. It changes nothing.
func CheckWorkbook(w *spreadsheet.Workbook, opts ...Option) (*Report, error) {
	return CheckWorkbookContext(context.Background(), w, opts...)
}

// CheckWorkbookContext is [CheckWorkbook], abandoned with the error of ctx when
// ctx is done.
func CheckWorkbookContext(ctx context.Context, w *spreadsheet.Workbook, opts ...Option) (*Report, error) {
	c := &sheetCheck{checker: newChecker(ctx, opts), wb: w}
	if err := c.titleCheck(w.Properties); err != nil {
		return nil, err
	}
	for s := range w.Sheets() {
		if err := c.sheet(s); err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	return c.done()
}

type sheetCheck struct {
	*checker
	wb *spreadsheet.Workbook
}

// styleUse is the cells of a sheet that share a fault of their format.
type styleUse struct {
	rule    Rule
	message string
	over    spreadsheet.Range
}

type cellFault struct {
	style int
	rule  Rule
}

// formatFacts is what a cell format says about the two rules on formats.
type formatFacts struct {
	red     bool
	ratio   float64
	low     bool
	unknown bool
}

func (c *sheetCheck) sheet(s *spreadsheet.Sheet) error {
	at := Location{Sheet: s.Name()}
	words := []string{"Sheet", "Chart", "Macro", "Dialog"}
	if defaultName(s.Name(), words...) {
		c.add(SheetDefaultName, at, s.Name(), "the sheet keeps its default name", fixer{FixName, s.SetName})
	}
	if s.Kind() != spreadsheet.Worksheet {
		return nil
	}
	if err := s.Load(); err != nil {
		return err
	}
	// Faults of cell formats are reported once for each format, over the
	// cells that have it, in the order they are met.
	var uses []*styleUse
	found := map[cellFault]*styleUse{}
	facts := map[int]formatFacts{}
	use := func(cell spreadsheet.Cell, style int, rule Rule, message string) {
		u := found[cellFault{style, rule}]
		if u == nil {
			u = &styleUse{rule: rule, message: message, over: spreadsheet.Range{From: cell.Ref(), To: cell.Ref()}}
			found[cellFault{style, rule}] = u
			uses = append(uses, u)
			return
		}
		u.over = spreadsheet.Range{
			From: spreadsheet.Ref{Row: min(u.over.From.Row, cell.Ref().Row), Column: min(u.over.From.Column, cell.Ref().Column)},
			To:   spreadsheet.Ref{Row: max(u.over.To.Row, cell.Ref().Row), Column: max(u.over.To.Column, cell.Ref().Column)},
		}
	}
	blank := true
	n := 0
	for cell := range s.Cells() {
		if n++; n%4096 == 0 && c.ctx.Err() != nil {
			return c.ctx.Err()
		}
		value := cell.Value()
		_, formula := cell.Formula()
		if value.Type == spreadsheet.Empty && !formula {
			continue
		}
		blank = false
		if value.Type == spreadsheet.Empty || value.Type == spreadsheet.String && strings.TrimSpace(value.Text) == "" {
			continue
		}
		index := cell.StyleIndex()
		f, ok := facts[index]
		if !ok {
			f = c.format(index)
			facts[index] = f
		}
		if f.red && value.Type == spreadsheet.Number {
			use(cell, index, NumberFormatRedOnly, "only the colour red shows that a number is negative")
		}
		switch {
		case f.unknown:
			use(cell, index, ContrastLow, "")
		case f.low:
			use(cell, index, ContrastLow, fmt.Sprintf("the text has a contrast of %.2f to 1", f.ratio))
		}
	}
	for _, u := range uses {
		where := Location{Sheet: s.Name(), Range: u.over.From.String()}
		if u.over.From != u.over.To {
			where.Range += ":" + u.over.To.String()
		}
		if u.message == "" {
			c.skip(u.rule, where, "the text stands on a gradient or pattern")
		} else {
			c.add(u.rule, where, "", u.message)
		}
	}
	for _, t := range s.Tables() {
		blank = false
		where := Location{Sheet: s.Name(), Range: rangeText(t.Range())}
		if t.HeaderRows() == 0 {
			c.add(TableHeaderRow, where, t.Name(), "the table has no header row")
		}
		if defaultName(t.Name(), "Table") {
			c.add(TableDefaultName, where, t.Name(), "the table keeps its default name", fixer{FixName, t.Rename})
		}
	}
	if merged := s.MergedCells(); len(merged) > 0 {
		c.add(TableMergedCells, Location{Sheet: s.Name(), Range: rangeText(merged[0])}, "",
			fmt.Sprintf("the sheet has %d merged ranges", len(merged)))
	}
	c.links(s)
	drawn, err := c.drawings(s)
	if err != nil {
		c.skip(AltTextMissing, at, "a drawing cannot be read: "+err.Error())
	}
	if blank && !drawn && err == nil {
		c.add(SheetBlank, at, s.Name(), "the sheet holds nothing")
	}
	return nil
}

func rangeText(r spreadsheet.Range) string {
	if r.From == r.To {
		return r.From.String()
	}
	return r.From.String() + ":" + r.To.String()
}

// format judges a cell format.
func (c *sheetCheck) format(index int) formatFacts {
	styles := c.wb.Styles()
	st := styles.Style(index)
	out := formatFacts{red: redOnly(st.NumberFormat)}
	fg, ok := styles.ResolveColor(st.Font.Color)
	if !ok {
		return out // the automatic colour adapts to what is behind it
	}
	bg := uint32(0xFFFFFF)
	switch {
	case st.Fill.Gradient != nil:
		out.unknown = true
		return out
	case st.Fill.Pattern == "" || st.Fill.Pattern == "none":
	case st.Fill.Pattern == "solid":
		if v, ok := styles.ResolveColor(st.Fill.Foreground); ok {
			bg = v & 0xFFFFFF
		}
	default:
		out.unknown = true
		return out
	}
	size := st.Font.SizePoints
	if size == 0 {
		size = defaultSize
	}
	out.ratio = ContrastRatio(fg&0xFFFFFF, bg)
	out.low = !ContrastPasses(out.ratio, size, st.Font.Bold)
	return out
}

// redOnly reports a number format whose section for negative numbers is red
// and writes neither a minus sign nor parentheses (ECMA-376 Part 1, 18.8.30).
func redOnly(code string) bool {
	var sections []string
	var b strings.Builder
	var red []bool
	isRed, quoted := false, false
	for i := 0; i < len(code); i++ {
		switch ch := code[i]; {
		case quoted:
			quoted = ch != '"'
		case ch == '"':
			quoted = true
		case ch == '\\' || ch == '_' || ch == '*':
			i++ // the character that follows is not a sign of the number
		case ch == '[':
			end := strings.IndexByte(code[i:], ']')
			if end < 0 {
				return false
			}
			if strings.EqualFold(code[i+1:i+end], "red") {
				isRed = true
			}
			i += end
		case ch == ';':
			sections, red = append(sections, b.String()), append(red, isRed)
			b.Reset()
			isRed = false
		default:
			b.WriteByte(ch)
		}
	}
	sections, red = append(sections, b.String()), append(red, isRed)
	return len(sections) > 1 && red[1] && !strings.ContainsAny(sections[1], "-(")
}

// links judges the text of the cells that carry a hyperlink.
func (c *sheetCheck) links(s *spreadsheet.Sheet) {
	if !c.wants(HyperlinkText) {
		return
	}
	links := s.Hyperlinks()
	slices.SortStableFunc(links, func(a, b spreadsheet.Hyperlink) int {
		if d := a.Range.From.Row - b.Range.From.Row; d != 0 {
			return d
		}
		return a.Range.From.Column - b.Range.From.Column
	})
	for _, h := range links {
		cell := s.CellAt(h.Range.From.Row, h.Range.From.Column)
		value := cell.Value()
		text := value.Text
		switch value.Type {
		case spreadsheet.Number:
			text = strconv.FormatFloat(value.Number, 'g', -1, 64)
		case spreadsheet.Bool:
			text = strings.ToUpper(strconv.FormatBool(value.Bool))
		}
		if vagueLink(text, h.URL) {
			c.add(HyperlinkText, Location{Sheet: s.Name(), Range: rangeText(h.Range)}, "",
				fmt.Sprintf("the link text %q does not say where the link goes", text))
		}
	}
}

// drawings judges the objects drawn on a sheet and reports whether there are
// any.
func (c *sheetCheck) drawings(s *spreadsheet.Sheet) (drawn bool, err error) {
	strict := c.wb.Package().Strict()
	drawing := -1
	err = bridge.EditDrawings(s, func(root markup.Node) bool {
		drawing++
		var walk func(n markup.Node)
		walk = func(n markup.Node) {
			for e := range n.Elements() {
				name := e.Name()
				if name.Space == nsMC && name.Local == "AlternateContent" {
					choice := e.Child(nsMC, "Choice")
					if choice.IsZero() {
						choice = e.Child(nsMC, "Fallback")
					}
					walk(choice)
					continue
				}
				if name.Space != nsXDR && name.Space != strictXDR {
					continue
				}
				switch name.Local {
				case "twoCellAnchor", "oneCellAnchor", "absoluteAnchor":
					walk(e)
				case "pic", "sp", "grpSp", "graphicFrame", "cxnSp", "contentPart":
					drawn = true
					c.object(s, drawing, e, strict)
				}
			}
		}
		walk(root)
		return false
	})
	return drawn, err
}

func (c *sheetCheck) object(s *spreadsheet.Sheet, drawing int, object markup.Node, strict bool) {
	// The non-visual properties lie under nvPicPr, nvSpPr and the like.
	var props markup.Node
	for e := range object.Elements() {
		if strings.HasPrefix(e.LocalName(), "nv") {
			for p := range e.Elements() {
				if p.LocalName() == "cNvPr" {
					props = p
				}
			}
			break
		}
	}
	if props.IsZero() || isDecorative(props) {
		return
	}
	if hidden, _ := props.Attr("", "hidden"); hidden == "1" || hidden == "true" {
		return
	}
	descr, _ := props.Attr("", "descr")
	title, _ := props.Attr("", "title")
	kind := object.LocalName()
	if strings.TrimSpace(descr+title) == "" && (kind == "cxnSp" || kind == "sp" && drawingText(object)) {
		return
	}
	id, _ := props.Attr("", "id")
	number, _ := strconv.Atoi(id)
	name, _ := props.Attr("", "name")
	c.altTextRules(Location{Sheet: s.Name(), ShapeID: number}, name, descr, title, false,
		altFixes(onDrawing(s, drawing, props), strict))
}

// onDrawing edits a node of a drawing of a sheet. A drawing is read anew each
// time, so the node is found again by where its drawing is and by its place in
// the drawing, counted in elements of its name, which no fix changes.
func onDrawing(s *spreadsheet.Sheet, drawing int, found markup.Node) nodeEdit {
	return func(change func(markup.Node) error) error {
		// Counted only when a fix is made: it takes a pass over the drawing.
		place := placeOf(found)
		var failed error
		at := -1
		err := bridge.EditDrawings(s, func(root markup.Node) bool {
			if at++; at != drawing {
				return false
			}
			n := nthProperties(root, place)
			if n.IsZero() {
				return false
			}
			failed = change(n)
			return failed == nil
		})
		if err != nil {
			return err
		}
		return failed
	}
}

// drawingText reports text in the body of a shape.
func drawingText(shape markup.Node) bool {
	for e := range shape.Elements() {
		if e.LocalName() != "txBody" {
			continue
		}
		for t := range e.Descendants() {
			if t.LocalName() == "t" && strings.TrimSpace(t.Text()) != "" {
				return true
			}
		}
	}
	return false
}

// placeOf counts the cNvPr elements before n in its drawing.
func placeOf(n markup.Node) int {
	root := n
	for !root.Parent().IsZero() && root.Parent().Kind() == n.Kind() {
		root = root.Parent()
	}
	place := 0
	for e := range root.Descendants() {
		if e == n {
			break
		}
		if e.LocalName() == "cNvPr" {
			place++
		}
	}
	return place
}

func nthProperties(root markup.Node, place int) markup.Node {
	for e := range root.Descendants() {
		if e.LocalName() != "cNvPr" {
			continue
		}
		if place == 0 {
			return e
		}
		place--
	}
	return markup.Node{}
}
