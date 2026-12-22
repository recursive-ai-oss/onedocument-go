package rtfdoc

import (
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/rtfread"
)

var underlineWords = map[string]string{"single": "ul", "dotted": "uld", "double": "uldb", "words": "ulw",
	"wave": "ulwave", "dash": "uldash", "dotDash": "uldashd", "dotDotDash": "uldashdd", "thick": "ulth",
	"dottedHeavy": "ulthd", "dashedHeavy": "ulthdash", "dashDotHeavy": "ulthdashd", "dashDotDotHeavy": "ulthdashdd",
	"wavyHeavy": "ulhwave", "dashLong": "ulldash", "dashLongHeavy": "ulthldash", "wavyDouble": "ululdbwave"}

var highlightColors = func() map[string]document.Color {
	m := map[string]document.Color{}
	for rgb, name := range highlights {
		m[name] = document.Color(rgb)
	}
	return m
}()

// runWords writes the character formatting of a run.
func (e *exporter) runWords(f document.RunFormat) {
	w := e.w
	if n, ok := e.styleNumber[f.StyleID]; ok && f.StyleID != "" {
		w.WordParam("cs", n)
	}
	name := f.ASCII
	if name == "" {
		name = f.HighANSI
	}
	if name != "" {
		w.WordParam("f", e.font(name))
	} else {
		w.WordParam("f", 0)
	}
	if f.Size > 0 {
		w.WordParam("fs", int(f.Size))
	}
	for _, t := range []struct {
		on   bool
		word string
	}{{f.Bold, "b"}, {f.Italic, "i"}, {f.Caps, "caps"}, {f.SmallCaps, "scaps"}, {f.Strike, "strike"},
		{f.Outline, "outl"}, {f.Shadow, "shad"}, {f.Emboss, "embo"}, {f.Imprint, "impr"}, {f.Hidden, "v"}} {
		if t.on {
			w.Word(t.word)
		}
	}
	if f.DoubleStrike {
		w.WordParam("striked", 1)
	}
	if word := underlineWords[f.Underline]; word != "" {
		w.Word(word)
		if c := e.color(f.UnderlineColor); c > 0 {
			w.WordParam("ulc", c)
		}
	}
	if c := e.color(f.Color); c > 0 {
		w.WordParam("cf", c)
	}
	if c, ok := highlightColors[f.Highlight]; ok {
		w.WordParam("highlight", e.color(c))
	}
	if c := e.color(f.Fill); c > 0 {
		w.WordParam("chcbpat", c)
	}
	if f.Border.Visible() {
		w.Word("chbrdr")
		e.borderWords(f.Border)
	}
	switch f.VerticalAlign {
	case document.Superscript:
		w.Word("super")
	case document.Subscript:
		w.Word("sub")
	}
	if f.Position > 0 {
		w.WordParam("up", int(f.Position))
	} else if f.Position < 0 {
		w.WordParam("dn", -int(f.Position))
	}
	if f.Spacing != 0 {
		w.WordParam("expndtw", int(f.Spacing))
	}
	if f.Scale != 100 && f.Scale > 0 {
		w.WordParam("charscalex", f.Scale)
	}
	if id := languageID(f.Language); id != 0 {
		w.WordParam("lang", id)
	}
	if f.RightToLeft {
		w.Word("rtlch")
	}
}

var borderStyleWords = map[string]string{"single": "brdrs", "thick": "brdrth", "double": "brdrdb", "dotted": "brdrdot",
	"dashed": "brdrdash", "dashSmallGap": "brdrdashsm", "dotDash": "brdrdashd", "dotDotDash": "brdrdashdd",
	"triple": "brdrtriple", "wave": "brdrwavy", "doubleWave": "brdrwavydb", "inset": "brdrinset", "outset": "brdroutset",
	"threeDEmboss": "brdremboss", "threeDEngrave": "brdrengrave", "thinThickSmallGap": "brdrtnthsg",
	"thickThinSmallGap": "brdrthtnsg"}

func (e *exporter) borderWords(b document.Border) {
	word := borderStyleWords[b.Style]
	if word == "" {
		word = "brdrs"
	}
	e.w.Word(word)
	e.w.WordParam("brdrw", int(b.Width)*5/2) // eighths of a point to twips
	if b.Space > 0 {
		e.w.WordParam("brsp", b.Space*20)
	}
	if c := e.color(b.Color.Value); c > 0 {
		e.w.WordParam("brdrcf", c)
	}
}

// side writes a border that is drawn, after the word that names its side.
func (e *exporter) side(word string, b document.Border) {
	if b.Visible() {
		e.w.Word(word)
		e.borderWords(b)
	}
}

var alignmentWords = map[string]string{"center": "qc", "right": "qr", "end": "qr", "both": "qj", "justify": "qj",
	"distribute": "qd"}

var tabWords = map[string]string{"center": "tqc", "end": "tqr", "right": "tqr", "decimal": "tqdec"}

