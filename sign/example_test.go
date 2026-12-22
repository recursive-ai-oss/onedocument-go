package sign_test

import (
	"errors"
	"fmt"

	"recursiveai.org/go/onedocument/sign"
)

func ExampleSign() {
	ca := newAuthority()
	key, cert := ca.issue(2, now.AddDate(1, 0, 0))

	signed, err := sign.Sign(docx(), key, cert, sign.WithSigningTime(signedAt), sign.WithXAdES())
	if err != nil {
		panic(err)
	}
	report, err := sign.Verify(signed, sign.WithRoots(ca.cert), sign.WithCRLs(ca.crl(signedAt)), sign.WithTime(now))
	if err != nil {
		panic(err)
	}
	s := report.Signatures[0]
	fmt.Println(s.Status, s.Level, s.Signer.Subject.CommonName, s.SignedAt.Format("2006-01-02"))
	// Output: valid XAdES Test Signer 2026-03-01
}

func ExampleVerify() {
	report, err := sign.Verify(docx())
	fmt.Println(errors.Is(err, sign.ErrUnsigned))
	fmt.Println(report.Unsigned)
	// Output:
	// true
	// [/_rels/.rels /word/document.xml]
}
