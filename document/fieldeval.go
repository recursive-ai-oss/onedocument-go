package document

// The engine that computes fields (ECMA-376 Part 1, 17.16), shared by
// [Document.UpdateFields] and layout.

import (
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/internal/fieldhook"
	"recursiveai.org/go/onedocument/internal/wordfield"
	"recursiveai.org/go/onedocument/markup"
)

func init() {
	fieldhook.New = func(doc any, env fieldhook.Env) fieldhook.Engine {
		return newFieldEngine(doc.(*Document), env)
	}
}

// Bounds on what fields compute from an untrusted file.
const (
	maxRefTargets = 2000
	maxRefText    = 4 << 20 // bytes written by all REF fields
	maxStyled     = 50_000  // texts one style offers STYLEREF
	maxStyleRefs  = 100     // styles and switches STYLEREF is asked for
	maxScanned    = 5 << 20 // paragraphs read for STYLEREF
	maxFieldText  = 1 << 16 // bytes of a computed value
)

// fieldEngine computes the fields of a document as it stands. What it has read
// of the document it keeps, so it is made anew after an edit that moves
// content.
type fieldEngine struct {
	d   *Document
	env fieldhook.Env

	loaded   bool
	fields   []*Field
	byMarker map[markup.Node]*Field

	marks map[string]*Bookmark
	// paras are the paragraphs of the body in order, order the index of each.
	paras []Paragraph
	order map[markup.Node]int

	seq    map[markup.Node]int
	chains map[markup.Node][]chainLink
	// sections is the section of each block of the body, numbers the marks of
	// the notes and notes those found in bookmarks.
	sections map[markup.Node]int
	numbers  map[markup.Node]string
	notes    map[string]noteTarget
	// scanned counts the paragraphs read for STYLEREF.
	scanned int
	styled  map[string][]fieldhook.Match
	refs    map[string]string
	written int
}

func newFieldEngine(d *Document, env fieldhook.Env) *fieldEngine {
	return &fieldEngine{d: d, env: env}
}

func (e *fieldEngine) load() {
	if e.loaded {
		return
	}
	e.loaded = true
	// A document whose fields or body cannot be read computes nothing from them.
	e.fields, _ = e.d.Fields()
	e.byMarker = make(map[markup.Node]*Field, len(e.fields))
	for _, f := range e.fields {
		e.byMarker[f.marker()] = f
	}
	e.marks = map[string]*Bookmark{}
	if all, err := e.d.Bookmarks(); err == nil {
		for _, b := range all {
			if k := strings.ToLower(b.Name); e.marks[k] == nil {
				e.marks[k] = b
			}
		}
	}
	e.order = map[markup.Node]int{}
	if body, err := e.d.Body(); err == nil {
		for p := range body.Paragraphs() {
			e.order[p.node] = len(e.paras)
			e.paras = append(e.paras, p)
		}
	}
}

// closed reports a field that keeps its result: one that is locked, stands in a
// locked field or in the result of one that copies its content from elsewhere,
// or is not finished.
func closed(f *Field) bool {
	if !f.Simple() && f.end.IsZero() {
		return true
	}
	for c := f; c != nil; c = c.parent {
		if c.Locked() {
			return true
		}
		if p := c.parent; p != nil && !c.inCode && copiesContent(p.Type()) {
			return true
		}
	}
	return false
}

// Value implements [fieldhook.Engine].
func (e *fieldEngine) Value(id markup.Node, instr string) (fieldhook.Value, fieldhook.Status) {
	e.load()
	f := e.byMarker[id]
	if f == nil || closed(f) {
		return fieldhook.Value{}, fieldhook.Stored
	}
	v, status := e.compute(f, ParseFieldCode(instr))
	if status == fieldhook.Computed && v.Text == f.Result() && (f.Simple() || !f.sep.IsZero()) {
		// The stored runs show it already, with their formatting.
		status = fieldhook.Stored
	}
	return v, status
}

