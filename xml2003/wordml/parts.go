package wordml

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/xml2003/internal/common"
)

// sectionProperties writes a w:sectPr, and the headers and footers inside it
// as parts of their own.
func (w *writer) sectionProperties(n markup.Node) string {
	var b strings.Builder
	var seen [2]map[string]bool
	seen[0], seen[1] = map[string]bool{}, map[string]bool{}
	for e := range n.Elements() {
		footer := 0
		switch {
		case e.Is(Namespace, "hdr"):
		case e.Is(Namespace, "ftr"):
			footer = 1
		default:
			continue
		}
		written, _ := e.Attr(Namespace, "type")
		kind, ok := map[string]string{"odd": "default", "even": "even", "first": "first", "": "default"}[written]
		if !ok || seen[footer][kind] {
			w.c.Repaired(e, "header-type", "a header or footer of an unknown or repeated kind is left out")
			continue
		}
		seen[footer][kind] = true
		tag, rel := "hdr", "header"
		w.headers++
		if footer == 1 {
			tag, rel = "ftr", "footer"
		}
		name := rel + strconv.Itoa(w.headers) + ".xml"
		current := w.part
		p := &part{name: "/word/" + name, contentType: mimeW + rel + "+xml"}
		w.part = p
		s := &story{w: w}
		s.blocks(e, nil)
		if !s.endsInParagraph {
			s.b.WriteString("<w:p/>")
		}
		w.part = current
		w.add(*p, tag, s.b.String())
		b.WriteString("<w:" + rel + `Reference w:type="` + kind + `" r:id="` + w.main.relate(rel, name, false) + `"/>`)
	}
	_, formatting := w.annotations(n)
	w.properties(&b, n, sectionTable)
	b.WriteString(w.formattingChange(formatting, "sectPrChange", "sectPr", func(old markup.Node) string {
		var o strings.Builder
		w.properties(&o, old, sectionTable)
		return "<w:sectPr>" + o.String() + "</w:sectPr>"
	}))
	return "<w:sectPr>" + b.String() + "</w:sectPr>"
}

// wrapped is a row or a cell with the tracked changes around it.
type wrapped struct {
	n    markup.Node
	revs []*revision
}

// collect gathers the elements named local below n, looking through the
// wrappers that may stand around them.
func (w *writer) collect(out []wrapped, n markup.Node, local string, revs []*revision, other func(markup.Node) bool) []wrapped {
	for e := range n.Elements() {
		switch e.NamespaceURI() {
		case Namespace:
			switch {
			case e.LocalName() == local:
				out = append(out, wrapped{e, revs})
			case !other(e):
				w.c.Unmapped(e)
			}
		case nsAux:
		case nsAML:
			content := e.Child(nsAML, "content")
			switch annotationType(e) {
			case "Word.Insertion", "Word.Deletion":
				out = w.collect(out, content, local, append(revs[:len(revs):len(revs)], revisionOf(e)), other)
			default:
				w.c.Omit(e, "unmapped", "annotations between rows and cells are left out")
			}
		case nsVML, common.NSOffice, nsVWord:
			w.c.Unmapped(e)
		default:
			w.custom(e)
			out = w.collect(out, e, local, revs, other)
		}
	}
	return out
}

// maxColumns bounds the columns of a grid that is made up for a table without
// one.
const maxColumns = 1000

