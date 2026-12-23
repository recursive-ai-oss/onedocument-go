package redact

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/internal/leak"
	"recursiveai.org/go/onedocument/internal/scrub"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func category(d *scrub.Doc, q *opc.Part) string {
	ct := strings.ToLower(q.ContentType())
	has := func(s string) bool { return strings.Contains(ct, s) }
	switch {
	case has("comment"):
		return "comments"
	case has("header+") || has("footer+"):
		return "headers-footers"
	case has("footnotes") || has("endnotes"):
		return "notes"
	case has("notesslide") || has("notesmaster"):
		return "speaker-notes"
	case has("slidelayout") || has("slidemaster"):
		return "layouts-masters"
	case has("chart"):
		return "chart"
	case has("sharedstrings"):
		return "shared-strings"
	case has("-properties+"):
		return "properties"
	case strings.Contains(strings.ToLower(q.Name()), "/customxml/"):
		return "custom-xml"
	case q == d.Pkg.MainPart() && d.Kind == scrub.Word:
		return "body"
	case has("worksheet"):
		return "sheet"
	case has("slide+"):
		return "slide"
	}
	return "other"
}

func (j *job) part(d *scrub.Doc, q *opc.Part) {
	if len(j.matches(q.Name())) > 0 {
		j.gap(PartName, q.Name())
	}
	if ct := strings.ToLower(q.ContentType()); strings.Contains(ct, "vbaproject") || strings.HasSuffix(ct, "/rtf") {
		j.gap(OpaquePart, q.Name())
	}
	if scrub.IsXML(q) && d.Err(q) == nil {
		j.count(category(d, q), q.Name(), j.xml(d, q))
		return
	}
	data, err := q.Data()
	if err != nil {
		j.gap(OpaquePart, q.Name())
		return
	}
	if scrub.IsXML(q) {
		j.gap(PartNotXML, q.Name())
	}
	if bytes.HasPrefix(data, []byte("PK\x03\x04")) {
		if j.depth < 4 {
			j.depth++
			before := j.report.Replacements
			out, err := j.run(data, false)
			j.depth--
			if err == nil {
				// An embedded package is rewritten only when something in it
				// matched, so that others keep their bytes.
				if j.report.Replacements != before || len(leak.Search(data, j.needles, j.lim).Hits) > 0 {
					q.SetData(out)
				}
				return
			}
		}
		j.gap(EmbeddedPackage, q.Name())
	}
	var out []byte
	n := 0
	if bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
		out, n = j.png(data)
	} else {
		out, n = j.binary(data, strings.HasPrefix(q.ContentType(), "image/"))
	}
	if n > 0 {
		q.SetData(out)
		j.count("binary-overwrite", q.Name(), n)
	}
}

// binary writes X over the matches found in the bytes of a part that has no
// text to edit, keeping its length.
func (j *job) binary(data []byte, image bool) ([]byte, int) {
	out, n := slices.Clone(data), 0
	for _, needle := range j.needles {
		if needle.Pattern != nil {
			continue
		}
		for i, form := range leak.Encodings(needle.Literal) {
			filler := []byte{'X'}
			switch i {
			case 1:
				filler = []byte{'X', 0}
			case 2:
				filler = []byte{0, 'X'}
			}
			for at := 0; len(form) > 0; {
				k := bytes.Index(out[at:], form)
				if k < 0 {
					break
				}
				at += k
				for b := range form {
					out[at+b] = filler[b%len(filler)]
				}
				at += len(form)
				n++
			}
		}
	}
	// Patterns run over printable runs. In a picture, short matches turn up by
	// chance in compressed pixels, so more is asked of them.
	shortest, run := 4, 1
	if image {
		shortest, run = 6, 8
	}
	for _, re := range j.res[:len(j.res)] {
		i := slices.IndexFunc(j.needles, func(n leak.Needle) bool { return n.Pattern == re })
		if i < 0 {
			continue
		}
		for _, m := range printableRun.FindAllIndex(out, -1) {
			if m[1]-m[0] < max(run, 4) {
				continue
			}
			for _, f := range re.FindAllIndex(out[m[0]:m[1]], -1) {
				if f[1]-f[0] >= shortest {
					for b := m[0] + f[0]; b < m[0]+f[1]; b++ {
						out[b] = 'X'
					}
					n++
				}
			}
		}
	}
	return out, n
}

