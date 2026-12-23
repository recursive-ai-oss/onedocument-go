package sign_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"io"
	"math/big"
	"testing"
	"time"

	"recursiveai.org/go/onecrypto/policy"
	"recursiveai.org/go/onecrypto/tsp"

	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/sign"
)

var (
	signedAt = time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	now      = time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
)

// authority is a certification authority made for one test run.
type authority struct {
	key  *ecdsa.PrivateKey
	cert *x509.Certificate
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func newKey() *ecdsa.PrivateKey { return must(ecdsa.GenerateKey(elliptic.P256(), rand.Reader)) }

func certificate(template, parent *x509.Certificate, public crypto.PublicKey, key crypto.Signer) *x509.Certificate {
	if parent == nil {
		parent = template
	}
	der := must(x509.CreateCertificate(rand.Reader, template, parent, public, key))
	return must(x509.ParseCertificate(der))
}

func newAuthority() *authority {
	key := newKey()
	return &authority{key, certificate(&x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test Root"},
		NotBefore: signedAt.AddDate(-5, 0, 0), NotAfter: now.AddDate(20, 0, 0),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}, nil, &key.PublicKey, key)}
}

func (a *authority) issue(serial int64, notAfter time.Time) (*ecdsa.PrivateKey, *x509.Certificate) {
	key := newKey()
	return key, certificate(&x509.Certificate{
		SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: "Test Signer"},
		NotBefore: signedAt.AddDate(-1, 0, 0), NotAfter: notAfter, KeyUsage: x509.KeyUsageDigitalSignature,
	}, a.cert, &key.PublicKey, a.key)
}

func (a *authority) crl(issued time.Time, revoked ...int64) []byte {
	template := &x509.RevocationList{Number: big.NewInt(1), ThisUpdate: issued, NextUpdate: now.AddDate(1, 0, 0)}
	for _, serial := range revoked {
		template.RevokedCertificateEntries = append(template.RevokedCertificateEntries,
			x509.RevocationListEntry{SerialNumber: big.NewInt(serial), RevocationTime: issued})
	}
	return must(x509.CreateRevocationList(rand.Reader, template, a.cert, a.key))
}

// trusting are the options that trust the authority at the test's time.
func (a *authority) trusting(crl ...[]byte) []sign.VerifyOption {
	if crl == nil {
		crl = [][]byte{a.crl(now.AddDate(0, -1, 0))}
	}
	return []sign.VerifyOption{sign.WithRoots(a.cert), sign.WithCRLs(crl...), sign.WithTime(now)}
}

// timestamper is a time-stamping authority under a that stamps at the time.
func (a *authority) timestamper(at time.Time) func(context.Context, crypto.Hash, []byte) ([]byte, error) {
	key := newKey()
	// RFC 3161 2.3: a critical extended key usage of time stamping alone.
	usage := must(asn1.Marshal([]asn1.ObjectIdentifier{{1, 3, 6, 1, 5, 5, 7, 3, 8}}))
	cert := certificate(&x509.Certificate{
		SerialNumber: big.NewInt(99), Subject: pkix.Name{CommonName: "Test TSA"},
		NotBefore: signedAt.AddDate(-1, 0, 0), NotAfter: now.AddDate(5, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtraExtensions: []pkix.Extension{{Id: asn1.ObjectIdentifier{2, 5, 29, 37}, Critical: true, Value: usage}},
	}, a.cert, &key.PublicKey, a.key)
	tsa := &tsp.Authority{Certificate: cert, Key: key, TSAPolicy: asn1.ObjectIdentifier{1, 2, 3}}
	return func(_ context.Context, h crypto.Hash, digest []byte) ([]byte, error) {
		request, err := tsp.NewRequest(h, digest, nil)
		if err != nil {
			return nil, err
		}
		response, err := tsa.Respond(request.Raw, at)
		if err != nil {
			return nil, err
		}
		r, err := tsp.ParseResponse(response, policy.Limits{})
		if err != nil {
			return nil, err
		}
		return r.Token, nil
	}
}

const mainType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"

const body = `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Pay 10</w:t></w:r></w:p></w:body></w:document>`

func docx() []byte {
	p := opc.New()
	main := must(p.Add("/word/document.xml", mainType, []byte(body)))
	p.Relationships().Add("http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument", main)
	var b bytes.Buffer
	must(p.WriteTo(&b))
	return b.Bytes()
}

func odt() []byte {
	p := must(odf.New(odf.MediaText))
	var b bytes.Buffer
	must(p.WriteTo(&b))
	return b.Bytes()
}

// entries reads every entry of a ZIP file.
func entries(t testing.TB, data []byte) (names []string, content map[string][]byte) {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	content = map[string][]byte{}
	for _, f := range z.File {
		r := must(f.Open())
		names = append(names, f.Name)
		content[f.Name] = must(io.ReadAll(r))
		r.Close()
	}
	return names, content
}

// rezip rewrites a ZIP file with the entries changed by edit; an added name
// goes last.
func rezip(t testing.TB, data []byte, edit func(map[string][]byte)) []byte {
	t.Helper()
	names, content := entries(t, data)
	edit(content)
	for name := range content {
		found := false
		for _, n := range names {
			found = found || n == name
		}
		if !found {
			names = append(names, name)
		}
	}
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, name := range names {
		if c, ok := content[name]; ok {
			f := must(w.Create(name))
			must(f.Write(c))
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func replace(t testing.TB, data []byte, entry, old, new string) []byte {
	t.Helper()
	return rezip(t, data, func(m map[string][]byte) {
		if !bytes.Contains(m[entry], []byte(old)) {
			t.Fatalf("%s does not hold %q", entry, old)
		}
		m[entry] = bytes.Replace(m[entry], []byte(old), []byte(new), 1)
	})
}
