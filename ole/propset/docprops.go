package propset

import (
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docprops"
)

// The loss code of a property that has no counterpart in a package.
const lossProperty = "propset.document-property-not-carried"

// The identifiers of the SummaryInformation properties that hold text
// ([MS-OSHARED] 2.3.3.2.1).
var summaryText = []struct {
	id    uint32
	field docprops.Field
}{{2, docprops.Title}, {3, docprops.Subject}, {4, docprops.Creator}, {5, docprops.Keywords},
	{6, docprops.Description}, {7, docprops.Template}, {8, docprops.LastModifiedBy}, {9, docprops.Revision},
	{18, docprops.Application}}

var summaryDates = []struct {
	id    uint32
	field docprops.Field
}{{11, docprops.LastPrinted}, {12, docprops.Created}, {13, docprops.Modified}}

var summaryNumbers = []struct {
	id    uint32
	field docprops.Field
}{{14, docprops.Pages}, {15, docprops.Words}, {16, docprops.Characters}, {19, docprops.DocSecurity}}

// The same for DocumentSummaryInformation (2.3.3.2.2).
var documentText = []struct {
	id    uint32
	field docprops.Field
}{{2, docprops.Category}, {3, docprops.PresentationFormat}, {14, docprops.Manager}, {15, docprops.Company},
	{27, docprops.ContentStatus}, {28, docprops.Language}, {29, docprops.Version}}

var documentNumbers = []struct {
	id    uint32
	field docprops.Field
}{{5, docprops.Lines}, {6, docprops.Paragraphs}, {7, docprops.Slides}, {8, docprops.Notes},
	{9, docprops.HiddenSlides}, {17, docprops.CharactersWithSpaces}}

var documentFlags = []struct {
	id       uint32
	element  string
	inverted bool
}{{11, "ScaleCrop", false}, {16, "LinksUpToDate", true}, {19, "SharedDoc", false}, {22, "HyperlinksChanged", false}}

const (
	idEditTime     = 10
	idBytes        = 4
	idMMClips      = 10
	idHeadingPairs = 12
	idDocParts     = 13
	idAppVersion   = 23
	ticksPerMinute = 600_000_000
	linkBase       = "_PID_LINKBASE"
	documentGUID   = "_PID_GUID"
	hyperlinks     = "_PID_HLINKS"
)

// ReadDocumentProperties writes into dst what the SummaryInformation and
// DocumentSummaryInformation streams of a binary Office file hold; either may
// be nil. What has no counterpart in a package is added to losses, which may
// be nil, as is a stream that cannot be read: a damaged stream is not an
// error. The errors are those of editing dst.
func ReadDocumentProperties(dst *docprops.Properties, summary, documentSummary []byte, losses *diag.LossReport, opts ...Option) error {
	m := &mapper{dst: dst, losses: losses}
	m.summary(m.read(SummaryStreamName, summary, opts))
	m.documentSummary(m.read(DocumentSummaryStreamName, documentSummary, opts))
	return m.err
}

type mapper struct {
	dst    *docprops.Properties
	losses *diag.LossReport
	stream string
	err    error
}

func (m *mapper) lose(what string) {
	m.losses.Add(lossProperty, diag.Omitted, diag.Location{Part: m.stream}, what)
}

func (m *mapper) keep(err error) {
	if m.err == nil {
		m.err = err
	}
}

func (m *mapper) read(name string, b []byte, opts []Option) *Stream {
	m.stream = name
	if b == nil {
		return nil
	}
	s, defects, err := Read(b, opts...)
	if err != nil {
		m.lose("a property set stream cannot be read")
		return nil
	}
	for _, d := range defects {
		if d.Severity != diag.Repaired {
			m.lose("a damaged property is left out")
		}
	}
	return s
}

// xmlText removes the characters that XML cannot carry (XML 1.0, 2.2).
func xmlText(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' || r >= 0x20 && r != 0xFFFE && r != 0xFFFF {
			return r
		}
		return -1
	}, s)
}