func (w *writer) table(b *strings.Builder, n markup.Node, revs []*revision) {
	rows := w.collect(nil, n, "tr", revs, func(e markup.Node) bool {
		return e.LocalName() == "tblPr" || e.LocalName() == "tblGrid" || e.LocalName() == "proofErr"
	})
	if len(rows) == 0 {
		w.c.Repaired(n, "empty-table", "a table without rows is left out")
		return
	}
	tblPr := n.Child(Namespace, "tblPr")
	b.WriteString("<w:tbl><w:tblPr>")
	_, formatting := w.annotations(tblPr)
	w.properties(b, tblPr, tableTable)
	b.WriteString(w.formattingChange(formatting, "tblPrChange", "tblPr", func(old markup.Node) string {
		var o strings.Builder
		w.properties(&o, old, tableTable)
		return "<w:tblPr>" + o.String() + "</w:tblPr>"
	}))
	b.WriteString("</w:tblPr><w:tblGrid>")

	cells := make([][]wrapped, len(rows))
	columns := 0
	for i, row := range rows {
		cells[i] = w.collect(nil, row.n, "tc", row.revs, func(e markup.Node) bool {
			return e.LocalName() == "trPr" || e.LocalName() == "tblPrEx" || e.LocalName() == "proofErr"
		})
		span := 0
		for _, c := range cells[i] {
			g := 1
			if v, ok := c.n.Child(Namespace, "tcPr").Child(Namespace, "gridSpan").Attr(Namespace, "val"); ok {
				if x, _, ok := common.Int(v); ok && x > 1 {
					g = int(min(x, maxColumns))
				}
			}
			span += g
		}
		columns = max(columns, min(span, maxColumns))
	}

	grid := 0
	for c := range n.Child(Namespace, "tblGrid").Elements() {
		if !c.Is(Namespace, "gridCol") {
			continue
		}
		var at strings.Builder
		w.attributes(&at, c, attrs("w/u"))
		b.WriteString("<w:gridCol" + at.String() + "/>")
		grid++
	}
	if grid == 0 {
		w.c.Repaired(n, "no-grid", "a table has no grid; one is made from its cells")
		for range columns {
			b.WriteString(`<w:gridCol w:w="` + strconv.Itoa(9360/columns) + `"/>`)
		}
	}
	b.WriteString("</w:tblGrid>")

	for i, row := range rows {
		if len(cells[i]) == 0 {
			w.c.Repaired(row.n, "empty-row", "a row without cells is left out")
			continue
		}
		b.WriteString("<w:tr>")
		if ex := row.n.Child(Namespace, "tblPrEx"); !ex.IsZero() {
			w.wrap(b, "w:tblPrEx", func(b *strings.Builder) { w.properties(b, ex, tableTable) })
		}
		trPr := row.n.Child(Namespace, "trPr")
		marks, formatting := w.annotations(trPr)
		w.wrap(b, "w:trPr", func(b *strings.Builder) {
			w.properties(b, trPr, rowTable)
			b.WriteString(w.marks(row.n, append(row.revs[:len(row.revs):len(row.revs)], marks...)))
			b.WriteString(w.formattingChange(formatting, "trPrChange", "trPr", func(old markup.Node) string {
				var o strings.Builder
				w.properties(&o, old, rowTable)
				return "<w:trPr>" + o.String() + "</w:trPr>"
			}))
		})
		for _, c := range cells[i] {
			w.cell(b, c)
		}
		b.WriteString("</w:tr>")
	}
	b.WriteString("</w:tbl>")
}

func (w *writer) cell(b *strings.Builder, c wrapped) {
	b.WriteString("<w:tc>")
	tcPr := c.n.Child(Namespace, "tcPr")
	marks, formatting := w.annotations(tcPr)
	w.wrap(b, "w:tcPr", func(b *strings.Builder) {
		w.properties(b, tcPr, cellTable)
		for _, m := range marks {
			tag := "cellIns"
			if m.deletion {
				tag = "cellDel"
			}
			b.WriteString("<w:" + tag + w.change(tcPr, m.author, m.date) + "/>")
		}
		b.WriteString(w.formattingChange(formatting, "tcPrChange", "tcPr", func(old markup.Node) string {
			var o strings.Builder
			w.properties(&o, old, cellTable)
			return "<w:tcPr>" + o.String() + "</w:tcPr>"
		}))
	})
	s := &story{w: w}
	// The properties are no content; blocks reports what it does not know.
	for e := range c.n.Elements() {
		if !e.Is(Namespace, "tcPr") {
			s.block(e, c.revs)
		}
	}
	b.WriteString(s.b.String())
	if !s.endsInParagraph || s.section != "" {
		b.WriteString("<w:p/>")
	}
	b.WriteString("</w:tc>")
}

var settingsTable []elemSpec

