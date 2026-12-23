// Package databind holds the forms of data that filling a document takes
// besides plain Go values: a [Record], which gives its members by name, and
// [XMLData] read from an XML document. Packages template and mailmerge name
// these types too, and a value of one is good for both.
//
// Data from XML fills a template or a mail merge:
//
//	data, err := databind.XML([]byte(`<order><customer>Ada</customer></order>`))
//	if err != nil {
//		return err
//	}
//	t, err := template.ParseText("Dear {{ customer }}")
//	if err != nil {
//		return err
//	}
//	if _, err := t.Render(os.Stdout, data); err != nil {
//		return err
//	}
package databind

import "recursiveai.org/go/onedocument/markup"

// Record is data with named members. A value that implements it is read
// through it rather than by its fields. A nil pointer that implements it is no
// value at all.
type Record interface {
	// Field returns the member of that name, and false when there is none.
	Field(name string) (any, bool)
}

// XMLData is data read from an XML document by [XML]. The attributes and child
// elements of the root element are the data's members, elements that repeat
// under one name are a list, and an element with neither attributes nor
// children is its text. The zero value holds no data.
type XMLData struct{ root markup.Node }

// XML reads data from an XML document, which has no document type definition.
// opts are those of [markup.Parse]; without them its default limits apply.
func XML(document []byte, opts ...markup.Option) (XMLData, error) {
	d, err := markup.Parse(document, opts...)
	if err != nil {
		return XMLData{}, err
	}
	return XMLData{d.Root()}, nil
}

// Root returns the root element of the document.
func (x XMLData) Root() markup.Node { return x.root }
