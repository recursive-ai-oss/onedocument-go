package docbin

import (
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/oleps"
)

// Bookmarks and comment ranges.

// storyAt returns the part of the text that holds the position.
func (c *conversion) storyAt(cp int) StoryKind {
	for _, s := range c.f.stories {
		if cp >= s.Start && cp < s.End() {
			return s.Kind
		}
	}
	return StoryMain
}

func (c *conversion) mark(cp int, xml string) {
	c.markers[cp] = append(c.markers[cp], marker{xml: xml, story: c.storyAt(cp)})
}

// ranges reads the starts and ends of a kind of bookmark: the starts name their
// end by index (FBKF, 2.9.71).
func (c *conversion) ranges(starts, ends int, size int) (from, to []int, data [][]byte) {
	a, data := plc(c.region(starts, "the bookmark starts"), size)
	b, _ := plc(c.region(ends, "the bookmark ends"), 0)
	for i := range data {
		j := int(le.Uint16(data[i]))
		if j >= len(b) || a[i] < 0 || b[j] < a[i] || b[j] > len(c.f.text) {
			c.defect("doc.bookmark", diag.Dropped, "table", 0, "a bookmark has no sound range")
			from, to = append(from, -1), append(to, -1)
			continue
		}
		from, to = append(from, a[i]), append(to, b[j])
	}
	return from, to, data
}

func (c *conversion) readBookmarks() {
	if c.f.info.Legacy() {
		return
	}
	names, _ := sttb(c.region(pairBookmarkNames, "the bookmark names"))
	from, to, _ := c.ranges(pairBookmarkStarts, pairBookmarkEnds, 4)
	for i := range from {
		if from[i] < 0 || i >= len(names) {
			continue
		}
		c.nextID++
		id := itoa(c.nextID)
		c.mark(from[i], `<w:bookmarkStart w:id="`+id+`" w:name="`+escaped(names[i])+`"/>`)
		c.mark(to[i], `<w:bookmarkEnd w:id="`+id+`"/>`)
	}
}

// Notes and comments.

// noteStories returns the ranges of the stories of notes or comments.
func (c *conversion) noteStories(pair int, kind StoryKind, size int) [][2]int {
	if out, ok := c.stories[pair]; ok {
		return out
	}
	b := c.region(pair, "the "+kind.String()+" table")
	part := c.f.storyOf(kind)
	n := len(b)/(4+size) - 1
	if size == 0 {
		n = len(b)/4 - 1
	}
	var out [][2]int
	if len(b) < 4 {
		n = 0
	}
	last := 0 // no two stories may share text
	for i := range max(n, 0) {
		from, to := int(int32(le.Uint32(b[4*i:]))), int(int32(le.Uint32(b[4*i+4:])))
		if from < last || to < from || to > part.Length {
			out = append(out, [2]int{-1, -1})
			continue
		}
		last = to
		out = append(out, [2]int{part.Start + from, part.Start + to})
	}
	c.stories[pair] = out
	return out
}

