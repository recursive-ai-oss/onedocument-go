package template

import (
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/markup"
)

// Data is data read from a document of its own, to be given to a rendering.
type Data struct{ root any }

// XML reads data from an XML document, which has no document type definition.
// The attributes and child elements of the root element are the data's
// members, elements that repeat under one name are a sequence, and an element
// with neither attributes nor children is its text. Text that reads as a
// number is a number in formulas and prints as written.
func XML(document []byte) (Data, error) {
	d, err := markup.Parse(document)
	if err != nil {
		return Data{}, err
	}
	return Data{&xmlElement{d.Root()}}, nil
}

type xmlElement struct{ n markup.Node }

func xmlText(s string) value {
	v := text(s)
	if f, ok := calc.ParseNumber(strings.TrimSpace(s), calc.NumberContext{}); ok {
		v.num, v.b = f, []byte{}
	}
	return v
}

func (e *xmlElement) simple() bool {
	if !e.n.FirstElement().IsZero() {
		return false
	}
	for a := range e.n.Attrs() {
		if a.Name.Space != markup.XMLNSNamespace {
			return false
		}
	}
	return true
}

func (s *source) xmlValue(e *xmlElement) value {
	if e.simple() {
		return xmlText(e.n.Text())
	}
	return value{kind: vRecord, rec: &record{get: e.field}}
}

func (e *xmlElement) field(name string) (any, bool) {
	// An exact spelling wins over one that differs in case.
	for _, same := range []func(a, b string) bool{func(a, b string) bool { return a == b }, strings.EqualFold} {
		for a := range e.n.Attrs() {
			if a.Name.Space != markup.XMLNSNamespace && same(a.Name.Local, name) {
				return xmlText(a.Value), true
			}
		}
		var found []any
		for c := range e.n.Elements() {
			if same(c.LocalName(), name) {
				found = append(found, &xmlElement{c})
			}
		}
		switch len(found) {
		case 0:
		case 1:
			return found[0], true
		default:
			return found, true
		}
	}
	return nil, false
}