var printableRun = regexp.MustCompile(`[ -~]{4,}`)

// png drops the text chunks that hold a match (PNG 11.3.3).
func (j *job) png(data []byte) ([]byte, int) {
	out := slices.Clone(data[:8])
	n, at := 0, 8
	for at+12 <= len(data) {
		size := int(binary.BigEndian.Uint32(data[at:]))
		if size < 0 || size > len(data)-at-12 {
			break
		}
		chunk := data[at : at+12+size]
		at += len(chunk)
		switch string(chunk[4:8]) {
		case "tEXt", "zTXt", "iTXt", "eXIf":
			single := append(slices.Clone(data[:8]), chunk...)
			if len(leak.Search(single, j.needles, j.lim).Hits) > 0 {
				n++
				continue
			}
		}
		if crc32.ChecksumIEEE(chunk[4:len(chunk)-4]) == binary.BigEndian.Uint32(chunk[len(chunk)-4:]) || n == 0 {
			out = append(out, chunk...)
		}
	}
	return append(out, data[at:]...), n
}

// Flags of a piece of a paragraph, which decide the readings it is part of.
const (
	isDeleted uint8 = 1 << iota
	isInserted
	isCode
	inChoice
	inFallback
	isHidden
	isRuby // the phonetic guide above Word text
)

// atom is one piece of text of a paragraph or string.
type atom struct {
	node    markup.Node // the text node; zero for a tab or break, which stays
	element markup.Node
	text    string
	flags   uint8
	cover   []bool
	marks   map[int]int // at a byte where a match starts, its length in characters
}

type unit struct{ atoms []*atom }

// collect gathers the text of a part into units: the text of the runs of a
// paragraph or string is one unit, every other element's text its own.
func collect(root markup.Node) (units []*unit, others []markup.Node) {
	var visit func(n markup.Node, u *unit, flags uint8)
	visit = func(n markup.Node, u *unit, flags uint8) {
		local := n.LocalName()
		switch local {
		case "p", "si", "is", "text", "rPh":
			u = &unit{}
			units = append(units, u)
		case "del", "moveFrom", "delText":
			flags |= isDeleted
		case "ins", "moveTo":
			flags |= isInserted
		case "instrText":
			flags |= isCode
		case "delInstrText":
			flags |= isCode | isDeleted
		case "Choice":
			flags |= inChoice
		case "Fallback":
			flags |= inFallback
		case "rt":
			flags |= isRuby
		case "r":
			rPr := n.Child(n.NamespaceURI(), "rPr")
			if !rPr.Child(scrub.NSW, "vanish").IsZero() {
				flags |= isHidden
			}
		case "tab", "br", "cr", "noBreakHyphen":
			if p := n.Parent().LocalName(); u != nil && (p == "r" || p == "p") {
				t := "\n"
				switch local {
				case "tab":
					t = "\t"
				case "noBreakHyphen":
					t = "-"
				}
				u.atoms = append(u.atoms, &atom{element: n, text: t, flags: flags})
			}
		}
		joins := u != nil && (local == "t" || local == "delText" || local == "instrText" || local == "delInstrText" ||
			// SVG splits one line of text over spans as it likes.
			n.NamespaceURI() == nsSVG)
		var own *unit
		for c := n.FirstChild(); !c.IsZero(); c = c.Next() {
			switch c.Kind() {
			case markup.ElementNode:
				visit(c, u, flags)
			case markup.TextNode, markup.CDATANode:
				into := u
				if !joins {
					if own == nil {
						own = &unit{}
						units = append(units, own)
					}
					into = own
				}
				into.atoms = append(into.atoms, &atom{node: c, element: n, text: c.Text(), flags: flags})
			default:
				others = append(others, c)
			}
		}
	}
	// The XML parser bounds the depth.
	visit(root, nil, 0)
	return units, others
}

const nsSVG = "http://www.w3.org/2000/svg"

// The readings of a unit: each leaves out the pieces with one of its flags,
// and the last two read field codes alone.
var readings = []struct{ without, only uint8 }{
	{inFallback, 0}, {inChoice, 0},
	{inFallback | isDeleted | isCode, 0}, {inChoice | isDeleted | isCode, 0},
	{inFallback | isDeleted | isCode | isHidden, 0},
	{inFallback | isInserted | isCode, 0},
	{inFallback | isRuby | isCode, 0}, {inFallback | isRuby | isDeleted | isCode | isHidden, 0},
	{inFallback, isCode}, {inChoice, isCode},
}

