package sign_test

import (
	"bytes"
	"errors"
	"testing"

	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/sign"
	"recursiveai.org/go/onedocument/vba"
)

// docm is a document with a project of one module.
func docm(source string) []byte {
	p := must(opc.OpenBytes(docx()))
	project := vba.NewProject("Test")
	project.AddModule("Module1", vba.Standard, "Attribute VB_Name = \"Module1\"\r\n"+source)
	must(vba.SetPackage(p, project))
	var b bytes.Buffer
	must(p.WriteTo(&b))
	return b.Bytes()
}

func TestSignMacros(t *testing.T) {
	ca := newAuthority()
	key, cert := ca.issue(2, now.AddDate(1, 0, 0))
	input := docm("Sub A()\r\nEnd Sub\r\n")
	if r, err := sign.VerifyMacros(input, ca.trusting()...); !errors.Is(err, sign.ErrUnsigned) || len(r.Signatures) != 0 {
		t.Fatalf("unsigned: %v", err)
	}
	out, err := sign.SignMacros(input, key, cert, sign.WithSigningTime(signedAt))
	if err != nil {
		t.Fatal(err)
	}
	if again := must(sign.SignMacros(input, key, cert, sign.WithSigningTime(signedAt))); len(again) != len(out) {
		t.Error("the same input gave another size")
	}
	r, err := sign.VerifyMacros(out, ca.trusting()...)
	if err != nil {
		for _, s := range r.Signatures {
			t.Log(s.Kind, s.Status, s.Integrity, s.Certificate, s.Reason)
		}
		t.Fatal(err)
	}
	if len(r.Signatures) != 3 {
		t.Fatalf("%d signatures", len(r.Signatures))
	}
	for i, s := range r.Signatures {
		if s.Kind != vba.SignatureKind(i+1) || !s.Signer.Equal(cert) || !s.SignedAt.Equal(signedAt) {
			t.Errorf("%v signed by %v at %v", s.Kind, s.Signer != nil, s.SignedAt)
		}
	}
	// The project is replaced and the signatures are left as they were.
	other := must(opc.OpenBytes(docm("Sub B()\r\nEnd Sub\r\n")))
	p := must(opc.OpenBytes(out))
	p.Part("/word/vbaProject.bin").SetData(must(other.Part("/word/vbaProject.bin").Data()))
	var changed bytes.Buffer
	must(p.WriteTo(&changed))
	r, err = sign.VerifyMacros(changed.Bytes(), ca.trusting()...)
	if !errors.Is(err, sign.ErrBadSignature) {
		t.Fatal(err)
	}
	for _, s := range r.Signatures {
		if s.Status != sign.Invalid || s.Integrity != sign.IntegrityBroken {
			t.Errorf("%v: %v %v", s.Kind, s.Status, s.Integrity)
		}
	}
	// The older forms alone leave parts of a project unsigned.
	old := must(sign.SignMacros(out, key, cert, sign.WithMacroKinds(vba.LegacySignature, vba.AgileSignature)))
	if r, err := sign.VerifyMacros(old, ca.trusting()...); !errors.Is(err, sign.ErrPartial) || len(r.Signatures) != 2 {
		t.Errorf("older forms: %v", err)
	}
	// Nobody trusted: unchecked, not broken.
	if _, err := sign.VerifyMacros(out); !errors.Is(err, sign.ErrUnchecked) {
		t.Errorf("no roots: %v", err)
	}
}

func FuzzVerifyMacros(f *testing.F) {
	ca := newAuthority()
	key, cert := ca.issue(2, now.AddDate(1, 0, 0))
	signed := must(sign.SignMacros(docm("Sub A()\r\nEnd Sub\r\n"), key, cert))
	part := must(must(opc.OpenBytes(signed)).Part("/word/vbaProjectSignatureV3.bin").Data())
	f.Add(part)
	f.Add([]byte{1, 0, 0, 0, 44, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x30})
	options := ca.trusting()
	f.Fuzz(func(t *testing.T, signature []byte) {
		p := must(opc.OpenBytes(signed))
		p.Part("/word/vbaProjectSignatureV3.bin").SetData(signature)
		var b bytes.Buffer
		must(p.WriteTo(&b))
		r, err := sign.VerifyMacros(b.Bytes(), options...)
		if err == nil && !bytes.Equal(signature, part) && r.Signatures[2].Signer == nil {
			t.Fatal("valid without a signer")
		}
	})
}