func (c *conversion) writeNotes() error {
	if c.f.info.Legacy() {
		c.legacyParts()
		return nil
	}
	for _, x := range []struct {
		kind      string
		ref, text int
		story     StoryKind
		numbers   map[int]int
	}{
		{"footnote", pairFootnoteRef, pairFootnoteText, StoryFootnotes, c.footnotes},
		{"endnote", pairEndnoteRef, pairEndnoteText, StoryEndnotes, c.endnotes},
	} {
		cps, data := plc(c.region(x.ref, "the "+x.kind+" references"), 2)
		stories := c.noteStories(x.text, x.story, 0)
		if c.f.storyOf(x.story).Length == 0 {
			continue
		}
		p, _, err := c.part(c.main, "/word/"+x.kind+"s.xml", ctBase+x.kind+"s+xml", relBase+x.kind+"s")
		if err != nil {
			return err
		}
		w := c.writer(p, x.story)
		var b strings.Builder
		for i, sep := range []string{"separator", "continuationSeparator"} {
			b.WriteString("<w:" + x.kind + ` w:type="` + sep + `" w:id="` + itoa(i-1) + `"><w:p><w:pPr><w:spacing w:after="0" w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:` +
				sep + "/></w:r></w:p></w:" + x.kind + ">")
		}
		for i := range data {
			if i >= len(stories) || stories[i][0] < 0 || cps[i] < 0 || cps[i] >= c.f.storyOf(StoryMain).Length {
				c.defect("doc.notes", diag.Dropped, "table", 0, "a "+x.kind+" has no sound reference or text")
				continue
			}
			x.numbers[cps[i]] = i + 1
			if le.Uint16(data[i]) == 0 {
				c.customMarks[cps[i]] = true
			}
			blocks, err := w.blocks(stories[i][0], stories[i][1], nil)
			if err != nil {
				return err
			}
			if blocks == "" {
				blocks = "<w:p/>"
			}
			b.WriteString("<w:" + x.kind + ` w:id="` + itoa(i+1) + `">` + blocks + "</w:" + x.kind + ">")
		}
		if err := c.setXML(p, x.kind+"s", b.String()); err != nil {
			return err
		}
	}
	return c.writeComments()
}

func (c *conversion) writeComments() error {
	const atrd = 30 // ATRDPre10 (2.9.2)
	cps, data := plc(c.region(pairCommentRef, "the comment references"), atrd)
	if len(data) == 0 || c.f.storyOf(StoryComments).Length == 0 {
		return nil
	}
	stories := c.noteStories(pairCommentText, StoryComments, 0)
	var authors []string
	for b := c.region(pairCommentAuthors, "the comment authors"); len(b) >= 2; {
		n := min(2*int(le.Uint16(b)), len(b)-2)
		authors = append(authors, utf16String(b[2:2+n]))
		b = b[2+n:]
	}
	// The ranges of comments are bookmarks of their own, matched by a tag.
	ranged := map[uint32][2]int{}
	_, tags := sttb(c.region(pairCommentMarks, "the comment bookmarks"))
	from, to, _ := c.ranges(pairCommentStarts, pairCommentEnds, 4)
	for i := range min(len(tags), len(from)) {
		if len(tags[i]) >= 6 && from[i] >= 0 {
			ranged[le.Uint32(tags[i][2:])] = [2]int{from[i], to[i]}
		}
	}
	extra := c.region(pairCommentExtra, "the comment dates")
	p, _, err := c.part(c.main, "/word/comments.xml", ctBase+"comments+xml", relBase+"comments")
	if err != nil {
		return err
	}
	w := c.writer(p, StoryComments)
	var b strings.Builder
	for i, d := range data {
		if i >= len(stories) || stories[i][0] < 0 || cps[i] < 0 || cps[i] >= c.f.storyOf(StoryMain).Length {
			c.defect("doc.comments", diag.Dropped, "table", 0, "a comment has no sound reference or text")
			continue
		}
		c.comments[cps[i]] = i
		if r, ok := ranged[le.Uint32(d[26:])]; ok && le.Uint32(d[26:]) != 0xFFFFFFFF {
			id := itoa(i)
			c.mark(r[0], `<w:commentRangeStart w:id="`+id+`"/>`)
			c.mark(r[1], `<w:commentRangeEnd w:id="`+id+`"/>`)
		}
		author, initials := "Unknown", utf16String(d[2:2+2*min(int(le.Uint16(d)), 9)])
		if a := int(le.Uint16(d[20:])); a < len(authors) {
			author = authors[a]
		}
		b.WriteString(`<w:comment w:id="` + itoa(i) + `" w:author="` + escaped(author) + `"`)
		if len(extra) >= 18*(i+1) {
			if date := dateTime(le.Uint32(extra[18*i:])); date != "" {
				b.WriteString(` w:date="` + date + `"`)
			}
		}
		blocks, err := w.blocks(stories[i][0], stories[i][1], nil)
		if err != nil {
			return err
		}
		if blocks == "" {
			blocks = "<w:p/>"
		}
		b.WriteString(` w:initials="` + escaped(initials) + `">` + blocks + "</w:comment>")
	}
	return c.setXML(p, "comments", b.String())
}

