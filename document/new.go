package document

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/opc"
)

const newBody = `<w:body><w:sectPr><w:pgSz w:w="12240" w:h="15840"/>` +
	`<w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440" w:header="720" w:footer="720" w:gutter="0"/>` +
	`<w:cols w:space="720"/></w:sectPr></w:body>`

const newStyles = `<w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:asciiTheme="minorHAnsi" w:eastAsiaTheme="minorHAnsi" w:hAnsiTheme="minorHAnsi" w:cstheme="minorBidi"/>` +
	`<w:sz w:val="22"/><w:szCs w:val="22"/><w:lang w:val="en-US" w:eastAsia="en-US" w:bidi="ar-SA"/></w:rPr></w:rPrDefault>` +
	`<w:pPrDefault><w:pPr><w:spacing w:after="160" w:line="259" w:lineRule="auto"/></w:pPr></w:pPrDefault></w:docDefaults>` +
	`<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/><w:qFormat/></w:style>` +
	`<w:style w:type="character" w:default="1" w:styleId="DefaultParagraphFont"><w:name w:val="Default Paragraph Font"/><w:uiPriority w:val="1"/><w:semiHidden/><w:unhideWhenUsed/></w:style>` +
	`<w:style w:type="table" w:default="1" w:styleId="TableNormal"><w:name w:val="Normal Table"/><w:uiPriority w:val="99"/><w:semiHidden/><w:unhideWhenUsed/>` +
	`<w:tblPr><w:tblInd w:w="0" w:type="dxa"/><w:tblCellMar><w:top w:w="0" w:type="dxa"/><w:left w:w="108" w:type="dxa"/><w:bottom w:w="0" w:type="dxa"/><w:right w:w="108" w:type="dxa"/></w:tblCellMar></w:tblPr></w:style>` +
	`<w:style w:type="numbering" w:default="1" w:styleId="NoList"><w:name w:val="No List"/><w:uiPriority w:val="99"/><w:semiHidden/><w:unhideWhenUsed/></w:style>`

const newSettings = `<w:defaultTabStop w:val="720"/><w:characterSpacingControl w:val="doNotCompress"/>` +
	`<w:compat><w:compatSetting w:name="compatibilityMode" w:uri="http://schemas.microsoft.com/office/word" w:val="15"/></w:compat>`

// New returns a document with an empty body on a US Letter page, the default
// styles (the theme's Calibri, 11 point), a theme and the settings of a current
// Word document. The body holds no paragraph, so the first [Story.AddParagraph]
// writes the first line; a document saved or laid out as it is has one empty
// page. Built-in styles are added when they are first named, as by
// [Story.AddStyledParagraph], or with [Styles.AddBuiltIn].
func New(opts ...Option) *Document {
	c := newConfig(opts)
	pkg := opc.New(opc.WithLimits(c.lim))
	const name = "/word/document.xml"
	// The names are fixed and valid, so adding the parts cannot fail.
	main, err := pkg.Add(name, ctBase+"document.main+xml",
		[]byte(xmlHeader+"<w:document"+rootNamespaces+">"+newBody+"</w:document>"))
	if err != nil {
		panic("document: " + err.Error())
	}
	pkg.Relationships().Add(relBase+"officeDocument", main)
	d, err := fromPackage(pkg, c)
	if err != nil {
		panic("document: " + err.Error())
	}
	for _, x := range []struct{ kind, inner string }{{"styles", newStyles}, {"settings", newSettings}} {
		if _, _, err := d.addPart(x.kind, x.inner, false); err != nil {
			panic("document: " + err.Error())
		}
	}
	theme, err := pkg.Add("/word/theme/theme1.xml", drawing.ThemeContentType, drawing.DefaultTheme())
	if err != nil {
		panic("document: " + err.Error())
	}
	rels, err := main.Relationships()
	if err != nil {
		panic("document: " + err.Error())
	}
	rels.Add(drawing.ThemeRelationshipType, theme)
	return d
}

type builtIn struct {
	id, name  string
	typ       StyleType
	para, run string // XML with the prefix w
}

