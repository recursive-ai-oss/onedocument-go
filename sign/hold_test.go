package sign_test

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"errors"
	"math/big"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/sign"
)

// Reason codes of RFC 5280, 5.3.1.
const (
	keyCompromise   = 1
	superseded      = 4
	certificateHold = 6
)

func listed(serial int64, at time.Time, reason int) x509.RevocationListEntry {
	return x509.RevocationListEntry{SerialNumber: big.NewInt(serial), RevocationTime: at, ReasonCode: reason}
}

// list is a revocation list with the given number, which orders it.
func (a *authority) list(number int64, issued time.Time, extensions []pkix.Extension,
	entries ...x509.RevocationListEntry) []byte {
	return must(x509.CreateRevocationList(rand.Reader, &x509.RevocationList{
		Number: big.NewInt(number), ThisUpdate: issued, NextUpdate: now.AddDate(1, 0, 0),
		RevokedCertificateEntries: entries, ExtraExtensions: extensions,
	}, a.cert, a.key))
}

func (a *authority) subordinate(serial int64) *authority {
	key := newKey()
	return &authority{key, certificate(&x509.Certificate{
		SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: "Test Intermediate"},
		NotBefore: signedAt.AddDate(-2, 0, 0), NotAfter: now.AddDate(10, 0, 0),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}, a.cert, &key.PublicKey, a.key)}
}

// holds are lists about a signer of serial 3 below an intermediate of serial 2.
func holds() (root *authority, key *ecdsa.PrivateKey, cert, intermediate *x509.Certificate, cases map[string]struct {
	lists [][]byte
	want  sign.CertificateStatus
}) {
	root = newAuthority()
	sub := root.subordinate(2)
	key, cert = sub.issue(3, now.AddDate(1, 0, 0))
	held, later := signedAt.AddDate(0, 1, 0), now.AddDate(0, -1, 0)
	fromRoot := func(e ...x509.RevocationListEntry) []byte { return root.list(1, later, nil, e...) }
	fromSub := func(e ...x509.RevocationListEntry) []byte { return sub.list(1, later, nil, e...) }
	onHold := listed(3, held, certificateHold)
	// An extension that is not understood makes a list unusable (5.2).
	unusable := sub.list(2, later, []pkix.Extension{{Id: asn1.ObjectIdentifier{1, 2, 3}, Critical: true,
		Value: []byte{5, 0}}}, listed(3, held, keyCompromise))
	stranger := newAuthority().subordinate(2).list(2, later, nil, listed(3, held, keyCompromise))
	cases = map[string]struct {
		lists [][]byte
		want  sign.CertificateStatus
	}{
		"signer":       {[][]byte{fromRoot(), fromSub(onHold)}, sign.CertificateOnHold},
		"intermediate": {[][]byte{fromRoot(listed(2, held, certificateHold)), fromSub()}, sign.CertificateOnHold},
		"both":         {[][]byte{fromRoot(listed(2, held, certificateHold)), fromSub(onHold)}, sign.CertificateOnHold},
		// A later complete list without the entry ends the hold (6.3.3).
		"lifted": {[][]byte{fromRoot(), sub.list(1, held, nil, onHold), sub.list(2, later, nil)}, sign.CertificateTrusted},
		"held, then revoked": {[][]byte{fromRoot(), sub.list(1, held, nil, onHold),
			sub.list(2, later, nil, listed(3, later, keyCompromise))}, sign.CertificateRevoked},
		"held below a revoked one": {[][]byte{fromRoot(listed(2, held, superseded)), fromSub(onHold)}, sign.CertificateRevoked},
		"revoked below a held one": {[][]byte{fromRoot(listed(2, held, certificateHold)),
			fromSub(listed(3, held, 0))}, sign.CertificateRevoked},
		"beside an unusable list":   {[][]byte{fromRoot(), fromSub(onHold), unusable}, sign.CertificateRevocationUnknown},
		"beside another key's list": {[][]byte{fromRoot(), fromSub(onHold), stranger}, sign.CertificateRevocationUnknown},
	}
	return root, key, cert, sub.cert, cases
}

func TestCertificateOnHold(t *testing.T) {
	root, key, cert, intermediate, cases := holds()
	chain := sign.WithChain(intermediate)
	signed := must(sign.Sign(docx(), key, cert, chain, sign.WithSigningTime(signedAt)))
	project := withProject(wordFile(0), "Sub A()\r\nEnd Sub\r\n")
	macros := must(sign.SignMacros(project, key, cert, chain, sign.WithSigningTime(signedAt)))
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			outcome, want := sign.Unchecked, sign.ErrUnchecked
			if c.want == sign.CertificateTrusted {
				outcome, want = sign.Valid, nil
			}
			opts := root.trusting(c.lists...)
			r, err := sign.Verify(signed, opts...)
			if !errors.Is(err, want) {
				t.Fatal(err)
			}
			if s := r.Signatures[0]; s.Status != outcome || s.Certificate != c.want {
				t.Errorf("document: %v, certificate %v", s.Status, s.Certificate)
			}
			m, err := sign.VerifyMacros(macros, opts...)
			if !errors.Is(err, want) {
				t.Fatal(err)
			}
			for _, s := range m.Signatures {
				if s.Status != outcome || s.Certificate != c.want {
					t.Errorf("macros %v: %v, certificate %v", s.Kind, s.Status, s.Certificate)
				}
			}
		})
	}
}

// A time stamp does not set aside a hold that was in force when it was made.
func TestCertificateOnHoldWhenStamped(t *testing.T) {
	ca := newAuthority()
	key, cert := ca.issue(2, now.AddDate(1, 0, 0))
	signed := must(sign.Sign(docx(), key, cert, sign.WithSigningTime(signedAt),
		sign.WithTimestamper(ca.timestamper(signedAt))))
	list := ca.list(1, now.AddDate(0, -1, 0), nil, listed(2, signedAt.AddDate(0, -1, 0), certificateHold))
	r, _ := sign.Verify(signed, ca.trusting(list)...)
	if s := r.Signatures[0]; s.TimestampedAt.IsZero() || s.Certificate != sign.CertificateOnHold ||
		s.Certificate.String() != "on hold" {
		t.Errorf("stamped %v, certificate %v", s.TimestampedAt, s.Certificate)
	}
}