// legacyParts reports the parts of a Word 6 or 95 file beyond its main text,
// which are appended to it since nothing says how they are divided.
func (c *conversion) legacyParts() {
	for _, s := range c.f.stories[1:] {
		if s.Length > 0 {
			c.lose("doc.legacy-parts", diag.Approximated, "notes, headers and text boxes of Word 6 and 95 files are appended to the body")
			return
		}
	}
}

// The body, its sections and their headers.

// headerKinds are the six stories each section has in the header document
// (2.3.3), in order.
var headerKinds = [6]struct{ element, kind string }{{"header", "even"}, {"header", "default"}, {"footer", "even"},
	{"footer", "default"}, {"header", "first"}, {"footer", "first"}}

// references writes the headers and footers of a section and returns the
// elements that name them.
func (c *conversion) headerReferences(section int) (string, error) {
	if c.f.info.Legacy() {
		return "", nil
	}
	stories := c.noteStories(pairHeaders, StoryHeaders, 0)
	var headers, footers strings.Builder
	for k, x := range headerKinds {
		i := 6 + 6*section + k
		if i >= len(stories) || stories[i][1] <= stories[i][0] || stories[i][0] < 0 {
			continue
		}
		c.drawingID++
		kind := x.element
		p, id, err := c.part(c.main, "/word/"+kind+itoa(6*section+k+1)+".xml", ctBase+kind+"+xml", relBase+kind)
		if err != nil {
			return "", err
		}
		// The last mark only guards the story from the next one.
		blocks, err := c.writer(p, StoryHeaders).blocks(stories[i][0], stories[i][1]-1, nil)
		if err != nil {
			return "", err
		}
		if blocks == "" || strings.HasSuffix(blocks, "</w:tbl>") {
			blocks += "<w:p/>"
		}
		element := "hdr"
		out := &headers
		if kind == "footer" {
			element, out = "ftr", &footers
		}
		if err := c.setXML(p, element, blocks); err != nil {
			return "", err
		}
		out.WriteString("<w:" + kind + `Reference w:type="` + x.kind + `" r:id="` + id + `"/>`)
	}
	return headers.String() + footers.String(), nil
}

