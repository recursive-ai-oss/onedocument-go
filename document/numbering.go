package document

import (
	"iter"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/markup"
)

// ListLevel is one of the nine levels of a list definition.
type ListLevel struct {
	// Start is the number of the first item.
	Start int
	// Format is the number format, such as "decimal", "upperRoman",
	// "lowerLetter", "bullet" or "none"; "" reads as "decimal".
	Format string
	// Text is the pattern of the label, in which %1 to %9 stand for the
	// numbers of the levels, such as "%1." or "%1.%2". For a bullet it is the
	// bullet character.
	Text string
	// Suffix follows the label: "tab" (also ""), "space" or "nothing".
	Suffix        string
	Justification Alignment
	// Legal shows every number of the label in decimal.
	Legal bool
	// RestartAfter limits what restarts the level: it starts again after a
	// paragraph of a level above the one-based RestartAfter; 0 means never.
	// Unset, any higher level restarts it.
	RestartAfter Opt[int]
	// Style is the id of the paragraph style tied to the level.
	Style     string
	Paragraph ParagraphProperties
	Run       RunProperties
}

type listLevel struct {
	ListLevel
	node markup.Node
}

type abstractList struct {
	id                      int
	styleLink, numStyleLink string
	levels                  [9]*listLevel
}

type listInstance struct {
	id, abstract int
	start        [9]Opt[int]
	levels       [9]*listLevel // replaced levels
}

type numberingSheet struct {
	d         *Document
	abstracts map[int]*abstractList
	instances map[int]*listInstance
	order     []int
}

func (d *Document) lists() *numberingSheet {
	return d.current().numbering.get(struct{}{}, d.loadNumbering)
}

func parseLevel(n markup.Node) *listLevel {
	l := &listLevel{node: n}
	l.Start, _ = childInt(n, "start")
	l.Format, _ = childVal(n, "numFmt")
	if l.Format == "" {
		l.Format = "decimal"
	}
	l.Text, _ = childVal(n, "lvlText")
	l.Suffix, _ = childVal(n, "suff")
	if v, ok := childVal(n, "lvlJc"); ok {
		l.Justification, _ = parseAlignment(v)
	}
	l.Legal = onChild(n, "isLgl")
	if v, ok := childInt(n, "lvlRestart"); ok {
		l.RestartAfter = Set(v)
	}
	l.Style, _ = childVal(n, "pStyle")
	l.Paragraph = parseParagraphProperties(child(n, "pPr"))
	l.Run = parseRunProperties(child(n, "rPr"))
	return l
}

func levelIndex(n markup.Node) (int, bool) {
	i, ok := intAttr(n, "ilvl")
	return i, ok && i >= 0 && i <= 8
}

func (d *Document) loadNumbering() *numberingSheet {
	s := &numberingSheet{d: d, abstracts: map[int]*abstractList{}, instances: map[int]*listInstance{}}
	for n := range kids(d.secondary("numbering", "numbering")) {
		switch wName(n) {
		case "abstractNum":
			id, ok := intAttr(n, "abstractNumId")
			if !ok {
				continue
			}
			a := &abstractList{id: id}
			a.styleLink, _ = childVal(n, "styleLink")
			a.numStyleLink, _ = childVal(n, "numStyleLink")
			for l := range kids(n) {
				if i, ok := levelIndex(l); ok && isW(l, "lvl") {
					a.levels[i] = parseLevel(l)
				}
			}
			s.abstracts[id] = a
		case "num":
			id, ok := intAttr(n, "numId")
			if !ok {
				continue
			}
			in := &listInstance{id: id}
			if in.abstract, ok = childInt(n, "abstractNumId"); !ok {
				in.abstract = -1
			}
			for o := range kids(n) {
				i, ok := levelIndex(o)
				if !ok || !isW(o, "lvlOverride") {
					continue
				}
				if v, ok := childInt(o, "startOverride"); ok {
					in.start[i] = Set(v)
				}
				if l := child(o, "lvl"); !l.IsZero() {
					in.levels[i] = parseLevel(l)
				}
			}
			if s.instances[id] == nil {
				s.order = append(s.order, id)
			}
			s.instances[id] = in
		}
	}
	return s
}

