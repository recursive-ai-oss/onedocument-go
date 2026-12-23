package sign

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onecrypto/xmldsig"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/atomicfile"
	"recursiveai.org/go/onedocument/internal/zipio"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/vba"
)

// SignOption changes what [Sign] writes.
type SignOption interface{ sign(*signing) }

type signOption func(*signing)

func (o signOption) sign(s *signing) { o(s) }

type signing struct {
	ctx      context.Context // of signing macros
	at       time.Time
	hash     crypto.Hash
	xades    bool
	chain    []*x509.Certificate
	exclude  []string
	random   io.Reader
	stamp    func(context.Context, crypto.Hash, []byte) ([]byte, error)
	comments string
	lim      diag.Limits
	// office marks a signature of an Office Open XML package.
	office bool
	// macroKinds are the forms [SignMacros] writes.
	macroKinds []vba.SignatureKind
}

// WithSigningTime sets the time the signature claims, which is now by default.
func WithSigningTime(t time.Time) SignOption { return signOption(func(s *signing) { s.at = t }) }

// WithDigest sets the hash of the digests and of the signature: SHA-256, the
// default, SHA-384 or SHA-512.
func WithDigest(h crypto.Hash) SignOption { return signOption(func(s *signing) { s.hash = h }) }

// WithXAdES adds the XAdES signed properties, which name the signer's
// certificate, as [MS-OFFCRYPTO] 2.5.2.6 describes.
func WithXAdES() SignOption { return signOption(func(s *signing) { s.xades = true }) }

// WithTimestamper makes a XAdES signature with a time stamp. stamp returns the
// DER time-stamp token (RFC 3161) over digest; this package sends nothing
// anywhere. It implies [WithXAdES].
func WithTimestamper(stamp func(ctx context.Context, h crypto.Hash, digest []byte) ([]byte, error)) SignOption {
	return signOption(func(s *signing) { s.stamp, s.xades = stamp, true })
}

// WithChain puts intermediate certificates into the signature.
func WithChain(certificates ...*x509.Certificate) SignOption {
	return signOption(func(s *signing) { s.chain = append(s.chain, certificates...) })
}

// Exclude leaves the named parts (in OpenDocument, "/" and the file name)
// unsigned. Verifying such a signature reports [ErrPartial] unless only
// document properties are left out. A name that is not in the document is an
// error.
func Exclude(names ...string) SignOption {
	return signOption(func(s *signing) { s.exclude = append(s.exclude, names...) })
}

// WithRandom sets the source of randomness given to the key. By default it is
// crypto/rand, except for an *ecdsa.PrivateKey, which then signs
// deterministically (RFC 6979), so that the same input, key and time give the
// same file. RSA signatures are always deterministic.
func WithRandom(r io.Reader) SignOption { return signOption(func(s *signing) { s.random = r }) }

// WithComments records why an Office document was signed. It is not used for
// OpenDocument.
func WithComments(text string) SignOption {
	return signOption(func(s *signing) { s.comments = text })
}

// Sign returns a signed copy of an Office Open XML or OpenDocument package.
// The signature covers every part, except what [Exclude] names and earlier
// signatures, which stay as they are and remain valid. All other content is
// kept byte for byte.
//
// key may live anywhere, such as in a hardware token; it must be the RSA key
// of at least 1024 bits, or the ECDSA key, of cert. The certificate is not
// judged: whoever verifies does that.
//
// The error matches [diag.ErrInvalid] for a key, certificate or option that
// cannot be used, [diag.ErrFormat] for an input that is not a document or is
// too damaged to say what would be signed, and [diag.ErrUnsupported] for a
// binary, encrypted or single-file document.
func Sign(data []byte, key crypto.Signer, cert *x509.Certificate, opts ...SignOption) ([]byte, error) {
	return SignContext(context.Background(), data, key, cert, opts...)
}

// SignContext is [Sign]; ctx is passed to the time stamper.
func SignContext(ctx context.Context, data []byte, key crypto.Signer, cert *x509.Certificate, opts ...SignOption) ([]byte, error) {
	s := &signing{hash: crypto.SHA256}
	for _, o := range opts {
		o.sign(s)
	}
	s.lim = s.lim.WithDefaults()
	if s.at.IsZero() {
		s.at = time.Now()
	}
	s.at = s.at.UTC().Truncate(time.Second)
	signer, err := s.signer(key, cert)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	kind, err := sniff(data, s.lim)
	switch {
	case err != nil:
		return nil, err
	case kind == kindBinary:
		return nil, unsupported("sign.binary", "binary and encrypted files cannot be signed")
	case kind == kindODF:
		return s.odf(ctx, data, signer)
	}
	return s.ooxml(ctx, data, signer)
}

