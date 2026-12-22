package schema

import (
	"encoding/base64"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/markup"
)

// Primitive is what the text of a simple type is before its other facets.
type Primitive uint8

// The primitives. Text is any string.
const (
	Text Primitive = iota
	Boolean
	Integer
	Number
	HexBinary
	Base64Binary
)

// SimpleType describes the values of a simple type of the schemas: the text it
// admits. The typed getters of the views report other text as absent, and the
// setters refuse to write it; the text itself stays readable through the node.
// A SimpleType must not be modified.
type SimpleType struct {
	// Name is the type's name, such as "w:ST_Jc".
	Name      string
	Primitive Primitive
	// Values is the enumeration, if there is one. Numbers are compared as
	// numbers.
	Values []string
	// Min and Max bound a number when HasMin and HasMax say so.
	Min, Max                   float64
	HasMin, HasMax             bool
	ExclusiveMin, ExclusiveMax bool
	// MinLength and MaxLength bound the length: in characters, in bytes for
	// binary values, in items for lists. A zero MaxLength is no bound.
	MinLength, MaxLength int
	// Patterns are XML Schema regular expressions the whole text must all
	// match.
	Patterns []string
	// Union lists the types of which the text must satisfy one.
	Union []*SimpleType
	// Item is the type of each item of a white-space separated list.
	Item *SimpleType
	// Strict describes the type in Strict documents where it differs.
	Strict *SimpleType

	once     sync.Once
	patterns []*regexp.Regexp
}

// Valid reports whether text is a value of the type, in the Strict form of the
// standard or the Transitional one.
func (t *SimpleType) Valid(text string, strictForm bool) bool {
	if strictForm && t.Strict != nil {
		t = t.Strict
	}
	if t.Union != nil && !slices.ContainsFunc(t.Union, func(m *SimpleType) bool { return m.Valid(text, strictForm) }) {
		return false
	}
	length := -1
	var number float64
	switch {
	case t.Item != nil:
		items := strings.Fields(text)
		for _, s := range items {
			if !t.Item.Valid(s, strictForm) {
				return false
			}
		}
		length = len(items)
	case t.Primitive == Boolean:
		switch trim(text) {
		case "true", "false", "1", "0":
		default:
			return false
		}
	case t.Primitive == Integer:
		s := strings.TrimPrefix(trim(text), "+")
		if v, err := strconv.ParseInt(s, 10, 64); err == nil {
			number = float64(v)
		} else if v, err := strconv.ParseUint(s, 10, 64); err == nil {
			number = float64(v)
		} else {
			return false
		}
	case t.Primitive == Number:
		v, ok := ParseFloat(text)
		if !ok {
			return false
		}
		number = v
	case t.Primitive == HexBinary:
		s := trim(text)
		if len(s)%2 != 0 || strings.Trim(s, "0123456789abcdefABCDEF") != "" {
			return false
		}
		length = len(s) / 2
	case t.Primitive == Base64Binary:
		b, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(text), ""))
		if err != nil {
			return false
		}
		length = len(b)
	}
	numeric := t.Primitive == Integer || t.Primitive == Number
	if numeric {
		if t.HasMin && !(number > t.Min || number == t.Min && !t.ExclusiveMin) {
			return false
		}
		if t.HasMax && !(number < t.Max || number == t.Max && !t.ExclusiveMax) {
			return false
		}
	}
	if t.Values != nil && !slices.ContainsFunc(t.Values, func(v string) bool {
		if numeric {
			n, ok := ParseFloat(v)
			return ok && n == number
		}
		return v == text
	}) {
		return false
	}
	if t.MinLength > 0 || t.MaxLength > 0 {
		if length < 0 {
			length = utf8.RuneCountInString(text)
		}
		if length < t.MinLength || t.MaxLength > 0 && length > t.MaxLength {
			return false
		}
	}
	if t.Patterns == nil {
		return true
	}
	t.once.Do(func() {
		for _, p := range t.Patterns {
			t.patterns = append(t.patterns, regexp.MustCompile("^(?:"+p+")$"))
		}
	})
	for _, p := range t.patterns {
		if !p.MatchString(text) {
			return false
		}
	}
	return true
}

// Restrict returns what get reads of an attribute of n, or nothing when the
// attribute's text is not a value of t.
func Restrict[T any](t *SimpleType, n markup.Node, space, local string, get func(markup.Node, string, string) (T, bool)) (T, bool) {
	if s, ok := n.Attr(space, local); ok && t.Valid(s, strict(n)) {
		return get(n, space, local)
	}
	var none T
	return none, false
}