// abstract returns the definition a list uses, following numbering style links.
func (s *numberingSheet) abstract(numID int) *abstractList {
	in := s.instances[numID]
	if in == nil {
		s.d.once("docx.num-missing", itoa(numID), "a paragraph names the missing list "+itoa(numID))
		return nil
	}
	a := s.abstracts[in.abstract]
	seen := map[*abstractList]bool{}
	for a != nil && a.numStyleLink != "" && !seen[a] {
		seen[a] = true
		var next *abstractList
		if st := s.d.sheet().byID[a.numStyleLink]; st != nil {
			if target := s.instances[st.para.NumID.v]; target != nil {
				next = s.abstracts[target.abstract]
			}
		}
		if next == nil || seen[next] {
			s.d.once("docx.num-link-broken", a.numStyleLink, "a numbering style link leads nowhere")
			break
		}
		a = next
	}
	if a == nil {
		s.d.once("docx.num-abstract-missing", itoa(numID), "the list "+itoa(numID)+" has no definition")
	}
	return a
}

// defined is level for a level the list need not have.
func (s *numberingSheet) defined(numID, level int) *listLevel {
	a := s.abstract(numID)
	if a == nil {
		return nil
	}
	if l := s.instances[numID].levels[level]; l != nil {
		return l
	}
	return a.levels[level]
}

// level returns the definition of a level of a list, or nil.
func (s *numberingSheet) level(numID, level int) *listLevel {
	a := s.abstract(numID)
	if a == nil || level < 0 || level > 8 {
		return nil
	}
	if l := s.instances[numID].levels[level]; l != nil {
		return l
	}
	l := a.levels[level]
	if l == nil {
		s.d.once("docx.num-level-missing", itoa(numID), "the list "+itoa(numID)+" lacks a level")
	}
	return l
}

func (s *numberingSheet) levelOfStyle(numID int, style string) (int, bool) {
	a := s.abstract(numID)
	if a == nil {
		return 0, false
	}
	for i, l := range a.levels {
		if l != nil && l.Style == style {
			return i, true
		}
	}
	return 0, false
}

// Numbering is the list definitions of a document.
type Numbering struct{ d *Document }

// Numbering returns the list definitions.
func (d *Document) Numbering() Numbering { return Numbering{d} }

// List is a list paragraphs can belong to.
type List struct {
	// ID is what paragraphs refer to.
	ID int
	// DefinitionID is the definition the list takes its levels from. Lists
	// that share one continue each other's numbers.
	DefinitionID int
	// Levels holds the levels in effect; a level that is not defined is zero.
	Levels [9]ListLevel
	// StartOverrides restart levels the first time the list is used.
	StartOverrides [9]Opt[int]
}

// List returns the list with the id.
func (n Numbering) List(id int) (List, bool) {
	s := n.d.lists()
	in := s.instances[id]
	if in == nil {
		return List{}, false
	}
	l := List{ID: id, DefinitionID: in.abstract, StartOverrides: in.start}
	if a := s.abstract(id); a != nil {
		l.DefinitionID = a.id
		for i := range l.Levels {
			if lv := s.level(id, i); lv != nil {
				l.Levels[i] = lv.ListLevel
			}
		}
	}
	return l, true
}

// Lists iterates over the lists in the order they are defined.
func (n Numbering) Lists() iter.Seq[List] {
	return func(yield func(List) bool) {
		for _, id := range n.d.lists().order {
			l, _ := n.List(id)
			if !yield(l) {
				return
			}
		}
	}
}

// ListDefinition describes a list to add.
type ListDefinition struct {
	// Levels holds up to nine levels, outermost first. Missing levels repeat
	// the last one given, numbered in their own right.
	Levels []ListLevel
}