func builtInStyle(name string) (builtIn, bool) {
	lower := strings.ToLower(name)
	lower = strings.Replace(lower, "heading", "heading ", 1)
	lower = strings.Join(strings.Fields(lower), " ")
	if n, ok := strings.CutPrefix(lower, "heading "); ok && len(n) == 1 && n[0] >= '1' && n[0] <= '9' {
		level := int(n[0] - '1')
		size := []int{32, 26, 24, 22, 22, 22, 22, 21, 21}[level]
		run := `<w:b/><w:bCs/>`
		if level > 2 {
			run += `<w:i/><w:iCs/>`
		}
		if level < 3 {
			run += `<w:color w:val="2F5496"/>`
		}
		run += `<w:sz w:val="` + itoa(size) + `"/><w:szCs w:val="` + itoa(size) + `"/>`
		before := "40"
		if level == 0 {
			before = "240"
		}
		return builtIn{id: "Heading" + n, name: "heading " + n, typ: ParagraphStyle, run: run,
			para: `<w:keepNext/><w:keepLines/><w:spacing w:before="` + before + `" w:after="0"/><w:outlineLvl w:val="` + itoa(level) + `"/>`}, true
	}
	if n, ok := strings.CutPrefix(lower, "toc"); ok && len(strings.TrimSpace(n)) == 1 && strings.TrimSpace(n) >= "1" && strings.TrimSpace(n) <= "9" {
		n = strings.TrimSpace(n)
		indent := itoa(int(n[0]-'1') * 220)
		return builtIn{id: "TOC" + n, name: "toc " + n, typ: ParagraphStyle, para: `<w:spacing w:after="100"/><w:ind w:left="` + indent + `"/>`}, true
	}
	if n, ok := strings.CutPrefix(lower, "index "); ok && len(n) == 1 && n[0] >= '1' && n[0] <= '9' {
		indent := itoa(int(n[0]-'0') * 220)
		return builtIn{id: "Index" + n, name: "index " + n, typ: ParagraphStyle, para: `<w:spacing w:after="0" w:line="240" w:lineRule="auto"/><w:ind w:left="` + indent + `" w:hanging="220"/>`}, true
	}
	for _, b := range []builtIn{
		{id: "IndexHeading", name: "index heading", typ: ParagraphStyle, para: `<w:keepNext/><w:spacing w:before="240" w:after="120"/>`, run: `<w:b/><w:bCs/>`},
		{id: "TableofAuthorities", name: "table of authorities", typ: ParagraphStyle, para: `<w:spacing w:after="0"/><w:ind w:left="220" w:hanging="220"/>`},
		{id: "TOAHeading", name: "toa heading", typ: ParagraphStyle, para: `<w:keepNext/><w:spacing w:before="120"/>`, run: `<w:b/><w:bCs/>`},
		{id: "Title", name: "Title", typ: ParagraphStyle, para: `<w:spacing w:after="0" w:line="240" w:lineRule="auto"/><w:contextualSpacing/>`,
			run: `<w:spacing w:val="-10"/><w:kern w:val="28"/><w:sz w:val="56"/><w:szCs w:val="56"/>`},
		{id: "Subtitle", name: "Subtitle", typ: ParagraphStyle, run: `<w:color w:val="5A5A5A"/><w:spacing w:val="15"/>`},
		{id: "Caption", name: "caption", typ: ParagraphStyle, para: `<w:spacing w:after="200" w:line="240" w:lineRule="auto"/>`,
			run: `<w:i/><w:iCs/><w:color w:val="44546A"/><w:sz w:val="18"/><w:szCs w:val="18"/>`},
		{id: "ListParagraph", name: "List Paragraph", typ: ParagraphStyle, para: `<w:ind w:left="720"/><w:contextualSpacing/>`},
		{id: "Quote", name: "Quote", typ: ParagraphStyle, para: `<w:spacing w:before="200"/><w:ind w:left="864" w:right="864"/><w:jc w:val="center"/>`,
			run: `<w:i/><w:iCs/><w:color w:val="404040"/>`},
		{id: "Header", name: "header", typ: ParagraphStyle, para: `<w:tabs><w:tab w:val="center" w:pos="4680"/><w:tab w:val="right" w:pos="9360"/></w:tabs><w:spacing w:after="0" w:line="240" w:lineRule="auto"/>`},
		{id: "Footer", name: "footer", typ: ParagraphStyle, para: `<w:tabs><w:tab w:val="center" w:pos="4680"/><w:tab w:val="right" w:pos="9360"/></w:tabs><w:spacing w:after="0" w:line="240" w:lineRule="auto"/>`},
		{id: "Hyperlink", name: "Hyperlink", typ: CharacterStyle, run: `<w:color w:val="0563C1"/><w:u w:val="single"/>`},
		{id: "FootnoteText", name: "footnote text", typ: ParagraphStyle, para: `<w:spacing w:after="0" w:line="240" w:lineRule="auto"/>`, run: `<w:sz w:val="20"/><w:szCs w:val="20"/>`},
		{id: "FootnoteReference", name: "footnote reference", typ: CharacterStyle, run: `<w:vertAlign w:val="superscript"/>`},
		{id: "EndnoteText", name: "endnote text", typ: ParagraphStyle, para: `<w:spacing w:after="0" w:line="240" w:lineRule="auto"/>`, run: `<w:sz w:val="20"/><w:szCs w:val="20"/>`},
		{id: "EndnoteReference", name: "endnote reference", typ: CharacterStyle, run: `<w:vertAlign w:val="superscript"/>`},
		{id: "CommentText", name: "annotation text", typ: ParagraphStyle, para: `<w:spacing w:line="240" w:lineRule="auto"/>`, run: `<w:sz w:val="20"/><w:szCs w:val="20"/>`},
		{id: "CommentReference", name: "annotation reference", typ: CharacterStyle, run: `<w:sz w:val="16"/><w:szCs w:val="16"/>`},
		{id: "TableGrid", name: "Table Grid", typ: TableStyle, para: `<w:spacing w:after="0" w:line="240" w:lineRule="auto"/>`},
	} {
		if strings.EqualFold(b.name, name) || strings.EqualFold(b.id, name) {
			return b, true
		}
	}
	return builtIn{}, false
}

