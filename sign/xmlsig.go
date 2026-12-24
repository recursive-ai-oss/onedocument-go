package sign

// What the package formats share: one XML signature is checked, classified
// and, when its certificate made it, judged for trust. Every digest and value
// is checked by onecrypto's xmldsig; this file decides what the outcomes mean
// for a document.

import (
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"recursiveai.org/go/onecrypto"
	"recursiveai.org/go/onecrypto/pkix"
	"recursiveai.org/go/onecrypto/xmldsig"

	"recursiveai.org/go/onedocument/diag"
)

const (
	nsDSig  = xmldsig.Namespace
	nsXAdES = "http://uri.etsi.org/01903/v1.3.2#"
	// maxSignatures bounds the signatures of one document.
	maxSignatures = 64
)

// xmlLimits bounds the reading and checking of signature markup. External
// content is as large as a part may be, and packages list every part.
func xmlLimits(lim diag.Limits) xmldsig.Limits {
	return xmldsig.Limits{
		MaxSize:               lim.MaxPartSize,
		MaxDepth:              lim.MaxXMLDepth,
		MaxSignatures:         maxSignatures,
		MaxReferences:         10_000,
		MaxManifestReferences: lim.MaxParts,
		MaxDigested:           2 * min(lim.MaxTotalSize, 1<<60),
	}
}

// canonicalization reports whether the algorithm only canonicalizes.
func canonicalization(algorithm string) bool {
	switch strings.TrimSuffix(algorithm, "#WithComments") {
	case xmldsig.C14N10, xmldsig.C14N11:
		return true
	}
	return algorithm == xmldsig.ExclusiveC14N || algorithm == xmldsig.ExclusiveWithComments
}

func onlyCanonicalization(transforms []string) bool {
	return len(transforms) == 0 || len(transforms) == 1 && canonicalization(transforms[0])
}

// state collects what is wrong with a signature. The gravest outcome wins.
type state struct {
	integrity Integrity // IntegrityOK until something is found
	reason    error
}

func (s *state) broken(err error) {
	if s.integrity != IntegrityBroken {
		s.integrity, s.reason = IntegrityBroken, err
	}
}

func (s *state) unchecked(err error) {
	if s.integrity == IntegrityOK {
		s.integrity, s.reason = IntegrityUnchecked, err
	}
}

var (
	errStructure = errors.New("the signature is not built as its format requires")
	errChanged   = errors.New("signed content has changed or is missing")
	errTransform = errors.New("a transform is not accepted")
	errReference = errors.New("a reference leads out of the document")
)

// judged records the outcome of a failed check: a mismatch is evidence of
// tampering, anything else only says that it could not be checked.
func (s *state) judged(err error) {
	if errors.Is(err, onecrypto.ErrTampered) {
		s.broken(err)
		return
	}
	s.unchecked(err)
}

// xmlSignature is one ds:Signature after checking.
type xmlSignature struct {
	*state
	sig *xmldsig.Signature
}

// check verifies one signature of doc. It returns an error only when the
// document could not be judged within its limits.
func (v *verification) check(doc *xmldsig.Document, el xmldsig.Element, opts *xmldsig.VerifyOptions) (xmlSignature, error) {
	out := xmlSignature{state: &state{integrity: IntegrityOK}}
	if err := v.ctx.Err(); err != nil {
		return out, err
	}
	res, err := doc.VerifySignature(el, opts)
	if res == nil || len(res.Signatures) != 1 {
		if errors.Is(err, onecrypto.ErrLimit) {
			return out, limitError(err)
		}
		out.unchecked(err)
		return out, nil
	}
	sig := res.Signatures[0]
	out.sig = sig
	if errors.Is(sig.Err, onecrypto.ErrLimit) {
		return out, limitError(sig.Err)
	}
	// Entries of signed manifests are judged one by one by the caller. A
	// failure elsewhere is judged here.
	signedInfo := len(sig.References) > 0 && !slices.ContainsFunc(sig.References, func(r *xmldsig.Reference) bool { return !r.Valid })
	if !sig.Valid && (!signedInfo || !slices.ContainsFunc(sig.Manifests, func(m *xmldsig.Manifest) bool {
		return slices.ContainsFunc(m.References, func(r *xmldsig.Reference) bool { return !r.Valid })
	})) {
		var e *xmldsig.Error
		switch {
		// A reference to an element that is not there, or to a name two
		// elements answer to, is what a wrapping attack leaves behind.
		case errors.As(sig.Err, &e) && e.Reference >= 0 && e.Rule == "dereference" &&
			strings.HasPrefix(sig.References[e.Reference].URI, "#"):
			out.broken(sig.Err)
		default:
			out.judged(sig.Err)
		}
	}
	// A transform that removes content would let what is left out be changed.
	for _, r := range sig.References {
		if !strings.HasPrefix(r.URI, "#") {
			continue
		}
		if !onlyCanonicalization(r.Transforms) {
			out.unchecked(errTransform)
		}
	}
	return out, nil
}

func limitError(err error) error {
	e := diag.NewError(diag.ErrLimit, "sign.limit", diag.Location{}, "a signature asks for more work than the limits allow")
	e.Err = err
	return e
}

// signedElement reports whether a reference of SignedInfo covers exactly e.
func signedElement(sig *xmldsig.Signature, e xmldsig.Element) (xmldsig.Element, bool) {
	for _, r := range sig.References {
		if r.Valid && !r.Element.IsZero() && r.Element.Same(e) && onlyCanonicalization(r.Transforms) {
			return r.Element, true
		}
	}
	return xmldsig.Element{}, false
}