var leaderWords = map[string]string{"dot": "tldot", "middleDot": "tlmdot", "hyphen": "tlhyph", "underscore": "tlul",
	"heavy": "tlth"}

func (e *exporter) paragraphWords(f document.ParagraphFormat) {
	w := e.w
	if f.RightToLeft {
		w.Word("rtlpar")
	}
	if word := alignmentWords[f.Alignment.String()]; word != "" {
		w.Word(word)
	} else {
		w.Word("ql")
	}
	for _, v := range []struct {
		word string
		n    document.Twips
	}{{"li", f.IndentStart}, {"ri", f.IndentEnd}, {"fi", f.FirstLineIndent}, {"sb", f.SpaceBefore}, {"sa", f.SpaceAfter}} {
		if v.n != 0 {
			w.WordParam(v.word, int(v.n))
		}
	}
	if f.AutoBefore {
		w.WordParam("sbauto", 1)
	}
	if f.AutoAfter {
		w.WordParam("saauto", 1)
	}
	switch v := int(f.LineSpacing.Value); f.LineSpacing.Rule {
	case document.LineMultiple:
		if v != 240 && v > 0 {
			w.WordParam("sl", v)
			w.WordParam("slmult", 1)
		}
	case document.LineAtLeast:
		w.WordParam("sl", v)
		w.WordParam("slmult", 0)
	case document.LineExactly:
		w.WordParam("sl", -v)
		w.WordParam("slmult", 0)
	}
	if f.KeepNext {
		w.Word("keepn")
	}
	if f.KeepLines {
		w.Word("keep")
	}
	if f.PageBreakBefore {
		w.Word("pagebb")
	}
	if !f.WidowControl {
		w.Word("nowidctlpar")
	}
	if f.ContextualSpacing {
		w.Word("contextualspace")
	}
	if f.OutlineLevel >= 0 && f.OutlineLevel < 9 {
		w.WordParam("outlinelevel", f.OutlineLevel)
	}
	if c := e.color(f.Fill); c > 0 {
		w.WordParam("cbpat", c)
	}
	e.side("brdrt", f.BorderTop)
	e.side("brdrl", f.BorderLeft)
	e.side("brdrb", f.BorderBottom)
	e.side("brdrr", f.BorderRight)
	e.side("brdrbtw", f.BorderBetween)
	for _, t := range f.Tabs {
		if t.Alignment == "clear" {
			continue
		}
		if word := tabWords[t.Alignment]; word != "" {
			w.Word(word)
		}
		if word := leaderWords[t.Leader]; word != "" {
			w.Word(word)
		}
		if t.Alignment == "bar" {
			w.WordParam("tb", int(t.Position))
		} else {
			w.WordParam("tx", int(t.Position))
		}
	}
}

// styleSheet writes the paragraph and character styles with their own
// formatting and that of the styles they are based on.
func (e *exporter) styleSheet() {
	if len(e.styles) == 0 {
		return
	}
	byID := map[string]document.Style{}
	for _, s := range e.styles {
		byID[s.ID] = s
	}
	w := e.w
	w.OpenGroup()
	w.Word("stylesheet")
	for _, s := range e.styles {
		n := e.styleNumber[s.ID]
		chain := []document.Style{s}
		for p, ok := byID[s.BasedOn]; ok && len(chain) < 12; p, ok = byID[p.BasedOn] {
			chain = append(chain, p)
		}
		if s.Type == document.CharacterStyle {
			w.OpenGroup()
			w.Symbol('*')
			w.WordParam("cs", n)
			w.Word("additive")
		} else {
			w.OpenGroup()
			w.WordParam("s", n)
		}
		if based, ok := e.styleNumber[s.BasedOn]; ok && s.BasedOn != "" {
			w.WordParam("sbasedon", based)
		}
		if next, ok := e.styleNumber[s.Next]; ok && s.Next != "" {
			w.WordParam("snext", next)
		}
		run := document.RunFormat{Scale: 100, Size: 24}
		para := document.ParagraphFormat{WidowControl: true, OutlineLevel: 9, LineSpacing: document.LineSpacing{Value: 240}}
		for i := len(chain) - 1; i >= 0; i-- {
			overlayRun(&run, chain[i].RunProperties())
			if s.Type == document.ParagraphStyle {
				overlayParagraph(&para, chain[i].ParagraphProperties())
			}
		}
		if s.Type == document.ParagraphStyle {
			e.paragraphWords(para)
		}
		e.runWords(run)
		w.Text(strings.ReplaceAll(s.Name, ";", ",") + ";")
		w.CloseGroup()
	}
	w.CloseGroup()
	w.Newline()
}

func apply[T any](to *T, from document.Opt[T]) {
	if v, ok := from.Get(); ok {
		*to = v
	}
}

