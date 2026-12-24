package sign

// The signatures of OpenDocument packages (ODF 1.3 Part 2, clause 5).

import (
	"bytes"
	"errors"
	"net/url"
	"slices"
	"strings"

	"recursiveai.org/go/onecrypto"
	"recursiveai.org/go/onecrypto/xmldsig"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/zipio"
)

const (
	nsODFSignatures = "urn:oasis:names:tc:opendocument:xmlns:digitalsignature:1.0"
	nsDC            = "http://purl.org/dc/elements/1.1/"
	odfSignatures   = "META-INF/documentsignatures.xml"
)

// odfPackage is the files of an OpenDocument package as stored.
type odfPackage struct {
	zip     *zipio.Reader
	files   map[string]*zipio.Entry
	defects []diag.Defect
}

func openODF(data []byte, lim diag.Limits) (*odfPackage, error) {
	z, err := zipio.NewReader(bytes.NewReader(data), int64(len(data)), lim)
	if err != nil {
		return nil, err
	}
	p := &odfPackage{zip: z, files: map[string]*zipio.Entry{}, defects: slices.Clone(z.Damage())}
	for _, e := range z.Entries() {
		switch {
		case strings.HasSuffix(e.Name, "/") && e.Size == 0:
		case p.files[e.Name] != nil:
			p.defects = append(p.defects, diag.Defect{Code: "odf.duplicate-entry", Severity: diag.Dropped,
				Message: "a second entry of the same name is ignored", Location: diag.Location{Part: e.Name}})
		case !relativeFile(e.Name):
			p.defects = append(p.defects, diag.Defect{Code: "odf.unsafe-name", Severity: diag.Dropped,
				Message: "an entry whose name leaves the package is ignored", Location: diag.Location{Part: e.Name}})
		default:
			p.files[e.Name] = e
		}
	}
	return p, nil
}

// relativeFile reports a name that stays inside the package.
func relativeFile(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.ContainsAny(name, "\x00\\") {
		return false
	}
	return !slices.Contains(strings.Split(name, "/"), "..")
}

// signatureFile reports the files that hold signatures, which a document
// signature does not cover (5.2).
func signatureFile(name string) bool {
	rest, ok := strings.CutPrefix(name, "META-INF/")
	return ok && !strings.Contains(rest, "/") && strings.Contains(rest, "signatures")
}

func optionalFile(name string) bool {
	return name == "/META-INF/manifest.xml" || name == "/mimetype"
}

func (p *odfPackage) content() []string {
	var out []string
	for name := range p.files {
		if !signatureFile(name) {
			out = append(out, "/"+name)
		}
	}
	slices.Sort(out)
	return out
}

// referencedFile maps a reference URI to the name of a file of the package.
func referencedFile(uri string) (string, bool) {
	first, _, _ := strings.Cut(uri, "/")
	if strings.ContainsAny(uri, "#?") || strings.Contains(first, ":") {
		return "", false
	}
	name, err := url.PathUnescape(strings.TrimPrefix(uri, "./"))
	return name, err == nil && relativeFile(name)
}

// odfResolver maps the reference URIs of a signature to files of the package
// and nothing else: they are written by whoever made the file.
type odfResolver struct {
	p       *odfPackage
	missing map[string]bool
	// read keeps what has been inflated, for signatures that share files.
	read map[string][]byte
}

func (r *odfResolver) resolve(uri string) (xmldsig.External, error) {
	name, ok := referencedFile(uri)
	if !ok {
		return xmldsig.External{}, errReference
	}
	data, ok := r.read[name]
	if !ok {
		e := r.p.files[name]
		if e == nil {
			r.missing[name] = true
			return xmldsig.External{}, errChanged
		}
		var err error
		if data, err = e.ReadAll(); err != nil {
			return xmldsig.External{}, err
		}
		r.read[name] = data
	}
	return xmldsig.External{Stream: bytes.NewReader(data)}, nil
}

// signatures reads the signature file of the package, which may have none.
func (p *odfPackage) signatures(v *verification) (data []byte, doc *xmldsig.Document, err error) {
	e := p.files[odfSignatures]
	if e == nil {
		return nil, nil, nil
	}
	if data, err = e.ReadAll(); err != nil {
		return nil, nil, err
	}
	doc, root, problem, err := parseSignatures(data, v.lim)
	switch {
	case err != nil:
		return nil, nil, err
	case problem != nil || !is(root, nsODFSignatures, "document-signatures"):
		return nil, nil, formatError("sign.not-signatures", odfSignatures, "the signature file cannot be read")
	}
	return data, doc, nil
}

func (v *verification) odf(input []byte) (*Report, error) {
	p, err := openODF(input, v.lim)
	if err != nil {
		return nil, err
	}
	data, doc, err := p.signatures(v)
	if err != nil {
		return nil, err
	}
	r := &Report{Defects: p.defects}
	var elements []xmldsig.Element
	if doc != nil {
		elements = doc.Signatures()
	}
	if len(elements) > maxSignatures {
		return nil, limitError(errors.New("too many signatures"))
	}
	resolver := &odfResolver{p: p, missing: map[string]bool{}, read: map[string][]byte{}}
	budget := xmldsig.NewBudget(xmlLimits(v.lim))
	var checked []xmlSignature
	properties := false
	for _, el := range elements {
		x, err := v.check(doc, el, &xmldsig.VerifyOptions{
			SignatureOnly: true, Time: v.at, Resolver: resolver.resolve, Budget: budget,
		})
		if err != nil {
			return nil, err
		}
		checked = append(checked, x)
		properties = properties || signsProperties(x.sig)
	}
	var found []xadesFinding
	if properties && !v.affordable(doc.Root()) {
		properties = false
		for _, x := range checked {
			if signsProperties(x.sig) {
				x.unchecked(errTimestampSize)
			}
		}
	}
	if properties {
		if found, err = v.xades(data, resolver.resolve, nil, nil); err != nil {
			return nil, err
		}
	}
	for i, x := range checked {
		s := &Signature{Part: "/" + odfSignatures}
		if x.sig != nil {
			odfContent(s, x, resolver.missing)
		}
		var xades *xadesFinding
		if signsProperties(x.sig) && i < len(found) {
			xades = &found[i]
		}
		if err := v.finish(s, x, nil, xades); err != nil {
			return nil, err
		}
		r.Signatures = append(r.Signatures, s)
	}
	r.complete(p.content(), "/content.xml", optionalFile)
	return r, nil
}

// odfContent lists the files a signature covers and takes its date.
func odfContent(s *Signature, x xmlSignature, missing map[string]bool) {
	for _, ref := range x.sig.References {
		if strings.HasPrefix(ref.URI, "#") {
			if ref.Valid && !ref.Element.IsZero() {
				descendants(ref.Element, func(e xmldsig.Element) {
					if is(e, nsDC, "date") {
						s.SignedAt = parseTime(e.Text())
					}
				})
			}
			continue
		}
		name, ok := referencedFile(ref.URI)
		switch {
		case !ok:
			x.unchecked(errReference)
		// Only canonicalizations apply to files (5.3).
		case !onlyCanonicalization(ref.Transforms):
			x.unchecked(errTransform)
		case ref.Valid:
			s.Signed = append(s.Signed, "/"+name)
		case missing[name] || errors.Is(ref.Err, onecrypto.ErrTampered):
			x.broken(errChanged)
			s.Changed = append(s.Changed, "/"+name)
		}
	}
}
