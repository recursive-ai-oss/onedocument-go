package sign_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/ole"
	"recursiveai.org/go/onedocument/sign"
	"recursiveai.org/go/onedocument/vba"
)

func wide(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return b
}

func compound(streams map[string][]byte) []byte {
	f := ole.New()
	for name, data := range streams {
		if err := f.SetStream(name, data); err != nil {
			panic(err)
		}
	}
	var b bytes.Buffer
	must(f.WriteTo(&b))
	return b.Bytes()
}

// wordFile is a Word file with one document variable and nothing else: an
// information block of 61 pairs, the last of which is StwUser ([MS-DOC]
// 2.5.1). The flags are those of its base.
func wordFile(flags uint16) []byte {
	fib := make([]byte, 34+2+2+61*8)
	le := binary.LittleEndian
	le.PutUint16(fib[2:], 0x00C1)
	le.PutUint16(fib[0x0A:], flags)
	le.PutUint16(fib[36:], 61)
	table := []byte{0xFF, 0xFF, 1, 0, 4, 0, 4, 0}
	table = append(append(table, wide("Keep")...), 0, 0, 0, 0)
	table = append(append(table, 3, 0), wide("yes")...)
	le.PutUint32(fib[38+60*8+4:], uint32(len(table)))
	return compound(map[string][]byte{"WordDocument": fib, "0Table": table})
}

func record(version, kind uint16, body []byte) []byte {
	b := binary.LittleEndian.AppendUint16(nil, version)
	b = binary.LittleEndian.AppendUint16(b, kind)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(body)))
	return append(b, body...)
}

// presentationFile is a presentation of one document record and the edit that
// names it ([MS-PPT] 2.1.2).
func presentationFile() []byte {
	le := binary.LittleEndian
	doc := record(0x000F, 0x03E8, append(record(1, 0x03E9, make([]byte, 4)), record(0, 0x03EA, nil)...))
	directory := len(doc)
	doc = append(doc, record(0, 0x1772, le.AppendUint32(le.AppendUint32(nil, 1|1<<20), 0))...)
	edit := make([]byte, 28)
	le.PutUint32(edit[12:], uint32(directory))
	le.PutUint32(edit[16:], 1)
	le.PutUint32(edit[20:], 1)
	current := make([]byte, 20)
	le.PutUint32(current[8:], uint32(len(doc)))
	doc = append(doc, record(0, 0x0FF5, edit)...)
	return compound(map[string][]byte{"PowerPoint Document": doc, "Current User": record(0, 0x0FF6, current)[:28]})
}

func workbookFile(records ...byte) []byte {
	globals := append([]byte{9, 8, 4, 0, 0, 6, 5, 0, 0x42, 0, 2, 0, 0xB0, 4}, records...)
	return compound(map[string][]byte{"Workbook": append(globals, 0x0A, 0, 0, 0)})
}

// withProject puts a project of one module into a binary file.
func withProject(file []byte, source string) []byte {
	f := must(vba.OpenBytes(file))
	p := vba.NewProject("Test")
	p.AddModule("Module1", vba.Standard, "Attribute VB_Name = \"Module1\"\r\n"+source)
	must(f.SetProject(p))
	var b bytes.Buffer
	must(f.WriteTo(&b))
	return b.Bytes()
}

func stored(file []byte) *vba.StoredProject {
	return must(vba.FindStoredProject(must(ole.OpenBytes(file))))
}