// Stored implements [fieldhook.Engine].
func (e *fieldEngine) Stored(id markup.Node) string {
	e.load()
	if f := e.byMarker[id]; f != nil {
		return f.Result()
	}
	return ""
}

// switchesAllowed reports whether the field has only the formatting switches
// and the ones named, each a single letter.
func switchesAllowed(code FieldCode, own string) bool {
	for _, s := range code.Switches {
		if n := strings.ToLower(s.Name); !strings.Contains("*#@", n) && !strings.Contains(own, n) {
			return false
		}
	}
	return true
}

// computedTypes are the fields [fieldEngine.compute] knows.
var computedTypes = map[string]bool{
	"AUTHOR": true, "TITLE": true, "SUBJECT": true, "KEYWORDS": true, "COMMENTS": true, "LASTSAVEDBY": true,
	"REVNUM": true, "TEMPLATE": true, "EDITTIME": true, "INFO": true, "DOCPROPERTY": true, "FILENAME": true,
	"NUMWORDS": true, "NUMCHARS": true, "DATE": true, "TIME": true, "CREATEDATE": true, "SAVEDATE": true,
	"PRINTDATE": true, "IF": true, "=": true, "SYMBOL": true, "QUOTE": true, "SEQ": true, "REF": true,
	"STYLEREF": true, "NOTEREF": true, "SECTION": true,
}

// compute works out a field from its code, at the place where it stands.
func (e *fieldEngine) compute(f *Field, code FieldCode) (fieldhook.Value, fieldhook.Status) {
	e.load()
	stored := fieldhook.Value{}
	var value wordfield.Value
	switch code.Type {
	case "SEQ":
		n, ok := e.sequences()[f.marker()]
		if !ok || !switchesAllowed(code, "chnrs") {
			return stored, fieldhook.Stored
		}
		if _, hidden := code.Switch("h"); hidden {
			if _, formatted := code.Switch("*"); !formatted {
				return stored, fieldhook.Computed
			}
		}
		value = wordfield.Number(float64(n))
	case "REF":
		text, status := e.ref(f, code)
		if status != fieldhook.Computed {
			return stored, status
		}
		value = wordfield.Text(text)
	case "STYLEREF":
		text, status := e.styleRef(f, code)
		if status != fieldhook.Computed {
			return stored, status
		}
		value = wordfield.Text(text)
	case "IF":
		text, ok := condition(code)
		if !ok {
			return stored, fieldhook.Stored
		}
		value = wordfield.Text(text)
	case "=":
		if len(code.Arguments) == 0 || !switchesAllowed(code, "") {
			return stored, fieldhook.Stored
		}
		v, err := wordfield.Formula(code.Arguments[0], formulaRefs{e, f})
		if err != nil {
			return stored, fieldhook.Stored
		}
		// Without a picture Word keeps at most two decimals.
		text := strings.TrimSuffix(strings.TrimRight(strconv.FormatFloat(v, 'f', 2, 64), "0"), ".")
		if text == "-0" {
			text = "0"
		}
		value = wordfield.Value{Text: text, Number: v, IsNumber: true}
	case "SYMBOL":
		return symbolField(code)
	case "QUOTE":
		if len(code.Arguments) == 0 || !switchesAllowed(code, "") {
			return stored, fieldhook.Stored
		}
		value = wordfield.Text(strings.Join(code.Arguments, " "))
	case "SECTION":
		p := e.d.paragraphOf(f.story.part, f.marker())
		if f.story.kind != BodyStory || !switchesAllowed(code, "") {
			return stored, fieldhook.Stored
		}
		value = wordfield.Number(float64(e.sectionOf(p.node) + 1))
	default:
		v, ok := e.information(code)
		if !ok {
			return stored, fieldhook.Stored
		}
		value = v
	}
	text := wordfield.Format(value, fieldSwitches(code))
	if len(text) > maxFieldText {
		return stored, fieldhook.Stored
	}
	return fieldhook.Value{Text: text}, fieldhook.Computed
}

