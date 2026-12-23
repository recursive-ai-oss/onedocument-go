package sign_test

import (
	"bytes"
	"crypto"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"math/big"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onecrypto/xmldsig"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/cfbio"
	"recursiveai.org/go/onedocument/sign"
)

func TestSignAndVerify(t *testing.T) {
	ca := newAuthority()
	key, cert := ca.issue(2, now.AddDate(1, 0, 0))
	for name, c := range map[string]struct {
		input []byte
		opts  []sign.SignOption
		level sign.Level
	}{
		"docx":         {docx(), nil, sign.LevelXMLDSig},
		"docx XAdES":   {docx(), []sign.SignOption{sign.WithXAdES()}, sign.LevelXAdES},
		"docx stamped": {docx(), []sign.SignOption{sign.WithTimestamper(ca.timestamper(signedAt))}, sign.LevelXAdEST},
		"odt":          {odt(), nil, sign.LevelXMLDSig},
		"odt XAdES":    {odt(), []sign.SignOption{sign.WithXAdES()}, sign.LevelXAdES},
	} {
		t.Run(name, func(t *testing.T) {
			opts := append([]sign.SignOption{sign.WithSigningTime(signedAt)}, c.opts...)
			out, err := sign.Sign(c.input, key, cert, opts...)
			if err != nil {
				t.Fatal(err)
			}
			if c.level != sign.LevelXAdEST {
				if again := must(sign.Sign(c.input, key, cert, opts...)); !bytes.Equal(out, again) {
					t.Error("the same input, key and time gave another file")
				}
			}
			_, before := entries(t, c.input)
			_, after := entries(t, out)
			for n, data := range before {
				if n != "[Content_Types].xml" && n != "_rels/.rels" && !bytes.Equal(after[n], data) {
					t.Errorf("%s changed", n)
				}
			}
			r, err := sign.Verify(out, ca.trusting()...)
			if err != nil {
				t.Fatal(err)
			}
			s := r.Signatures[0]
			if s.Level != c.level || !s.Signer.Equal(cert) || !s.SignedAt.Equal(signedAt) || len(r.Unsigned) != 0 {
				t.Errorf("level %v at %v, unsigned %v", s.Level, s.SignedAt, r.Unsigned)
			}
			if c.level == sign.LevelXAdEST && !s.TimestampedAt.Equal(signedAt) {
				t.Errorf("time stamp %v", s.TimestampedAt)
			}
			// A second signature leaves the first one whole.
			twice, err := sign.Sign(out, key, cert, opts...)
			if err != nil {
				t.Fatal(err)
			}
			r, err = sign.Verify(twice, ca.trusting()...)
			if err != nil || len(r.Signatures) != 2 {
				t.Fatalf("twice: %v", err)
			}
		})
	}
}