func indented(level int) ParagraphProperties {
	return ParagraphProperties{IndentStart: Set(Twips(720 * (level + 1))), Hanging: Set(Twips(360))}
}

// BulletList returns the definition of a bulleted list in the form Word
// creates.
func BulletList() ListDefinition {
	var def ListDefinition
	for i := range 9 {
		bullet, font := "\uf0b7", "Symbol"
		switch i % 3 {
		case 1:
			bullet, font = "o", "Courier New"
		case 2:
			bullet, font = "\uf0a7", "Wingdings"
		}
		f := Font{Name: Set(font)}
		def.Levels = append(def.Levels, ListLevel{Start: 1, Format: "bullet", Text: bullet, Paragraph: indented(i),
			Run: RunProperties{ASCII: f, HighANSI: f, ComplexScript: f, FontHint: Set("default")}})
	}
	return def
}

// NumberedList returns the definition of a numbered list in the form Word
// creates: 1., a., i., and again.
func NumberedList() ListDefinition {
	var def ListDefinition
	for i := range 9 {
		format := [3]string{"decimal", "lowerLetter", "lowerRoman"}[i%3]
		p := indented(i)
		jc := AlignStart
		if i%3 == 2 {
			jc, p.Hanging = AlignEnd, Set(Twips(180))
		}
		def.Levels = append(def.Levels, ListLevel{Start: 1, Format: format, Text: "%" + itoa(i+1) + ".", Justification: jc, Paragraph: p})
	}
	return def
}

func (n Numbering) newIDs(root markup.Node) (abstractID, numID int) {
	numID = 1
	for c := range kids(root) {
		if v, ok := intAttr(c, "abstractNumId"); ok && isW(c, "abstractNum") {
			abstractID = max(abstractID, v+1)
		}
		if v, ok := intAttr(c, "numId"); ok && isW(c, "num") {
			numID = max(numID, v+1)
		}
	}
	return abstractID, numID
}

func insertNum(root markup.Node, fragment string) (markup.Node, error) {
	if c := root.Child(nsW, "numIdMacAtCleanup"); !c.IsZero() {
		return c.InsertXMLBefore(fragment)
	}
	return root.AppendXML(fragment)
}

// AddList defines a new list and returns its id for [Paragraph.SetList],
// creating the numbering part if the document has none.
func (n Numbering) AddList(def ListDefinition) (int, error) {
	if len(def.Levels) == 0 || len(def.Levels) > 9 {
		return 0, invalid("docx.list", "a list has one to nine levels")
	}
	root, err := n.d.ensurePart("numbering", "")
	if err != nil {
		return 0, err
	}
	abstractID, numID := n.newIDs(root)
	t := writer(root)
	var levels strings.Builder
	for i := range 9 {
		l := def.Levels[min(i, len(def.Levels)-1)]
		format := l.Format
		if format == "" {
			format = "decimal"
		}
		text := l.Text
		if i >= len(def.Levels) && format != "bullet" {
			text = "%" + itoa(i+1) + "."
		}
		inner := t.el("start", "", "val", itoa(l.Start)) + t.el("numFmt", "", "val", format)
		if v, ok := l.RestartAfter.Get(); ok {
			inner += t.el("lvlRestart", "", "val", itoa(v))
		}
		if l.Style != "" {
			inner += t.el("pStyle", "", "val", l.Style)
		}
		if l.Legal {
			inner += t.el("isLgl", "")
		}
		if l.Suffix != "" {
			inner += t.el("suff", "", "val", l.Suffix)
		}
		inner += t.el("lvlText", "", "val", text) + t.el("lvlJc", "", "val", l.Justification.String())
		levels.WriteString(t.el("lvl", inner, "ilvl", itoa(i)))
	}
	fragment := t.el("abstractNum", t.el("multiLevelType", "", "val", "hybridMultilevel")+levels.String(), "abstractNumId", itoa(abstractID))
	var a markup.Node
	if first := root.Child(nsW, "num"); !first.IsZero() {
		a, err = first.InsertXMLBefore(fragment)
	} else {
		a, err = insertNum(root, fragment)
	}
	if err != nil {
		return 0, err
	}
	i := 0
	for lvl := range a.Elements() {
		if !isW(lvl, "lvl") {
			continue
		}
		l := def.Levels[min(i, len(def.Levels)-1)]
		i++
		pPr, err := lvl.AppendXML(t.el("pPr", ""))
		if err == nil {
			err = writeParagraphProperties(pPr, l.Paragraph)
		}
		if err == nil {
			err = dropEmpty(pPr)
		}
		if err != nil {
			return 0, err
		}
		rPr, err := lvl.AppendXML(t.el("rPr", ""))
		if err == nil {
			err = writeRunProperties(rPr, l.Run)
		}
		if err == nil {
			err = dropEmpty(rPr)
		}
		if err != nil {
			return 0, err
		}
	}
	if _, err := insertNum(root, t.el("num", t.el("abstractNumId", "", "val", itoa(abstractID)), "numId", itoa(numID))); err != nil {
		return 0, err
	}
	return numID, nil
}