// descendants calls f for e and every element below it.
func descendants(e xmldsig.Element, f func(xmldsig.Element)) {
	f(e)
	for _, c := range e.Children() {
		descendants(c, f)
	}
}

func is(e xmldsig.Element, space, local string) bool {
	n := e.Name()
	return n.Space == space && n.Local == local
}

// parseTime reads an xsd:dateTime or the shorter forms of the W3C date and
// time profile, which SignatureTime uses. A time without a zone is UTC.
func parseTime(s string) time.Time {
	s = strings.TrimSpace(s)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02T15:04Z07:00", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC().Truncate(time.Second)
		}
	}
	return time.Time{}
}

func decode64(s string) []byte {
	b, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(s), ""))
	if err != nil {
		return nil
	}
	return b
}

// keyInfo returns the certificates of the signature's KeyInfo, which are
// hints for building a path and are not trusted.
func keyInfo(sig xmldsig.Element) []*pkix.Certificate {
	var out []*pkix.Certificate
	for _, k := range sig.Children() {
		if !is(k, nsDSig, "KeyInfo") {
			continue
		}
		descendants(k, func(e xmldsig.Element) {
			if is(e, nsDSig, "X509Certificate") && len(out) < 16 {
				if c, err := pkix.ParseCertificate(decode64(e.Text()), nil); err == nil {
					out = append(out, c)
				}
			}
		})
	}
	return out
}

// embeddedCRLs returns the revocation lists a XAdES signature carries. They
// are signed by their issuers, not by the signer, so they only add evidence.
func embeddedCRLs(sig xmldsig.Element) [][]byte {
	var out [][]byte
	descendants(sig, func(e xmldsig.Element) {
		if is(e, nsXAdES, "EncapsulatedCRLValue") && len(out) < 64 {
			if b := decode64(e.Text()); b != nil {
				out = append(out, b)
			}
		}
	})
	return out
}

// finish fills in what follows from the checked signature: XAdES, the signer
// and the trust in its certificate. xades is nil when the signature signs no
// XAdES properties.
func (v *verification) finish(s *Signature, x xmlSignature, extra []*x509.Certificate, xades *xadesFinding) error {
	var signer *pkix.Certificate
	var intermediates []*pkix.Certificate
	var embedded [][]byte
	if x.sig != nil {
		signer = x.sig.PKIXCertificate
		s.Signer = x.sig.Certificate
		intermediates = keyInfo(x.sig.Element)
		embedded = embeddedCRLs(x.sig.Element)
		// Nothing the signature library refused may pass for sound, whatever
		// part of it the rules of the format did not look at.
		if !x.sig.Valid {
			x.judged(x.sig.Err)
		}
	}
	for _, c := range extra {
		if p, err := pkix.ParseCertificate(c.Raw, nil); err == nil {
			intermediates = append(intermediates, p)
		}
	}
	at, proven := v.at, false
	if xades != nil {
		s.Warnings = xades.warnings
		switch {
		case xades.certificate == checkFailed:
			x.broken(errors.New("the signed properties name another certificate"))
		case xades.certificate == checkPassed:
			s.Level = LevelXAdES
			if s.SignedAt.IsZero() {
				s.SignedAt = xades.signingTime
			}
			if !xades.stamped.IsZero() {
				s.Level, s.TimestampedAt = LevelXAdEST, xades.stamped
				at, proven = xades.stamped, true
			}
		}
	}
	if signer != nil {
		var err error
		s.Certificate, err = v.trust(signer, intermediates, embedded, at, proven)
		if err != nil {
			return err
		}
	}
	s.conclude(x.state)
	return nil
}

// conclude sets the integrity, status and reason from what was found.
func (s *Signature) conclude(x *state) {
	s.Integrity, s.Reason = x.integrity, x.reason
	switch {
	case s.Integrity == IntegrityBroken:
		s.Status, s.Signed, s.LeftOut = Invalid, nil, nil
	case s.Integrity == IntegrityOK && s.Certificate == CertificateTrusted:
		s.Status = Valid
	default:
		s.Status = Unchecked
		if s.Reason == nil {
			s.Reason = fmt.Errorf("the certificate is %s", s.Certificate)
		}
	}
	slices.Sort(s.Signed)
	slices.Sort(s.Changed)
	s.Signed, s.Changed = slices.Compact(s.Signed), slices.Compact(s.Changed)
}

// complete works out what each signature and all valid ones leave uncovered.
// content lists what a signature could cover, sorted.
func (r *Report) complete(content []string, main string, optional func(string) bool) {
	union := map[string]bool{}
	var left map[string][]string
	for _, s := range r.Signatures {
		covered := map[string]bool{}
		for _, p := range s.Signed {
			covered[p] = true
			if s.Status == Valid {
				union[p] = true
			}
		}
		// Leaving nothing but optional content uncovered is not enough: a
		// signature that does not cover the main content has not signed the
		// document, whatever that content is called and also when there is none.
		s.partial = s.partial || !covered[main]
		s.Uncovered = nil
		for _, p := range content {
			if !covered[p] {
				s.Uncovered = append(s.Uncovered, p)
				s.partial = s.partial || !optional(p)
			}
		}
		if s.Status != Valid {
			continue
		}
		for part, ids := range s.LeftOut {
			if left == nil {
				left = map[string][]string{}
			}
			if before, ok := left[part]; ok {
				ids = slices.DeleteFunc(slices.Clone(before), func(id string) bool { return !slices.Contains(ids, id) })
			}
			left[part] = ids
		}
	}
	for _, p := range content {
		if !union[p] {
			r.Unsigned = append(r.Unsigned, p)
		}
	}
	for part, ids := range left {
		if len(ids) == 0 {
			delete(left, part)
		}
	}
	r.LeftOut = left
}
