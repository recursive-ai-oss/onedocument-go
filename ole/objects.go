package ole

import (
	"bytes"
	"path"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

const (
	transitionalRels = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	strictRels       = "http://purl.oclc.org/ooxml/officeDocument/relationships"
	mcNS             = "http://schemas.openxmlformats.org/markup-compatibility/2006"

	// ObjectRelationship is the type of the relationship to an OLE object, and
	// PackageRelationship that to an embedded Office document (ECMA-376 Part
	// 1, 15.2).
	ObjectRelationship  = transitionalRels + "/oleObject"
	PackageRelationship = transitionalRels + "/package"

	// ObjectContentType is the content type of a compound file that holds an
	// OLE object.
	ObjectContentType = "application/vnd.openxmlformats-officedocument.oleObject"
)

// Object is an embedded or linked object of a package, as one relationship of a
// part states it.
type Object struct {
	// Source is the name of the part that holds the object, such as
	// "/word/document.xml", and ID the id of its relationship there.
	Source, ID string
	// Part is the name of the part with the data; it is empty for a link and
	// for a relationship that leads nowhere. ContentType is that of the part.
	Part, ContentType string
	// ProgID is the programmatic identifier the source states, or empty.
	ProgID string
	// Link is the target of a linked object, as written. It is never followed.
	Link string
	// Preview is the name of the picture part shown for the object, or empty.
	Preview string

	pkg *opc.Package
}

// kindOfRelationship is "oleObject", "package" or "".
func kindOfRelationship(typ string) string {
	for _, base := range []string{transitionalRels, strictRels} {
		if rest, ok := strings.CutPrefix(typ, base+"/"); ok && (rest == "oleObject" || rest == "package") {
			return rest
		}
	}
	return ""
}

// relationshipID returns the r:id of an element, or the attribute of the
// relationships namespace with another name.
func relationshipID(n markup.Node, local string) string {
	if v, ok := n.Attr(transitionalRels, local); ok {
		return v
	}
	v, _ := n.Attr(strictRels, local)
	return v
}

// references returns the elements of a part whose r:id is id.
func references(root markup.Node, id string) []markup.Node {
	var out []markup.Node
	for n := range root.Descendants() {
		if relationshipID(n, "id") == id {
			out = append(out, n)
		}
	}
	return out
}

func parse(q *opc.Part, lim diag.Limits) (*markup.Document, error) {
	data, err := q.Data()
	if err != nil {
		return nil, err
	}
	return markup.Parse(data, markup.WithPart(q.Name()), markup.WithLimits(lim))
}

// Objects lists the embedded and linked objects of a package, in the order of
// its parts and of their relationships. The workbook that holds the data of a
// chart is part of the chart and is not listed. A source part that cannot be
// read as XML still has its objects listed, without ProgID and preview.
func Objects(pkg *opc.Package, opts ...Option) ([]Object, error) {
	lim := limitsOf(opts)
	var out []Object
	for q := range pkg.Parts() {
		rels, err := q.Relationships()
		if err != nil {
			return nil, err
		}
		chart := strings.Contains(q.ContentType(), "drawingml.chart") || strings.Contains(q.ContentType(), "chartex")
		var found []Object
		for rel := range rels.All() {
			kind := kindOfRelationship(rel.Type)
			if kind == "" || kind == "package" && chart {
				continue
			}
			o := Object{Source: q.Name(), ID: rel.ID, pkg: pkg}
			if rel.External {
				o.Link = rel.Target
			} else if target := rels.Part(rel); target != nil {
				o.Part, o.ContentType = target.Name(), target.ContentType()
			}
			found = append(found, o)
		}
		if len(found) == 0 {
			continue
		}
		doc, err := parse(q, lim)
		if err != nil {
			if _, limit := err.(*diag.LimitError); limit {
				return nil, err
			}
			out = append(out, found...)
			continue
		}
		// One walk serves every object of the part.
		byID := map[string]int{}
		for i, o := range found {
			byID[o.ID] = i
		}
		for n := range doc.Root().Descendants() {
			i, ok := byID[relationshipID(n, "id")]
			if !ok {
				continue
			}
			progID, has := n.Attr("", "ProgID")
			if !has {
				progID, has = n.Attr("", "progId")
			}
			if !has || found[i].ProgID != "" {
				continue
			}
			found[i].ProgID = progID
			if id := previewID(n); id != "" {
				if rel, ok := rels.ByID(id); ok && !rel.External {
					if target := rels.Part(rel); target != nil {
						found[i].Preview = target.Name()
					}
				}
			}
		}
		out = append(out, found...)
	}
	return out, nil
}

// previewID finds the relationship of the picture shown for an object element.
func previewID(n markup.Node) string {
	// A worksheet states it on a child, a presentation in a picture inside,
	// and a word-processing document in the shape beside the element.
	roots := []markup.Node{n}
	if p := n.Parent(); !p.IsZero() && p.LocalName() == "object" {
		roots = append(roots, p)
	}
	for _, root := range roots {
		for d := range root.Descendants() {
			switch d.LocalName() {
			case "objectPr":
				return relationshipID(d, "id")
			case "imagedata":
				return relationshipID(d, "id")
			case "blip":
				return relationshipID(d, "embed")
			}
		}
	}
	return ""
}

func (o Object) part() (*opc.Part, error) {
	if o.pkg != nil && o.Part != "" {
		if q := o.pkg.Part(o.Part); q != nil {
			return q, nil
		}
	}
	return nil, diag.NewError(diag.ErrInvalid, "ole.no-data", diag.Location{Part: o.Source},
		"the object has no data in the package")
}

// Data returns the content of the part of the object: a compound file, or an
// Office document. The slice must not be modified.
func (o Object) Data() ([]byte, error) {
	q, err := o.part()
	if err != nil {
		return nil, err
	}
	return q.Data()
}

// File returns the file an object holds, and a name for it: the file a package
// object wraps, the Office document of a compound file's Package stream, and
// otherwise the content of the part itself. The name comes from the object or
// from the part and holds no directory, but it is otherwise as written: check
// it before using it.
func (o Object) File(opts ...Option) (name string, data []byte, err error) {
	data, err = o.Data()
	if err != nil {
		return "", nil, err
	}
	name = path.Base(o.Part)
	if !bytes.HasPrefix(data, []byte("\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1")) {
		return name, data, nil
	}
	f, err := OpenBytes(data, opts...)
	if err != nil {
		return "", nil, err
	}
	s, err := f.ObjectStorage("/")
	if err != nil {
		return "", nil, err
	}
	stem := strings.TrimSuffix(name, path.Ext(name))
	if packaged, ok := s.PackagedFile(); ok {
		label := packaged.Label
		if i := strings.LastIndexAny(label, `/\:`); i >= 0 {
			label = label[i+1:]
		}
		if label == "" || label == "." || label == ".." {
			label = stem
		}
		return label, packaged.Data, nil
	}
	if b, ok := s.stream(packageStream); ok {
		progID := s.Info().ProgID
		for prefix, ext := range map[string]string{"Word.": ".docx", "Excel.": ".xlsx", "PowerPoint.": ".pptx"} {
			if strings.HasPrefix(progID, prefix) {
				return stem + ext, b, nil
			}
		}
		return stem + ".zip", b, nil
	}
	return name, data, nil
}

// used reports whether any relationship of the package leads to the part.
func used(pkg *opc.Package, name string) (bool, error) {
	for q := range pkg.Parts() {
		rels, err := q.Relationships()
		if err != nil {
			return false, err
		}
		for rel := range rels.All() {
			if target := rels.Part(rel); target != nil && target.Name() == name {
				return true, nil
			}
		}
	}
	return false, nil
}

func dropUnused(pkg *opc.Package, name string) error {
	if name == "" {
		return nil
	}
	in, err := used(pkg, name)
	if err == nil && !in {
		pkg.Remove(name)
	}
	return err
}

// source returns the part that holds the object and its relationship.
func (o Object) source() (*opc.Part, *opc.Relationships, opc.Relationship, error) {
	missing := diag.NewError(diag.ErrInvalid, "ole.object-missing", diag.Location{Part: o.Source},
		"the package no longer holds the object")
	if o.pkg == nil {
		return nil, nil, opc.Relationship{}, missing
	}
	q := o.pkg.Part(o.Source)
	if q == nil {
		return nil, nil, opc.Relationship{}, missing
	}
	rels, err := q.Relationships()
	if err != nil {
		return nil, nil, opc.Relationship{}, err
	}
	rel, ok := rels.ByID(o.ID)
	if !ok || kindOfRelationship(rel.Type) == "" {
		return nil, nil, opc.Relationship{}, missing
	}
	return q, rels, rel, nil
}

// Remove takes the object out of the document. Its picture stays where it was,
// as a plain picture: in a word-processing document the shape loses the object,
// in a worksheet the drawing shape stays, and on a slide the object's frame
// becomes its picture. The part with the data is removed when nothing else
// refers to it.
//
// Call it on a package that no document, workbook or presentation is editing:
// their pending changes to the same part would replace this one.
func (o Object) Remove(opts ...Option) error {
	lim := limitsOf(opts)
	q, rels, rel, err := o.source()
	if err != nil {
		return err
	}
	doc, err := parse(q, lim)
	if err != nil {
		return err
	}
	changed := false
	// One element goes at a time: removing it can take others with it.
	for {
		refs := references(doc.Root(), rel.ID)
		var n markup.Node
		for _, r := range refs {
			switch r.LocalName() {
			case "OLEObject", "objectEmbed", "objectLink", "oleObject", "oleObj":
				n = r
			}
			if !n.IsZero() {
				break
			}
		}
		if n.IsZero() {
			break
		}
		if err := removeElement(n); err != nil {
			return err
		}
		changed = true
	}
	if changed {
		q.SetData(doc.Bytes())
	}
	target := ""
	if !rel.External {
		if p := rels.Part(rel); p != nil {
			target = p.Name()
		}
	}
	rels.Remove(rel.ID)
	return dropUnused(o.pkg, target)
}

// removeElement removes an object element with what only it needs around it.
func removeElement(n markup.Node) error {
	switch n.LocalName() {
	case "OLEObject", "objectEmbed", "objectLink":
		// The shape keeps the picture and is no longer marked as an object.
		if p := n.Parent(); !p.IsZero() {
			for d := range p.Descendants() {
				if d.LocalName() == "shape" {
					d.RemoveAttr("urn:schemas-microsoft-com:office:office", "ole")
				}
			}
		}
		return n.Remove()
	case "oleObj":
		var picture []byte
		for d := range n.Descendants() {
			if d.LocalName() == "pic" {
				picture = d.XML()
				break
			}
		}
		frame := n
		for !frame.IsZero() && frame.LocalName() != "graphicFrame" {
			frame = frame.Parent()
		}
		if frame.IsZero() {
			return n.Remove()
		}
		frame = outsideAlternate(frame)
		if picture == nil {
			return frame.Remove()
		}
		_, err := frame.ReplaceXML(string(picture))
		return err
	}
	list := n.Parent()
	if list.LocalName() == "Choice" || list.LocalName() == "Fallback" {
		n = outsideAlternate(n)
		list = n.Parent()
	}
	if err := n.Remove(); err != nil {
		return err
	}
	// An empty oleObjects element is not valid.
	if list.LocalName() == "oleObjects" && list.FirstElement().IsZero() {
		return outsideAlternate(list).Remove()
	}
	return nil
}

// outsideAlternate returns the mc:AlternateContent that offers n as one of its
// forms, or n when there is none. Only one that holds nothing else counts.
func outsideAlternate(n markup.Node) markup.Node {
	p := n.Parent()
	if (p.LocalName() == "Choice" || p.LocalName() == "Fallback") && p.Parent().Is(mcNS, "AlternateContent") {
		count := 0
		for range p.Elements() {
			count++
		}
		if count == 1 {
			return p.Parent()
		}
	}
	return n
}

// Replace puts another object in the place of an embedded one, keeping its
// picture, size and place; the picture of e is not used. The application shows
// the old picture until the object is next opened in it. A linked object
// cannot be replaced: that is an error matching [diag.ErrUnsupported].
//
// Call it on a package that no document, workbook or presentation is editing,
// as for [Object.Remove].
func (o *Object) Replace(e Embedding, opts ...Option) error {
	lim := limitsOf(opts)
	q, rels, rel, err := o.source()
	if err != nil {
		return err
	}
	if rel.External {
		return diag.NewError(diag.ErrUnsupported, "ole.replace-link", diag.Location{Part: o.Source},
			"a linked object cannot be replaced")
	}
	if len(e.Data) == 0 {
		return badCall("ole.embedding", "the embedding has no data")
	}
	doc, err := parse(q, lim)
	if err != nil {
		return err
	}
	old := ""
	if p := rels.Part(rel); p != nil {
		old = p.Name()
	}
	dir := path.Dir(old)
	if old == "" {
		dir = path.Dir(o.Source) + "/embeddings"
	}
	added, err := e.AddPart(o.pkg, dir)
	if err != nil {
		return err
	}
	// The relationship keeps its id, so the markup keeps referring to it.
	typ := e.relationship(o.pkg.Strict())
	temp := rels.Add(typ, added)
	rels.Remove(temp.ID)
	rel.Type, rel.Target = typ, temp.Target
	rels.Set(rel)
	changed := false
	for _, n := range references(doc.Root(), rel.ID) {
		for _, name := range []string{"ProgID", "progId"} {
			if v, ok := n.Attr("", name); ok && v != e.ProgID {
				if err := n.SetAttr("", name, e.ProgID); err != nil {
					return err
				}
				changed = true
			}
		}
	}
	if changed {
		q.SetData(doc.Bytes())
	}
	o.Part, o.ContentType, o.ProgID = added.Name(), added.ContentType(), e.ProgID
	return dropUnused(o.pkg, old)
}

// freeName returns the first of dir/stem1.ext, dir/stem2.ext ... that no part
// has.
func freeName(pkg *opc.Package, dir, stem, ext string) string {
	for i := 1; ; i++ {
		name := dir + "/" + stem + strconv.Itoa(i) + ext
		if pkg.Part(name) == nil {
			return name
		}
	}
}