// SignFile signs the file at path and writes the result to out, which may be
// path. See [Sign].
func SignFile(path, out string, key crypto.Signer, cert *x509.Certificate, opts ...SignOption) error {
	return SignFileContext(context.Background(), path, out, key, cert, opts...)
}

// SignFileContext is [SignFile] under a context, as [SignContext]. Once ctx is
// done, out is left as it was.
func SignFileContext(ctx context.Context, path, out string, key crypto.Signer, cert *x509.Certificate, opts ...SignOption) error {
	data, err := readFile(path, opts)
	if err != nil {
		return err
	}
	signed, err := SignContext(ctx, data, key, cert, opts...)
	if err != nil {
		return err
	}
	return atomicfile.Write(ctx, out, nil, func(w io.Writer) error {
		_, err := w.Write(signed)
		return err
	})
}

func invalid(msg string) error {
	return diag.NewError(diag.ErrInvalid, "sign.invalid-argument", diag.Location{}, msg)
}

// keySigner gives the key the randomness the caller chose.
type keySigner struct {
	crypto.Signer
	random io.Reader
}

func (k keySigner) Sign(_ io.Reader, digest []byte, opts crypto.SignerOpts) ([]byte, error) {
	return k.Signer.Sign(k.random, digest, opts)
}

func (s *signing) signer(key crypto.Signer, cert *x509.Certificate) (xmldsig.Signer, error) {
	var none xmldsig.Signer
	if key == nil || cert == nil {
		return none, invalid("a key and its certificate are needed")
	}
	switch s.hash {
	case crypto.SHA256, crypto.SHA384, crypto.SHA512:
	default:
		return none, invalid("documents are signed with SHA-256, SHA-384 or SHA-512")
	}
	public, ok := cert.PublicKey.(interface{ Equal(crypto.PublicKey) bool })
	if !ok || !public.Equal(key.Public()) {
		return none, invalid("the key is not the certificate's")
	}
	random := s.random
	switch k := key.Public().(type) {
	case *rsa.PublicKey:
		// ECMA-376 Part 2, 10.8.
		if k.N.BitLen() < 1024 {
			return none, invalid("an RSA key of less than 1024 bits may not sign")
		}
	case *ecdsa.PublicKey:
	default:
		return none, invalid("documents are signed with RSA or ECDSA keys")
	}
	if _, plain := key.(*ecdsa.PrivateKey); random == nil && !plain {
		random = rand.Reader
	}
	return xmldsig.Signer{Key: keySigner{key, random}, Certificate: cert, Chain: s.chain, Hash: s.hash}, nil
}

// signature makes a ds:Signature, inside data when it is not nil.
func (s *signing) signature(ctx context.Context, data []byte, signer xmldsig.Signer, o *xmldsig.SignOptions) ([]byte, error) {
	o.CanonicalizationMethod, o.NoPrefix = xmldsig.C14N10, true
	var out []byte
	var err error
	if s.xades {
		out, err = signXAdES(ctx, data, signer, s, o)
	} else {
		out, err = xmldsig.Sign(data, signer, o)
	}
	if err != nil {
		e := diag.NewError(diag.ErrInvalid, "sign.failed", diag.Location{}, "the signature could not be made")
		e.Err = err
		return nil, e
	}
	return out, nil
}

// excluded checks that every excluded name is one of the content.
func (s *signing) excluded(content []string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, name := range s.exclude {
		if !slices.Contains(content, name) {
			return nil, invalid("there is no " + strconv.Quote(name) + " to exclude")
		}
		out[name] = true
	}
	return out, nil
}

// sound refuses a file whose damage leaves open what would be signed.
func sound(defects []diag.Defect) error {
	for _, d := range defects {
		if d.Severity == diag.Dropped {
			return formatError("sign.damaged", d.Location.Part, "the file is damaged and is not signed: "+d.Message)
		}
	}
	return nil
}

const signatureSpace = `xmlns="` + nsDSig + `"`

