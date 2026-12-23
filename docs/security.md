# Security

## What never happens

- **No network.** The library makes no connections. Linked pictures, remote
  templates, external workbooks and data sources are never fetched; a caller who
  wants one supplies it.
- **Nothing from a file is run.** Macros, scripts and embedded objects are data.
- **Opening calculates nothing** and changes nothing.

## Untrusted files

Every reader assumes its input may be hostile. Limits are checked before the
memory they govern is allocated; going over one is an error matching
`diag.ErrLimit`, and nothing is silently cut off. The zero `diag.Limits` is the
default set, and its fields say what each bounds. Lower them for a service that
takes files from strangers:

```go
_, err := document.OpenFile("report.docx", document.WithLimits(diag.Limits{
	MaxTotalSize: 64 << 20,
	MaxParts:     2000,
}))
if errors.Is(err, diag.ErrLimit) {
	fmt.Println("the file is too large")
} else if err != nil {
	return err
}
```

Use the `Context` form of a call, such as `OpenContext`, to bound time. The
error categories of package `diag` tell a malformed file (`ErrFormat`) from a
missing password (`ErrPassword`), an unsupported one (`ErrUnsupported`) and a
limit.

Damage is repaired or skipped where that is safe, and listed: see `Defects`.

Names, text and link targets read from a file are whatever its author wrote.
The writers of HTML, Markdown and SVG escape them for the place they go to.
Your code has to do the same, and must not use a name from a file as a file
path without checking it.

## Passwords and encryption

Encrypted Office Open XML, XLSB, XLS, DOC, PPT and OpenDocument files open with
`WithPassword`. Certificate-only, rights-managed and third-party encryption
cannot be opened.

A document, workbook or presentation opened with a password is encrypted with it
again when saved. Encryption can be added or removed when saving:

```go
doc, err := document.OpenFile("report.docx")
if err != nil {
	return err
}
defer doc.Close()
if err := doc.SaveFile("sealed.docx", officecrypt.WithEncryption("correct horse")); err != nil {
	return err
}
sealed, err := document.OpenFile("sealed.docx", document.WithPassword("correct horse"))
if err != nil {
	return err
}
defer sealed.Close()
```

The default for Office Open XML is agile encryption with AES-256 and SHA-512.
An `.xls` file is encrypted with RC4, which is weak, like the other older
schemes; package `officecrypt` says how. The "protection" of
a sheet, a document or a presentation against editing is not encryption: anyone
can read such a file and remove the protection.

Text, pictures and PDF files made from an encrypted file are new outputs and are
not encrypted.

## Signatures

Package `sign` signs Office Open XML and OpenDocument packages, with XAdES if
asked, and verifies them; it also verifies and makes the signatures of VBA
projects. You give the key (any `crypto.Signer`, so it can stay in hardware),
and the roots and revocation lists to verify with: nothing is taken from the
machine or fetched.

```go
if err := sign.SignFile("report.docx", "signed.docx", key, cert, sign.WithXAdES()); err != nil {
	return err
}
report, err := sign.VerifyFile("signed.docx", sign.WithRoots(root), sign.WithCRLs(crl))
if err != nil {
	return err // not signed as a whole by someone under this root
}
fmt.Println(report.Signatures[0].Signer.Subject.CommonName)
```

A nil error means that someone holding a certificate under one of your roots
signed the whole document. Compare the signer with whom you expect. Saving a
signed document with changes leaves signatures that no longer hold.

## Redaction

Package `redact` removes text or regions, not just covers them, then searches
the written file again with separate code. If something is found, or not all of
the file could be searched, it returns `redact.ErrNotVerified` and no file.

```go
plan := redact.Plan{Matches: []redact.Match{{Literal: "Quillfeather"}}}
if _, err := redact.RedactFile("memo.docx", "public.docx", plan); err != nil {
	return err
}
```

Text inside the pixels of pictures is not read; remove such a picture by region.
`redact` takes Office Open XML; `onedocument.Redact` takes the other formats the
module reads and writes the result as Office Open XML.

## Sanitising

Package `inspect` reports what a file holds that its reader does not see, such
as comments, revisions, hidden content and personal information, and removes
what you choose:

```go
found, err := inspect.InspectFile("memo.docx")
if err != nil {
	return err
}
for _, f := range found.Findings {
	fmt.Println(f.Category)
}
if _, err := inspect.SanitizeFile("memo.docx", "clean.docx"); err != nil {
	return err
}
```

The written file is read and inspected again, and nothing is returned if content
that was to go is still found. It does not look for text in white or tiny type,
shapes covered by others, metadata inside pictures or the contents of embedded
files.