// Nothing but a signature of the whole document by a trusted signer may give a
// nil error.
func TestNilErrorOnlyWhenWhole(t *testing.T) {
	ca := newAuthority()
	key, cert := ca.issue(2, now.AddDate(1, 0, 0))
	signed := must(sign.Sign(docx(), key, cert, sign.WithSigningTime(signedAt)))
	signedODF := must(sign.Sign(odt(), key, cert, sign.WithSigningTime(signedAt)))
	excluded := must(sign.Sign(docx(), key, cert, sign.Exclude("/word/document.xml")))

	// The document package saves what it did not change, so an edit leaves a
	// signature that fails.
	d := must(document.Open(bytes.NewReader(signed), int64(len(signed))))
	must(must(d.Body()).AddParagraph("and 1000 more"))
	var edited bytes.Buffer
	must(d.WriteTo(&edited))

	for name, c := range map[string]struct {
		data []byte
		opts []sign.VerifyOption
		want error
	}{
		"never signed":  {docx(), ca.trusting(), sign.ErrUnsigned},
		"no roots":      {signed, []sign.VerifyOption{sign.WithTime(now)}, sign.ErrUnchecked},
		"no lists":      {signed, []sign.VerifyOption{sign.WithRoots(ca.cert), sign.WithTime(now)}, sign.ErrUnchecked},
		"revoked":       {signed, ca.trusting(ca.crl(now.AddDate(0, -1, 0), 2)), sign.ErrUnchecked},
		"other root":    {signed, newAuthority().trusting(), sign.ErrUnchecked},
		"part left out": {excluded, ca.trusting(), sign.ErrPartial},
		"changed":       {replace(t, signed, "word/document.xml", "Pay 10", "Pay 90"), ca.trusting(), sign.ErrBadSignature},
		"edited":        {edited.Bytes(), ca.trusting(), sign.ErrBadSignature},
		"part added": {rezip(t, signed, func(m map[string][]byte) { m["word/evil.xml"] = []byte("<x/>") }),
			ca.trusting(), sign.ErrPartial},
		"relationship added": {replace(t, signed, "_rels/.rels", "</Relationships>",
			`<Relationship Id="rId99" Type="urn:x" Target="word/document.xml"/></Relationships>`), ca.trusting(), sign.ErrPartial},
		"signature removed": {rezip(t, signed, func(m map[string][]byte) { delete(m, "_xmlsignatures/sig1.xml") }),
			ca.trusting(), diag.ErrFormat},
		"content put in the origin": {rezip(t, signed, func(m map[string][]byte) { m["_xmlsignatures/origin.sigs"] = []byte("<x/>") }),
			ca.trusting(), sign.ErrPartial},
		"odt changed": {replace(t, signedODF, "content.xml", "<office:text", "<office:text "), ca.trusting(), sign.ErrBadSignature},
		"odt file added": {rezip(t, signedODF, func(m map[string][]byte) { m["Scripts/x.js"] = []byte("x") }),
			ca.trusting(), sign.ErrPartial},
		"odt file hidden below a signature name": {rezip(t, signedODF, func(m map[string][]byte) {
			m["META-INF/signatures/x.js"] = []byte("x")
		}), ca.trusting(), sign.ErrPartial},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := sign.Verify(c.data, c.opts...)
			if !errors.Is(err, c.want) {
				t.Errorf("%v, want %v", err, c.want)
			}
		})
	}
}

// A certificate that has expired since it signed is accepted only with a time
// stamp, and with revocation data that still speaks for it.
func TestExpiredCertificate(t *testing.T) {
	ca := newAuthority()
	key, cert := ca.issue(2, signedAt.AddDate(0, 1, 0))
	plain := must(sign.Sign(docx(), key, cert, sign.WithSigningTime(signedAt), sign.WithXAdES()))
	stamped := must(sign.Sign(docx(), key, cert, sign.WithSigningTime(signedAt),
		sign.WithTimestamper(ca.timestamper(signedAt))))
	before, after := ca.crl(signedAt.AddDate(0, 0, 14)), ca.crl(now.AddDate(0, -1, 0))
	status := func(data, list []byte) sign.CertificateStatus {
		r, _ := sign.Verify(data, ca.trusting(list)...)
		return r.Signatures[0].Certificate
	}
	if got := status(plain, before); got != sign.CertificateExpired {
		t.Error("without a stamp:", got)
	}
	if got := status(stamped, before); got != sign.CertificateTrusted {
		t.Error("stamped:", got)
	}
	// RFC 5280 3.3.
	if got := status(stamped, after); got != sign.CertificateRevocationUnknown {
		t.Error("stamped, list from after expiry:", got)
	}
}