// Restart makes a new list from the definition of numID whose level starts at
// start, and returns its id. Paragraphs given that list begin again.
func (n Numbering) Restart(numID, level, start int) (int, error) {
	s := n.d.lists()
	in := s.instances[numID]
	if in == nil || level < 0 || level > 8 || start < 0 {
		return 0, invalid("docx.list", "no such list, level or start")
	}
	root, err := n.d.ensurePart("numbering", "")
	if err != nil {
		return 0, err
	}
	_, id := n.newIDs(root)
	t := writer(root)
	_, err = insertNum(root, t.el("num", t.el("abstractNumId", "", "val", itoa(in.abstract))+
		t.el("lvlOverride", t.el("startOverride", "", "val", itoa(start)), "ilvl", itoa(level)), "numId", itoa(id)))
	return id, err
}

// Label is the number or bullet Word puts before a list paragraph.
type Label struct {
	// Text is the label as it reads, "" for a level that shows nothing.
	Text         string
	NumID, Level int
	// Number is the value of the paragraph's own level.
	Number int
	// Format is the number format of the level.
	Format string
	// Suffix follows the label: "tab", "space" or "nothing".
	Suffix        string
	Justification Alignment
	// Run is the formatting of the label itself.
	Run RunFormat
}

// ListLabel returns the label of a list paragraph. Numbers are counted the way
// Word counts them: the body, the headers and footers, the footnotes, the
// endnotes, the comments and the body's text boxes each count on their own. The
// labels of the whole document are worked out on first use and kept until it is
// edited.
func (p Paragraph) ListLabel() (Label, bool) {
	l, ok := p.d.current().labels.get(struct{}{}, p.d.countLabels)[p.node]
	if !ok {
		return Label{}, false
	}
	direct := parseRunProperties(child(p.pPr(), "rPr"))
	if lv := p.d.lists().level(l.NumID, l.Level); lv != nil {
		direct.overlay(&lv.Run)
	}
	l.Run = *p.runFormat(&direct)
	return l, true
}

type counter struct {
	value [9]int
	used  [9]bool
}

