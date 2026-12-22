package presentation

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
)

// Footers says what the date, footer and slide number placeholders of a slide
// show.
type Footers struct {
	ShowDate bool
	// Date is the text of the date; with DateField it is the text last
	// computed for the field.
	Date string
	// DateField makes the date update itself: a field type from "datetime1" to
	// "datetime13" (ECMA-376 Part 1, 21.1.2.2.4), or "" for fixed text.
	DateField       string
	ShowFooter      bool
	Footer          string
	ShowSlideNumber bool
}

func (s *surface) placeholderOf(t PlaceholderType) *Shape {
	for _, sh := range placeholders(s) {
		if ph, _ := sh.Placeholder(); ph.Type == t {
			return sh
		}
	}
	return nil
}

// Footers returns what the slide's own placeholders show. A slide shows a date,
// footer or number only where it has the placeholder.
func (s *Slide) Footers() Footers {
	var f Footers
	if sh := s.placeholderOf(PlaceholderDate); sh != nil {
		f.ShowDate, f.Date, f.DateField = true, sh.Text(), dateField(sh)
	}
	if sh := s.placeholderOf(PlaceholderFooter); sh != nil {
		f.ShowFooter, f.Footer = true, sh.Text()
	}
	f.ShowSlideNumber = s.placeholderOf(PlaceholderSlideNumber) != nil
	return f
}

// SetFooters adds, fills or removes the date, footer and slide number
// placeholders of the slide. A placeholder that is added takes its position and
// appearance from the layout or master.
func (s *Slide) SetFooters(f Footers) error {
	if err := s.editable(); err != nil {
		return err
	}
	if f.DateField != "" {
		if n, err := strconv.Atoi(strings.TrimPrefix(f.DateField, "datetime")); err != nil || n < 1 || n > 13 {
			return s.p.invalid("pptx.date-field", "not a date field: "+f.DateField)
		}
	}
	field := func(kind, text string) string {
		return `<a:p><a:fld id="` + guid("field", kind) + `" type="` + kind + `"><a:t>` + markup.Escape(text) + `</a:t></a:fld></a:p>`
	}
	plain := func(text string) string {
		if text == "" {
			return "<a:p/>"
		}
		return "<a:p><a:r><a:t>" + markup.Escape(text) + "</a:t></a:r></a:p>"
	}
	date := plain(f.Date)
	if f.DateField != "" {
		date = field(f.DateField, f.Date)
	}
	first := int(intAttr(s.p.Node(), "firstSlideNum", 1))
	for _, one := range []struct {
		typ   PlaceholderType
		show  bool
		name  string
		attrs string
		body  string
	}{
		{PlaceholderDate, f.ShowDate, "Date Placeholder", ` type="dt" sz="half" idx="10"`, date},
		{PlaceholderFooter, f.ShowFooter, "Footer Placeholder", ` type="ftr" sz="quarter" idx="11"`, plain(f.Footer)},
		{PlaceholderSlideNumber, f.ShowSlideNumber, "Slide Number Placeholder", ` type="sldNum" sz="quarter" idx="12"`,
			field("slidenum", strconv.Itoa(s.Index()+first))},
	} {
		sh := s.placeholderOf(one.typ)
		if !one.show {
			if sh != nil {
				if err := sh.node.Remove(); err != nil {
					return err
				}
			}
			continue
		}
		if sh == nil {
			attrs := one.attrs
			if l := s.Layout(); l != nil {
				if of := l.placeholderOf(one.typ); of != nil {
					attrs = phAttributes(of)
				}
			}
			id := s.nextShapeID()
			if _, err := s.addToTree(placeholderXML(id, one.name+" "+strconv.Itoa(int(id-1)), attrs, one.body)); err != nil {
				return err
			}
			continue
		}
		if sh.TextBody().Node.IsZero() {
			if _, err := s.p.appendTo(sh.node, "<p:txBody><a:bodyPr/><a:lstStyle/>"+one.body+"</p:txBody>"); err != nil {
				return err
			}
			continue
		}
		if sh.Text() == textOf(one.body) && (one.typ != PlaceholderDate || dateField(sh) == f.DateField) {
			continue
		}
		if err := s.p.replaceParagraphs(sh.TextBody().Node, one.body); err != nil {
			return err
		}
	}
	return nil
}

// replaceParagraphs puts one paragraph in the place of those of a text body.
// It keeps the paragraph properties of the first and the run properties of its
// first run or field.
func (p *Presentation) replaceParagraphs(body markup.Node, paragraph string) error {
	first := body.Child(nsA, "p")
	var pPr, rPr, end markup.Node = first.Child(nsA, "pPr"), markup.Node{}, first.Child(nsA, "endParaRPr")
	for run := range (drawing.Paragraph{Node: first}).Runs() {
		if rPr = run.Node.Child(nsA, "rPr"); !rPr.IsZero() {
			break
		}
	}
	n, err := p.appendTo(body, paragraph)
	if err != nil {
		return err
	}
	if !rPr.IsZero() {
		for c := range n.Elements() {
			if c.Is(nsA, "r") || c.Is(nsA, "fld") {
				if _, err := c.PrependXML(string(rPr.XML())); err != nil {
					return err
				}
			}
		}
	}
	if !pPr.IsZero() {
		if _, err := n.PrependXML(string(pPr.XML())); err != nil {
			return err
		}
	}
	if !end.IsZero() {
		if _, err := n.AppendXML(string(end.XML())); err != nil {
			return err
		}
	}
	for c := range body.Elements() {
		if c.Is(nsA, "p") && c != n {
			if err := c.Remove(); err != nil {
				return err
			}
		}
	}
	return nil
}

// textOf returns the text of a paragraph this package wrote.
func textOf(paragraph string) string {
	_, rest, ok := strings.Cut(paragraph, "<a:t>")
	if !ok {
		return ""
	}
	text, _, _ := strings.Cut(rest, "</a:t>")
	return strings.NewReplacer("&lt;", "<", "&gt;", ">", "&quot;", `"`, "&apos;", "'", "&amp;", "&").Replace(text)
}

// dateField returns the type of the date field of a placeholder, or "".
func dateField(sh *Shape) string {
	for n := range sh.TextBody().Node.Descendants() {
		if n.Is(nsA, "fld") && strings.HasPrefix(attr(n, "type"), "datetime") {
			return attr(n, "type")
		}
	}
	return ""
}