var headerCodes = regexp.MustCompile(`&"[^"]*"|&\d+|&K[0-9A-Fa-f]{6}|&K\d\d[+-]\d{3}|&[A-Za-z+\-]`)

// find marks in the atoms of a unit what each match covers, in every reading,
// and returns how many places match.
func (j *job) find(u *unit) int {
	starts := map[*atom]map[int]bool{}
	for _, r := range readings {
		type span struct {
			a  *atom
			at int // the byte of the atom
		}
		var text []byte
		var from []span
		for _, a := range u.atoms {
			if a.flags&r.without != 0 || a.flags&r.only != r.only {
				continue
			}
			// Format codes of a page header do not print.
			var skip [][]int
			if l := a.element.LocalName(); strings.HasSuffix(l, "Header") || strings.HasSuffix(l, "Footer") {
				skip = headerCodes.FindAllStringIndex(a.text, -1)
			}
			for i := 0; i < len(a.text); i++ {
				if len(skip) > 0 && i >= skip[0][0] {
					i = skip[0][1] - 1
					skip = skip[1:]
					continue
				}
				text = append(text, a.text[i])
				from = append(from, span{a, i})
			}
		}
		s := string(text)
		for _, m := range j.matches(s) {
			first := from[m[0]]
			if starts[first.a] == nil {
				starts[first.a] = map[int]bool{}
			}
			starts[first.a][first.at] = true
			if first.a.marks == nil {
				first.a.marks = map[int]int{}
			}
			first.a.marks[first.at] = max(first.a.marks[first.at], utf8.RuneCountInString(s[m[0]:m[1]]))
			for _, p := range from[m[0]:m[1]] {
				if p.a.cover == nil {
					p.a.cover = make([]bool, len(p.a.text))
				}
				p.a.cover[p.at] = true
			}
		}
	}
	n := 0
	for _, m := range starts {
		n += len(m)
	}
	return n
}

// rewritten is the text of an atom with what is covered taken out and marks
// written where matches start. with returns the mark for a match of n
// characters starting at byte at.
func (a *atom) rewritten(with func(at, n int) string) string {
	var b strings.Builder
	for i := 0; i < len(a.text); i++ {
		if n, ok := a.marks[i]; ok && a.cover[i] {
			b.WriteString(with(i, n))
		}
		if !a.cover[i] {
			b.WriteByte(a.text[i])
		}
	}
	return b.String()
}

func isFormula(local string) bool {
	switch local {
	case "f", "formula", "formula1", "formula2", "definedName":
		return true
	}
	return false
}

func quoted(s string, at int) bool { return strings.Count(s[:at], `"`)%2 == 1 }

var referenceField = regexp.MustCompile(`(?i)^\s*(REF|PAGEREF|NOTEREF)\b`)

func preserve(e markup.Node, s string) {
	if s != strings.TrimSpace(s) && (e.LocalName() == "t" || e.LocalName() == "delText" || e.LocalName() == "instrText") {
		_ = e.SetAttr(markup.XMLNamespace, "space", "preserve")
	}
}

var escapeX = regexp.MustCompile(`_x[0-9A-Fa-f]{4}_`)

func unescapeX(s string) string {
	return escapeX.ReplaceAllStringFunc(s, func(m string) string {
		v, _ := strconv.ParseUint(m[2:6], 16, 32)
		return string(utf16.Decode([]uint16{uint16(v)}))
	})
}

// encoded redacts a value that is stored whole in base64.
func (j *job) encoded(v string) (string, int) {
	packed := strings.Join(strings.Fields(v), "")
	if len(packed) < 12 || len(packed)%4 != 0 {
		return v, 0
	}
	raw, err := base64.StdEncoding.DecodeString(packed)
	if err != nil {
		return v, 0
	}
	out, n := j.binary(raw, false)
	if n == 0 {
		return v, 0
	}
	return base64.StdEncoding.EncodeToString(out), n
}

