package odf_test

import (
	"bytes"
	"errors"
	"regexp"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/zipio"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/officecrypt"
)

// Every form that can be asked for is written, says so in the manifest and
// reads back with its password only.
func TestSetPasswordForms(t *testing.T) {
	for name, form := range map[string]struct {
		cipher officecrypt.ODFCipher
		whole  bool
		says   string
	}{
		"default":  {0, true, "aes256-gcm"},
		"aes256":   {officecrypt.ODFAES256CBC, false, "aes256-cbc"},
		"blowfish": {officecrypt.ODFBlowfishCFB, false, "Blowfish CFB"},
	} {
		p, err := odf.New("application/vnd.oasis.opendocument.text")
		if err != nil {
			t.Fatal(err)
		}
		want, err := p.Read(odf.ContentPart)
		if err != nil {
			t.Fatal(err)
		}
		opts := []officecrypt.Option{officecrypt.WithSpinCount(1000)}
		if form.cipher != 0 {
			opts = append(opts, officecrypt.WithODFCipher(form.cipher))
		}
		if err := p.SetPassword("pässword", opts...); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if _, err := p.WriteTo(&out); err != nil {
			t.Fatal(name, err)
		}
		if bytes.Contains(out.Bytes(), want) {
			t.Errorf("%s: the content is readable", name)
		}
		if _, err := odf.OpenBytes(out.Bytes(), odf.WithPassword("wrong")); !errors.Is(err, diag.ErrPassword) {
			t.Errorf("%s: wrong password: %v", name, err)
		}
		q, err := odf.OpenBytes(out.Bytes(), odf.WithPassword("pässword"))
		if err != nil {
			t.Fatal(name, err)
		}
		if got, err := q.Read(odf.ContentPart); err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s: content: %v", name, err)
		}
		closed, err := odf.OpenBytes(out.Bytes())
		if err != nil {
			t.Fatal(name, err)
		}
		if got := closed.Has("encrypted-package"); got != form.whole {
			t.Errorf("%s: wrapped = %v", name, got)
		}
		if !form.whole {
			m, _ := closed.Read("META-INF/manifest.xml")
			if !bytes.Contains(m, []byte(form.says)) {
				t.Errorf("%s: manifest lacks %q: %s", name, form.says, m)
			}
		}
	}
}

// What the manifest says about an encrypted file is checked: its salt, how the
// key is derived, and the length of the plaintext.
func TestEncryptionDataChecked(t *testing.T) {
	p, err := odf.New("application/vnd.oasis.opendocument.text")
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SetPassword("x", officecrypt.WithODFCipher(officecrypt.ODFAES256CBC), officecrypt.WithSpinCount(1000)); err != nil {
		t.Fatal(err)
	}
	var sound bytes.Buffer
	if _, err := p.WriteTo(&sound); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]struct {
		from, to string
		want     error
	}{
		"no salt":            {`salt="[^"]*"`, `salt=""`, diag.ErrEncryption},
		"unknown derivation": {`"PBKDF2"`, `"urn:example:kdf"`, diag.ErrEncryption},
		"short size":         {`(content.xml"[^>]*size)="[0-9]+"`, `$1="7"`, diag.ErrFormat},
		"huge size":          {`(content.xml"[^>]*size)="[0-9]+"`, `$1="9000000000000000"`, diag.ErrLimit},
	} {
		data := withManifest(t, sound.Bytes(), edit.from, edit.to)
		q, err := odf.OpenBytes(data, odf.WithPassword("x"))
		if err == nil {
			_, err = q.Read(odf.ContentPart)
		}
		if !errors.Is(err, edit.want) {
			t.Errorf("%s: %v, want %v", name, err, edit.want)
		}
	}
}

// withManifest returns the package with its manifest edited.
func withManifest(t *testing.T, data []byte, from, to string) []byte {
	t.Helper()
	r, err := zipio.NewReader(bytes.NewReader(data), int64(len(data)), diag.Limits{}.WithDefaults())
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w := zipio.NewWriter(&out)
	for _, e := range r.Entries() {
		b, err := e.ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		if e.Name == "META-INF/manifest.xml" {
			edited := regexp.MustCompile(from).ReplaceAll(b, []byte(to))
			if bytes.Equal(edited, b) {
				t.Fatalf("%s is not in the manifest: %s", from, b)
			}
			b = edited
		}
		if err := w.Add(zipio.Header{Name: e.Name, Method: zipio.Store}, b); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