// manifestSignature signs a part of an OpenDocument file only through a
// Manifest, which the file format does not use.
func manifestSignature(t *testing.T, ca *authority, data []byte) []byte {
	key, cert := ca.issue(3, now.AddDate(1, 0, 0))
	_, files := entries(t, data)
	resolve := func(uri string) (xmldsig.External, error) { return xmldsig.External{Data: files[uri]}, nil }
	signature := must(xmldsig.Sign([]byte(`<d:document-signatures xmlns:d="urn:oasis:names:tc:opendocument:xmlns:digitalsignature:1.0"/>`),
		xmldsig.Signer{Key: key, Certificate: cert}, &xmldsig.SignOptions{
			References: []xmldsig.SignReference{{URI: "styles.xml"}, {URI: "#m",
				Transforms: []xmldsig.Transform{{Algorithm: xmldsig.C14N10}}}},
			Objects:  []xmldsig.Object{{ManifestID: "m", Manifest: []xmldsig.SignReference{{URI: "content.xml"}}}},
			Resolver: resolve,
		}))
	return rezip(t, data, func(m map[string][]byte) { m["META-INF/documentsignatures.xml"] = signature })
}

func TestFailedManifestEntryIsNotSound(t *testing.T) {
	ca := newAuthority()
	data := manifestSignature(t, ca, odt())
	r, _ := sign.Verify(data, ca.trusting()...)
	if r.Signatures[0].Status != sign.Valid {
		t.Fatal("as made:", r.Signatures[0].Reason)
	}
	r, _ = sign.Verify(replace(t, data, "content.xml", "<office:text", "<office:text "), ca.trusting()...)
	if got := r.Signatures[0].Status; got == sign.Valid {
		t.Error("a signature with a manifest entry that does not match is", got)
	}
}

func TestHostileSignatures(t *testing.T) {
	ca := newAuthority()
	key, cert := ca.issue(2, now.AddDate(1, 0, 0))
	signed := must(sign.Sign(docx(), key, cert, sign.WithSigningTime(signedAt)))
	const part = "_xmlsignatures/sig1.xml"
	_, files := entries(t, signed)
	xml := string(files[part])
	start := strings.Index(xml, `<Object Id="idPackageObject"`)
	object := xml[start : start+strings.Index(xml[start:], "</Object>")+len("</Object>")]
	forged := strings.Replace(object, "/word/document.xml?", "/word/evil.xml?", 1)
	for name, data := range map[string][]byte{
		// The signed object is kept aside and another takes its place.
		"wrapped": replace(t, signed, part, object, forged+`<Object Id="keep">`+object+`</Object>`),
		// Two elements answer to the signed name.
		"duplicate id": replace(t, signed, part, object, object+forged),
		"transform": replace(t, signed, part, `<Reference URI="/word/document.xml?ContentType=`+mainType+`">`,
			`<Reference URI="/word/document.xml?ContentType=`+mainType+`"><Transforms><Transform Algorithm="http://www.w3.org/TR/1999/REC-xpath-19991116"><XPath>false()</XPath></Transform></Transforms>`),
		"file":     replace(t, signed, part, "/word/document.xml?", "file:///etc/passwd?"),
		"network":  replace(t, signed, part, "/word/document.xml?", "//host/share/x?"),
		"above":    replace(t, signed, part, "/word/document.xml?", "/../../x?"),
		"doctype":  replace(t, signed, part, "<Signature ", `<!DOCTYPE Signature [<!ENTITY e "x">]><Signature `),
		"not xml":  rezip(t, signed, func(m map[string][]byte) { m[part] = []byte("<Signature") }),
		"not this": rezip(t, signed, func(m map[string][]byte) { m[part] = []byte("<x/>") }),
	} {
		t.Run(name, func(t *testing.T) {
			r, err := sign.Verify(data, ca.trusting()...)
			if err == nil || r == nil {
				t.Fatalf("accepted or not judged: %v", err)
			}
			if s := r.Signatures[0]; s.Status == sign.Valid {
				t.Error("status", s.Status)
			}
		})
	}
}

func TestLimits(t *testing.T) {
	_, err := sign.Verify(docx(), sign.WithLimits(diag.Limits{MaxParts: 1}))
	if !errors.Is(err, diag.ErrLimit) {
		t.Error(err)
	}
	_, err = sign.Verify([]byte("plain text"))
	if !errors.Is(err, diag.ErrFormat) {
		t.Error(err)
	}
}