func (t *SimpleType) refused(text string) error {
	return invalid("schema.value", strconv.Quote(text)+" is not a value of "+t.Name)
}

// Set sets an attribute of n to text, a value of t.
func (t *SimpleType) Set(n markup.Node, space, local, text string) error {
	if n.Kind() == markup.ElementNode && !t.Valid(text, strict(n)) {
		return t.refused(text)
	}
	return SetAttr(n, space, local, text)
}

// setFirst sets the first of the forms that is a value of t.
func (t *SimpleType) setFirst(n markup.Node, space, local string, forms ...string) error {
	strictForm := n.Kind() == markup.ElementNode && strict(n)
	for _, s := range forms {
		if t.Valid(s, strictForm) {
			return SetAttr(n, space, local, s)
		}
	}
	return t.refused(forms[0])
}

func boolForms(v bool) []string {
	if v {
		return []string{"1", "t", "true", "on"}
	}
	return []string{"0", "f", "false", "off"}
}

// SetBool sets an attribute of n to a boolean, in a form t admits.
func (t *SimpleType) SetBool(n markup.Node, space, local string, v bool) error {
	return t.setFirst(n, space, local, boolForms(v)...)
}

// SetPercent sets an attribute of n to a percentage, with the percent sign
// where t or a Strict document requires it.
func (t *SimpleType) SetPercent(n markup.Node, space, local string, v Percent) error {
	return t.setFirst(n, space, local, FormatPercent(n, v), strconv.FormatFloat(float64(v)/1000, 'f', -1, 64)+"%")
}

// SetNumberOrPercent sets an attribute of n, adding the percent sign where t
// requires one, as Strict documents do.
func (t *SimpleType) SetNumberOrPercent(n markup.Node, space, local string, v NumberOrPercent) error {
	if v.Percent {
		return t.setFirst(n, space, local, v.String())
	}
	return t.setFirst(n, space, local, v.String(), v.String()+"%")
}

// SetNumberOrToken sets an attribute of n. Where t takes a number only as a
// percentage, the number counts thousandths of a percent.
func (t *SimpleType) SetNumberOrToken(n markup.Node, space, local string, v NumberOrToken) error {
	if v.Token != "" {
		return t.setFirst(n, space, local, v.Token)
	}
	return t.setFirst(n, space, local, v.String(), strconv.FormatFloat(v.Number/1000, 'f', -1, 64)+"%")
}

// Text returns the character content of n, "" when it is not a value of t.
func (t *SimpleType) Text(n markup.Node) string {
	s := n.Text()
	if n.Kind() == markup.ElementNode && !t.Valid(s, strict(n)) {
		return ""
	}
	return s
}

// SetText replaces the character content of n with text, a value of t.
func (t *SimpleType) SetText(n markup.Node, text string) error {
	if n.Kind() == markup.ElementNode && !t.Valid(text, strict(n)) {
		return t.refused(text)
	}
	return SetText(n, text)
}

// NumberOrToken is a value of a type that takes a number or one of a few
// words, such as "auto" or "indefinite".
type NumberOrToken struct {
	Number float64
	Token  string // the word, "" for a number
}

// String returns the value as a document writes it.
func (v NumberOrToken) String() string {
	if v.Token != "" {
		return v.Token
	}
	return strconv.FormatFloat(v.Number, 'f', -1, 64)
}

// ParseNumberOrToken reads a number or a word. A percentage, as "50%", is read
// as the number of thousandths of a percent, 50000.
func ParseNumberOrToken(s string) (NumberOrToken, bool) {
	if number, ok := strings.CutSuffix(trim(s), "%"); ok {
		if _, ok := ParseFloat(number); ok {
			v, ok := ParsePercent(s)
			return NumberOrToken{Number: float64(v)}, ok
		}
	}
	if v, ok := ParseFloat(s); ok {
		return NumberOrToken{Number: v}, true
	}
	return NumberOrToken{Token: s}, s != ""
}

// NumberOrTokenAttr returns such an attribute of n.
func NumberOrTokenAttr(n markup.Node, space, local string) (NumberOrToken, bool) {
	s, ok := n.Attr(space, local)
	if !ok {
		return NumberOrToken{}, false
	}
	return ParseNumberOrToken(s)
}