// sectPr writes the properties of a section.
func (c *conversion) sectPr(i int) (string, error) {
	p := newSectionProps()
	if i < len(c.f.sections) {
		list := c.f.sections[i].Modifiers
		if err := c.f.spend(&c.work, list); err != nil {
			return "", err
		}
		for _, s := range list {
			if !p.apply(s) {
				c.unmapped(s)
			}
		}
	}
	refs, err := c.headerReferences(i)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("<w:sectPr>" + refs)
	for _, x := range []struct {
		name string
		set  xset
	}{{"footnotePr", p.footnotes}, {"endnotePr", p.endnotes}} {
		b.WriteString(x.set.wrap(x.name, order("pos numFmt numStart numRestart")))
	}
	if i > 0 || p.breakKind != 2 {
		if p.breakKind != 2 && p.breakKind < 5 {
			p.set.val("type", []string{"continuous", "nextColumn", "nextPage", "evenPage", "oddPage"}[p.breakKind])
		}
	}
	size := p.set.el("pgSz")
	size.attr("w", itoa(p.width)).attr("h", itoa(p.height))
	p.set.reset("pgMar").attr("top", itoa(p.top)).attr("right", itoa(p.right)).attr("bottom", itoa(p.bottom)).
		attr("left", itoa(p.left)).attr("header", itoa(p.header)).attr("footer", itoa(p.footer)).attr("gutter", itoa(p.gutter))
	if !p.borders.empty() {
		var x strings.Builder
		p.borders.write(&x, order("top left bottom right"))
		e := p.set.reset("pgBorders")
		e.inner = x.String()
		if v := p.borderFlags; v != 0 {
			e.attr("zOrder", []string{"front", "back", "front", "front"}[v>>3&3])
			e.attr("display", []string{"allPages", "firstPage", "notFirstPage", "allPages"}[v&3])
			e.attr("offsetFrom", []string{"text", "page"}[min(v>>5&7, 1)])
		}
	}
	if e := p.lines.m["lnNumType"]; e != nil && slicesContainsAttr(e, "countBy") {
		*p.set.reset("lnNumType") = *e
	}
	if p.restart {
		p.page.el("pgNumType").attr("start", itoa(int(p.pageStart)))
	}
	if e := p.page.m["pgNumType"]; e != nil {
		*p.set.reset("pgNumType") = *e
	}
	cols := p.set.el("cols")
	cols.attr("space", itoa(max(p.space, 0)))
	if p.columns > 1 {
		cols.attr("num", itoa(p.columns))
		if !p.even && len(p.widths) > 0 {
			cols.attr("equalWidth", "0")
			var x strings.Builder
			for k := range p.columns {
				x.WriteString(`<w:col w:w="` + itoa(p.widths[k]) + `"`)
				if k < p.columns-1 {
					gap, ok := p.gaps[k]
					if !ok {
						gap = p.space
					}
					x.WriteString(` w:space="` + itoa(max(gap, 0)) + `"`)
				}
				x.WriteString("/>")
			}
			cols.inner = x.String()
		}
	}
	if p.title {
		p.set.reset("titlePg")
	}
	if e := p.grid.m["docGrid"]; e != nil {
		*p.set.reset("docGrid") = *e
	}
	p.set.write(&b, order(`type pgSz pgMar paperSrc pgBorders lnNumType pgNumType cols formProt vAlign titlePg
		textDirection bidi rtlGutter docGrid`))
	b.WriteString("</w:sectPr>")
	return b.String(), nil
}

func slicesContainsAttr(e *xel, name string) bool {
	for i := 0; i < len(e.attrs); i += 2 {
		if e.attrs[i] == name {
			return true
		}
	}
	return false
}

func (c *conversion) writeBody() error {
	main := c.f.storyOf(StoryMain)
	ends := map[int]int{}
	for i, s := range c.f.sections {
		if i+1 < len(c.f.sections) {
			ends[s.End] = i
		}
	}
	w := c.writer(c.main, StoryMain)
	body, err := w.blocks(main.Start, main.End(), ends)
	if err != nil {
		return err
	}
	if c.f.info.Legacy() {
		for _, s := range c.f.stories[1:] {
			if s.Length == 0 {
				continue
			}
			more, err := c.writer(c.main, s.Kind).blocks(s.Start, s.End(), nil)
			if err != nil {
				return err
			}
			body += more
		}
	}
	boxes, err := c.strayBoxes(w)
	if err != nil {
		return err
	}
	body += boxes
	last, err := c.sectPr(len(c.f.sections) - 1)
	if err != nil {
		return err
	}
	stray, err := c.strayParts()
	if err != nil {
		return err
	}
	body += stray
	if body == "" || strings.HasSuffix(body, "</w:tbl>") {
		body += "<w:p/>"
	}
	return c.setXML(c.main, "document", "<w:body>"+body+last+"</w:body>")
}

