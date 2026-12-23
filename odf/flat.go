package odf

import (
	"bytes"
	"encoding/base64"
	"io"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/markup"
)

// WriteFlatTo saves the document as flat XML, one office:document (Part 3,
// 3.1.2). The parts of a package are merged and its pictures embedded; other
// files of the package, embedded objects among them, are left out. A flat
// document is written as [Package.WriteTo] does. A flat document cannot be
// encrypted, so an encrypted one is refused until [Package.RemoveEncryption].
func (p *Package) WriteFlatTo(w io.Writer) (int64, error) {
	if p.flat != nil {
		return p.flat.WriteTo(w)
	}
	if p.Encrypted() {
		return 0, invalidError("odf.flat-encrypted", "", "a flat document cannot be encrypted; remove the encryption first")
	}
	data, err := p.flatten()
	if err != nil {
		return 0, err
	}
	n, err := w.Write(data)
	return int64(n), err
}

const mediaChart = mediaBase + "chart"

// The children of office:document in the order of the schema.
var flatOrder = []string{"meta", "settings", "scripts", "font-face-decls", "styles", "automatic-styles", "master-styles", "body"}

// copyOf parses a part again, so that merging does not change the package.
func (p *Package) copyOf(name string) (*markup.Document, error) {
	if !p.Has(name) {
		return nil, nil
	}
	data, err := p.Read(name)
	if err != nil {
		return nil, err
	}
	return markup.Parse(bytes.Clone(data), markup.WithLimits(p.lim), markup.WithPart(name))
}

func (p *Package) flatten() ([]byte, error) {
	docs := map[string]*markup.Document{}
	for _, name := range []string{ContentPart, StylesPart, MetaPart, SettingsPart} {
		d, err := p.copyOf(name)
		if err != nil {
			return nil, err
		}
		if d != nil {
			docs[name] = d
		}
	}
	if err := renameAutomatic(docs[ContentPart], docs[StylesPart]); err != nil {
		return nil, err
	}
	spaces := map[string]string{"office": NSOffice}
	order := []string{"office"}
	sections := map[string]*bytes.Buffer{}
	faces := map[string]bool{}
	version := p.Version()
	budget := p.lim.MaxPartSize
	for _, name := range []string{ContentPart, StylesPart, MetaPart, SettingsPart} {
		d := docs[name]
		if d == nil {
			continue
		}
		if err := p.embed(d, &budget); err != nil {
			return nil, err
		}
		var local strings.Builder // declarations that clash with another part's
		for a := range d.Root().Attrs() {
			prefix, ok := strings.CutPrefix(a.Prefix+":"+a.Name.Local, "xmlns:")
			if !ok {
				continue
			}
			if old, seen := spaces[prefix]; !seen {
				spaces[prefix] = a.Value
				order = append(order, prefix)
			} else if old != a.Value {
				local.WriteString(" xmlns:" + prefix + `="` + markup.Escape(a.Value) + `"`)
			}
		}
		for s := range d.Root().Elements() {
			if s.NamespaceURI() != NSOffice {
				continue
			}
			buf := sections[s.LocalName()]
			if buf == nil {
				buf = &bytes.Buffer{}
				sections[s.LocalName()] = buf
			}
			for c := s.FirstChild(); !c.IsZero(); c = c.Next() {
				if c.Kind() == markup.ElementNode && s.LocalName() == "font-face-decls" {
					face, _ := c.Attr(NSStyle, "name")
					if faces[face] {
						continue
					}
					faces[face] = true
				}
				raw := c.XML()
				if local.Len() > 0 && c.Kind() == markup.ElementNode {
					at := 1 + len(c.QName())
					raw = append(append(append([]byte{}, raw[:at]...), local.String()...), raw[at:]...)
				}
				buf.Write(raw)
			}
		}
	}
	var out bytes.Buffer
	out.WriteString(xmlHeader + "<office:document")
	for _, prefix := range order {
		out.WriteString(" xmlns:" + prefix + `="` + markup.Escape(spaces[prefix]) + `"`)
	}
	if version != "" {
		out.WriteString(` office:version="` + markup.Escape(version) + `"`)
	}
	out.WriteString(` office:mimetype="` + markup.Escape(p.mediaType) + `">`)
	for _, name := range flatOrder {
		if buf := sections[name]; buf != nil {
			out.WriteString("<office:" + name + ">")
			out.Write(buf.Bytes())
			out.WriteString("</office:" + name + ">")
		}
	}
	out.WriteString("</office:document>")
	return out.Bytes(), nil
}

