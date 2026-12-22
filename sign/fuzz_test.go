package sign

import (
	"context"
	"testing"

	"recursiveai.org/go/onedocument/diag"
)

var fuzzLimits = diag.Limits{MaxTotalSize: 1 << 22, MaxPartSize: 1 << 20, MaxParts: 100}

func FuzzVerify(f *testing.F) {
	f.Add([]byte("PK\x03\x04"))
	f.Add([]byte("\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1"))
	f.Fuzz(func(t *testing.T, data []byte) {
		r, err := Verify(data, WithLimits(fuzzLimits))
		// Nothing is trusted, so nothing can be accepted.
		if err == nil {
			t.Fatal(r)
		}
	})
}

// The stream of a binary file's signatures.
func FuzzSignatureStream(f *testing.F) {
	f.Add(make([]byte, 12))
	f.Add(append([]byte{0, 0, 0, 0, 0, 0, 0, 0, 60, 0, 0, 0}, make([]byte, 64)...))
	f.Fuzz(func(t *testing.T, data []byte) {
		records, _, err := signatureRecords(data)
		for _, r := range records {
			r.signed()
		}
		_, _ = records, err
	})
}

// The markup of a signature, as a part of a package and as the file of an
// OpenDocument package.
func FuzzSignatureMarkup(f *testing.F) {
	f.Add([]byte(`<Signature xmlns="http://www.w3.org/2000/09/xmldsig#"><SignedInfo/><SignatureValue/></Signature>`))
	f.Add([]byte(`<Signature xmlns="http://www.w3.org/2000/09/xmldsig#"><Object Id="idPackageObject"><Manifest/></Object></Signature>`))
	f.Fuzz(func(t *testing.T, data []byte) {
		v := &verification{ctx: context.Background(), lim: fuzzLimits.WithDefaults()}
		doc, root, problem, err := parseSignatures(data, v.lim)
		if problem != nil || err != nil {
			return
		}
		for _, el := range append(doc.Signatures(), root) {
			if _, err := v.check(doc, el, nil); err != nil {
				return
			}
		}
		keyInfo(root)
		embeddedCRLs(root)
		selectRelationships(root, data, v.lim)
	})
}