func init() {
	separators := func(tag string) elemSpec {
		return nested(tag, children("w:"+tag, []elemSpec{
			choice("pos", "page-bottom beneath-text sect-end doc-end"),
			func() elemSpec {
				e := valued("numFmt", "s")
				e.attrs[0].kind, e.attrs[0].enum = kEnum, numberFormatEnum
				return e
			}(),
			valued("numStart", "u"),
			choice("numRestart", "continuous each-sect each-page"),
			// The separators are written anew, so theirs are not carried.
			nested("footnote", func(*writer, *strings.Builder, markup.Node) {}),
			nested("endnote", func(*writer, *strings.Builder, markup.Node) {}),
		}))
	}
	zoom := el("zoom", "percent/u")
	zoom.required = "percent"
	protection := el("documentProtection", "edit/s enforcement/o formatting/o")
	protection.attrs[0].kind, protection.attrs[0].enum = kEnum,
		enum("none read-only comments tracked-changes=trackedChanges forms")
	protection.special = func(w *writer, b *strings.Builder, n markup.Node) {
		if _, ok := n.Attr(Namespace, "unprotectPassword"); ok {
			w.c.Omit(n, "settings", "the password of the editing protection is not carried over")
		}
		var at strings.Builder
		w.attributes(&at, n, protection.attrs)
		b.WriteString("<w:documentProtection" + at.String() + "/>")
	}
	spacing := choice("characterSpacingControl",
		"DontCompress=doNotCompress CompressPunctuation=compressPunctuation "+
			"CompressPunctuationAndJapaneseKana=compressPunctuationAndJapaneseKana")
	settingsTable = []elemSpec{
		zoom, toggle("removePersonalInformation"), toggle("displayBackgroundShape"), toggle("mirrorMargins"),
		toggle("alignBordersAndEdges"), toggle("bordersDontSurroundHeader:bordersDoNotSurroundHeader"),
		toggle("bordersDontSurroundFooter:bordersDoNotSurroundFooter"), toggle("gutterAtTop"),
		toggle("trackRevisions"), protection, valued("defaultTabStop", "u"), toggle("autoHyphenation"),
		valued("consecutiveHyphenLimit", "u"), valued("hyphenationZone", "u"), toggle("doNotHyphenateCaps"),
		valued("defaultTableStyle", "s"), toggle("evenAndOddHeaders"), toggle("noPunctuationKerning"), spacing,
		separators("footnotePr"), separators("endnotePr"),
	}
}

// viewSettings are the settings of docPr that describe the editing session or
// how the file itself is checked, not the document.
var viewSettings = map[string]bool{"view": true, "proofState": true, "validateAgainstSchema": true,
	"saveInvalidXML": true, "ignoreMixedContent": true, "alwaysShowPlaceholderText": true,
	"doNotUnderlineInvalidXML": true, "showXMLTags": true, "alwaysMergeEmptyNamespace": true,
	"saveSmartTagsAsXML": true, "punctuationKerning": true, "optimizeForBrowser": true,
	"allowPNG": true, "doNotSaveAsSingleFile": true, "stylePaneFormatFilter": true, "revisionView": true,
	"formsDesign": true, "hideSpellingErrors": true, "hideGrammaticalErrors": true, "proofErr": true,
	"doNotShadeFormData": true, "documentType": true}

func (w *writer) settings(main *part, docPr markup.Node) {
	known := map[string]bool{}
	for i := range settingsTable {
		known[settingsTable[i].from] = true
	}
	var b strings.Builder
	found := map[string]markup.Node{}
	for e := range docPr.Elements() {
		name := e.LocalName()
		switch {
		case e.NamespaceURI() == Namespace && known[name]:
			found[name] = e
		case e.NamespaceURI() == Namespace && viewSettings[name]:
		case e.Is(Namespace, "compat"):
			if !e.FirstElement().IsZero() {
				w.c.Omit(e, "compatibility", "compatibility options are not carried over")
			}
		default:
			w.c.Omit(e, "settings", "settings with no counterpart are left out, such as "+common.Shorten(e.QName()))
		}
	}
	for i := range settingsTable {
		if e, ok := found[settingsTable[i].from]; ok {
			w.element(&b, e, &settingsTable[i])
		}
	}
	if b.Len() == 0 {
		return
	}
	main.relate("settings", "settings.xml", false)
	w.add(part{name: "/word/settings.xml", contentType: mimeW + "settings+xml"}, "settings", b.String())
}