// named is the style of the type with that id or name, added first if the
// document lacks it and it is one of the built-in styles.
func (s Styles) named(idOrName string, t StyleType) (Style, error) {
	if st, ok := s.find(idOrName, t); ok {
		return st, nil
	}
	if b, ok := builtInStyle(idOrName); ok && b.typ == t {
		return s.AddBuiltIn(idOrName)
	}
	kind := "paragraph"
	switch t {
	case CharacterStyle:
		kind = "character"
	case TableStyle:
		kind = "table"
	}
	return Style{}, invalid("docx.style-not-found", "the document has no "+kind+" style "+strconv.Quote(idOrName)+
		" and no built-in one has that name; Styles.Add defines one")
}

// AddBuiltIn returns the style of that name, adding one of Word's built-in
// styles if the document lacks it: "Heading 1" to "Heading 9", "Title",
// "Subtitle", "Caption", "List Paragraph", "Quote", "Header", "Footer",
// "Hyperlink", "Table Grid", "toc 1" to "toc 9", "index 1" to "index 9",
// "index heading", "table of authorities", "toa heading", and the "footnote", "endnote" and "annotation"
// pairs of "text" and "reference" styles. The definitions are plain: they use no theme.
func (s Styles) AddBuiltIn(name string) (Style, error) {
	b, known := builtInStyle(name)
	if !known {
		return Style{}, invalid("docx.style-not-found", "not a built-in style that can be added: "+name)
	}
	for _, want := range []string{b.id, b.name} {
		if st, ok := s.find(want, b.typ); ok {
			return st, nil
		}
	}
	if _, taken := s.ByID(b.id); taken {
		return Style{}, invalid("docx.style-exists", "the id "+b.id+" belongs to another style")
	}
	def := StyleDefinition{ID: b.id, Name: b.name, Type: b.typ}
	if b.typ == ParagraphStyle {
		if n, ok := s.Default(ParagraphStyle); ok {
			def.BasedOn, def.Next = n.ID, n.ID
		}
	} else if n, ok := s.Default(b.typ); ok {
		def.BasedOn = n.ID
	}
	st, err := s.Add(def)
	if err != nil {
		return st, err
	}
	t := writer(st.node)
	prefixed := func(x string) string {
		return strings.ReplaceAll(strings.ReplaceAll(x, "<w:", "<"+t.p+":"), " w:", " "+t.p+":")
	}
	for _, x := range []struct{ local, inner string }{{"pPr", b.para}, {"rPr", b.run}} {
		if x.inner == "" {
			continue
		}
		if _, err := insertOrdered(st.node, stylesOrder, x.local, t.el(x.local, prefixed(x.inner))); err != nil {
			return st, err
		}
	}
	if b.typ == TableStyle {
		edge := Set(Border{Style: "single", Width: 4, Color: RGBColor(Auto)})
		var borders strings.Builder
		for _, n := range tableBorderNames {
			borders.WriteString(t.border(n, edge.Value))
		}
		if _, err := insertOrdered(st.node, stylesOrder, "tblPr", t.el("tblPr", t.el("tblBorders", borders.String()))); err != nil {
			return st, err
		}
	}
	return st, nil
}