// xml redacts the text, attribute values and comments of a part.
func (j *job) xml(d *scrub.Doc, q *opc.Part) (count int) {
	root := d.Root(q)
	if d.Kind == scrub.Sheet {
		j.results(d, q)
		for _, c := range d.Cells(q) {
			if c.Node.Is(scrub.NSS, "c") {
				count += j.number(c.Node, j.shown[q][[2]int{c.Col, c.Row}])
			}
		}
	}
	units, others := collect(root)
	for _, n := range others {
		if len(j.matches(n.Text())) > 0 && n.Remove() == nil {
			count++
		}
	}
	// The document may have comments before and after its root.
	for n := root.Parent().FirstChild(); !n.IsZero(); n = n.Next() {
		if n.Kind() == markup.CommentNode && len(j.matches(n.Text())) > 0 && n.Remove() == nil {
			count++
		}
	}
	var broken []markup.Node // formulas that cannot take a mark
	for _, u := range units {
		if j.stop.Stopped() {
			return
		}
		if len(u.atoms) == 1 {
			a := u.atoms[0]
			if a.node.IsZero() || !scrub.Attached(a.node) {
				continue
			}
			// The index of a shared string is not text.
			if l := a.element.LocalName(); l == "v" && scrub.Val(a.element.Parent(), "t") == "s" && a.element.NamespaceURI() == scrub.NSS {
				continue
			}
			if strings.Contains(a.text, "_x") {
				if plain := unescapeX(a.text); plain != a.text && len(j.matches(plain)) > 0 {
					a.text = plain
				}
			}
		}
		n := j.find(u)
		if n == 0 {
			if len(u.atoms) == 1 {
				if v, k := j.encoded(u.atoms[0].text); k > 0 {
					_ = u.atoms[0].node.SetText(v)
					count += k
				}
			}
			continue
		}
		count += n
		for _, a := range u.atoms {
			if a.cover == nil {
				continue
			}
			dropReadings(a.element)
			if a.node.IsZero() && a.element.LocalName() == "noBreakHyphen" {
				scrub.Cut(a.element)
			}
			if a.node.IsZero() || !scrub.Attached(a.node) {
				continue
			}
			local := a.element.LocalName()
			failed := false
			s := a.rewritten(func(at, n int) string {
				removed := string([]rune(a.text[at:])[:min(n, utf8.RuneCountInString(a.text[at:]))])
				switch {
				case isFormula(local) && !quoted(a.text, at):
					if r, _ := utf8.DecodeRuneInString(removed); r >= '0' && r <= '9' {
						failed = true
					}
					return j.identifier(removed)
				case a.flags&isCode != 0 && !quoted(a.text, at) && referenceField.MatchString(a.text):
					return j.identifier(removed)
				}
				return j.mark(n)
			})
			if failed && local == "f" {
				broken = append(broken, a.element)
				continue
			}
			if a.node.SetText(s) == nil {
				preserve(a.element, s)
			}
		}
	}
	if len(broken) > 0 {
		for _, f := range broken {
			scrub.Cut(f)
		}
		d.DropCalcChain()
	}
	for _, e := range scrub.Elements(root) {
		if scrub.Attached(e) {
			count += j.attributes(e)
		}
	}
	return count
}

// dropReadings removes how the text around e is pronounced, which would go on
// saying what was removed: the phonetic runs of a string (ECMA-376 Part 1,
// 18.4.6) and the guide text of ruby (17.3.3.25).
func dropReadings(e markup.Node) {
	for ; !e.IsZero() && e.Kind() == markup.ElementNode; e = e.Parent() {
		switch e.LocalName() {
		case "si", "is":
			for c := range e.Elements() {
				if l := c.LocalName(); l == "rPh" || l == "phoneticPr" {
					_ = c.Remove()
				}
			}
			return
		case "ruby":
			for _, t := range scrub.Find(e.Child(scrub.NSW, "rt"), scrub.NSW, "t") {
				_ = t.SetText("")
			}
			return
		}
	}
}

// number turns a number, date, boolean or error that matches into a string.
// formatted notes what the number cells show, where that is not what is
// stored: a number format can spell a number the way it is searched for.
func (j *job) formatted(d *scrub.Doc, pkg []byte) {
	j.shown = map[*opc.Part]map[[2]int]string{}
	wb, err := spreadsheet.OpenBytes(pkg, spreadsheet.WithLimits(j.lim))
	if err != nil {
		j.gap(FormattedValues, "the workbook")
		return
	}
	defer wb.Close()
	for _, tab := range d.Sheets() {
		sheet := wb.Sheet(tab.Name)
		if tab.Part == nil || sheet == nil {
			continue
		}
		shown := map[[2]int]string{}
		for _, c := range d.Cells(tab.Part) {
			if t := scrub.Val(c.Node, "t"); t != "" && t != "n" && t != "d" || c.Node.Child(scrub.NSS, "v").IsZero() {
				continue
			}
			if s := sheet.CellAt(c.Row, c.Col).DisplayText(); len(j.matches(s)) > 0 {
				shown[[2]int{c.Col, c.Row}] = s
			}
		}
		j.shown[tab.Part] = shown
	}
}