func TestSignRefuses(t *testing.T) {
	ca := newAuthority()
	key, cert := ca.issue(2, now.AddDate(1, 0, 0))
	other, _ := ca.issue(3, now.AddDate(1, 0, 0))
	short := must(rsa.GenerateKey(rand.Reader, 1024))
	short.N = new(big.Int).Rsh(short.N, 16)
	for name, call := range map[string]func() ([]byte, error){
		"another key": func() ([]byte, error) { return sign.Sign(docx(), other, cert) },
		"MD5":         func() ([]byte, error) { return sign.Sign(docx(), key, cert, sign.WithDigest(crypto.MD5)) },
		"SHA-1":       func() ([]byte, error) { return sign.Sign(docx(), key, cert, sign.WithDigest(crypto.SHA1)) },
		"no such part": func() ([]byte, error) {
			return sign.Sign(docx(), key, cert, sign.Exclude("/word/nothing.xml"))
		},
	} {
		if _, err := call(); !errors.Is(err, diag.ErrInvalid) {
			t.Error(name, err)
		}
	}
}

// binaryFile is a Word file with a CryptoAPI signature, built as [MS-OFFCRYPTO]
// 2.5.1 describes.
func binaryFile(t *testing.T, key *rsa.PrivateKey, cert *x509.Certificate, text string) []byte {
	write := func(items ...cfbio.Item) []byte {
		var b bytes.Buffer
		if err := cfbio.Write(&b, items); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	// The root's class id is zero, and there is one stream.
	h := md5.New()
	h.Write(make([]byte, 16))
	for _, c := range "WordDocument" {
		h.Write([]byte{byte(c), 0})
	}
	h.Write([]byte("Pay 10"))
	signTime := make([]byte, 8)
	ticks := uint64(signedAt.Unix()+11644473600) * 10_000_000
	binary.LittleEndian.PutUint32(signTime, uint32(ticks>>32))
	binary.LittleEndian.PutUint32(signTime[4:], uint32(ticks))
	digest := md5.Sum(append(h.Sum(nil), signTime...))
	value := must(rsa.SignPKCS1v15(rand.Reader, key, crypto.MD5, digest[:]))
	slices.Reverse(value)
	info := make([]byte, 52)
	copy(info[16:], signTime)
	binary.LittleEndian.PutUint32(info[24:], 0x8003)
	binary.LittleEndian.PutUint32(info[28:], uint32(len(value)))
	binary.LittleEndian.PutUint32(info[32:], uint32(len(cert.Raw)))
	info = append(info, 0, 0, 0, 0) // empty signer and issuer names
	info = append(append(info, value...), cert.Raw...)
	stream := binary.LittleEndian.AppendUint32(nil, 0) // no intermediate certificates
	stream = binary.LittleEndian.AppendUint32(stream, 0)
	stream = binary.LittleEndian.AppendUint32(stream, uint32(len(info)))
	stream = binary.LittleEndian.AppendUint32(append(stream, info...), 0)
	return write(cfbio.Bytes("WordDocument", []byte(text)), cfbio.Bytes("_signatures", stream))
}

func TestBinary(t *testing.T) {
	ca := newAuthority()
	key := must(rsa.GenerateKey(rand.Reader, 2048))
	_, template := ca.issue(4, now.AddDate(1, 0, 0))
	cert := certificate(template, ca.cert, &key.PublicKey, ca.key)
	data := binaryFile(t, key, cert, "Pay 10")
	r, err := sign.Verify(data, ca.trusting()...)
	if !errors.Is(err, sign.ErrUnchecked) || r.Signatures[0].Integrity != sign.IntegrityOK {
		t.Fatal("MD5 by default:", err)
	}
	r, err = sign.Verify(data, append(ca.trusting(), sign.AllowLegacyMD5())...)
	if err != nil || !r.Signatures[0].SignedAt.Equal(signedAt) {
		t.Fatal(err)
	}
	_, err = sign.Verify(binaryFile(t, key, cert, "Pay 90"), append(ca.trusting(), sign.AllowLegacyMD5())...)
	if !errors.Is(err, sign.ErrBadSignature) {
		t.Error("changed:", err)
	}
}

// Listing the signer itself as trusted would leave its revocation unasked.
func TestSignerIsNoAnchor(t *testing.T) {
	ca := newAuthority()
	key, cert := ca.issue(2, now.AddDate(1, 0, 0))
	signed := must(sign.Sign(docx(), key, cert, sign.WithSigningTime(signedAt)))
	r, err := sign.Verify(signed, sign.WithRoots(cert), sign.WithCRLs(ca.crl(signedAt)), sign.WithTime(now))
	if !errors.Is(err, sign.ErrUnchecked) || r.Signatures[0].Certificate != sign.CertificateUntrusted {
		t.Error(err)
	}
}

func TestSizeBounds(t *testing.T) {
	ca := newAuthority()
	key, cert := ca.issue(2, now.AddDate(1, 0, 0))
	signed := must(sign.Sign(docx(), key, cert, sign.WithTimestamper(ca.timestamper(signedAt))))
	// The token is not signed, so anyone can swap a huge one in.
	const token = `:EncapsulatedTimeStamp xmlns:xades="http://uri.etsi.org/01903/v1.3.2#">`
	huge := replace(t, signed, "_xmlsignatures/sig1.xml", token, token+strings.Repeat("AAAA", 200_000))
	r, err := sign.Verify(huge, ca.trusting()...)
	if !errors.Is(err, sign.ErrUnchecked) || !strings.Contains(err.Error(), "too large") {
		t.Error(err, r)
	}
	var file bytes.Buffer
	if err := cfbio.Write(&file, []cfbio.Item{cfbio.Bytes("WordDocument", nil),
		cfbio.Bytes("_signatures", make([]byte, 1<<20+1))}); err != nil {
		t.Fatal(err)
	}
	if _, err := sign.Verify(file.Bytes(), ca.trusting()...); !errors.Is(err, diag.ErrLimit) {
		t.Error(err)
	}
}

// [MS-OFFCRYPTO] 2.5.2.6 has an Office signature say that its policy is
// implied; OpenDocument asks for nothing of the kind.
func TestSignaturePolicyImplied(t *testing.T) {
	ca := newAuthority()
	key, cert := ca.issue(2, now.AddDate(1, 0, 0))
	for name, c := range map[string]struct {
		input []byte
		part  string
		want  bool
	}{
		"docx": {docx(), "_xmlsignatures/sig1.xml", true},
		"odt":  {odt(), "META-INF/documentsignatures.xml", false},
	} {
		out := must(sign.Sign(c.input, key, cert, sign.WithXAdES(), sign.WithSigningTime(signedAt)))
		_, content := entries(t, out)
		if got := bytes.Contains(content[c.part], []byte("SignaturePolicyImplied")); got != c.want {
			t.Errorf("%s: implied = %v", name, got)
		}
		if _, err := sign.Verify(out, ca.trusting()...); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Revocation data that cannot be checked says nothing about the document: the
// signature is unchecked, not invalid.
func TestUncheckableRevocationData(t *testing.T) {
	ca := newAuthority()
	key, cert := ca.issue(2, now.AddDate(1, 0, 0))
	signed := must(sign.Sign(docx(), key, cert, sign.WithSigningTime(signedAt)))
	// The same issuer name over another key.
	forged := newAuthority().crl(now.AddDate(0, -1, 0), 2)
	r, err := sign.Verify(signed, ca.trusting(forged)...)
	if !errors.Is(err, sign.ErrUnchecked) {
		t.Fatal(err)
	}
	if s := r.Signatures[0]; s.Status != sign.Unchecked || s.Integrity != sign.IntegrityOK {
		t.Errorf("%v, %v, %v", s.Status, s.Integrity, s.Certificate)
	}
}