var styleTypes = map[string]string{"": "paragraph", "paragraph": "paragraph", "character": "character",
	"table": "table", "list": "numbering"}

func (w *writer) styles(main *part, styles, fonts markup.Node) {
	p := part{name: "/word/styles.xml", contentType: mimeW + "styles+xml"}
	current := w.part
	w.part = &p
	var b strings.Builder
	// The defaults are stated, if empty: without them a reader may apply those
	// of a new document.
	b.WriteString("<w:docDefaults><w:rPrDefault>")
	if d := fonts.Child(Namespace, "defaultFonts"); !d.IsZero() {
		var at strings.Builder
		w.attributes(&at, d, attrs("ascii/s h-ansi:hAnsi/s fareast:eastAsia/s cs/s"))
		b.WriteString("<w:rPr><w:rFonts" + at.String() + "/></w:rPr>")
	}
	b.WriteString("</w:rPrDefault><w:pPrDefault/></w:docDefaults>")

	// A style is known by its id, which some writers leave out.
	used := map[string]bool{}
	for s := range styles.Elements() {
		if id, _ := s.Attr(Namespace, "styleId"); s.Is(Namespace, "style") && id != "" {
			used[id] = true
		}
	}
	written := map[string]bool{}
	made := 0
	for s := range styles.Elements() {
		if !s.Is(Namespace, "style") {
			switch s.LocalName() {
			case "latentStyles", "versionOfBuiltInStylenames":
			default:
				w.c.Unmapped(s)
			}
			continue
		}
		id, _ := s.Attr(Namespace, "styleId")
		if id == "" {
			name, _ := s.Child(Namespace, "name").Attr(Namespace, "val")
			base := strings.ReplaceAll(name, " ", "")
			if base == "" {
				base = "Style"
			}
			id = base
			for used[id] {
				made++
				id = base + strconv.Itoa(made)
			}
			used[id] = true
			w.c.Repaired(s, "style-id", "a style has no id and is given one")
		} else if written[id] {
			w.c.Repaired(s, "duplicate-style", "two styles have one id; the first is kept")
			continue
		}
		written[id] = true
		kind, _ := s.Attr(Namespace, "type")
		t, ok := styleTypes[kind]
		if !ok {
			w.c.Repaired(s, "style-type", "a style of an unknown type is taken for a paragraph style")
			t = "paragraph"
		}
		b.WriteString(`<w:style w:type="` + t + `"`)
		if v, _ := s.Attr(Namespace, "default"); v == "on" {
			b.WriteString(` w:default="1"`)
		}
		common.Attr(&b, "w:styleId", id)
		b.WriteString(">")
		w.style(&b, s)
		b.WriteString("</w:style>")
	}
	w.part = current
	main.relate("styles", "styles.xml", false)
	w.add(p, "styles", b.String())
}

var styleHead = []elemSpec{valued("name", "s"), valued("aliases", "s"), valued("basedOn", "s"), valued("next", "s"),
	valued("link", "s"), toggle("autoRedefine"), toggle("hidden"), toggle("semiHidden"), toggle("locked"),
	valued("rsid", "h")}