func integer(v any) (int64, bool) {
	switch x := v.(type) {
	case int8:
		return int64(x), true
	case int16:
		return int64(x), true
	case int32:
		return int64(x), true
	case int64:
		return x, true
	case uint8:
		return int64(x), true
	case uint16:
		return int64(x), true
	case uint32:
		return int64(x), true
	case uint64:
		return int64(x), x <= math.MaxInt64
	}
	return 0, false
}

func (m *mapper) text(f docprops.Field, v any) bool {
	s, ok := v.(string)
	if ok && s != "" {
		m.keep(m.dst.Set(f, xmlText(s)))
	}
	return ok
}

func (m *mapper) number(f docprops.Field, v any) bool {
	n, ok := integer(v)
	if ok {
		m.keep(m.dst.Set(f, strconv.FormatInt(n, 10)))
	}
	return ok
}

// date writes a time, leaving out one that W3CDTF has no form for.
func (m *mapper) date(f docprops.Field, v any) bool {
	ticks, ok := v.(FileTime)
	if ok && ticks != 0 {
		t := ticks.Time()
		if t.Year() > 9999 {
			return false
		}
		m.keep(m.dst.SetTime(f, t))
	}
	return ok
}

func (m *mapper) summary(s *Stream) {
	set := s.Set(SummaryInformation)
	if set == nil {
		return
	}
properties:
	for _, p := range set.Properties {
		if p.Type == TypeEmpty || p.Type == TypeNull {
			continue
		}
		ok := false
		for _, f := range summaryText {
			if f.id == p.ID {
				if m.text(f.field, p.Value) {
					continue properties
				}
			}
		}
		for _, f := range summaryDates {
			if f.id == p.ID {
				ok = m.date(f.field, p.Value)
			}
		}
		for _, f := range summaryNumbers {
			if f.id == p.ID {
				ok = m.number(f.field, p.Value)
			}
		}
		if ticks, is := p.Value.(FileTime); is && p.ID == idEditTime {
			m.keep(m.dst.Set(docprops.TotalTime, strconv.FormatUint(uint64(ticks)/ticksPerMinute, 10)))
			ok = true
		}
		if !ok {
			m.lose("summary property " + strconv.FormatUint(uint64(p.ID), 10))
		}
	}
}

func (m *mapper) documentSummary(s *Stream) {
	if set := s.Set(DocumentSummaryInformation); set != nil {
		for _, p := range set.Properties {
			if p.Type != TypeEmpty && p.Type != TypeNull && !m.documentProperty(p) {
				m.lose("document summary property " + strconv.FormatUint(uint64(p.ID), 10))
			}
		}
	}
	if set := s.Set(UserDefinedProperties); set != nil {
		for _, p := range set.Properties {
			name, named := set.Names[p.ID]
			if !named {
				m.lose("a custom property without a name")
				continue
			}
			m.custom(name, p)
		}
	}
}