// strayParts returns the text of notes, comments and headers that nothing
// places, so that none of it is lost, and reports custom note separators.
func (c *conversion) strayParts() (string, error) {
	if c.f.info.Legacy() {
		return "", nil
	}
	for i, s := range c.noteStories(pairHeaders, StoryHeaders, 0) {
		if i < 6 && s[0] >= 0 && strings.Trim(c.f.Text(s[0], s[1]), "\r\x03\x04") != "" {
			c.lose("doc.separators", diag.Omitted, "custom separators of footnotes and endnotes are replaced by the usual ones")
		}
	}
	var b strings.Builder
	for _, x := range []struct {
		kind   StoryKind
		placed bool
	}{{StoryFootnotes, len(c.footnotes) > 0}, {StoryEndnotes, len(c.endnotes) > 0}, {StoryComments, len(c.comments) > 0},
		{StoryHeaders, len(c.stories[pairHeaders]) > 0}} {
		s := c.f.storyOf(x.kind)
		if x.placed || strings.Trim(c.f.Text(s.Start, s.End()), "\r\x02\x05") == "" {
			continue
		}
		w := c.writer(c.main, x.kind)
		w.box = true
		blocks, err := w.blocks(s.Start, s.End(), nil)
		if err != nil {
			return "", err
		}
		c.defect("doc.stray-text", diag.Repaired, "table", 0, "the text of the "+x.kind.String()+" cannot be placed; it follows the body")
		b.WriteString(blocks)
	}
	return b.String(), nil
}

// Document properties.

var summaryFields = map[uint32]docprops.Field{2: docprops.Title, 3: docprops.Subject, 4: docprops.Creator,
	5: docprops.Keywords, 6: docprops.Description, 8: docprops.LastModifiedBy, 9: docprops.Revision,
	0x0A: docprops.TotalTime, 0x0B: docprops.LastPrinted, 0x0C: docprops.Created, 0x0D: docprops.Modified,
	0x0E: docprops.Pages, 0x0F: docprops.Words, 0x10: docprops.Characters, 0x12: docprops.Application}

var documentFields = map[uint32]docprops.Field{2: docprops.Category, 3: docprops.PresentationFormat, 5: docprops.Lines,
	6: docprops.Paragraphs, 0x0E: docprops.Manager, 0x0F: docprops.Company, 0x11: docprops.CharactersWithSpaces,
	0x1A: docprops.ContentType, 0x1B: docprops.ContentStatus, 0x1C: docprops.Language, 0x1D: docprops.Version}

// writeProperties carries the properties of the summary streams ([MS-OSHARED]
// 2.3.3) into the document's.
func (c *conversion) writeProperties(d *document.Document) error {
	var target *docprops.Properties
	lost := func() {
		c.lose("doc.properties", diag.Omitted, "document properties with no counterpart are left out")
	}
	for _, name := range []string{"\x05SummaryInformation", "\x05DocumentSummaryInformation"} {
		data, ok := c.f.summaries[name]
		if !ok {
			if c.f.encrypted {
				if e, found := c.f.cfb.Stat(name); !found || e.Storage {
					continue
				}
			}
			var err error
			if data, err = c.f.stream(name); err != nil {
				continue
			}
		}
		sets, ok := oleps.Read(data)
		if !ok && !c.f.encrypted {
			c.defect("doc.properties", diag.Dropped, name[1:], 0, "a property set is damaged")
		}
		for _, set := range sets {
			fields := map[uint32]docprops.Field(nil)
			switch set.FMTID {
			case oleps.SummaryInformation:
				fields = summaryFields
			case oleps.DocSummaryInformation:
				fields = documentFields
			}
			for _, p := range set.Properties {
				if p.Value == nil || p.Value == "" {
					continue
				}
				if target == nil {
					var err error
					if target, err = d.Properties(); err != nil {
						return err
					}
				}
				var err error
				switch {
				case set.FMTID == oleps.UserDefined:
					if p.Name == "" {
						lost()
						continue
					}
					err = target.SetCustom(p.Name, p.Value)
				case fields[p.ID] != 0:
					err = setField(target, fields[p.ID], p.Value)
				default:
					// Counts and flags Office keeps for itself go unnoticed.
					switch {
					case set.FMTID == oleps.SummaryInformation && (p.ID == 7 || p.ID == 0x11):
						lost()
					}
					continue
				}
				if err != nil {
					lost()
				}
			}
		}
	}
	return nil
}

func setField(p *docprops.Properties, field docprops.Field, value any) error {
	switch v := value.(type) {
	case string:
		return p.Set(field, v)
	case int64:
		return p.Set(field, itoa(int(v)))
	case bool, float64:
		return nil
	default:
		return setTime(p, field, value)
	}
}
