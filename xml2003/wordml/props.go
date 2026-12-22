package wordml

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/xml2003/internal/common"
)

// Property containers are converted by table. The order of a table is the
// order of the elements in the schema of ECMA-376 Part 1, so the output is
// valid whatever order the file has.

type valueKind uint8

const (
	kString valueKind = iota
	kOnOff
	kInt   // a whole number, possibly negative
	kUint  // a whole number
	kColor // six hexadecimal digits or "auto"
	kHex   // hexadecimal digits
	kEnum
	kDate
)

type attrSpec struct {
	from, to string
	kind     valueKind
	enum     map[string]string
}

type elemSpec struct {
	from, to string
	attrs    []attrSpec
	// required names an attribute without which the element means nothing.
	required string
	// special writes what a table cannot say.
	special func(w *writer, b *strings.Builder, n markup.Node)
}

// enum maps the values of the 2003 schema, which are hyphenated, to those of
// ECMA-376. A word is "from" or "from=to"; to defaults to from in camel case.
func enum(words string) map[string]string {
	m := map[string]string{}
	for _, f := range strings.Fields(words) {
		from, to, ok := strings.Cut(f, "=")
		if !ok {
			to = camel(from)
		}
		m[from] = to
		m[to] = to
	}
	return m
}

func camel(s string) string {
	parts := strings.Split(s, "-")
	for i := 1; i < len(parts); i++ {
		if p := parts[i]; p != "" {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, "")
}

// attrs reads "from[:to]/kind ..." where kind is s, o, i, u, c, h or d.
func attrs(spec string) []attrSpec {
	var out []attrSpec
	for _, f := range strings.Fields(spec) {
		name, k, _ := strings.Cut(f, "/")
		from, to, ok := strings.Cut(name, ":")
		if !ok {
			to = camel(from)
		}
		kind := kString
		switch k {
		case "o":
			kind = kOnOff
		case "i":
			kind = kInt
		case "u":
			kind = kUint
		case "c":
			kind = kColor
		case "h":
			kind = kHex
		case "d":
			kind = kDate
		}
		out = append(out, attrSpec{from: from, to: to, kind: kind})
	}
	return out
}

func el(name string, spec string) elemSpec {
	from, to, ok := strings.Cut(name, ":")
	if !ok {
		to = camel(from)
	}
	return elemSpec{from: from, to: to, attrs: attrs(spec)}
}

// valued is an element whose one attribute, val, it cannot do without.
func valued(name, kind string) elemSpec {
	e := el(name, "val/"+kind)
	e.required = "val"
	return e
}

func choice(name, words string) elemSpec {
	e := valued(name, "s")
	e.attrs[0].kind, e.attrs[0].enum = kEnum, enum(words)
	return e
}

func toggle(name string) elemSpec {
	e := el(name, "val/o")
	return e
}

func nested(name string, special func(w *writer, b *strings.Builder, n markup.Node)) elemSpec {
	e := el(name, "")
	e.special = special
	return e
}

const borderStyles = "nil none single thick double dotted dashed dot-dash dot-dot-dash triple " +
	"thin-thick-small-gap thick-thin-small-gap thin-thick-thin-small-gap thin-thick-medium-gap " +
	"thick-thin-medium-gap thin-thick-thin-medium-gap thin-thick-large-gap thick-thin-large-gap " +
	"thin-thick-thin-large-gap wave double-wave dashed-small-gap=dashSmallGap dash-dot-stroked " +
	"three-d-emboss=threeDEmboss three-d-engrave=threeDEngrave outset inset"

const numberFormats = "decimal upperRoman lowerRoman upperLetter lowerLetter ordinal cardinalText ordinalText hex " +
	"chicago ideographDigital japaneseCounting aiueo iroha decimalFullWidth decimalHalfWidth japaneseLegal " +
	"japaneseDigitalTenThousand decimalEnclosedCircle decimalFullWidth2 aiueoFullWidth irohaFullWidth decimalZero " +
	"bullet ganada chosung decimalEnclosedFullstop decimalEnclosedParen decimalEnclosedCircleChinese " +
	"ideographEnclosedCircle ideographTraditional ideographZodiac ideographZodiacTraditional taiwaneseCounting " +
	"ideographLegalTraditional taiwaneseCountingThousand taiwaneseDigital chineseCounting chineseLegalSimplified " +
	"chineseCountingThousand"

var (
	numberFormatEnum = enum(numberFormats + " koreanDigital koreanCounting koreanLegal koreanDigital2 hebrew1 " +
		"hebrew2 arabicAlpha arabicAbjad hindiVowels hindiConsonants hindiNumbers hindiCounting thaiLetters " +
		"thaiNumbers thaiCounting vietnameseCounting numberInDash russianLower russianUpper none " +
		"upper-roman lower-roman upper-letter lower-letter cardinal-text ordinal-text decimal-zero")

	borderAttrs = []attrSpec{{from: "val", to: "val", kind: kEnum, enum: enum(borderStyles)},
		{from: "color", to: "color", kind: kColor}, {from: "sz", to: "sz", kind: kUint},
		{from: "space", to: "space", kind: kUint}, {from: "shadow", to: "shadow", kind: kOnOff},
		{from: "frame", to: "frame", kind: kOnOff}}

	shadingSpec = elemSpec{from: "shd", to: "shd", required: "val", attrs: []attrSpec{
		{from: "val", to: "val", kind: kEnum, enum: enum("nil clear solid horz-stripe vert-stripe " +
			"reverse-diag-stripe diag-stripe horz-cross diag-cross thin-horz-stripe thin-vert-stripe " +
			"thin-reverse-diag-stripe thin-diag-stripe thin-horz-cross thin-diag-cross pct-5 pct-10 pct-12-5=pct12 " +
			"pct-15 pct-20 pct-25 pct-30 pct-35 pct-37-5=pct37 pct-40 pct-45 pct-50 pct-55 pct-60 pct-62-5=pct62 " +
			"pct-65 pct-70 pct-75 pct-80 pct-85 pct-87-5=pct87 pct-90 pct-95")},
		{from: "color", to: "color", kind: kColor}, {from: "fill", to: "fill", kind: kColor}}}

	widthAttrs = "w/i type/s"

	highlightWords = "black blue cyan green magenta red yellow white dark-blue dark-cyan dark-green " +
		"dark-magenta dark-red dark-yellow dark-gray light-gray none"

	alignWords = "left center right both medium-kashida distribute list-tab=numTab high-kashida low-kashida " +
		"thai-distribute start end"

	textFlowWords = "lr-tb tb-rl bt-lr lr-tb-v tb-rl-v tb-lr-v"
)

var runTable, paragraphTable, tableTable, rowTable, cellTable, sectionTable, levelTable []elemSpec

func borders(names ...string) func(w *writer, b *strings.Builder, n markup.Node) {
	var table []elemSpec
	for _, name := range names {
		table = append(table, elemSpec{from: name, to: name, attrs: borderAttrs, required: "val"})
	}
	return func(w *writer, b *strings.Builder, n markup.Node) {
		w.wrap(b, "w:"+n.LocalName(), func(b *strings.Builder) { w.properties(b, n, table) })
	}
}

func children(tag string, table []elemSpec) func(w *writer, b *strings.Builder, n markup.Node) {
	return func(w *writer, b *strings.Builder, n markup.Node) {
		w.wrap(b, tag, func(b *strings.Builder) { w.properties(b, n, table) })
	}
}

func margins(tag string) func(w *writer, b *strings.Builder, n markup.Node) {
	var table []elemSpec
	for _, side := range []string{"top", "left", "bottom", "right"} {
		table = append(table, el(side, widthAttrs))
	}
	return children(tag, table)
}

func init() {
	runTable = []elemSpec{
		valued("rStyle", "s"),
		el("rFonts", "ascii/s h-ansi:hAnsi/s fareast:eastAsia/s cs/s hint/s"),
		toggle("b"), toggle("b-cs:bCs"), toggle("i"), toggle("i-cs:iCs"), toggle("caps"), toggle("smallCaps"),
		toggle("strike"), toggle("dstrike"), toggle("outline"), toggle("shadow"), toggle("emboss"), toggle("imprint"),
		toggle("noProof"), toggle("snapToGrid"), toggle("vanish"), toggle("webHidden"),
		valued("color", "c"), valued("spacing", "i"), valued("w", "u"), valued("kern", "u"), valued("position", "i"),
		valued("sz", "u"), valued("sz-cs:szCs", "u"),
		choice("highlight", highlightWords),
		func() elemSpec {
			e := el("u", "val/s color/c")
			e.attrs[0].kind, e.attrs[0].enum = kEnum, enum("single words double thick dotted dotted-heavy dash "+
				"dashed-heavy dash-long dash-long-heavy dot-dash dash-dot-heavy dot-dot-dash dash-dot-dot-heavy wave "+
				"wavy-heavy wavy-double none")
			return e
		}(),
		choice("effect", "blink-background lights ants-black ants-red shimmer sparkle none"),
		{from: "bdr", to: "bdr", attrs: borderAttrs, required: "val"},
		shadingSpec,
		el("fitText", "val/u id/i"),
		choice("vertAlign", "baseline superscript subscript"),
		toggle("rtl"), toggle("cs"),
		choice("em", "none dot comma circle under-dot"),
		el("lang", "val/s fareast:eastAsia/s bidi/s"),
		el("asianLayout:eastAsianLayout", "id/i combine/o combine-brackets/s vert/o vert-compress/o"),
		toggle("specVanish"),
	}

	tab := elemSpec{from: "tab", to: "tab", required: "val", attrs: []attrSpec{
		{from: "val", to: "val", kind: kEnum, enum: enum("clear left center right decimal bar list=num num start end")},
		{from: "leader", to: "leader", kind: kEnum, enum: enum("none dot hyphen underscore heavy middle-dot")},
		{from: "pos", to: "pos", kind: kInt}}}
	tab.special = func(w *writer, b *strings.Builder, n markup.Node) {
		var at strings.Builder
		// A stop needs both its kind and its place.
		if written := w.attributes(&at, n, tab.attrs); written["val"] && written["pos"] {
			b.WriteString("<w:tab" + at.String() + "/>")
		} else {
			w.c.Repaired(n, "missing-value", "a tab stop without its kind or place is left out")
		}
	}
	tabs := []elemSpec{tab}
	paragraphTable = []elemSpec{
		valued("pStyle", "s"),
		toggle("keepNext"), toggle("keepLines"), toggle("pageBreakBefore"),
		el("framePr", "drop-cap/s lines/u w/u h/u vspace:vSpace/u hspace:hSpace/u wrap/s hanchor:hAnchor/s "+
			"vanchor:vAnchor/s x/i x-align:xAlign/s y/i y-align:yAlign/s h-rule:hRule/s anchor-lock:anchorLock/o"),
		toggle("widowControl"),
		nested("listPr:numPr", (*writer).listProperties),
		toggle("supressLineNumbers:suppressLineNumbers"),
		nested("pBdr", borders("top", "left", "bottom", "right", "between", "bar")),
		shadingSpec,
		nested("tabs", children("w:tabs", tabs)),
		toggle("suppressAutoHyphens"), toggle("kinsoku"), toggle("wordWrap"), toggle("overflowPunct"),
		toggle("topLinePunct"), toggle("autoSpaceDE"), toggle("autoSpaceDN"), toggle("bidi"),
		toggle("adjustRightInd"), toggle("snapToGrid"),
		el("spacing", "before/u before-lines/i before-autospacing/o after/u after-lines/i after-autospacing/o "+
			"line/i line-rule:lineRule/s"),
		el("ind", "left/i left-chars/i right/i right-chars/i hanging/u hanging-chars/i first-line/u "+
			"first-line-chars/i"),
		toggle("contextualSpacing"), toggle("mirrorIndents"), toggle("suppressOverlap"),
		choice("jc", alignWords),
		choice("textDirection", textFlowWords),
		choice("textAlignment", "top center baseline bottom auto"),
		valued("outlineLvl", "u"),
	}
	for i := range paragraphTable {
		if paragraphTable[i].from == "spacing" {
			for j := range paragraphTable[i].attrs {
				if a := &paragraphTable[i].attrs[j]; a.from == "line-rule" {
					a.kind, a.enum = kEnum, enum("auto exact at-least")
				}
			}
		}
	}

	rowAlign := choice("jc", "left center right start end")
	tableTable = []elemSpec{
		valued("tblStyle", "s"),
		el("tblpPr", "leftFromText/u rightFromText/u topFromText/u bottomFromText/u vertAnchor/s horzAnchor/s "+
			"tblpXSpec/s tblpX/i tblpYSpec/s tblpY/i"),
		choice("tblOverlap", "never overlap"),
		toggle("bidiVisual"),
		valued("tblStyleRowBandSize", "u"), valued("tblStyleColBandSize", "u"),
		el("tblW", widthAttrs), rowAlign, el("tblCellSpacing", widthAttrs), el("tblInd", widthAttrs),
		nested("tblBorders", borders("top", "left", "bottom", "right", "insideH", "insideV")),
		shadingSpec,
		func() elemSpec {
			e := el("tblLayout", "type/s")
			e.attrs[0].kind, e.attrs[0].enum = kEnum, enum("Fixed=fixed fixed autofit")
			return e
		}(),
		nested("tblCellMar", margins("w:tblCellMar")),
		valued("tblLook", "h"),
	}
	rowTable = []elemSpec{
		valued("cnfStyle", "s"),
		valued("divId", "i"), valued("gridBefore", "u"), valued("gridAfter", "u"),
		el("wBefore", widthAttrs), el("wAfter", widthAttrs),
		toggle("cantSplit"),
		el("trHeight", "val/u h-rule:hRule/s"),
		toggle("tblHeader"),
		el("tblCellSpacing", widthAttrs), rowAlign, toggle("hidden"),
	}
	for i := range rowTable {
		if rowTable[i].from == "trHeight" {
			rowTable[i].attrs[1].kind, rowTable[i].attrs[1].enum = kEnum, enum("auto exact at-least")
		}
	}
	merge := func(name string) elemSpec {
		e := el(name, "val/s")
		e.attrs[0].kind, e.attrs[0].enum = kEnum, enum("restart continue")
		return e
	}
	cellTable = []elemSpec{
		valued("cnfStyle", "s"), el("tcW", widthAttrs), valued("gridSpan", "u"), merge("hmerge:hMerge"),
		merge("vmerge:vMerge"),
		nested("tcBorders", borders("top", "left", "bottom", "right", "insideH", "insideV", "tl2br", "tr2bl")),
		shadingSpec, toggle("noWrap"), nested("tcMar", margins("w:tcMar")),
		choice("textFlow:textDirection", textFlowWords), toggle("tcFitText"),
		choice("vAlign", "top center bottom both"), toggle("hideMark"),
	}
	noteTable := []elemSpec{
		choice("pos", "page-bottom beneath-text sect-end doc-end"),
		func() elemSpec {
			e := valued("numFmt", "s")
			e.attrs[0].kind, e.attrs[0].enum = kEnum, numberFormatEnum
			return e
		}(),
		valued("numStart", "u"),
		choice("numRestart", "continuous each-sect each-page"),
	}
	pageBorders := borders("top", "left", "bottom", "right")
	sectionTable = []elemSpec{
		nested("footnotePr", children("w:footnotePr", noteTable)),
		nested("endnotePr", children("w:endnotePr", noteTable)),
		choice("type", "next-page next-column continuous even-page odd-page"),
		func() elemSpec {
			e := el("pgSz", "w/u h/u orient/s code/u")
			e.attrs[2].kind, e.attrs[2].enum = kEnum, enum("portrait landscape")
			return e
		}(),
		{from: "pgMar", to: "pgMar", special: (*writer).pageMargins},
		el("paperSrc", "first/u other/u"),
		{from: "pgBorders", to: "pgBorders", special: func(w *writer, b *strings.Builder, n markup.Node) {
			var at strings.Builder
			for _, a := range []struct{ from, to, words string }{
				{"z-order", "zOrder", "front back"}, {"display", "display", "all-pages first-page not-first-page"},
				{"offset-from", "offsetFrom", "page text"}} {
				if v, ok := n.Attr(Namespace, a.from); ok {
					if t, ok := enum(a.words)[v]; ok {
						common.Attr(&at, "w:"+a.to, t)
					}
				}
			}
			start := b.Len()
			b.WriteString("<w:pgBorders" + at.String() + ">")
			inner := b.Len()
			var sides strings.Builder
			pageBorders(w, &sides, n)
			s := strings.TrimSuffix(strings.TrimPrefix(sides.String(), "<w:pgBorders>"), "</w:pgBorders>")
			b.WriteString(s)
			if b.Len() == inner && at.Len() == 0 {
				truncate(b, start)
				return
			}
			b.WriteString("</w:pgBorders>")
		}},
		func() elemSpec {
			e := el("lnNumType", "count-by/u start/u distance/u restart/s")
			e.attrs[3].kind, e.attrs[3].enum = kEnum, enum("new-page new-section continuous")
			return e
		}(),
		func() elemSpec {
			e := el("pgNumType", "fmt/s start/u chap-style/u chap-sep/s")
			e.attrs[0].kind, e.attrs[0].enum = kEnum, numberFormatEnum
			e.attrs[3].kind, e.attrs[3].enum = kEnum, enum("hyphen period colon em-dash en-dash")
			return e
		}(),
		nested("cols", func(w *writer, b *strings.Builder, n markup.Node) {
			var at strings.Builder
			w.attributes(&at, n, attrs("equalWidth/o space/u num/u sep/o"))
			var inner strings.Builder
			w.properties(&inner, n, []elemSpec{el("col", "w/u space/u")})
			b.WriteString("<w:cols" + at.String() + ">" + inner.String() + "</w:cols>")
		}),
		toggle("formProt"),
		choice("vAlign", "top center bottom both"),
		toggle("noEndnote"), toggle("titlePg"),
		choice("textFlow:textDirection", textFlowWords),
		toggle("bidi"), toggle("rtlGutter"),
		func() elemSpec {
			e := el("docGrid", "type/s line-pitch/i char-space/i")
			e.attrs[0].kind, e.attrs[0].enum = kEnum, enum("default lines lines-and-chars snap-to-chars")
			return e
		}(),
	}
}

func truncate(b *strings.Builder, n int) {
	s := b.String()[:n]
	b.Reset()
	b.WriteString(s)
}

// attributes writes the attributes of n that the specs name, repairing or
// leaving out values that are not of their kind. It reports the names written.
func (w *writer) attributes(b *strings.Builder, n markup.Node, specs []attrSpec) map[string]bool {
	var written map[string]bool
	for _, a := range specs {
		v, ok := n.Attr(Namespace, a.from)
		if !ok {
			continue
		}
		out, ok := w.value(n, v, a)
		if !ok {
			continue
		}
		common.Attr(b, "w:"+a.to, out)
		if written == nil {
			written = map[string]bool{}
		}
		written[a.to] = true
	}
	return written
}

func (w *writer) value(n markup.Node, v string, a attrSpec) (string, bool) {
	bad := func() (string, bool) {
		w.c.Repaired(n, "bad-value", "a value is not allowed here and is left out: "+
			common.Shorten(n.LocalName()+" "+a.from+"="+v))
		return "", false
	}
	switch a.kind {
	case kOnOff:
		switch v {
		case "on", "true", "1", "t":
			return "1", true
		case "off", "false", "0", "f":
			return "0", true
		}
		return bad()
	case kInt, kUint:
		i, exact, ok := common.Int(v)
		if !ok || i > 1<<31-1 || i < -(1<<31) || a.kind == kUint && i < 0 {
			return bad()
		}
		if !exact {
			w.c.Repaired(n, "fraction", "a number with a fraction is rounded")
		}
		return strconv.FormatInt(i, 10), true
	case kColor:
		if v == "auto" {
			return v, true
		}
		if h := strings.TrimPrefix(v, "#"); len(h) == 6 && isHex(h) {
			return strings.ToUpper(h), true
		}
		return bad()
	case kHex:
		if v != "" && len(v) <= 8 && isHex(v) {
			return strings.ToUpper(strings.Repeat("0", max(0, 4-len(v))) + v), true
		}
		return bad()
	case kEnum:
		if t, ok := a.enum[v]; ok {
			return t, true
		}
		return bad()
	case kDate:
		if t, ok := common.Time(v); ok {
			return t.Format("2006-01-02T15:04:05Z"), true
		}
		return bad()
	}
	if v == "" && a.from == "val" {
		return bad()
	}
	return v, true
}

func isHex(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i] | 0x20; !(s[i] >= '0' && s[i] <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// properties writes the children of a property container in the order of the
// table. Annotations are the caller's; hints of the auxiliary namespace say
// nothing that is not said elsewhere.
func (w *writer) properties(b *strings.Builder, n markup.Node, table []elemSpec) {
	found := make([][]markup.Node, len(table))
	for c := range n.Elements() {
		if c.NamespaceURI() != Namespace {
			if s := c.NamespaceURI(); s != nsAux && s != nsAML {
				w.c.Unmapped(c)
			}
			continue
		}
		name, ok := c.LocalName(), false
		// The schema spells it supressLineNumbers; some writers correct it.
		if name == "suppressLineNumbers" {
			name = "supressLineNumbers"
		}
		for i := range table {
			if table[i].from == name {
				found[i] = append(found[i], c)
				ok = true
				break
			}
		}
		if !ok && !w.handled(name) {
			w.c.Unmapped(c)
		}
	}
	for i := range table {
		list := found[i]
		if len(list) == 0 {
			continue
		}
		// Only tab stops and columns repeat. Of anything else given twice the
		// attributes are taken together, the later over the earlier.
		if name := table[i].from; len(list) > 1 && name != "tab" && name != "col" {
			w.c.Repaired(list[1], "duplicate-property", "a property is given more than once; the last is kept")
			if table[i].special == nil {
				w.merged(b, list, &table[i])
				continue
			}
			list = list[len(list)-1:]
		}
		for _, c := range list {
			w.element(b, c, &table[i])
		}
	}
}

// handled names the children of property containers that are converted apart
// from the tables.
func (w *writer) handled(name string) bool {
	switch name {
	case "rPr", "sectPr", "hdr", "ftr":
		return true
	}
	return false
}

func (w *writer) element(b *strings.Builder, n markup.Node, s *elemSpec) {
	if s.special != nil {
		s.special(w, b, n)
		return
	}
	var at strings.Builder
	written := w.attributes(&at, n, s.attrs)
	if s.required != "" && !written[s.required] {
		if _, present := n.Attr(Namespace, s.required); !present {
			w.c.Repaired(n, "missing-value", "a property without its value is left out: "+common.Shorten(s.from))
		}
		return
	}
	// An element all of whose attributes were refused says nothing: written
	// empty, a toggle would turn something on.
	if len(written) == 0 {
		for _, a := range s.attrs {
			if _, present := n.Attr(Namespace, a.from); present {
				return
			}
		}
	}
	b.WriteString("<w:" + s.to + at.String() + "/>")
}

// merged writes one element with the attributes of several.
func (w *writer) merged(b *strings.Builder, list []markup.Node, s *elemSpec) {
	var at strings.Builder
	written := false
	for _, a := range s.attrs {
		for i := len(list) - 1; i >= 0; i-- {
			if _, ok := list[i].Attr(Namespace, a.from); ok {
				written = len(w.attributes(&at, list[i], []attrSpec{a})) > 0 || written
				break
			}
		}
	}
	if !written {
		w.element(b, list[len(list)-1], s)
		return
	}
	b.WriteString("<w:" + s.to + at.String() + "/>")
}

// pageMargins writes w:pgMar, all of whose attributes the schema requires, so
// those not given are stated as the defaults.
func (w *writer) pageMargins(b *strings.Builder, n markup.Node) {
	b.WriteString("<w:pgMar")
	for _, m := range []struct{ name, value string }{{"top", "1440"}, {"right", "1440"}, {"bottom", "1440"},
		{"left", "1440"}, {"header", "720"}, {"footer", "720"}, {"gutter", "0"}} {
		kind := kUint
		if m.name == "top" || m.name == "bottom" {
			kind = kInt
		}
		if !w.attributes(b, n, []attrSpec{{from: m.name, to: m.name, kind: kind}})[m.name] {
			b.WriteString(" w:" + m.name + `="` + m.value + `"`)
		}
	}
	b.WriteString("/>")
}

// wrap writes what fill produces inside an element, or nothing when fill
// writes nothing.
func (w *writer) wrap(b *strings.Builder, tag string, fill func(*strings.Builder)) {
	var inner strings.Builder
	fill(&inner)
	if inner.Len() > 0 {
		b.WriteString("<" + tag + ">" + inner.String() + "</" + tag + ">")
	}
}

// listProperties writes w:listPr as w:numPr. The label text and font that
// Word writes beside it are hints it derives from the list.
func (w *writer) listProperties(b *strings.Builder, n markup.Node) {
	w.wrap(b, "w:numPr", func(b *strings.Builder) {
		w.properties(b, n, []elemSpec{valued("ilvl", "u"), valued("ilfo:numId", "u")})
	})
}