func (m *mapper) documentProperty(p Property) bool {
	for _, f := range documentText {
		if f.id == p.ID {
			return m.text(f.field, p.Value)
		}
	}
	for _, f := range documentNumbers {
		if f.id == p.ID {
			return m.number(f.field, p.Value)
		}
	}
	for _, f := range documentFlags {
		if f.id == p.ID {
			b, ok := p.Value.(bool)
			if ok {
				m.keep(m.dst.SetElement(f.element, strconv.FormatBool(b != f.inverted)))
			}
			return ok
		}
	}
	switch p.ID {
	case idBytes:
		// The size of the file, which the package has no element for.
		return true
	case idMMClips:
		n, ok := integer(p.Value)
		if ok {
			m.keep(m.dst.SetElement("MMClips", strconv.FormatInt(n, 10)))
		}
		return ok
	case idAppVersion:
		n, ok := integer(p.Value)
		if ok {
			minor := strconv.FormatInt(n&0xFFFF, 10)
			if len(minor) < 4 {
				minor = "0000"[len(minor):] + minor
			}
			m.keep(m.dst.Set(docprops.AppVersion, strconv.FormatInt(n>>16&0xFFFF, 10)+"."+minor))
		}
		return ok
	case idDocParts:
		items, ok := p.Value.([]any)
		var titles []string
		for _, item := range items {
			s, is := unwrap(item).(string)
			ok = ok && is
			titles = append(titles, xmlText(s))
		}
		if ok {
			m.keep(m.dst.SetTitlesOfParts(titles))
		}
		return ok
	case idHeadingPairs:
		items, ok := p.Value.([]any)
		ok = ok && len(items)%2 == 0
		var pairs []docprops.HeadingPair
		for i := 0; ok && i < len(items); i += 2 {
			s, isText := unwrap(items[i]).(string)
			n, isNumber := integer(unwrap(items[i+1]))
			ok = isText && isNumber
			pairs = append(pairs, docprops.HeadingPair{Heading: xmlText(s), Count: int(n)})
		}
		if ok {
			m.keep(m.dst.SetHeadingPairs(pairs))
		}
		return ok
	}
	return false
}

func unwrap(v any) any {
	if tv, ok := v.(TypedValue); ok {
		return tv.Value
	}
	return v
}

func (m *mapper) custom(name string, p Property) {
	switch name {
	case documentGUID:
		return
	case linkBase:
		if b, ok := p.Value.([]byte); ok {
			u := make([]uint16, len(b)/2)
			for i := range u {
				u[i] = le.Uint16(b[2*i:])
			}
			if s := trimNUL(string(utf16.Decode(u))); s != "" {
				m.keep(m.dst.Set(docprops.HyperlinkBase, xmlText(s)))
			}
			return
		}
	case hyperlinks:
		// A blob of a count and links; an empty list loses nothing.
		if b, ok := p.Value.([]byte); ok && (len(b) < 4 || le.Uint32(b) == 0) {
			return
		}
	default:
		if value, ok := customValue(p); ok {
			name = xmlText(name)
			if name != "" {
				m.keep(m.dst.SetCustom(name, value))
				return
			}
		}
	}
	m.lose("custom property of a type or name a package cannot hold")
}

// customValue is the value of a property as a custom property of a package.
func customValue(p Property) (any, bool) {
	switch v := p.Value.(type) {
	case string:
		switch p.Type {
		case TypeBSTR, TypeLPSTR, TypeLPWSTR:
			return xmlText(v), true
		}
	case bool:
		return v, true
	case int8, int16, int32, uint8, uint16:
		n, _ := integer(v)
		return int32(n), p.Type != TypeError
	case int64, uint32, uint64:
		n, ok := integer(v)
		return n, ok && p.Type != TypeError
	case float32:
		return float64(v), !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
	case float64:
		return v, !math.IsNaN(v) && !math.IsInf(v, 0)
	case FileTime:
		t := v.Time()
		return t, v != 0 && t.Year() <= 9999
	case Date:
		t, ok := v.Time()
		return t, ok
	}
	return nil, false
}

