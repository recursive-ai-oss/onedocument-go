// Package sign verifies and makes the digital signatures of documents: the
// package signatures of Office Open XML files (ECMA-376 Part 2, clause 10),
// the signatures of OpenDocument files (ODF 1.3 Part 2, clause 5), XAdES
// ([MS-OFFCRYPTO] 2.5.2.6, ETSI EN 319 132-1) in both, and, for verification
// only, the CryptoAPI signatures of binary Word files ([MS-OFFCRYPTO] 2.5.1).
//
// # Verifying
//
// [Verify] returns a nil error only when the document is signed, every
// signature is valid and each one covers the whole document. Anything less is
// one of [ErrUnsigned], [ErrBadSignature], [ErrUnchecked] or [ErrPartial], and the
// [Report] returned with it says what was found:
//
//	report, err := sign.VerifyFile("contract.docx", sign.WithRoots(ca), sign.WithCRLs(crl))
//	if err != nil {
//		return err // not a document signed as a whole by someone you trust
//	}
//	who := report.Signatures[0].Signer
//
// A nil error says that someone holding a certificate under one of the roots
// signed all of the document. It does not say who that had to be: compare
// [Signature.Signer] with whom you expect, and give only roots that are meant
// for signing documents, as any certificate under them that may sign is
// accepted.
//
// An error matching [ErrUnchecked] means that something could not be judged,
// such as a certificate whose revocation status is not known. It is not a sign
// of forgery, which is [ErrBadSignature], and not a reason to accept either.
// A certificate that is on hold, [CertificateOnHold], may be reinstated, so
// such a signature is worth verifying again with later revocation data.
//
// Nothing is fetched and the trust store of the machine is not read. Without
// [WithRoots] no signature is valid. Without revocation data for a
// certificate, from [WithCRLs] or inside the signature, its status is unknown
// and the signature is not valid. A list issued after a certificate expired
// says nothing about it (RFC 5280, 3.3): a signature with a time stamp stays
// valid past that date only with revocation data from before it.
//
// The document properties (the parts below docProps, and manifest.xml and
// mimetype in OpenDocument) may be left out of a signature without making it
// partial, as office programs leave them out; [Signature.Uncovered] still
// lists them. The main part of the document, content.xml in OpenDocument, is
// never optional: a nil error always means that it is signed.
//
// # Signing
//
// [Sign] adds a signature over every part of the document and keeps all other
// content byte for byte. Saving a changed document with this module keeps the
// old signatures, which then fail to verify or no longer cover all of it.
//
// # Macros
//
// A VBA project has signatures of its own ([MS-OSHARED] 2.3.2), which say
// nothing about the document around it. [VerifyMacros] judges them and
// [SignMacros] makes them, in packages and in binary Word, Excel and
// PowerPoint files. Changing a project with package vba removes its
// signatures and reports it.
package sign
