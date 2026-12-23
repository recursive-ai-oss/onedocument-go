package document

// AddStyledParagraph appends a paragraph holding text, as
// [Story.AddParagraph] does, in the paragraph style with that id or name:
//
//	heading, err := body.AddStyledParagraph("Summary", "Heading 1")
//
// A built-in style the document lacks is added, as by [Styles.AddBuiltIn]. Any
// other name the document has no paragraph style for is an error matching
// [diag.ErrInvalid], and nothing is appended. An empty style names none, which
// gives the default paragraph style.
func (c container) AddStyledParagraph(text, style string) (Paragraph, error) {
	id := ""
	if style != "" {
		s, err := c.d.Styles().named(style, ParagraphStyle)
		if err != nil {
			return Paragraph{}, err
		}
		id = s.ID
	}
	p, err := c.AddParagraph(text)
	if err != nil || id == "" {
		return p, err
	}
	return p, p.SetStyle(id)
}