// MarshalDocumentProperties returns the SummaryInformation and
// DocumentSummaryInformation streams of a binary Office file that hold the
// properties of src. Text is written as UTF-16, the clock is not read, and a
// property that is not a number or date where one belongs is left out.
func MarshalDocumentProperties(src *docprops.Properties) (summary, documentSummary []byte, err error) {
	s := NewSet(SummaryInformation)
	d := NewSet(DocumentSummaryInformation)
	user := NewSet(UserDefinedProperties)
	var first error
	set := func(to *Set, id uint32, t Type, v any) {
		if e := to.Set(id, t, v); e != nil && first == nil {
			first = e
		}
	}
	text := func(to *Set, id uint32, f docprops.Field) {
		if v, ok := src.Get(f); ok && v != "" {
			set(to, id, TypeLPSTR, v)
		}
	}
	number := func(to *Set, id uint32, value string, ok bool) {
		if n, e := strconv.ParseInt(strings.TrimSpace(value), 10, 32); ok && e == nil {
			set(to, id, TypeInt32, int32(n))
		}
	}
	for _, f := range summaryText {
		text(s, f.id, f.field)
	}
	if v, ok := src.Get(docprops.TotalTime); ok {
		if n, e := strconv.ParseUint(strings.TrimSpace(v), 10, 32); e == nil {
			set(s, idEditTime, TypeFileTime, FileTime(n*ticksPerMinute))
		}
	}
	for _, f := range summaryDates {
		if t, ok := src.Time(f.field); ok && t.Year() >= 1601 {
			set(s, f.id, TypeFileTime, NewFileTime(t))
		}
	}
	for _, f := range summaryNumbers {
		v, ok := src.Get(f.field)
		number(s, f.id, v, ok)
	}

	for _, f := range documentText {
		text(d, f.id, f.field)
	}
	for _, f := range documentNumbers {
		v, ok := src.Get(f.field)
		number(d, f.id, v, ok)
	}
	clips, ok := src.Element("MMClips")
	number(d, idMMClips, clips, ok)
	for _, f := range documentFlags {
		if v, ok := src.Element(f.element); ok {
			if b, e := strconv.ParseBool(strings.TrimSpace(v)); e == nil {
				set(d, f.id, TypeBool, b != f.inverted)
			}
		}
	}
	if v, ok := src.Get(docprops.AppVersion); ok {
		major, minor, _ := strings.Cut(strings.TrimSpace(v), ".")
		a, e1 := strconv.ParseUint(major, 10, 16)
		b, e2 := strconv.ParseUint(minor, 10, 16)
		if e1 == nil && e2 == nil {
			set(d, idAppVersion, TypeInt32, int32(uint32(a<<16|b)))
		}
	}
	if pairs := src.HeadingPairs(); len(pairs) > 0 {
		items := make([]any, 0, 2*len(pairs))
		for _, p := range pairs {
			items = append(items, TypedValue{TypeLPSTR, p.Heading}, TypedValue{TypeInt32, int32(p.Count)})
		}
		set(d, idHeadingPairs, TypeVector|TypeVariant, items)
	}
	if titles := src.TitlesOfParts(); len(titles) > 0 {
		items := make([]any, len(titles))
		for i, t := range titles {
			items[i] = t
		}
		set(d, idDocParts, TypeVector|TypeLPSTR, items)
	}

	named := func(name string, t Type, v any) {
		if _, e := user.SetNamed(name, t, v); e != nil && first == nil {
			first = e
		}
	}
	if v, ok := src.Get(docprops.HyperlinkBase); ok && v != "" {
		u := utf16.Encode([]rune(v + "\x00"))
		b := make([]byte, 0, 2*len(u))
		for _, c := range u {
			b = le.AppendUint16(b, c)
		}
		named(linkBase, TypeBlob, b)
	}
	for name := range src.CustomNames() {
		if name == "" || strings.ContainsRune(name, 0) {
			continue
		}
		value, _ := src.Custom(name)
		switch v := value.(type) {
		case string:
			named(name, TypeLPWSTR, v)
		case bool:
			named(name, TypeBool, v)
		case int64:
			if kind, _ := src.CustomType(name); kind != "i8" && v >= math.MinInt32 && v <= math.MaxInt32 {
				named(name, TypeInt32, int32(v))
			} else {
				named(name, TypeInt64, v)
			}
		case float64:
			named(name, TypeFloat64, v)
		case time.Time:
			named(name, TypeFileTime, NewFileTime(v))
		}
	}

	if first != nil {
		return nil, nil, first
	}
	if summary, err = (&Stream{Sets: []*Set{s}}).Marshal(); err != nil {
		return nil, nil, err
	}
	sets := []*Set{d}
	if len(user.Properties) > 0 {
		sets = append(sets, user)
	}
	documentSummary, err = (&Stream{Sets: sets}).Marshal()
	return summary, documentSummary, err
}
