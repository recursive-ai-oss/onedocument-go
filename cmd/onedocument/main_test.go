package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"io"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/officecrypt"
)

type outcome struct {
	status         int
	stdout, stderr string
}

func invoke(stdin []byte, args ...string) outcome {
	var out, errs bytes.Buffer
	status := run(context.Background(), args, bytes.NewReader(stdin), &out, &errs)
	return outcome{status, out.String(), errs.String()}
}

func docx(t *testing.T, paragraphs ...string) []byte {
	t.Helper()
	d := document.New()
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range paragraphs {
		if _, err := body.AddParagraph(text); err != nil {
			t.Fatal(err)
		}
	}
	var b bytes.Buffer
	if _, err := d.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// folder makes a folder of files the working directory.
func folder(t *testing.T, files map[string][]byte) {
	t.Helper()
	t.Chdir(t.TempDir())
	for name, data := range files {
		if err := os.WriteFile(name, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// snapshot is every file of the working directory with its content.
func snapshot(t *testing.T) map[string]string {
	t.Helper()
	got := map[string]string{}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		got[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestRefusedRunsChangeNothing(t *testing.T) {
	doc := docx(t, "Alpha one", "Beta two")
	locked, err := officecrypt.EncryptBytes(doc, "secret")
	if err != nil {
		t.Fatal(err)
	}
	folder(t, map[string][]byte{
		"a.docx": doc, "locked.docx": locked, "out.docx": []byte("old"), "out.html": []byte("old"),
		"bad.docx": []byte("PK\x03\x04 not a document"), "d.json": []byte("{} {}"),
	})
	if err := os.Link("a.docx", "same.docx"); err != nil {
		t.Log(err) // not every file system has links
	}
	before := snapshot(t)
	for _, test := range []struct {
		status int
		says   string
		args   []string
	}{
		{2, "Usage", nil},
		{2, "unknown command", []string{"frobnicate"}},
		{2, "not defined", []string{"extract", "a.docx", "-nope"}},
		{2, "needs an argument", []string{"extract", "a.docx", "-o"}},
		{2, "given twice", []string{"render", "a.docx", "-o", "x.png", "-pages", "1", "-pages", "2"}},
		{2, "-pages", []string{"render", "a.docx", "-o", "x.png", "-pages", "0"}},
		{2, "-pages", []string{"render", "a.docx", "-o", "x.png", "-pages", "3-2"}},
		{2, "does not apply", []string{"render", "a.docx", "-o", "x.pdf", "-dpi", "72"}},
		{2, "does not apply", []string{"render", "a.docx", "-o", "x.png", "-quality", "50"}},
		{2, "cannot be given", []string{"render", "a.docx", "-o", "x.png", "-dpi", "72", "-width", "10"}},
		{2, "-dpi", []string{"render", "a.docx", "-o", "x.png", "-dpi", "NaN"}},
		{2, "names no format", []string{"convert", "a.docx", "out.zzz"}},
		{2, "-in-place", []string{"recalc", "a.docx"}},
		{2, "-in-place", []string{"sanitize", "a.docx"}},
		{2, "unknown category", []string{"sanitize", "a.docx", "-o", "x.docx", "-keep", "nothing"}},
		{2, "cannot be removed", []string{"sanitize", "a.docx", "-o", "x.docx", "-only", "active-x"}},
		{2, "Office Open XML", []string{"redact", "a.docx", "-o", "x.pdf", "-text", "Alpha"}},
		{2, "say what to remove", []string{"redact", "a.docx", "-o", "x.docx"}},
		{2, "standard input", []string{"template", "-", "-", "-o", "x.docx"}},
		{2, "one way", []string{"extract", "a.docx", "-password", "a", "-password-env", "B"}},
		{1, "absent.docx", []string{"detect", "absent.docx"}},
		{1, "absent.docx", []string{"extract", "absent.docx"}},
		{1, "bad.docx", []string{"convert", "bad.docx", "x.pdf"}},
		{1, "out.html: the file exists", []string{"convert", "a.docx", "out.html"}},
		{1, "a.docx: the file exists", []string{"convert", "a.docx", "a.docx"}},
		{1, "would replace an input", []string{"convert", "a.docx", "a.docx", "-force"}},
		{1, "would replace an input", []string{"extract", "a.docx", "-o", "a.docx", "-force"}},
		{1, "would replace an input", []string{"sanitize", "a.docx", "-o", "a.docx", "-force"}},
		{1, "would replace an input", []string{"redact", "a.docx", "-o", "a.docx", "-force", "-text", "Alpha"}},
		{1, "out.docx", []string{"sanitize", "a.docx", "-o", "out.docx"}},
		{1, "not a regular file", []string{"extract", "a.docx", "-o", ".", "-force"}},
		{1, "x.pdf", []string{"render", "a.docx", "-o", filepath.Join("no", "x.pdf")}},
		{1, "bad.docx", []string{"sanitize", "bad.docx", "-o", "out.docx", "-force"}},
		{1, "password", []string{"extract", "locked.docx"}},
		{1, "password", []string{"sanitize", "locked.docx", "-o", "x.docx"}},
		{1, "password", []string{"sanitize", "locked.docx", "-o", "x.docx", "-password", "wrong"}},
		{1, "not rewritten", []string{"sanitize", "locked.docx", "-in-place", "-password", "secret"}},
		{1, "not a workbook", []string{"recalc", "a.docx", "-in-place"}},
		{1, "more after", []string{"template", "a.docx", "d.json", "-o", "x.docx"}},
		{1, "standard input", []string{"extract", "-"}},
		{4, "not verified", []string{"redact", "a.docx", "-o", "x.docx", "-paragraphs", "90"}},
		{3, "not signed", []string{"verify", "a.docx"}},
	} {
		got := invoke(nil, test.args...)
		if got.status != test.status || !strings.Contains(got.stderr, test.says) || strings.Contains(got.stderr, "goroutine") {
			t.Errorf("%q: status %d, %q; want %d and %q", test.args, got.status, got.stderr, test.status, test.says)
		}
		if got.status == exitUsage && got.stdout != "" {
			t.Errorf("%q: wrote %q to standard output", test.args, got.stdout)
		}
		after := snapshot(t)
		for name, data := range after {
			if old, ok := before[name]; !ok || old != data {
				t.Fatalf("%q: changed or left %s", test.args, name)
			}
		}
		if len(after) != len(before) {
			t.Fatalf("%q: removed a file", test.args)
		}
	}
}

func TestInterruptedRunLeavesNothing(t *testing.T) {
	folder(t, map[string][]byte{"a.docx": docx(t, "Alpha")})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out, errs bytes.Buffer
	if status := run(ctx, []string{"convert", "a.docx", "x.html"}, strings.NewReader(""), &out, &errs); status != exitFailure {
		t.Error(status, errs.String())
	}
	if files := snapshot(t); len(files) != 1 {
		t.Error(files)
	}
}

// The context cancels at the first look at it, which is how an interrupt that
// arrives during the work is seen: each command must look, and write nothing.
func TestInterruptedWorkStops(t *testing.T) {
	folder(t, map[string][]byte{"a.docx": docx(t, "Alpha")})
	for _, args := range [][]string{
		{"inspect", "a.docx"},
		{"sanitize", "-o", "b.docx", "a.docx"},
		{"redact", "-text", "Alpha", "-o", "b.docx", "a.docx"},
	} {
		var out, errs bytes.Buffer
		status := run(stop.NewCounter(0), args, strings.NewReader(""), &out, &errs)
		if status != exitFailure || !strings.Contains(errs.String(), "interrupted") {
			t.Errorf("%s: status %d, %s", args[0], status, errs.String())
		}
		if files := snapshot(t); len(files) != 1 {
			t.Errorf("%s wrote %v", args[0], files)
		}
	}
}

type broken struct{}

func (broken) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestClosedOutput(t *testing.T) {
	folder(t, map[string][]byte{"a.docx": docx(t, "Alpha")})
	var errs bytes.Buffer
	if status := run(context.Background(), []string{"extract", "a.docx"}, strings.NewReader(""), broken{}, &errs); status != exitFailure {
		t.Error(status, errs.String())
	}
}

func TestDocumentCommands(t *testing.T) {
	doc := docx(t, "Alpha one", "Beta two")
	folder(t, map[string][]byte{"a.docx": doc, "é name.docx": docx(t, "Gamma")})
	expect := func(got outcome, status int, stdout string) {
		t.Helper()
		if got.status != status || stdout != "*" && strings.ReplaceAll("\n"+got.stdout, "\n\n", "\n") != "\n"+stdout {
			t.Errorf("status %d, stdout %q, stderr %q", got.status, got.stdout, got.stderr)
		}
	}
	expect(invoke(nil, "detect", "a.docx", "é name.docx"), 0, "a.docx: docx\né name.docx: docx\n")
	expect(invoke(doc, "detect", "-"), 0, "-: docx\n")
	expect(invoke(doc, "extract", "-"), 0, "Alpha one\nBeta two\n")
	got := invoke(nil, "extract", "a.docx", "absent", "é name.docx")
	expect(got, 1, "Alpha one\nBeta two\nGamma\n")

	expect(invoke(nil, "convert", "a.docx", "-to", "rtf", "-"), 0, "*")
	expect(invoke(nil, "convert", "a.docx", "b.odt"), 0, "")
	expect(invoke(nil, "extract", "-o", "text.txt", "--", "b.odt"), 0, "")
	expect(invoke(nil, "convert", "a.docx", "b.odt", "-force"), 0, "")

	expect(invoke(nil, "redact", "a.docx", "-o", "r.docx", "-text", "Beta"), 0, "")
	if got := invoke(nil, "extract", "r.docx"); strings.Contains(got.stdout, "Beta") {
		t.Error(got.stdout)
	}
	expect(invoke(nil, "sanitize", "r.docx", "-in-place"), 0, "")
	expect(invoke(nil, "inspect", "a.docx"), 0, "*")
	if got := invoke(nil, "check", "a.docx", "-json"); !json.Valid([]byte(got.stdout)) || got.status != 0 && got.status != 3 {
		t.Error(got)
	}
	for name := range snapshot(t) {
		if strings.HasSuffix(name, ".tmp") {
			t.Error("left", name)
		}
	}
}

func TestSignAndVerify(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	// An authority and the certificate it issues to the signer.
	ca := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Authority"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		SubjectKeyId: []byte{1},
	}
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "Signer"},
		NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, KeyUsage: x509.KeyUsageDigitalSignature,
	}
	authority, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	certificate := func(c *x509.Certificate, public *ecdsa.PublicKey) []byte {
		der, err := x509.CreateCertificate(rand.Reader, c, ca, public, authority)
		if err != nil {
			t.Fatal(err)
		}
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	root, signer := certificate(ca, &authority.PublicKey), certificate(leaf, &key.PublicKey)
	crl, err := x509.CreateRevocationList(rand.Reader, &x509.RevocationList{
		Number: big.NewInt(1), ThisUpdate: ca.NotBefore, NextUpdate: ca.NotAfter,
	}, ca, authority)
	if err != nil {
		t.Fatal(err)
	}
	folder(t, map[string][]byte{"a.docx": docx(t, "Alpha"), "ca.crt": root, "me.crt": signer, "ca.crl": crl})

	if got := invoke(keyPEM, "sign", "a.docx", "-key", "-", "-cert", "me.crt", "-o", "s.docx"); got.status != 0 {
		t.Fatal(got)
	}
	// Without a root the signer is not trusted.
	if got := invoke(nil, "verify", "s.docx"); got.status != exitProblem {
		t.Error(got)
	}
	got := invoke(nil, "verify", "s.docx", "-root", "ca.crt", "-crl", "ca.crl", "-json")
	if got.status != 0 || !strings.Contains(got.stdout, `"valid": true`) {
		t.Error(got)
	}
	t.Setenv("KEY", string(keyPEM))
	if got := invoke(nil, "sign", "a.docx", "-key-env", "KEY", "-cert", "me.crt", "-in-place"); got.status != 0 {
		t.Error(got)
	}
}

func TestPagesAreNamedByNumber(t *testing.T) {
	d := document.New()
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	for i, text := range []string{"one", "two", "three"} {
		p, err := body.AddParagraph(text)
		if err != nil {
			t.Fatal(err)
		}
		if i > 0 {
			if err := p.SetFormat(document.ParagraphProperties{PageBreakBefore: document.Set(true)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	var b bytes.Buffer
	if _, err := d.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	folder(t, map[string][]byte{"a.docx": b.Bytes(), "p-3.png": []byte("old")})
	// One name of several is taken: none is written.
	if got := invoke(nil, "render", "a.docx", "-o", "p.png", "-pages", "2-", "-dpi", "10"); got.status != 1 || len(snapshot(t)) != 2 {
		t.Error(got, len(snapshot(t)))
	}
	if got := invoke(nil, "render", "a.docx", "-o", "p.png", "-pages", "2-", "-dpi", "10", "-force"); got.status != 0 {
		t.Error(got)
	}
	var names []string
	for name := range snapshot(t) {
		names = append(names, name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"a.docx", "p-2.png", "p-3.png"}) {
		t.Error(names)
	}
}

func TestHelp(t *testing.T) {
	if got := invoke(nil, "help"); got.status != 0 || !strings.Contains(got.stdout, "onedocument") {
		t.Error(got)
	}
	for _, c := range commands {
		for _, args := range [][]string{{"help", c.name}, {c.name, "-h"}} {
			got := invoke(nil, args...)
			if got.status != 0 || !strings.Contains(got.stdout, "Example:") || !strings.Contains(c.example, "onedocument "+c.name) {
				t.Error(args, got)
			}
		}
	}
	got := invoke(nil, "version")
	if got.status != 0 || !strings.HasPrefix(got.stdout, "onedocument ") || strings.Count(got.stdout, ".") < 2 {
		t.Error(got)
	}
}