func overlayRun(f *document.RunFormat, p document.RunProperties) {
	apply(&f.ASCII, p.ASCII.Name)
	apply(&f.Bold, p.Bold)
	apply(&f.Italic, p.Italic)
	apply(&f.Caps, p.Caps)
	apply(&f.SmallCaps, p.SmallCaps)
	apply(&f.Strike, p.Strike)
	apply(&f.Hidden, p.Hidden)
	apply(&f.Size, p.Size)
	if c, ok := p.Color.Get(); ok {
		f.Color = c.Value
	}
	if u, ok := p.Underline.Get(); ok {
		f.Underline = u.Style
	}
	apply(&f.VerticalAlign, p.VerticalAlign)
}

func overlayParagraph(f *document.ParagraphFormat, p document.ParagraphProperties) {
	apply(&f.Alignment, p.Alignment)
	apply(&f.IndentStart, p.IndentStart)
	apply(&f.IndentEnd, p.IndentEnd)
	if v, ok := p.FirstLine.Get(); ok {
		f.FirstLineIndent = v
	}
	if v, ok := p.Hanging.Get(); ok {
		f.FirstLineIndent = -v
	}
	apply(&f.SpaceBefore, p.SpaceBefore)
	apply(&f.SpaceAfter, p.SpaceAfter)
	apply(&f.LineSpacing, p.LineSpacing)
	apply(&f.KeepNext, p.KeepNext)
	apply(&f.KeepLines, p.KeepLines)
	apply(&f.PageBreakBefore, p.PageBreakBefore)
	apply(&f.OutlineLevel, p.OutlineLevel)
}

// listTables writes the list table and the list override table for the lists
// the text uses.
func (e *exporter) listTables() {
	if len(e.lists) == 0 {
		return
	}
	w := e.w
	numbering := e.d.Numbering()
	var lists []document.List
	w.OpenDestination("listtable")
	for i, id := range e.lists {
		l, _ := numbering.List(id)
		lists = append(lists, l)
		w.OpenGroup()
		w.Word("list")
		for _, lv := range l.Levels {
			e.level(lv)
		}
		w.WordParam("listid", i+1)
		w.CloseGroup()
		w.Newline()
	}
	w.CloseGroup()
	w.OpenDestination("listoverridetable")
	for i, l := range lists {
		w.OpenGroup()
		w.Word("listoverride")
		w.WordParam("listid", i+1)
		highest := -1
		for level, o := range l.StartOverrides {
			if o.IsSet() {
				highest = level
			}
		}
		w.WordParam("listoverridecount", highest+1)
		for level := range highest + 1 {
			w.OpenGroup()
			w.Word("lfolevel")
			if v, ok := l.StartOverrides[level].Get(); ok {
				w.Word("listoverridestartat")
				w.WordParam("levelstartat", v)
			}
			w.CloseGroup()
		}
		w.WordParam("ls", i+1)
		w.CloseGroup()
	}
	w.CloseGroup()
	w.Newline()
}

func (e *exporter) level(lv document.ListLevel) {
	w := e.w
	format := lv.Format
	if format == "" {
		format = "decimal"
	}
	nfc, _ := rtfread.NumberFormat(format)
	jc := 0
	switch lv.Justification.String() {
	case "center":
		jc = 1
	case "right", "end":
		jc = 2
	}
	follow := 0
	switch lv.Suffix {
	case "space":
		follow = 1
	case "nothing":
		follow = 2
	}
	w.OpenGroup()
	w.Word("listlevel")
	w.WordParam("levelnfc", nfc)
	w.WordParam("levelnfcn", nfc)
	w.WordParam("leveljc", jc)
	w.WordParam("leveljcn", jc)
	w.WordParam("levelfollow", follow)
	w.WordParam("levelstartat", lv.Start)
	// The length, then the text, with the level a number stands for as a
	// byte below 9 (RTF 1.9.1, "List Level").
	var text []rune
	var places []byte
	s := lv.Text
	for s != "" && len(text) < 60 {
		if len(s) > 1 && s[0] == '%' && s[1] >= '1' && s[1] <= '9' {
			places = append(places, byte(len(text)+1))
			text = append(text, rune(s[1]-'1'))
			s = s[2:]
			continue
		}
		r, n := utf8.DecodeRuneInString(s)
		if r >= 9 {
			text = append(text, r)
		}
		s = s[n:]
	}
	w.OpenGroup()
	w.Word("leveltext")
	w.Hex(byte(len(text)))
	for _, r := range text {
		if r < 9 {
			w.Hex(byte(r))
		} else {
			w.Text(string(r))
		}
	}
	w.Text(";")
	w.CloseGroup()
	w.OpenGroup()
	w.Word("levelnumbers")
	for _, p := range places {
		w.Hex(p)
	}
	w.Text(";")
	w.CloseGroup()
	var para document.ParagraphFormat
	overlayParagraph(&para, lv.Paragraph)
	if name, ok := lv.Run.ASCII.Name.Get(); ok {
		w.WordParam("f", e.font(name))
	}
	w.WordParam("fi", int(para.FirstLineIndent))
	w.WordParam("li", int(para.IndentStart))
	w.CloseGroup()
}