// countLabels numbers every list paragraph of the document.
func (d *Document) countLabels() map[markup.Node]Label {
	out := map[markup.Node]Label{}
	stories, err := d.Stories()
	if err != nil {
		return out
	}
	flows := map[int][]*Story{}
	// Text boxes form one flow for each kind of story that holds them.
	var host StoryKind
	parts := map[markup.Node]*Story{}
	for _, s := range stories {
		switch s.kind {
		case TextBoxStory:
			flows[10+int(host)] = append(flows[10+int(host)], s)
			continue
		case HeaderStory, FooterStory:
			host = HeaderStory
			parts[s.node] = s
			continue
		}
		host = s.kind
		flows[int(s.kind)] = append(flows[int(s.kind)], s)
	}
	// Headers and footers count as one flow, section by section.
	sections, _ := d.Sections()
	for _, sec := range sections {
		for _, ref := range []struct {
			footer bool
			typ    HeaderType
		}{{false, EvenHeader}, {false, DefaultHeader}, {true, EvenHeader}, {true, DefaultHeader}, {true, FirstHeader}, {false, FirstHeader}} {
			if s := sec.own(ref.footer, ref.typ); s != nil && parts[s.node] != nil {
				delete(parts, s.node)
				flows[int(HeaderStory)] = append(flows[int(HeaderStory)], s)
			}
		}
	}
	sheet := d.lists()
	for _, key := range slices.Sorted(maps.Keys(flows)) {
		flow := flows[key]
		counters := map[*abstractList]*counter{}
		seen := map[int]bool{}
		for _, story := range flow {
			for p := range story.Paragraphs() {
				direct := p.Direct()
				_, numID, level, _ := p.styled(&direct)
				if numID == 0 {
					continue
				}
				a := sheet.abstract(numID)
				lv := sheet.level(numID, level)
				if a == nil || lv == nil {
					continue
				}
				c := counters[a]
				if c == nil {
					c = &counter{}
					counters[a] = c
				}
				if !seen[numID] {
					seen[numID] = true
					for i, o := range sheet.instances[numID].start {
						if o.set {
							c.used[i] = false
						}
					}
				}
				if c.used[level] {
					c.value[level]++
				} else {
					c.value[level], c.used[level] = sheet.startOf(numID, level), true
				}
				for j := level + 1; j < 9; j++ {
					restart := j
					if other := sheet.defined(numID, j); other != nil {
						restart = other.RestartAfter.Or(j)
					}
					if level < restart {
						c.used[j] = false
					}
				}
				l := Label{NumID: numID, Level: level, Number: c.value[level], Format: lv.Format, Suffix: lv.Suffix, Justification: lv.Justification}
				if l.Suffix == "" {
					l.Suffix = "tab"
				}
				l.Text = sheet.labelText(numID, lv, c)
				out[p.node] = l
			}
		}
	}
	return out
}

func (s *numberingSheet) startOf(numID, level int) int {
	if v, ok := s.instances[numID].start[level].Get(); ok {
		return v
	}
	if l := s.level(numID, level); l != nil {
		return l.Start
	}
	return 0
}

// maxLabel bounds the text of one label, which a file could otherwise make
// arbitrarily long for every paragraph.
const maxLabel = 512

func (s *numberingSheet) labelText(numID int, lv *listLevel, c *counter) string {
	text := lv.Text
	if len(text) > maxLabel {
		cut := maxLabel
		for !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut]
		s.d.once("docx.label-too-long", itoa(numID), "a list label is cut short")
	}
	if lv.Format == "bullet" {
		return text
	}
	var b strings.Builder
	for i := 0; i < len(text) && b.Len() < maxLabel; i++ {
		if text[i] != '%' || i+1 >= len(text) || text[i+1] < '1' || text[i+1] > '9' {
			b.WriteByte(text[i])
			continue
		}
		k := int(text[i+1] - '1')
		i++
		other := s.level(numID, k)
		if other == nil {
			continue
		}
		v := c.value[k]
		if !c.used[k] {
			v = s.startOf(numID, k)
		}
		format := other.Format
		if lv.Legal && format != "decimalZero" {
			format = "decimal"
		}
		b.WriteString(formatNumber(v, format))
	}
	return b.String()
}

var (
	ones = []string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven", "twelve",
		"thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen"}
	tens     = []string{"", "", "twenty", "thirty", "forty", "fifty", "sixty", "seventy", "eighty", "ninety"}
	ordinals = map[string]string{"one": "first", "two": "second", "three": "third", "five": "fifth", "eight": "eighth",
		"nine": "ninth", "twelve": "twelfth"}
)