func (w *writer) style(b *strings.Builder, s markup.Node) {
	var head [10]markup.Node
	var pPr, rPr, tblPr, trPr, tcPr markup.Node
	var conditions []markup.Node
	for e := range s.Elements() {
		if e.NamespaceURI() != Namespace {
			continue
		}
		switch name := e.LocalName(); name {
		case "pPr":
			pPr = e
		case "rPr":
			rPr = e
		case "tblPr":
			tblPr = e
		case "trPr":
			trPr = e
		case "tcPr":
			tcPr = e
		case "tblStylePr":
			conditions = append(conditions, e)
		default:
			known := false
			for i := range styleHead {
				if styleHead[i].from == name {
					head[i], known = e, true
				}
			}
			if !known {
				w.c.Unmapped(e)
			}
		}
	}
	for i := range styleHead {
		if !head[i].IsZero() {
			w.element(b, head[i], &styleHead[i])
		}
	}
	properties := func(pPr, rPr, tblPr, trPr, tcPr markup.Node) {
		b.WriteString(w.paragraphProperties(pPr, nil, false))
		b.WriteString(w.runProperties(rPr, nil, false))
		w.wrap(b, "w:tblPr", func(b *strings.Builder) { w.properties(b, tblPr, tableTable) })
		w.wrap(b, "w:trPr", func(b *strings.Builder) { w.properties(b, trPr, rowTable) })
		w.wrap(b, "w:tcPr", func(b *strings.Builder) { w.properties(b, tcPr, cellTable) })
	}
	properties(pPr, rPr, tblPr, trPr, tcPr)
	regions := enum("wholeTable firstRow lastRow firstCol lastCol band1Vert band2Vert band1Horz band2Horz " +
		"neCell nwCell seCell swCell")
	for _, c := range conditions {
		v, _ := c.Attr(Namespace, "type")
		t, ok := regions[v]
		if !ok {
			w.c.Repaired(c, "bad-value", "a conditional format of an unknown region is left out")
			continue
		}
		b.WriteString(`<w:tblStylePr w:type="` + t + `">`)
		properties(c.Child(Namespace, "pPr"), c.Child(Namespace, "rPr"), c.Child(Namespace, "tblPr"),
			c.Child(Namespace, "trPr"), c.Child(Namespace, "tcPr"))
		b.WriteString("</w:tblStylePr>")
	}
}

// numberFormatNames gives the numFmt of each MSONFC number ([MS-OSHARED]
// 2.2.1.3), which w:nfc holds. 40, a Chinese form, has no name of its own.
var numberFormatNames = append(strings.Fields(numberFormats), "chineseCounting", "koreanDigital", "koreanCounting",
	"koreanLegal", "koreanDigital2", "hebrew1", "arabicAlpha", "hebrew2", "arabicAbjad", "hindiVowels",
	"hindiConsonants", "hindiNumbers", "hindiCounting", "thaiLetters", "thaiNumbers", "thaiCounting",
	"vietnameseCounting", "numberInDash", "russianLower", "russianUpper")

// level writes one w:lvl of a list definition or of an override.
func (w *writer) level(b *strings.Builder, n markup.Node, ilvl int) {
	b.WriteString(`<w:lvl w:ilvl="` + strconv.Itoa(ilvl) + `"`)
	w.attributes(b, n, attrs("tentative/o"))
	b.WriteString(">")
	child := func(name string) markup.Node { return n.Child(Namespace, name) }
	one := func(s elemSpec) {
		if e := child(s.from); !e.IsZero() {
			w.element(b, e, &s)
		}
	}
	one(valued("start", "u"))
	if e := child("nfc"); !e.IsZero() {
		v, _ := e.Attr(Namespace, "val")
		x, _, ok := common.Int(v)
		format := "decimal"
		switch {
		case ok && x == 255:
			format = "none"
		case ok && x >= 0 && x < int64(len(numberFormatNames)):
			format = numberFormatNames[x]
		default:
			w.c.Repaired(e, "number-format", "an unknown number format code is taken for decimal")
		}
		b.WriteString(`<w:numFmt w:val="` + format + `"/>`)
	}
	one(valued("lvlRestart", "u"))
	one(valued("pStyle", "s"))
	one(toggle("isLgl"))
	one(choice("suff", "Tab=tab Space=space Nothing=nothing tab space nothing"))
	one(el("lvlText", "val/s null/o"))
	one(valued("lvlPicBulletId", "u"))
	one(toggle("legacy"))
	if e := child("legacy"); !e.IsZero() {
		w.c.Omit(e, "settings", "the measures of old-style numbering are left out")
	}
	one(choice("lvlJc", "left center right start end"))
	b.WriteString(w.paragraphProperties(child("pPr"), nil, false))
	b.WriteString(w.runProperties(child("rPr"), nil, false))
	b.WriteString("</w:lvl>")
}