// information computes the fields that say something about the document or the
// time (ECMA-376 Part 1, 17.16.5). It reports false for a property the
// document does not have, and where no time or file name was given.
func (e *fieldEngine) information(code FieldCode) (wordfield.Value, bool) {
	none := wordfield.Value{}
	name, args := code.Type, code.Arguments
	if name == "INFO" {
		if len(args) == 0 {
			return none, false
		}
		name, args = strings.ToUpper(args[0]), args[1:]
	}
	own := ""
	if name == "FILENAME" {
		own = "p"
	}
	if !switchesAllowed(code, own) {
		return none, false
	}
	switch name {
	case "FILENAME":
		if e.env.FileName == "" {
			return none, false
		}
		if _, full := code.Switch("p"); full {
			return wordfield.Text(e.env.FileName), true
		}
		return wordfield.Text(filepath.Base(e.env.FileName)), true
	case "DATE", "TIME":
		if e.env.Time.IsZero() {
			return none, false
		}
		picture := "M/d/yyyy"
		if name == "TIME" {
			picture = "h:mm AM/PM"
		}
		return moment(e.env.Time, picture), true
	}
	props, err := e.d.Properties()
	if err != nil {
		return none, false
	}
	text := func(field docprops.Field) (wordfield.Value, bool) {
		s, ok := props.Get(field)
		return wordfield.Text(s), ok
	}
	date := func(field docprops.Field) (wordfield.Value, bool) {
		t, ok := props.Time(field)
		if !ok {
			return none, false
		}
		// Dates are shown in the time zone of the time that was given.
		zone := time.UTC
		if !e.env.Time.IsZero() {
			zone = e.env.Time.Location()
		}
		return moment(t.In(zone), "M/d/yyyy h:mm:ss AM/PM"), true
	}
	// An argument replaces the property; nothing is written back.
	replaced := func(field docprops.Field) (wordfield.Value, bool) {
		if len(args) > 0 {
			return wordfield.Text(args[0]), true
		}
		return text(field)
	}
	switch name {
	case "AUTHOR":
		return replaced(docprops.Creator)
	case "TITLE":
		return replaced(docprops.Title)
	case "SUBJECT":
		return replaced(docprops.Subject)
	case "KEYWORDS":
		return replaced(docprops.Keywords)
	case "COMMENTS":
		return replaced(docprops.Description)
	case "LASTSAVEDBY":
		return text(docprops.LastModifiedBy)
	case "REVNUM":
		return text(docprops.Revision)
	case "TEMPLATE":
		return text(docprops.Template)
	case "EDITTIME":
		return text(docprops.TotalTime)
	case "CREATEDATE":
		return date(docprops.Created)
	case "SAVEDATE":
		return date(docprops.Modified)
	case "PRINTDATE":
		return date(docprops.LastPrinted)
	case "NUMWORDS", "NUMCHARS":
		// The count the application recorded (17.16.5), else one of the body.
		field := docprops.Words
		if name == "NUMCHARS" {
			field = docprops.Characters
		}
		if v, ok := text(field); ok && v.Text != "" {
			return v, true
		}
		n := 0
		for _, p := range e.paras {
			words := strings.FieldsFunc(p.Text(), unicode.IsSpace)
			if name == "NUMWORDS" {
				n += len(words)
				continue
			}
			for _, w := range words {
				n += utf8.RuneCountInString(w)
			}
		}
		return wordfield.Number(float64(n)), true
	case "DOCPROPERTY":
		if len(args) == 0 {
			return none, false
		}
		for custom := range props.CustomNames() {
			if !strings.EqualFold(custom, args[0]) {
				continue
			}
			v, _ := props.Custom(custom)
			switch v := v.(type) {
			case string:
				return wordfield.Text(v), true
			case bool:
				if v {
					return wordfield.Text("Y"), true
				}
				return wordfield.Text("N"), true
			case int64:
				return wordfield.Number(float64(v)), true
			case float64:
				return wordfield.Number(v), true
			case time.Time:
				return wordfield.Time(v), true
			}
			return none, false
		}
		switch builtin := strings.ToUpper(args[0]); builtin {
		case "AUTHOR", "TITLE", "SUBJECT", "KEYWORDS", "COMMENTS", "LASTSAVEDBY", "REVNUM", "TEMPLATE", "CREATEDATE":
			return e.information(FieldCode{Type: builtin})
		case "CREATETIME":
			return date(docprops.Created)
		case "LASTSAVEDTIME":
			return date(docprops.Modified)
		case "LASTPRINTED":
			return date(docprops.LastPrinted)
		case "REVISIONNUMBER":
			return text(docprops.Revision)
		case "TOTALEDITINGTIME":
			return text(docprops.TotalTime)
		case "NAMEOFAPPLICATION":
			return text(docprops.Application)
		case "WORDS":
			return e.information(FieldCode{Type: "NUMWORDS"})
		case "CHARACTERS":
			return e.information(FieldCode{Type: "NUMCHARS"})
		}
		for field := docprops.Title; field <= docprops.HiddenSlides; field++ {
			if strings.EqualFold(field.String(), args[0]) {
				return text(field)
			}
		}
	}
	return none, false
}