func TestBinaryMacros(t *testing.T) {
	ca := newAuthority()
	key, cert := ca.issue(2, now.AddDate(1, 0, 0))
	for _, k := range []struct {
		name  string
		file  []byte
		forms int
		// whole is what the report as a whole says of a good signature.
		whole error
	}{
		{"doc", wordFile(0), 3, nil},
		{"xls", workbookFile(), 1, sign.ErrPartial},
		{"ppt", presentationFile(), 1, sign.ErrPartial},
	} {
		t.Run(k.name, func(t *testing.T) {
			input := withProject(k.file, "Sub A()\r\nEnd Sub\r\n")
			if _, err := sign.VerifyMacros(input, ca.trusting()...); !errors.Is(err, sign.ErrUnsigned) {
				t.Fatalf("unsigned: %v", err)
			}
			signed, err := sign.SignMacros(input, key, cert, sign.WithSigningTime(signedAt))
			if err != nil {
				t.Fatal(err)
			}
			// Signing again replaces what is there.
			signed = must(sign.SignMacros(signed, key, cert, sign.WithSigningTime(signedAt)))
			judge := func(file []byte, whole error, status sign.Status, certificate sign.CertificateStatus, opts []sign.VerifyOption) {
				t.Helper()
				r, err := sign.VerifyMacros(file, opts...)
				if !errors.Is(err, whole) || r == nil || len(r.Signatures) != k.forms {
					t.Fatalf("%v, want %v", err, whole)
				}
				for _, s := range r.Signatures {
					if s.Status != status || s.Certificate != certificate {
						t.Errorf("%v: %v, certificate %v: %v", s.Kind, s.Status, s.Certificate, s.Reason)
					}
				}
			}
			judge(signed, k.whole, sign.Valid, sign.CertificateTrusted, ca.trusting())
			judge(signed, sign.ErrUnchecked, sign.Unchecked, sign.CertificateUntrusted,
				[]sign.VerifyOption{sign.WithRoots(newAuthority().cert), sign.WithTime(now)})
			judge(signed, sign.ErrUnchecked, sign.Unchecked, sign.CertificateRevocationUnknown,
				[]sign.VerifyOption{sign.WithRoots(ca.cert), sign.WithTime(now)})
			judge(signed, sign.ErrUnchecked, sign.Unchecked, sign.CertificateRevoked,
				ca.trusting(ca.crl(now.AddDate(0, -1, 0), 2)))
			judge(signed, sign.ErrUnchecked, sign.Unchecked, sign.CertificateExpired,
				[]sign.VerifyOption{sign.WithRoots(ca.cert), sign.WithCRLs(ca.crl(signedAt)), sign.WithTime(now.AddDate(2, 0, 0))})

			// The signatures of one project on another.
			other := withProject(signed, "Sub B()\r\nEnd Sub\r\n")
			if stored(other).Signatures != nil {
				t.Fatal("changing the project kept its signatures")
			}
			f := must(ole.OpenBytes(other))
			if err := vba.StoreSignatures(f, stored(signed).Signatures); err != nil {
				t.Fatal(err)
			}
			var changed bytes.Buffer
			must(f.WriteTo(&changed))
			judge(changed.Bytes(), sign.ErrBadSignature, sign.Invalid, sign.CertificateTrusted, ca.trusting())

			if k.name == "doc" {
				table := must(must(ole.OpenBytes(signed)).ReadFile("0Table"))
				if !bytes.Contains(table, wide("Keep")) || !bytes.Contains(table, wide("yes")) {
					t.Error("a document variable is gone")
				}
				return
			}
			_, err = sign.SignMacros(input, key, cert, sign.WithMacroKinds(vba.V3Signature))
			if !errors.Is(err, diag.ErrUnsupported) {
				t.Errorf("a form with no place: %v", err)
			}
		})
	}
}

func TestEncryptedBinaryMacros(t *testing.T) {
	ca := newAuthority()
	key, cert := ca.issue(2, now.AddDate(1, 0, 0))
	// A FilePass record; and the encryption flag of a Word file.
	book := workbookFile()
	book = withProject(book, "")
	f := must(ole.OpenBytes(book))
	globals := must(f.ReadFile("Workbook"))
	if err := f.SetStream("Workbook", append(append(globals[:8:8], 0x2F, 0, 0, 0), globals[8:]...)); err != nil {
		t.Fatal(err)
	}
	var encrypted bytes.Buffer
	must(f.WriteTo(&encrypted))
	for _, file := range [][]byte{encrypted.Bytes(), wordFile(0x0100)} {
		if r, err := sign.VerifyMacros(file, ca.trusting()...); r != nil || !errors.Is(err, diag.ErrUnsupported) {
			t.Errorf("verify: %v", err)
		}
		if _, err := sign.SignMacros(file, key, cert); !errors.Is(err, diag.ErrUnsupported) {
			t.Errorf("sign: %v", err)
		}
	}
}

// A list that cannot be read may revoke the signer, so nothing is judged
// without it, whether or not a signature would have needed it.
func TestUnreadableRevocationList(t *testing.T) {
	ca := newAuthority()
	bad := sign.WithCRLs(ca.crl(signedAt), []byte("not a list"))
	if r, err := sign.Verify(docx(), bad); r != nil || !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("documents: %v", err)
	}
	if r, err := sign.VerifyMacros(docm(""), bad); r != nil || !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("macros: %v", err)
	}
}
