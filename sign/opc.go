package sign

// The package signatures of ECMA-376 Part 2, clause 10.

import (
	"bytes"
	"crypto/x509"
	"errors"
	"slices"
	"strings"

	"recursiveai.org/go/onecrypto"
	"recursiveai.org/go/onecrypto/xmldsig"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

const (
	nsRelationships  = "http://schemas.openxmlformats.org/package/2006/relationships"
	nsPackageDSig    = "http://schemas.openxmlformats.org/package/2006/digital-signature"
	nsOfficeDSig     = "http://schemas.microsoft.com/office/2006/digsig"
	relSignatures    = nsRelationships + "/digital-signature/"
	relOrigin        = relSignatures + "origin"
	relSignature     = relSignatures + "signature"
	relCertificate   = relSignatures + "certificate"
	relTransform     = "http://schemas.openxmlformats.org/package/2006/RelationshipTransform"
	typeOrigin       = "application/vnd.openxmlformats-package.digital-signature-origin"
	typeSignature    = "application/vnd.openxmlformats-package.digital-signature-xmlsignature+xml"
	typeCertificate  = "application/vnd.openxmlformats-package.digital-signature-certificate"
	typeRelations    = "application/vnd.openxmlformats-package.relationships+xml"
	contentTypeQuery = "?ContentType="

	idPackageObject = "idPackageObject"
	idOfficeObject  = "idOfficeObject"
)

// optionalPart reports the document properties, which may be left out.
func optionalPart(name string) bool {
	switch strings.ToLower(name) {
	case "/docprops/app.xml", "/docprops/core.xml", "/docprops/custom.xml":
		return true
	}
	return false
}

// relationshipsName returns the name of the relationships part of a source.
func relationshipsName(owner string) string {
	i := strings.LastIndexByte(owner, '/')
	if owner == "" {
		return "/_rels/.rels"
	}
	return owner[:i] + "/_rels/" + owner[i+1:] + ".rels"
}

// relationshipsOf returns the relationships of the part named owner, or of the
// package for "". It is nil for a part that is not there.
func relationshipsOf(p *opc.Package, owner string) (*opc.Relationships, error) {
	if owner == "" {
		return p.Relationships(), nil
	}
	q := p.Part(owner)
	if q == nil {
		return nil, nil
	}
	return q.Relationships()
}

// signatureParts is what a package holds about its own signatures.
type signatureParts struct {
	origin     *opc.Part
	signatures []*opc.Part
	// certificates holds the certificate parts of each signature.
	certificates map[*opc.Part][]*x509.Certificate
	// own names what belongs to the signatures and is not document content.
	own map[string]bool
}

// onlyType reports whether every relationship is of the type.
func onlyType(r *opc.Relationships, typ string) bool {
	for rel := range r.All() {
		if rel.Type != typ || rel.External {
			return false
		}
	}
	return true
}

func findSignatures(p *opc.Package) (*signatureParts, error) {
	s := &signatureParts{certificates: map[*opc.Part][]*x509.Certificate{}, own: map[string]bool{}}
	root := p.Relationships()
	for rel := range root.ByType(relOrigin) {
		if s.origin != nil {
			return nil, formatError("sign.two-origins", "/_rels/.rels", "the package has more than one signature origin")
		}
		if s.origin = root.Part(rel); s.origin == nil {
			return nil, formatError("sign.no-origin", "/_rels/.rels", "the signature origin part is missing")
		}
	}
	if s.origin == nil {
		return s, nil
	}
	rels, err := s.origin.Relationships()
	if err != nil {
		return nil, err
	}
	// A part is left out of what has to be signed only when it is what its
	// relationship says it is: anything else is content no one signed.
	data, err := s.origin.Data()
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(s.origin.ContentType(), typeOrigin) && len(data) == 0 {
		s.own[s.origin.Name()] = true
	}
	if onlyType(rels, relSignature) {
		s.own[relationshipsName(s.origin.Name())] = true
	}
	for rel := range rels.ByType(relSignature) {
		q := rels.Part(rel)
		if q == nil {
			return nil, formatError("sign.no-signature-part", s.origin.Name(), "a signature part is missing")
		}
		if !slices.Contains(s.signatures, q) {
			if len(s.signatures) == maxSignatures {
				return nil, limits.Exceeded("MaxSignatures", maxSignatures, diag.Location{Part: q.Name()})
			}
			s.signatures = append(s.signatures, q)
		}
	}
	slices.SortFunc(s.signatures, func(a, b *opc.Part) int { return strings.Compare(a.Name(), b.Name()) })
	read := map[*opc.Part]*x509.Certificate{}
	for _, q := range s.signatures {
		if strings.EqualFold(q.ContentType(), typeSignature) {
			s.own[q.Name()] = true
		}
		rels, err := q.Relationships()
		if err != nil {
			return nil, err
		}
		if onlyType(rels, relCertificate) {
			s.own[relationshipsName(q.Name())] = true
		}
		for rel := range rels.ByType(relCertificate) {
			c := rels.Part(rel)
			if c == nil || len(s.certificates[q]) >= 8 {
				continue
			}
			cert, done := read[c]
			if !done {
				data, err := c.Data()
				if err != nil {
					return nil, err
				}
				if len(data) <= 1<<16 {
					cert, _ = x509.ParseCertificate(data)
				}
				read[c] = cert
			}
			if cert != nil {
				s.certificates[q] = append(s.certificates[q], cert)
				if strings.EqualFold(c.ContentType(), typeCertificate) {
					s.own[c.Name()] = true
				}
			}
		}
	}
	return s, nil
}

// content lists the parts a signature could cover, sorted.
func content(p *opc.Package, own map[string]bool) []string {
	var out []string
	for q := range p.Parts() {
		if !own[q.Name()] {
			out = append(out, q.Name())
		}
	}
	for name := range p.RelationshipsParts() {
		if !own[name] {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func (v *verification) ooxml(data []byte) (*Report, error) {
	p, err := opc.OpenBytes(data, opc.WithLimits(v.lim))
	if err != nil {
		return nil, err
	}
	defer p.Close()
	parts, err := findSignatures(p)
	if err != nil {
		return nil, err
	}
	// Relationships are read now so that damage in them is reported.
	p.Relationships()
	for q := range p.Parts() {
		if _, err := q.Relationships(); err != nil {
			return nil, err
		}
	}
	r := &Report{}
	budget := xmldsig.NewBudget(xmlLimits(v.lim))
	for _, q := range parts.signatures {
		s, err := v.packageSignature(p, q, parts.certificates[q], budget)
		if err != nil {
			return nil, err
		}
		r.Signatures = append(r.Signatures, s)
	}
	main := ""
	if q := p.MainPart(); q != nil {
		main = q.Name()
	}
	r.complete(content(p, parts.own), main, optionalPart)
	r.Defects = p.Defects()
	return r, nil
}

// packageResolver maps the reference URIs of a manifest (10.5.7.3) to parts
// of the package, and nothing else: they are written by whoever made the file.
type packageResolver struct {
	p       *opc.Package
	missing map[string]bool
}

// partReference splits a manifest reference into part name and content type.
func partReference(uri string) (name, contentType string, ok bool) {
	name, contentType, ok = strings.Cut(uri, contentTypeQuery)
	ok = ok && strings.HasPrefix(name, "/") && !strings.HasPrefix(name, "//") && !strings.Contains(uri, "#")
	return name, contentType, ok
}

func (r *packageResolver) resolve(uri string) (xmldsig.External, error) {
	name, _, ok := partReference(uri)
	if !ok {
		return xmldsig.External{}, errReference
	}
	_, _, data, found, err := r.p.Content(name)
	if err != nil {
		return xmldsig.External{}, err
	}
	if !found {
		r.missing[name] = true
		return xmldsig.External{}, errChanged
	}
	return xmldsig.External{Stream: bytes.NewReader(data)}, nil
}

func (v *verification) transforms() map[string]xmldsig.TransformFunc {
	return map[string]xmldsig.TransformFunc{
		relTransform: func(t xmldsig.Element, input []byte) ([]byte, error) {
			_, out, err := selectRelationships(t, input, v.lim)
			return out, err
		},
	}
}

func (v *verification) packageSignature(p *opc.Package, q *opc.Part, certificates []*x509.Certificate,
	budget *xmldsig.Budget) (*Signature, error) {
	s := &Signature{Part: q.Name()}
	data, err := q.Data()
	if err != nil {
		return nil, err
	}
	doc, root, problem, err := parseSignatures(data, v.lim)
	if err != nil {
		return nil, err
	}
	if problem == nil && !is(root, nsDSig, "Signature") {
		problem = errStructure
	}
	if problem != nil {
		s.conclude(&state{IntegrityUnchecked, problem})
		return s, nil
	}
	resolver := &packageResolver{p: p, missing: map[string]bool{}}
	x, err := v.check(doc, root, &xmldsig.VerifyOptions{
		SignatureOnly: true, Time: v.at, Certificates: certificates, Budget: budget,
		Resolver: resolver.resolve, Transforms: v.transforms(),
	})
	if err != nil {
		return nil, err
	}
	if x.sig != nil {
		if err := v.packageContent(p, s, x, resolver.missing); err != nil {
			return nil, err
		}
	}
	var xades *xadesFinding
	switch {
	case !signsProperties(x.sig):
	case !v.affordable(x.sig.Element):
		x.unchecked(errTimestampSize)
	default:
		found, err := v.xades(data, resolver.resolve, v.transforms(), certificates)
		if err != nil {
			return nil, err
		}
		if len(found) == 1 {
			xades = &found[0]
		}
	}
	return s, v.finish(s, x, certificates, xades)
}

// parseSignatures reads signature markup. problem says why it could not be
// read; err is a limit.
func parseSignatures(data []byte, lim diag.Limits) (doc *xmldsig.Document, root xmldsig.Element, problem, err error) {
	l := xmlLimits(lim)
	// A duplicated id is how signed content is swapped for other content. The
	// document is read so that the reference to it can be seen to fail.
	l.AllowDuplicateIDs = true
	doc, err = xmldsig.Parse(data, l)
	switch {
	case errors.Is(err, onecrypto.ErrLimit):
		return nil, root, nil, limitError(err)
	case err != nil:
		return nil, root, err, nil
	}
	return doc, doc.Root(), nil, nil
}

// packageContent applies the rules of the package format: what has to be
// signed for the signature to sign the package at all, and what the manifest
// of the signed object covers.
func (v *verification) packageContent(p *opc.Package, s *Signature, x xmlSignature, missing map[string]bool) error {
	sig := x.sig
	var objects []xmldsig.Element
	for _, c := range sig.Element.Children() {
		if is(c, nsDSig, "Object") && c.ID() == idPackageObject {
			objects = append(objects, c)
		}
	}
	count, inside := 0, true
	for _, r := range sig.References {
		if r.URI == "#"+idPackageObject {
			count++
		}
		inside = inside && strings.HasPrefix(r.URI, "#")
	}
	// 10.5.3, 10.5.4: one object for the package, referred to once.
	if len(objects) != 1 || count != 1 {
		x.broken(errStructure)
		return nil
	}
	// 10.5.7.2
	if !inside {
		x.unchecked(errReference)
		return nil
	}
	object, ok := signedElement(sig, objects[0])
	if !ok {
		// Either a check failed, which is recorded, or the reference is to
		// something else.
		x.unchecked(errStructure)
		return nil
	}
	var manifest *xmldsig.Manifest
	for _, c := range object.Children() {
		if !is(c, nsDSig, "Manifest") {
			continue
		}
		for _, m := range sig.Manifests {
			if m.Element.Same(c) {
				if manifest != nil {
					x.broken(errStructure)
					return nil
				}
				manifest = m
			}
		}
	}
	if manifest == nil {
		x.broken(errStructure)
		return nil
	}
	descendants(object, func(e xmldsig.Element) {
		if !is(e, nsPackageDSig, "SignatureTime") {
			return
		}
		for _, c := range e.Children() {
			if is(c, nsPackageDSig, "Value") {
				s.SignedAt = parseTime(c.Text())
			}
		}
	})
	for _, r := range sig.References {
		if r.Valid && r.URI == "#"+idOfficeObject && !r.Element.IsZero() {
			descendants(r.Element, func(e xmldsig.Element) {
				if is(e, nsOfficeDSig, "SignatureComments") {
					s.Comments = e.Text()
				}
			})
		}
	}
	entries := manifest.Element.Children()
	for i, r := range manifest.References {
		name, contentType, ok := partReference(r.URI)
		if !ok {
			x.unchecked(errReference)
			continue
		}
		if !r.Valid {
			if missing[name] || errors.Is(r.Err, onecrypto.ErrTampered) {
				x.broken(errChanged)
				s.Changed = append(s.Changed, name)
			} else {
				x.judged(r.Err)
			}
			continue
		}
		stored, actual, data, found, err := p.Content(name)
		if err != nil {
			return err
		}
		if !found {
			x.broken(errChanged)
			s.Changed = append(s.Changed, name)
			continue
		}
		// 10.9 b): the content type is signed with the reference.
		if !strings.EqualFold(actual, contentType) {
			x.broken(errChanged)
			s.Changed = append(s.Changed, stored)
			continue
		}
		relationships := len(r.Transforms) == 2 && r.Transforms[0] == relTransform && canonicalization(r.Transforms[1])
		switch {
		case relationships && strings.EqualFold(actual, typeRelations) && isRelationships(stored) && i < len(entries):
			if err := v.leftOut(p, s, stored, entries[i], data); err != nil {
				return err
			}
		case !onlyCanonicalization(r.Transforms):
			x.unchecked(errTransform)
			continue
		}
		s.Signed = append(s.Signed, stored)
	}
	return nil
}

// relationship is one Relationship element as selected for signing.
type relationship struct{ id, typ, target, mode string }

// selectRelationships is the relationships transform (10.6): the Relationship
// elements named by id or type, sorted by id, each with its TargetMode.
func selectRelationships(transform xmldsig.Element, input []byte, lim diag.Limits) ([]relationship, []byte, error) {
	ids, types := map[string]bool{}, map[string]bool{}
	for _, c := range transform.Children() {
		switch {
		case is(c, nsPackageDSig, "RelationshipReference"):
			id, _ := c.Attr("", "SourceId")
			ids[strings.ToLower(id)] = true
		case is(c, nsPackageDSig, "RelationshipsGroupReference"):
			typ, _ := c.Attr("", "SourceType")
			types[strings.ToLower(typ)] = true
		default:
			return nil, nil, errTransform
		}
	}
	doc, err := xmldsig.Parse(input, xmlLimits(lim))
	if err != nil {
		return nil, nil, err
	}
	root := doc.Root()
	if !is(root, nsRelationships, "Relationships") {
		return nil, nil, errTransform
	}
	type selected struct {
		relationship
		xml []byte
	}
	var kept []selected
	for _, c := range root.Children() {
		if !is(c, nsRelationships, "Relationship") {
			continue
		}
		id, _ := c.Attr("", "Id")
		typ, _ := c.Attr("", "Type")
		if !ids[strings.ToLower(id)] && !types[strings.ToLower(typ)] {
			continue
		}
		target, _ := c.Attr("", "Target")
		mode, moded := c.Attr("", "TargetMode")
		var b bytes.Buffer
		b.WriteString("<Relationship")
		for _, a := range c.Attrs() {
			if a.Name.Space == "" {
				b.WriteString(" " + a.Name.Local + `="` + markup.Escape(a.Value) + `"`)
			}
		}
		if !moded {
			mode = "Internal"
			b.WriteString(` TargetMode="Internal"`)
		}
		b.WriteString("></Relationship>")
		kept = append(kept, selected{relationship{id, typ, target, mode}, b.Bytes()})
	}
	slices.SortStableFunc(kept, func(a, b selected) int { return strings.Compare(a.id, b.id) })
	var out bytes.Buffer
	out.WriteString(`<Relationships xmlns="` + nsRelationships + `">`)
	list := make([]relationship, len(kept))
	for i, k := range kept {
		list[i] = k.relationship
		out.Write(k.xml)
	}
	out.WriteString("</Relationships>")
	return list, out.Bytes(), nil
}

// leftOut finds the relationships of a signed relationships part that the
// transform did not select. They are compared whole with what this module
// reads from the part, so that no second element of the same id can stand in
// for a signed one.
func (v *verification) leftOut(p *opc.Package, s *Signature, part string, reference xmldsig.Element, data []byte) error {
	var transform xmldsig.Element
	for _, c := range reference.Children() {
		if !is(c, nsDSig, "Transforms") {
			continue
		}
		for _, t := range c.Children() {
			if a, _ := t.Attr("", "Algorithm"); a == relTransform {
				transform = t
			}
		}
	}
	kept, _, err := selectRelationships(transform, data, v.lim)
	if err != nil {
		return err
	}
	signed := map[relationship]bool{}
	for _, k := range kept {
		signed[k] = true
	}
	owner, _ := relationshipsSource(part)
	rels, err := relationshipsOf(p, owner)
	if err != nil || rels == nil {
		return err
	}
	for rel := range rels.All() {
		mode := "Internal"
		if rel.External {
			mode = "External"
		}
		if signed[relationship{rel.ID, rel.Type, rel.Target, mode}] || rel.Type == relOrigin && owner == "" {
			continue
		}
		if s.LeftOut == nil {
			s.LeftOut = map[string][]string{}
		}
		s.LeftOut[part] = append(s.LeftOut[part], rel.ID)
		if !(owner == "" && propertiesRelationship(rels, rel)) {
			s.partial = true
		}
	}
	slices.Sort(s.LeftOut[part])
	return nil
}

// propertiesRelationship reports a relationship from the package to its
// document properties.
func propertiesRelationship(rels *opc.Relationships, rel opc.Relationship) bool {
	for _, kind := range []string{"/core-properties", "/extended-properties", "/custom-properties"} {
		if strings.HasSuffix(rel.Type, kind) {
			name, ok := rels.Resolve(rel)
			return ok && optionalPart(name)
		}
	}
	return false
}

func isRelationships(name string) bool {
	_, ok := relationshipsSource(name)
	return ok
}

// relationshipsSource returns the part a relationships part belongs to, "" for
// the package.
func relationshipsSource(name string) (string, bool) {
	i := strings.LastIndexByte(name, '/')
	if i < 0 {
		return "", false
	}
	dir, file := name[:i], name[i+1:]
	dir, ok := strings.CutSuffix(dir, "/_rels")
	file, ok2 := strings.CutSuffix(file, ".rels")
	if !ok || !ok2 {
		return "", false
	}
	if file == "" {
		return "", true
	}
	return dir + "/" + file, true
}
