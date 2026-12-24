package sign

import (
	"crypto/x509"
	"errors"
	"fmt"
	"time"

	"recursiveai.org/go/onedocument/diag"
)

// The reasons a document is not signed as a whole by someone trusted.
var (
	// ErrUnsigned means the document has no signature.
	ErrUnsigned = errors.New("sign: the document is not signed")
	// ErrBadSignature means a signature is broken: what it signed has changed
	// or is gone, or it does not sign the document as the format requires.
	ErrBadSignature = errors.New("sign: a signature is invalid")
	// ErrUnchecked means a signature could not be judged: its certificate is
	// not trusted, expired, revoked, on hold or of unknown revocation
	// status, or it uses something that is not supported or not accepted. It is not evidence
	// of tampering.
	ErrUnchecked = errors.New("sign: a signature could not be checked")
	// ErrPartial means the signatures are valid but do not cover the whole
	// document, or the file is damaged in a way that leaves content other
	// programs may read and no signature covers.
	ErrPartial = errors.New("sign: a signature does not cover the whole document")
)

// Status is the verdict on one signature. It is not a statement about the
// document, see [Valid].
type Status uint8

// The verdicts. The zero value is Unchecked.
const (
	// Unchecked means the signature could not be judged.
	Unchecked Status = iota
	// Valid means that the signature value and the digests match what the
	// signature refers to, and that its certificate is trusted. That may be
	// part of the document, or none of it: a signature can be Valid and sign
	// only data inside its own markup. Use [Report.Err] to learn whether the
	// document is signed, and [Signature.Signed] and [Signature.Uncovered] for
	// what one signature covers.
	Valid
	// Invalid means the signature is broken.
	Invalid
)

// String returns "unchecked", "valid" or "invalid".
func (s Status) String() string { return name([]string{"unchecked", "valid", "invalid"}, int(s)) }

// Integrity says whether a signature and what it signs agree.
type Integrity uint8

// The outcomes. The zero value is IntegrityUnchecked.
const (
	// IntegrityUnchecked means an algorithm, transform or key is not handled.
	IntegrityUnchecked Integrity = iota
	// IntegrityOK means the signature value and every digest match.
	IntegrityOK
	// IntegrityBroken means a value or digest does not match, signed data is
	// missing, or the signature is not built as its format requires.
	IntegrityBroken
)

// String returns "unchecked", "ok" or "broken".
func (i Integrity) String() string { return name([]string{"unchecked", "ok", "broken"}, int(i)) }

// CertificateStatus says what is known about the signer's certificate.
type CertificateStatus uint8

// The statuses. The zero value is CertificateNone.
const (
	// CertificateNone means no certificate was found to have made the
	// signature.
	CertificateNone CertificateStatus = iota
	// CertificateUntrusted means no acceptable path leads to a root given to
	// [WithRoots], or the certificate's key may not sign.
	CertificateUntrusted
	// CertificateExpired means it was past its validity at the time judged.
	CertificateExpired
	// CertificateNotYetValid means it was not yet valid at the time judged.
	CertificateNotYetValid
	// CertificateRevoked means it, or one above it, has been revoked for good,
	// or for a reason that is not stated.
	CertificateRevoked
	// CertificateOnHold means it, or one above it, is suspended and may be
	// reinstated (RFC 5280, 5.3.1), and none on the path is known to be revoked
	// for good. The signature is not accepted; verify it again with later
	// revocation data. Where data was passed over that may make the hold final,
	// the status is CertificateRevocationUnknown.
	CertificateOnHold
	// CertificateRevocationUnknown means a path leads to a root but no usable
	// revocation data says that its certificates are not revoked.
	CertificateRevocationUnknown
	// CertificateTrusted means a valid path leads to a root and nothing on it
	// is revoked or on hold.
	CertificateTrusted
)

// String returns a short name such as "trusted" or "revocation unknown".
func (c CertificateStatus) String() string {
	return name([]string{"none", "untrusted", "expired", "not yet valid", "revoked", "on hold", "revocation unknown", "trusted"}, int(c))
}

// Level is the form of a signature.
type Level uint8