// inlineObjects replaces links to the chart objects of the package by the
// documents themselves (Part 3, 10.4.6.2).
func (p *Package) inlineObjects(d *markup.Document, budget *int64) error {
	var objects []markup.Node
	for n := range d.Root().Descendants() {
		if n.Is(NSDraw, "object") {
			objects = append(objects, n)
		}
	}
	for _, n := range objects {
		href, ok := n.Attr(NSXLink, "href")
		if !ok {
			continue
		}
		dir := strings.TrimSuffix(strings.TrimPrefix(href, "./"), "/")
		content, err := p.copyOf(dir + "/" + ContentPart)
		if err != nil {
			return err
		}
		if content == nil || content.Root().Child(NSOffice, "body").Child(NSOffice, "chart").IsZero() {
			continue
		}
		styles, err := p.copyOf(dir + "/" + StylesPart)
		if err != nil {
			return err
		}
		var inner bytes.Buffer
		if styles != nil {
			if common := styles.Root().Child(NSOffice, "styles"); !common.IsZero() {
				inner.Write(common.XML())
			}
		}
		for _, local := range []string{"automatic-styles", "body"} {
			if section := content.Root().Child(NSOffice, local); !section.IsZero() {
				inner.Write(section.XML())
			}
		}
		if *budget -= int64(inner.Len()); *budget < 0 {
			return limits.Exceeded("MaxPartSize", p.lim.MaxPartSize, diag.Location{Part: dir})
		}
		for _, a := range []string{"href", "type", "show", "actuate"} {
			n.RemoveAttr(NSXLink, a)
		}
		if _, err := n.PrependXML("<office:document" + declarations(content, styles) + ` office:version="` + markup.Escape(p.Version()) +
			`" office:mimetype="` + mediaChart + `">` + inner.String() + "</office:document>"); err != nil {
			return err
		}
	}
	return nil
}

// declarations are the namespace declarations of the roots of the parts.
func declarations(parts ...*markup.Document) string {
	var b strings.Builder
	seen := map[string]bool{"office": true}
	b.WriteString(` xmlns:office="` + NSOffice + `"`)
	for _, d := range parts {
		if d == nil {
			continue
		}
		for a := range d.Root().Attrs() {
			if prefix, ok := strings.CutPrefix(a.Prefix+":"+a.Name.Local, "xmlns:"); ok && !seen[prefix] {
				seen[prefix] = true
				b.WriteString(" xmlns:" + prefix + `="` + markup.Escape(a.Value) + `"`)
			}
		}
	}
	return b.String()
}

// embed replaces links to pictures of the package by their base64 data
// (Part 3, 10.4.5). budget bounds what a picture used many times can grow to.
func (p *Package) embed(d *markup.Document, budget *int64) error {
	if err := p.inlineObjects(d, budget); err != nil {
		return err
	}
	var pictures []markup.Node
	for n := range d.Root().Descendants() {
		if n.Is(NSDraw, "image") || n.Is(NSDraw, "fill-image") || n.Is(NSStyle, "background-image") {
			pictures = append(pictures, n)
		}
	}
	for _, n := range pictures {
		href, ok := n.Attr(NSXLink, "href")
		if !ok {
			continue
		}
		name := strings.TrimPrefix(href, "./")
		if !p.Has(name) {
			continue
		}
		data, err := p.Read(name)
		if err != nil {
			return err
		}
		if *budget -= int64(base64.StdEncoding.EncodedLen(len(data))); *budget < 0 {
			return limits.Exceeded("MaxPartSize", p.lim.MaxPartSize, diag.Location{Part: name})
		}
		for _, a := range []string{"href", "type", "show", "actuate"} {
			n.RemoveAttr(NSXLink, a)
		}
		if _, err := n.PrependXML("<office:binary-data>" + base64.StdEncoding.EncodeToString(data) + "</office:binary-data>"); err != nil {
			return err
		}
	}
	return nil
}

// renameAutomatic renames the automatic styles of styles.xml whose names
// content.xml also uses, since one document has one set of them.
func renameAutomatic(content, styles *markup.Document) error {
	if content == nil || styles == nil {
		return nil
	}
	taken := map[string]bool{}
	for n := range content.Root().Child(NSOffice, "automatic-styles").Elements() {
		if name, ok := n.Attr(NSStyle, "name"); ok {
			taken[name] = true
		}
	}
	renamed := map[string]string{}
	next := 0
	for n := range styles.Root().Child(NSOffice, "automatic-styles").Elements() {
		name, ok := n.Attr(NSStyle, "name")
		if !ok || !taken[name] {
			continue
		}
		fresh := ""
		for fresh == "" || taken[fresh] {
			next++
			fresh = name + "_s" + strconv.Itoa(next)
		}
		renamed[name], taken[fresh] = fresh, true
		if err := n.SetAttr(NSStyle, "name", fresh); err != nil {
			return err
		}
	}
	if len(renamed) == 0 {
		return nil
	}
	for _, section := range []string{"automatic-styles", "master-styles"} {
		for n := range styles.Root().Child(NSOffice, section).Descendants() {
			var refs []markup.Attribute
			for a := range n.Attrs() {
				if strings.HasSuffix(a.Name.Local, "style-name") || a.Name.Local == "page-layout-name" {
					if renamed[a.Value] != "" {
						refs = append(refs, a)
					}
				}
			}
			for _, a := range refs {
				if err := n.SetAttr(a.Name.Space, a.Name.Local, renamed[a.Value]); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