func moment(t time.Time, picture string) wordfield.Value {
	return wordfield.Value{Text: wordfield.DatePicture(t, picture), Time: t, IsTime: true}
}

// condition evaluates IF (ECMA-376 Part 1, 17.16.5): two operands, an operator
// and the texts for either answer.
func condition(code FieldCode) (string, bool) {
	args := code.Arguments
	if !switchesAllowed(code, "") || len(args) == 0 {
		return "", false
	}
	// The operator may stand against its operands, as in 1=1.
	if len(args) < 2 || !isComparison(args[1]) {
		first := args[0]
		if i := strings.IndexAny(first, "<>="); i >= 0 {
			j := i + 1
			if j < len(first) && (first[j] == '=' || first[j] == '>') {
				j++
			}
			args = append([]string{first[:i], first[i:j], first[j:]}, args[1:]...)
		}
	}
	if len(args) < 4 {
		return "", false
	}
	met, ok := wordfield.Compare(args[0], args[1], args[2])
	switch {
	case !ok:
		return "", false
	case met:
		return args[3], true
	case len(args) > 4:
		return args[4], true
	}
	return "", true
}

func isComparison(s string) bool {
	_, ok := wordfield.Compare("", s, "")
	return ok
}

// The characters Windows-1252 has from 0x80 to 0x9F.
var windows1252 = [32]rune{0x20AC, 0x81, 0x201A, 0x192, 0x201E, 0x2026, 0x2020, 0x2021, 0x2C6, 0x2030, 0x160, 0x2039, 0x152, 0x8D, 0x17D, 0x8F,
	0x90, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014, 0x2DC, 0x2122, 0x161, 0x203A, 0x153, 0x9D, 0x17E, 0x178}

// symbolField computes SYMBOL: the character with a code, in the font of \f.
func symbolField(code FieldCode) (fieldhook.Value, fieldhook.Status) {
	if len(code.Arguments) == 0 || !switchesAllowed(code, "afhsu") {
		return fieldhook.Value{}, fieldhook.Stored
	}
	arg := code.Arguments[0]
	var n int64
	var err error
	if hex, ok := strings.CutPrefix(strings.ToLower(arg), "0x"); ok {
		n, err = strconv.ParseInt(hex, 16, 32)
	} else if n, err = strconv.ParseInt(arg, 10, 32); err != nil && utf8.RuneCountInString(arg) == 1 {
		r, _ := utf8.DecodeRuneInString(arg)
		n, err = int64(r), nil
	}
	if err != nil || n < 0x20 || n > unicode.MaxRune || !utf8.ValidRune(rune(n)) {
		return fieldhook.Value{}, fieldhook.Stored
	}
	font, _ := code.Switch("f")
	if _, unicodeCode := code.Switch("u"); !unicodeCode && n >= 0x80 && n <= 0x9F {
		n = int64(windows1252[n-0x80])
	}
	return fieldhook.Value{Text: string(rune(n)), Font: font}, fieldhook.Computed
}
