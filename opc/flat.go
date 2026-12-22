package opc

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

const flatNamespace = "http://schemas.microsoft.com/office/2006/xmlPackage"

// flatSource is what is kept of a Flat OPC input to write it again.
type flatSource struct {
	data   []byte // the whole input
	head   []byte // everything up to and including the root start tag
	prefix string // the namespace prefix of the root, with its colon
}

func badFlat(msg string, err error) error {
	e := diag.NewError(diag.ErrFormat, "packaging.bad-flat-opc", diag.Location{}, msg)
	e.Err = err
	return e
}

func (p *Package) readFlat(data []byte) error {
	doc, err := markup.Parse(data, markup.WithLimits(p.lim))
	if err != nil {
		if errors.Is(err, diag.ErrLimit) {
			return err
		}
		return badFlat("the document is not well-formed", err)
	}
	root := doc.Root()
	if !root.Is(flatNamespace, "package") {
		return badFlat("the root element is not pkg:package", nil)
	}
	p.flat = &flatSource{data: data}
	if prefix := root.Prefix(); prefix != "" {
		p.flat.prefix = prefix + ":"
	}
	for n := doc.Node().FirstChild(); !n.IsZero() && n != root; n = n.Next() {
		p.flat.head = n.AppendTo(p.flat.head)
	}
	// The root start tag, rebuilt so that it is never self-closing.
	p.flat.head = append(append(p.flat.head, '<'), root.QName()...)
	for a := range root.Attrs() {
		name := a.Name.Local
		if a.Prefix != "" {
			name = a.Prefix + ":" + name
		}
		p.flat.head = append(p.flat.head, " "+name+`="`+markup.Escape(a.Value)+`"`...)
	}
	p.flat.head = append(p.flat.head, '>')

	for e := range root.Elements() {
		if !e.Is(flatNamespace, "part") {
			continue
		}
		if len(p.items) >= p.lim.MaxParts {
			return &diag.LimitError{Limit: "MaxParts", Max: int64(p.lim.MaxParts)}
		}
		name, _ := e.Attr(flatNamespace, "name")
		contentType, _ := e.Attr(flatNamespace, "contentType")
		stored := name
		name = normalize(name)
		p.checkEscapes(stored, name)
		drop := func(msg string) {
			p.defect("packaging.bad-flat-part", diag.Dropped, name, msg)
		}
		if !ValidName(name) || contentType == "" {
			drop("a part has no valid name or no content type")
			continue
		}
		it := &item{kind: otherItem, name: name, flat: e.XML()}
		if x := e.Child(flatNamespace, "xmlData"); !x.IsZero() {
			content, err := xmlData(x)
			if err != nil {
				drop("the XML of the part cannot be taken out of the package")
				continue
			}
			it.data = content
		} else if b := e.Child(flatNamespace, "binaryData"); !b.IsZero() {
			text := strings.Map(func(r rune) rune {
				if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
					return -1
				}
				return r
			}, b.Text())
			content, err := base64.StdEncoding.DecodeString(text)
			if err != nil {
				drop("the part is not valid base64")
				continue
			}
			it.data = content
		} else {
			drop("a part has no data")
			continue
		}
		before := len(p.parts) + len(p.rels)
		p.place(it, name, contentType)
		if len(p.parts)+len(p.rels) == before {
			continue // a duplicate
		}
		p.items = append(p.items, it)
	}
	// The content types a zip of this package would declare.
	p.types.add(typeEntry{key: "rels", value: relationshipsType})
	p.types.add(typeEntry{key: "xml", value: "application/xml"})
	for _, it := range p.items {
		if it.part != nil {
			p.types.set(it.name, it.part.contentType)
		}
	}
	p.types.changed = false
	return nil
}

// xmlData returns the content of a pkg:xmlData element as a document of its
// own, declaring on its root the namespaces it inherited from the package.
func xmlData(x markup.Node) ([]byte, error) {
	root := x.FirstElement()
	if root.IsZero() {
		return []byte{}, nil
	}
	for outer := x; outer.Kind() == markup.ElementNode; outer = outer.Parent() {
		for a := range outer.Attrs() {
			if a.Name.Space != markup.XMLNSNamespace || a.Prefix == "" || a.Value == flatNamespace {
				continue
			}
			if _, has := root.Attr(markup.XMLNSNamespace, a.Name.Local); !has {
				if uri, _ := root.LookupNamespace(a.Name.Local); uri == a.Value {
					if err := root.SetAttr(markup.XMLNSNamespace, a.Name.Local, a.Value); err != nil {
						return nil, err
					}
				}
			}
		}
	}
	var out []byte
	first, last := x.FirstChild(), x.LastChild()
	for first.Kind() == markup.TextNode && strings.TrimSpace(first.Text()) == "" {
		first = first.Next()
	}
	for last.Kind() == markup.TextNode && strings.TrimSpace(last.Text()) == "" {
		last = last.Prev()
	}
	for n := first; !n.IsZero(); n = n.Next() {
		out = n.AppendTo(out)
		if n == last {
			break
		}
	}
	return out, nil
}