// levelIndex reads w:ilvl, which names one of nine levels.
func (w *writer) levelIndex(n markup.Node) (int, bool) {
	v, _ := n.Attr(Namespace, "ilvl")
	x, _, ok := common.Int(v)
	if !ok || x < 0 || x > 8 {
		w.c.Repaired(n, "list-level", "a list level that is not one of the nine is left out")
		return 0, false
	}
	return int(x), true
}

func (w *writer) number(n markup.Node, name string) (int64, bool) {
	v, ok := n.Attr(Namespace, name)
	x, _, good := common.Int(v)
	if !ok || !good || x < 0 || x > 1<<31-1 {
		w.c.Repaired(n, "list-id", "a list without a usable id is left out")
		return 0, false
	}
	return x, true
}

func (w *writer) lists(main *part, lists markup.Node) {
	if lists.IsZero() {
		return
	}
	p := part{name: "/word/numbering.xml", contentType: mimeW + "numbering+xml"}
	current := w.part
	w.part = &p
	var bullets, definitions, numbers strings.Builder
	abstract, used, pictureBullets := map[int64]bool{}, map[int64]bool{}, map[int64]bool{}
	for e := range lists.Elements() {
		if !e.Is(Namespace, "listPicBullet") && !e.Is(Namespace, "listDef") {
			continue
		}
		if e.LocalName() == "listPicBullet" {
			id, ok := w.number(e, "listPicBulletId")
			if !ok || pictureBullets[id] {
				continue
			}
			var pict strings.Builder
			w.pict(&pict, e.Child(Namespace, "pict"))
			if pict.Len() > 0 {
				pictureBullets[id] = true
				bullets.WriteString(`<w:numPicBullet w:numPicBulletId="` + strconv.FormatInt(id, 10) + `">` +
					pict.String() + "</w:numPicBullet>")
			}
			continue
		}
		id, ok := w.number(e, "listDefId")
		if !ok {
			continue
		}
		if abstract[id] {
			w.c.Repaired(e, "duplicate-list", "two list definitions have one id; the first is kept")
			continue
		}
		abstract[id] = true
		definitions.WriteString(`<w:abstractNum w:abstractNumId="` + strconv.FormatInt(id, 10) + `">`)
		for _, s := range []elemSpec{valued("lsid", "h"),
			choice("plt:multiLevelType", "SingleLevel=singleLevel Multilevel=multilevel HybridMultilevel=hybridMultilevel"),
			valued("tmpl", "h"), valued("name", "s"), valued("styleLink", "s"), valued("listStyleLink:numStyleLink", "s")} {
			if c := e.Child(Namespace, s.from); !c.IsZero() {
				if s.from == "lsid" {
					s.to = "nsid"
				}
				w.element(&definitions, c, &s)
			}
		}
		var levels [9]bool
		for c := range e.Elements() {
			if c.Is(Namespace, "lvl") {
				if i, ok := w.levelIndex(c); ok && !levels[i] {
					levels[i] = true
					w.level(&definitions, c, i)
				}
			}
		}
		definitions.WriteString("</w:abstractNum>")
	}
	for e := range lists.Elements() {
		switch {
		case e.Is(Namespace, "listPicBullet"), e.Is(Namespace, "listDef"):
			continue
		case !e.Is(Namespace, "list"):
			w.c.Unmapped(e)
			continue
		}
		id, ok := w.number(e, "ilfo")
		if !ok {
			continue
		}
		def := e.Child(Namespace, "ilst")
		to, ok := w.number(def, "val")
		if !ok {
			continue
		}
		if id == 0 || used[id] || !abstract[to] {
			w.c.Repaired(e, "list-id", "a list that repeats an id or names no definition is left out")
			continue
		}
		used[id] = true
		numbers.WriteString(`<w:num w:numId="` + strconv.FormatInt(id, 10) + `"><w:abstractNumId w:val="` +
			strconv.FormatInt(to, 10) + `"/>`)
		var levels [9]bool
		for o := range e.Elements() {
			if !o.Is(Namespace, "lvlOverride") {
				continue
			}
			i, ok := w.levelIndex(o)
			if !ok || levels[i] {
				continue
			}
			levels[i] = true
			numbers.WriteString(`<w:lvlOverride w:ilvl="` + strconv.Itoa(i) + `">`)
			if s := o.Child(Namespace, "startOverride"); !s.IsZero() {
				spec := valued("startOverride", "u")
				w.element(&numbers, s, &spec)
			}
			if l := o.Child(Namespace, "lvl"); !l.IsZero() {
				w.level(&numbers, l, i)
			}
			numbers.WriteString("</w:lvlOverride>")
		}
		numbers.WriteString("</w:num>")
	}
	w.part = current
	main.relate("numbering", "numbering.xml", false)
	w.add(p, "numbering", bullets.String()+definitions.String()+numbers.String())
}