// The levels.
const (
	// LevelXMLDSig is an XML signature.
	LevelXMLDSig Level = iota
	// LevelXAdES has signed properties that name the signer's certificate.
	LevelXAdES
	// LevelXAdEST also has a time stamp that verified.
	LevelXAdEST
	// LevelCryptoAPI is the signature of a binary file.
	LevelCryptoAPI
)

// String returns "XML-DSig", "XAdES", "XAdES-T" or "CryptoAPI".
func (l Level) String() string {
	return name([]string{"XML-DSig", "XAdES", "XAdES-T", "CryptoAPI"}, int(l))
}

func name(names []string, i int) string {
	if i < len(names) {
		return names[i]
	}
	return "unknown"
}

// Signature is what was found out about one signature. A [Status] of [Valid]
// alone does not say that it signs any of the document: see
// [Signature.Signed].
type Signature struct {
	// Part is the part or file that holds the signature.
	Part        string
	Status      Status
	Integrity   Integrity
	Certificate CertificateStatus
	Level       Level
	// Signer is the certificate whose key made the signature. It is nil when
	// no certificate verified the signature value.
	Signer *x509.Certificate
	// SignedAt is the time the signer claims, zero if none is signed. It is
	// not proof of anything.
	SignedAt time.Time
	// TimestampedAt is the time a trusted time stamp proves the signature
	// existed at, zero if there is none.
	TimestampedAt time.Time
	// Comments is what the signer wrote about an Office signature.
	Comments string
	// Signed lists the parts (in OpenDocument, "/" and the file name) that the
	// signature covers with matching digests. It is empty for an invalid
	// signature.
	Signed []string
	// Changed lists the signed items that do not match or are gone.
	Changed []string
	// Uncovered lists the content of the document the signature does not
	// cover, leaving out what belongs to signatures.
	Uncovered []string
	// LeftOut maps a signed relationships part to the ids of the
	// relationships in it that the signature does not cover.
	LeftOut map[string][]string
	// Warnings names weak algorithms that the time stamps of the signature
	// use. They do not change Status.
	Warnings []string
	// Reason says why Status is not Valid.
	Reason error

	// partial is set when something that matters is not covered.
	partial bool
}

// Report is what was found out about a document.
type Report struct {
	// Signatures lists the signatures, in the order of their parts.
	Signatures []*Signature
	// Unsigned lists the content no valid signature covers, leaving out what
	// belongs to signatures.
	Unsigned []string
	// LeftOut maps a relationships part to the ids of the relationships that
	// the valid signatures of the part leave out.
	LeftOut map[string][]string
	// Defects lists damage to the file that was repaired or passed over to
	// read it.
	Defects []diag.Defect
}

// Err returns nil when the document is signed, every signature is valid and
// each covers the whole document, apart from document properties; see the
// package documentation. A signature that does not cover the main part, or
// content.xml in OpenDocument, never covers the whole document. Otherwise the error matches [ErrUnsigned],
// [ErrBadSignature], [ErrUnchecked] or [ErrPartial], the first that applies
// in that order. A nil Report is ErrUnsigned.
func (r *Report) Err() error {
	if r == nil || len(r.Signatures) == 0 {
		return ErrUnsigned
	}
	for _, want := range []Status{Invalid, Unchecked} {
		for _, s := range r.Signatures {
			if s.Status != want {
				continue
			}
			base := ErrUnchecked
			if want == Invalid {
				base = ErrBadSignature
			}
			if s.Reason != nil {
				return fmt.Errorf("%w: %s: %w", base, s.Part, s.Reason)
			}
			return fmt.Errorf("%w: %s", base, s.Part)
		}
	}
	for _, s := range r.Signatures {
		if s.Status != Valid {
			return ErrUnchecked
		}
		if s.partial {
			return fmt.Errorf("%w: %s", ErrPartial, s.Part)
		}
	}
	for _, d := range r.Defects {
		if d.Severity == diag.Repaired || d.Severity == diag.Dropped {
			return fmt.Errorf("%w: the file is damaged: %s", ErrPartial, d.Message)
		}
	}
	return nil
}