func (s *signing) ooxml(ctx context.Context, data []byte, signer xmldsig.Signer) ([]byte, error) {
	s.office = true
	p, err := opc.OpenBytes(data, opc.WithLimits(s.lim))
	if err != nil {
		return nil, err
	}
	defer p.Close()
	if p.Flat() {
		return nil, unsupported("sign.flat", "single-file documents cannot be signed")
	}
	found, err := findSignatures(p)
	if err != nil {
		return nil, err
	}
	// Whatever is a signature's own is not signed again.
	own := found.own
	if found.origin != nil {
		own[found.origin.Name()] = true
		own[relationshipsName(found.origin.Name())] = true
	}
	for _, q := range found.signatures {
		own[q.Name()] = true
		own[relationshipsName(q.Name())] = true
	}
	list := content(p, own)
	skip, err := s.excluded(list)
	if err != nil {
		return nil, err
	}
	var references []xmldsig.SignReference
	read := map[string][]byte{}
	for _, name := range list {
		if skip[name] {
			continue
		}
		_, contentType, b, ok, err := p.Content(name)
		if err != nil {
			return nil, err
		}
		if !ok || contentType == "" {
			return nil, formatError("sign.no-content-type", name, "a part has no content type and cannot be signed")
		}
		uri := name + contentTypeQuery + contentType
		read[uri] = b
		ref := xmldsig.SignReference{URI: uri}
		if owner, ok := relationshipsSource(name); ok && strings.EqualFold(contentType, typeRelations) {
			rels, err := relationshipsOf(p, owner)
			if err != nil {
				return nil, err
			}
			if rels != nil {
				var params strings.Builder
				for rel := range rels.All() {
					if rel.Type != relOrigin || owner != "" {
						params.WriteString(`<mdssi:RelationshipReference xmlns:mdssi="` + nsPackageDSig +
							`" SourceId="` + markup.Escape(rel.ID) + `"/>`)
					}
				}
				if params.Len() > 0 {
					ref.Transforms = []xmldsig.Transform{
						{Algorithm: relTransform, Params: []byte(params.String())},
						{Algorithm: xmldsig.C14N10},
					}
				}
			}
		}
		references = append(references, ref)
	}
	if err := sound(p.Defects()); err != nil {
		return nil, err
	}

	stamp := s.at.Format(time.RFC3339)
	properties := `<SignatureProperties ` + signatureSpace + `><SignatureProperty Id="idSignatureTime" Target="#idPackageSignature">` +
		`<mdssi:SignatureTime xmlns:mdssi="` + nsPackageDSig + `"><mdssi:Format>YYYY-MM-DDThh:mm:ssTZD</mdssi:Format>` +
		`<mdssi:Value>` + stamp + `</mdssi:Value></mdssi:SignatureTime></SignatureProperty></SignatureProperties>`
	signature, err := s.signature(ctx, nil, signer, &xmldsig.SignOptions{
		ID: "idPackageSignature",
		References: []xmldsig.SignReference{
			{URI: "#" + idPackageObject, Type: nsDSig + "Object", Transforms: []xmldsig.Transform{{Algorithm: xmldsig.C14N10}}},
			{URI: "#" + idOfficeObject, Type: nsDSig + "Object", Transforms: []xmldsig.Transform{{Algorithm: xmldsig.C14N10}}},
		},
		Objects: []xmldsig.Object{
			{ID: idPackageObject, Manifest: references, Content: []byte(properties)},
			{ID: idOfficeObject, Content: []byte(officeObject(s.comments))},
		},
		Resolver: func(uri string) (xmldsig.External, error) {
			b, ok := read[uri]
			if !ok {
				return xmldsig.External{}, errReference
			}
			return xmldsig.External{Data: b}, nil
		},
		Transforms: (&verification{lim: s.lim}).transforms(),
	})
	if err != nil {
		return nil, err
	}

	origin := found.origin
	if origin == nil {
		name, err := freeName(p, "/_xmlsignatures/origin", ".sigs")
		if err != nil {
			return nil, err
		}
		if origin, err = p.Add(name, typeOrigin, []byte{}); err != nil {
			return nil, err
		}
		p.Relationships().Add(relOrigin, origin)
	}
	dir := origin.Name()[:strings.LastIndexByte(origin.Name(), '/')]
	name, err := freeName(p, dir+"/sig", ".xml")
	if err != nil {
		return nil, err
	}
	part, err := p.Add(name, typeSignature, signature)
	if err != nil {
		return nil, err
	}
	rels, err := origin.Relationships()
	if err != nil {
		return nil, err
	}
	rels.Add(relSignature, part)
	var out bytes.Buffer
	if _, err := p.WriteTo(&out); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// freeName returns the first name of the form stem, number, ext that no part
// has.
func freeName(p *opc.Package, stem, ext string) (string, error) {
	for i := 1; i <= maxSignatures+1; i++ {
		name := stem + strconv.Itoa(i) + ext
		if i == 1 && ext == ".sigs" {
			name = stem + ext
		}
		if p.Part(name) == nil {
			return name, nil
		}
	}
	return "", invalid("the document has too many signatures")
}

// officeObject is the idOfficeObject element of [MS-OFFCRYPTO] 2.5.2.5, with
// nothing said about the machine that signed.
func officeObject(comments string) string {
	return `<SignatureProperties ` + signatureSpace + `><SignatureProperty Id="idOfficeV1Details" Target="#idPackageSignature">` +
		`<SignatureInfoV1 xmlns="` + nsOfficeDSig + `"><SetupID></SetupID><SignatureText></SignatureText><SignatureImage/>` +
		`<SignatureComments>` + markup.Escape(comments) + `</SignatureComments><WindowsVersion>10.0</WindowsVersion>` +
		`<OfficeVersion>16.0</OfficeVersion><ApplicationVersion>16.0</ApplicationVersion><Monitors>1</Monitors>` +
		`<HorizontalResolution>1920</HorizontalResolution><VerticalResolution>1080</VerticalResolution><ColorDepth>32</ColorDepth>` +
		`<SignatureProviderId>{00000000-0000-0000-0000-000000000000}</SignatureProviderId><SignatureProviderUrl></SignatureProviderUrl>` +
		`<SignatureProviderDetails>9</SignatureProviderDetails><SignatureType>1</SignatureType></SignatureInfoV1>` +
		`</SignatureProperty></SignatureProperties>`
}

// fileURI is the reference URI of a file of an OpenDocument package.
func fileURI(name string) string {
	u := url.URL{Path: name}
	return u.EscapedPath()
}

func (s *signing) odf(ctx context.Context, data []byte, signer xmldsig.Signer) ([]byte, error) {
	p, err := openODF(data, s.lim)
	if err != nil {
		return nil, err
	}
	if err := sound(p.defects); err != nil {
		return nil, err
	}
	list := p.content()
	skip, err := s.excluded(list)
	if err != nil {
		return nil, err
	}
	doc := []byte(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<dsig:document-signatures xmlns:dsig="` +
		nsODFSignatures + `" dsig:version="1.2"></dsig:document-signatures>`)
	count := 0
	ids := map[string]bool{}
	if p.files[odfSignatures] != nil {
		v := &verification{lim: s.lim}
		existing, parsed, err := p.signatures(v)
		if err != nil {
			return nil, err
		}
		descendants(parsed.Root(), func(e xmldsig.Element) { ids[e.ID()] = true })
		count, doc = len(parsed.Signatures()), existing
	}
	if count >= maxSignatures {
		return nil, invalid("the document has too many signatures")
	}
	id := func(stem string) string {
		for i := 1; ; i++ {
			if name := stem + strconv.Itoa(i); !ids[name] {
				return name
			}
		}
	}
	signature, date := id("ID_Signature"), id("ID_Date")
	var references []xmldsig.SignReference
	read := map[string][]byte{}
	for _, name := range list {
		if skip[name] {
			continue
		}
		b, err := p.files[name[1:]].ReadAll()
		if err != nil {
			return nil, err
		}
		uri := fileURI(name[1:])
		read[uri] = b
		references = append(references, xmldsig.SignReference{URI: uri})
	}
	references = append(references, xmldsig.SignReference{URI: "#" + date,
		Transforms: []xmldsig.Transform{{Algorithm: xmldsig.C14N10}}})
	signed, err := s.signature(ctx, doc, signer, &xmldsig.SignOptions{
		ID:         signature,
		References: references,
		Objects: []xmldsig.Object{{Content: []byte(`<SignatureProperties ` + signatureSpace + `><SignatureProperty Id="` + date +
			`" Target="#` + signature + `"><dc:date xmlns:dc="` + nsDC + `">` + s.at.Format(time.RFC3339) +
			`</dc:date></SignatureProperty></SignatureProperties>`)}},
		Resolver: func(uri string) (xmldsig.External, error) {
			b, ok := read[uri]
			if !ok {
				return xmldsig.External{}, errReference
			}
			return xmldsig.External{Data: b}, nil
		},
	})
	if err != nil {
		return nil, err
	}
	return p.replace(odfSignatures, signed)
}

// replace returns the package with one file added or replaced and every other
// entry copied as it is stored.
func (p *odfPackage) replace(name string, data []byte) ([]byte, error) {
	var out bytes.Buffer
	z := zipio.NewWriter(&out)
	if err := z.SetComment(p.zip.Comment()); err != nil {
		return nil, err
	}
	done := false
	for _, e := range p.zip.Entries() {
		var err error
		if e.Name == name {
			done, err = true, z.Add(zipio.Header{Name: name, Method: zipio.Deflate}, data)
		} else {
			err = z.Copy(e)
		}
		if err != nil {
			return nil, err
		}
	}
	if !done {
		if err := z.Add(zipio.Header{Name: name, Method: zipio.Deflate}, data); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