// cardinal spells a number below a million in English.
func cardinal(n int) string {
	switch {
	case n < 20:
		return ones[n]
	case n < 100:
		if n%10 == 0 {
			return tens[n/10]
		}
		return tens[n/10] + "-" + ones[n%10]
	case n < 1000:
		s := ones[n/100] + " hundred"
		if n%100 != 0 {
			s += " " + cardinal(n%100)
		}
		return s
	}
	s := cardinal(n/1000) + " thousand"
	if n%1000 != 0 {
		s += " " + cardinal(n%1000)
	}
	return s
}

func ordinalWords(n int) string {
	s := cardinal(n)
	i := strings.LastIndexAny(s, " -") + 1
	last := s[i:]
	switch {
	case ordinals[last] != "":
		last = ordinals[last]
	case strings.HasSuffix(last, "y"):
		last = strings.TrimSuffix(last, "y") + "ieth"
	default:
		last += "th"
	}
	return s[:i] + last
}

func capitalise(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

func roman(n int) string {
	var b strings.Builder
	for _, r := range []struct {
		v int
		s string
	}{{1000, "m"}, {900, "cm"}, {500, "d"}, {400, "cd"}, {100, "c"}, {90, "xc"}, {50, "l"}, {40, "xl"}, {10, "x"}, {9, "ix"}, {5, "v"}, {4, "iv"}, {1, "i"}} {
		for n >= r.v {
			b.WriteString(r.s)
			n -= r.v
		}
	}
	return b.String()
}

// formatNumber writes n in a number format (ECMA-376 Part 1, 17.18.59). A
// format that is not produced, and a value a format cannot show, give decimal.
func formatNumber(n int, format string) string {
	const big = 32767 // the largest number Word formats otherwise than in digits
	ok := n > 0 && n <= big
	switch format {
	case "none":
		return ""
	case "decimalZero":
		if n >= 0 && n < 10 {
			return "0" + itoa(n)
		}
	case "upperRoman":
		if ok {
			return strings.ToUpper(roman(n))
		}
	case "lowerRoman":
		if ok {
			return roman(n)
		}
	case "upperLetter", "lowerLetter":
		if ok && n <= 26*30 {
			c := byte('a')
			if format == "upperLetter" {
				c = 'A'
			}
			return strings.Repeat(string(rune(c+byte((n-1)%26))), (n-1)/26+1)
		}
	case "ordinal":
		if n >= 0 {
			suffix := "th"
			if n%100 < 11 || n%100 > 13 {
				switch n % 10 {
				case 1:
					suffix = "st"
				case 2:
					suffix = "nd"
				case 3:
					suffix = "rd"
				}
			}
			return itoa(n) + suffix
		}
	case "cardinalText":
		if n >= 0 && n < 1_000_000 {
			return capitalise(cardinal(n))
		}
	case "ordinalText":
		if n > 0 && n < 1_000_000 {
			return capitalise(ordinalWords(n))
		}
	case "decimalEnclosedCircle":
		if n >= 1 && n <= 20 {
			return string(rune(0x2460 + n - 1))
		}
	case "decimalFullWidth":
		return strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return r - '0' + '０'
			}
			return r
		}, itoa(n))
	case "chicago":
		if ok && n <= 4*30 {
			return strings.Repeat([]string{"*", "†", "‡", "§"}[(n-1)%4], (n-1)/4+1)
		}
	case "hex":
		if n >= 0 {
			const digits = "0123456789ABCDEF"
			out := []byte{digits[n%16]}
			for n /= 16; n > 0; n /= 16 {
				out = append(out, digits[n%16])
			}
			slices.Reverse(out)
			return string(out)
		}
	case "numberInDash":
		return "- " + itoa(n) + " -"
	}
	return itoa(n)
}