func (j *job) number(c markup.Node, shown string) int {
	switch scrub.Val(c, "t") {
	case "s", "str", "inlineStr":
		return 0
	}
	v := c.Child(scrub.NSS, "v")
	text := v.Text()
	s, n := j.marked(text)
	if n == 0 {
		if s, n = j.marked(shown); n == 0 {
			return 0
		}
		// Charts and other caches keep the number itself.
		j.removed(text)
	}
	if !c.Child(scrub.NSS, "f").IsZero() {
		_ = c.SetAttr("", "t", "str")
		_ = v.SetText(s)
		return n
	}
	_ = v.Remove()
	_ = c.SetAttr("", "t", "inlineStr")
	is, t := scrub.Qualify(c, "is"), scrub.Qualify(c, "t")
	_, _ = c.PrependXML("<" + is + "><" + t + ">" + markup.Escape(s) + "</" + t + "></" + is + ">")
	return n
}

var (
	plainNumber = regexp.MustCompile(`^-?\d+(\.\d+)?$`)
	cellRefs    = regexp.MustCompile(`^\$?[A-Z]{1,3}\$?\d+(:\$?[A-Z]{1,3}\$?\d+)?$`)
)

// attributes redacts the attribute values of an element. Values that are a
// number or a cell reference are structure: a pattern that matches one would
// damage the file, so they are left and reported if the search finds them.
func (j *job) attributes(e markup.Node) (count int) {
	for _, a := range slices.Collect(e.Attrs()) {
		switch a.Name.Space {
		case markup.XMLNSNamespace, markup.XMLNamespace, scrub.NSR, scrub.NSMC:
			continue
		}
		if plainNumber.MatchString(a.Value) || cellRefs.MatchString(a.Value) {
			continue
		}
		value := a.Value
		if strings.Contains(value, "_x") && len(j.matches(unescapeX(value))) > 0 {
			value = unescapeX(value)
		}
		local, element := a.Name.Local, e.LocalName()
		name := local == "name" && (element == "sheet" || element == "definedName" || element == "bookmarkStart") ||
			element == "table" && (local == "name" || local == "displayName") ||
			local == "anchor" && element == "hyperlink" || element == "worksheetSource" && local == "sheet"
		s, n := j.replace(value, func(m [2]int) string {
			if name || local == "location" && !quoted(value, m[0]) {
				return j.identifier(value[m[0]:m[1]])
			}
			return j.mark(utf8.RuneCountInString(value[m[0]:m[1]]))
		})
		if n == 0 {
			s, n = j.encoded(value)
		}
		if n > 0 && e.SetAttr(a.Name.Space, local, s) == nil {
			count += n
		}
	}
	return count
}

// relationships rewrites the addresses of links that hold a match, and reports
// part references that do.
func (j *job) relationships(d *scrub.Doc) {
	for _, q := range append([]*opc.Part{nil}, d.Parts()...) {
		rels := d.Rels(q)
		if rels == nil {
			continue
		}
		name := "/"
		if q != nil {
			name = q.Name()
		}
		for _, rel := range slices.Collect(rels.All()) {
			target := rel.Target
			if u, err := url.PathUnescape(target); err == nil {
				target = u
			}
			if len(j.matches(target)) == 0 && len(j.matches(rel.Target)) == 0 {
				continue
			}
			if !rel.External {
				j.gap(PartName, path.Join(name, rel.Target))
				continue
			}
			s, n := j.replace(target, func(m [2]int) string { return j.identifier(target[m[0]:m[1]]) })
			if n == 0 {
				s, n = j.replace(rel.Target, func(m [2]int) string { return j.identifier(rel.Target[m[0]:m[1]]) })
			}
			rel.Target = strings.ReplaceAll(s, " ", "%20")
			rels.Set(rel)
			j.count("hyperlink-target", name, n)
		}
	}
}