// applications names the program that opens a main part, for the
// mso-application processing instruction Office writes in Flat OPC.
var applications = []struct{ marker, progID string }{
	{"wordprocessingml", "Word.Document"},
	{"ms-word", "Word.Document"},
	{"spreadsheetml", "Excel.Sheet"},
	{"ms-excel", "Excel.Sheet"},
	{"presentationml", "PowerPoint.Show"},
	{"ms-powerpoint", "PowerPoint.Show"},
}

func (p *Package) writeFlat(ctx context.Context, w io.Writer) (int64, error) {
	if p.flat != nil && !p.Modified() {
		n, err := w.Write(p.flat.data)
		return int64(n), err
	}
	items, fresh := p.sync()
	c := &counter{w: w}
	prefix := "pkg:"
	var head []byte
	if p.flat != nil {
		prefix, head = p.flat.prefix, p.flat.head
	} else {
		head = []byte(xmlDeclaration)
		if main := p.MainPart(); main != nil {
			for _, a := range applications {
				if strings.Contains(main.contentType, a.marker) {
					head = append(head, `<?mso-application progid="`+a.progID+`"?>`...)
					break
				}
			}
		}
		head = append(head, `<pkg:package xmlns:pkg="`+flatNamespace+`">`...)
	}
	if _, err := c.Write(head); err != nil {
		return c.n, err
	}
	for _, it := range items {
		if err := ctx.Err(); err != nil {
			return c.n, err
		}
		if it.kind != partItem && it.kind != relsItem {
			continue
		}
		data, contentType := fresh[it], relationshipsType
		if it.part != nil {
			contentType = it.part.contentType
		}
		// An untouched part of a Flat OPC input is copied as it was.
		if data == nil && it.flat != nil && (it.part == nil || bytes.Contains(it.flat, []byte(`"`+markup.Escape(contentType)+`"`))) {
			if _, err := c.Write(it.flat); err != nil {
				return c.n, err
			}
			continue
		}
		if data == nil {
			var err error
			switch {
			case it.part != nil:
				data, err = it.part.Data()
			case it.data == nil && it.entry != nil:
				data, err = it.entry.ReadAll()
			default:
				data = it.data
			}
			if err != nil {
				return c.n, err
			}
		}
		if _, err := c.Write(p.flatPart(prefix, it.name, contentType, data)); err != nil {
			return c.n, err
		}
	}
	_, err := c.Write([]byte("</" + prefix + "package>"))
	return c.n, err
}

// flatPart writes one pkg:part. XML goes in as markup; anything else, and XML
// that is not well-formed, as base64.
func (p *Package) flatPart(prefix, name, contentType string, data []byte) []byte {
	ns := prefix
	decl := ""
	if ns == "" {
		// Attributes need a prefix even when the elements have none.
		ns, decl = "pkg:", ` xmlns:pkg="`+flatNamespace+`"`
	}
	start := "<" + prefix + "part" + decl + " " + ns + `name="` + markup.Escape(name) + `" ` + ns + `contentType="` + markup.Escape(contentType) + `"`
	end := "</" + prefix + "part>"
	if strings.HasSuffix(contentType, "+xml") || strings.HasSuffix(contentType, "/xml") {
		if doc, err := markup.Parse(data, markup.WithLimits(p.lim)); err == nil {
			out := []byte(start + "><" + prefix + "xmlData>")
			n := doc.Node().FirstChild()
			if n.Kind() == markup.DeclarationNode {
				n = n.Next()
				for n.Kind() == markup.TextNode {
					n = n.Next()
				}
			}
			for ; !n.IsZero(); n = n.Next() {
				out = n.AppendTo(out)
			}
			return append(out, "</"+prefix+"xmlData>"+end...)
		}
	}
	out := []byte(start + " " + ns + `compression="store"><` + prefix + "binaryData>")
	enc := base64.StdEncoding.AppendEncode(nil, data)
	for line := range slices.Chunk(enc, 76) {
		out = append(append(out, line...), '\r', '\n')
	}
	out = bytes.TrimSuffix(out, []byte("\r\n"))
	return append(out, "</"+prefix+"binaryData>"+end...)
}
