package sign_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"

	"recursiveai.org/go/onecrypto/ades"
	"recursiveai.org/go/onecrypto/xmldsig"

	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/sign"
)

const (
	dsigSpace = "http://www.w3.org/2000/09/xmldsig#"
	originURI = "/_xmlsignatures/origin.sigs?ContentType=application/vnd.openxmlformats-package.digital-signature-origin"
)

// ownObject makes a signature, by a certificate under ca, over an object
// inside the signature and nothing outside it. document is what receives the
// signature, nil for a signature that stands alone.
func ownObject(t *testing.T, ca *authority, document []byte, object xmldsig.Object, xades bool) []byte {
	key, cert := ca.issue(4, now.AddDate(1, 0, 0))
	signer := xmldsig.Signer{Key: key, Certificate: cert}
	references := []xmldsig.SignReference{{URI: "#" + object.ID, Type: dsigSpace + "Object",
		Transforms: []xmldsig.Transform{{Algorithm: xmldsig.C14N10}}}}
	resolve := func(uri string) (xmldsig.External, error) { return xmldsig.External{Data: []byte{}}, nil }
	if xades {
		return must(ades.SignXAdES(context.Background(), document, signer, &ades.XAdESOptions{
			Level: ades.LevelB, References: references, Objects: []xmldsig.Object{object},
			CanonicalizationMethod: xmldsig.C14N10, SigningTime: signedAt, Resolver: resolve,
		}))
	}
	return must(xmldsig.Sign(document, signer, &xmldsig.SignOptions{
		CanonicalizationMethod: xmldsig.C14N10, References: references, Objects: []xmldsig.Object{object}, Resolver: resolve,
	}))
}

// A signature that is sound in itself and trusted, but signs nothing of the
// document, is never a signed document.
func TestSignatureOverNothingOfTheDocument(t *testing.T) {
	ca := newAuthority()
	key, cert := ca.issue(2, now.AddDate(1, 0, 0))
	signedDocx := must(sign.Sign(docx(), key, cert, sign.WithSigningTime(signedAt)))

	// The package format asks for a package object with a manifest
	// (ECMA-376 Part 2, 10.5); one that lists only the signature origin
	// satisfies it.
	manifest := xmldsig.Object{ID: "idPackageObject", ManifestID: "m",
		Manifest: []xmldsig.SignReference{{URI: originURI}}}
	plain := xmldsig.Object{ID: "own", Content: []byte(`<a xmlns="urn:x">b</a>`)}

	for _, c := range []struct {
		name   string
		odf    bool
		object xmldsig.Object
		xades  bool
		status sign.Status
		want   error
	}{
		{"docx, an object", false, plain, false, sign.Invalid, sign.ErrBadSignature},
		{"docx, an object, XAdES", false, plain, true, sign.Invalid, sign.ErrBadSignature},
		{"docx, a manifest of the origin", false, manifest, false, sign.Valid, sign.ErrPartial},
		{"odt", true, plain, false, sign.Valid, sign.ErrPartial},
		{"odt, XAdES", true, plain, true, sign.Valid, sign.ErrPartial},
	} {
		t.Run(c.name, func(t *testing.T) {
			var data []byte
			content := []string{"/content.xml", "/styles.xml"}
			if c.odf {
				signature := ownObject(t, ca, []byte(`<d:document-signatures xmlns:d="urn:oasis:names:tc:opendocument:xmlns:digitalsignature:1.0"/>`), c.object, c.xades)
				data = rezip(t, odt(), func(m map[string][]byte) { m["META-INF/documentsignatures.xml"] = signature })
			} else {
				content = []string{"/word/document.xml", "/_rels/.rels"}
				signature := ownObject(t, ca, nil, c.object, c.xades)
				data = rezip(t, signedDocx, func(m map[string][]byte) { m["_xmlsignatures/sig1.xml"] = signature })
			}
			r, err := sign.Verify(data, ca.trusting()...)
			if !errors.Is(err, c.want) {
				t.Fatalf("%v, want %v", err, c.want)
			}
			s := r.Signatures[0]
			if s.Status != c.status {
				t.Errorf("status %v (%v), want %v", s.Status, s.Reason, c.status)
			}
			// The signature origin belongs to the signatures, not to the
			// document.
			for _, name := range s.Signed {
				if name != "/_xmlsignatures/origin.sigs" {
					t.Errorf("signed %v", s.Signed)
				}
			}
			for _, name := range content {
				if !slices.Contains(r.Unsigned, name) || !slices.Contains(s.Uncovered, name) {
					t.Errorf("%s is not listed: unsigned %v", name, r.Unsigned)
				}
			}
		})
	}
}

// Leaving out what may be left out, or having nothing to leave out, does not
// make a document signed: the main part, or content.xml, has to be.
func TestNilErrorNeedsTheMainContent(t *testing.T) {
	ca := newAuthority()
	key, cert := ca.issue(2, now.AddDate(1, 0, 0))
	at := sign.WithSigningTime(signedAt)

	// A package whose main part has the name of a document property.
	disguised := func() []byte {
		p := opc.New()
		main := must(p.Add("/docProps/app.xml", mainType, []byte(body)))
		p.Relationships().Add("http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument", main)
		var b bytes.Buffer
		must(p.WriteTo(&b))
		return b.Bytes()
	}()
	without := func(data []byte, entry string) []byte {
		return rezip(t, data, func(m map[string][]byte) { delete(m, entry) })
	}
	noMain := func() []byte {
		p := opc.New()
		must(p.Add("/docProps/core.xml", "application/xml", []byte("<x/>")))
		var b bytes.Buffer
		must(p.WriteTo(&b))
		return b.Bytes()
	}()

	for name, data := range map[string][]byte{
		"main part left out": must(sign.Sign(disguised, key, cert, at, sign.Exclude("/docProps/app.xml"))),
		"no main part":       must(sign.Sign(noMain, key, cert, at)),
		"no content.xml":     must(sign.Sign(without(odt(), "content.xml"), key, cert, at)),
	} {
		t.Run(name, func(t *testing.T) {
			r, err := sign.Verify(data, ca.trusting()...)
			if !errors.Is(err, sign.ErrPartial) || r.Signatures[0].Status != sign.Valid {
				t.Errorf("%v, unsigned %v", err, r.Unsigned)
			}
		})
	}
}