func (w *writer) fontTable(main *part, fonts markup.Node) {
	var b strings.Builder
	seen := map[string]bool{}
	for f := range fonts.Elements() {
		if !f.Is(Namespace, "font") {
			continue
		}
		name, _ := f.Attr(Namespace, "name")
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		b.WriteString("<w:font")
		common.Attr(&b, "w:name", name)
		b.WriteString(">")
		for _, s := range []elemSpec{valued("altName", "s"), valued("panose-1:panose1", "h"), valued("charset", "h"),
			valued("family", "s"), toggle("notTrueType"), valued("pitch", "s"),
			el("sig", "usb-0:usb0/h usb-1:usb1/h usb-2:usb2/h usb-3:usb3/h csb-0:csb0/h csb-1:csb1/h")} {
			c := f.Child(Namespace, s.from)
			if c.IsZero() {
				continue
			}
			switch s.from {
			case "charset":
				// ECMA-376 Part 1, 17.8.3.2: one byte, two hexadecimal digits.
				if v, _ := c.Attr(Namespace, "val"); v != "" && len(v) <= 2 && isHex(v) {
					b.WriteString(`<w:charset w:val="` + strings.ToUpper(strings.Repeat("0", 2-len(v))+v) + `"/>`)
				}
				continue
			case "panose-1":
				if v, _ := c.Attr(Namespace, "val"); len(v) == 20 && isHex(v) {
					b.WriteString(`<w:panose1 w:val="` + v + `"/>`)
				}
				continue
			case "family":
				s.attrs[0].kind, s.attrs[0].enum = kEnum, enum("Decorative=decorative Modern=modern Roman=roman "+
					"Script=script Swiss=swiss Auto=auto System=auto")
			}
			w.element(&b, c, &s)
		}
		for c := range f.Elements() {
			if n := c.LocalName(); strings.HasPrefix(n, "embed") {
				w.c.Omit(c, "objects", "embedded fonts are not carried over")
			}
		}
		b.WriteString("</w:font>")
	}
	if b.Len() == 0 {
		return
	}
	main.relate("fontTable", "fontTable.xml", false)
	w.add(part{name: "/word/fontTable.xml", contentType: mimeW + "fontTable+xml"}, "fonts", b.String())
}

// noteParts writes the parts that gathered notes and comments while the text
// was converted.
func (w *writer) noteParts(main *part) {
	for kind, k := range noteKinds {
		p := w.side["/word/"+k.parts+".xml"]
		if p == nil {
			continue
		}
		var separators strings.Builder
		for i, t := range []string{"separator", "continuationSeparator"} {
			separators.WriteString("<w:" + k.name + ` w:type="` + t + `" w:id="` + strconv.Itoa(i) + `"><w:p><w:r><w:` +
				t + "/></w:r></w:p></w:" + k.name + ">")
		}
		main.relate(k.parts, k.parts+".xml", false)
		w.add(*p, k.parts, separators.String()+w.notes[kind].String())
	}
	if p := w.side["/word/comments.xml"]; p != nil {
		main.relate("comments", "comments.xml", false)
		w.add(*p, "comments", w.remarks.String())
	}
}
