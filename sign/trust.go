package sign

// Certification paths are built and validated by onecrypto's pkix/validate.
// This is the only file that calls it.

import (
	"bytes"
	"crypto/x509"
	"slices"
	"time"

	"recursiveai.org/go/onecrypto/pkix"
	"recursiveai.org/go/onecrypto/pkix/validate"
)

// maxEmbeddedRevocation bounds the revocation lists read from one signature.
const maxEmbeddedRevocation = 8 << 20

// trust judges the certificate that made a signature at the time at, which is
// proven when a trusted time stamp shows the signature existed then.
func (v *verification) trust(cert *pkix.Certificate, intermediates []*pkix.Certificate, embedded [][]byte,
	at time.Time, proven bool) (CertificateStatus, error) {
	var roots []*pkix.Certificate
	for _, r := range v.roots {
		c, err := pkix.ParseCertificate(r.Raw, nil)
		if err != nil {
			return 0, err
		}
		// A signer is never its own trust anchor: nothing above it would be
		// there to say that it has been revoked.
		if !bytes.Equal(c.PublicKey.Raw, cert.PublicKey.Raw) {
			roots = append(roots, c)
		}
	}
	if len(roots) == 0 {
		return CertificateUntrusted, nil
	}
	o := &validate.Options{
		Anchors:       validate.Anchors(roots...),
		Intermediates: intermediates,
		Time:          at,
		DataTime:      v.at,
		// A revocation after a proven time does not reach back, unless a key
		// was compromised.
		PastTime:   proven,
		CRLs:       v.revocations,
		Revocation: validate.RequireAll,
		// Lists and certificates that leave out what RFC 5280 asks of their
		// issuers, such as a CRL number, are still evidence; the checks that
		// decide trust are not relaxed.
		LenientStructure: true,
	}
	unread, size := false, 0
	for _, der := range embedded {
		// Reading a list takes many times its size.
		if size += len(der); size > maxEmbeddedRevocation {
			unread = true
			break
		}
		if l, err := pkix.ParseCRL(der, nil); err == nil {
			o.EmbeddedCRLs = append(o.EmbeddedCRLs, l)
		} else {
			unread = true
		}
	}
	// The error restates a report that is not valid; only a call that yields
	// no report has failed.
	report, err := validate.Validate(cert, o)
	if report == nil {
		return 0, err
	}
	// A certificate that says what its key is for has to allow signatures
	// (RFC 5280, 4.2.1.3).
	usage, present, err := cert.KeyUsage()
	mayNotSign := err != nil || present && usage&(x509.KeyUsageDigitalSignature|x509.KeyUsageContentCommitment) == 0
	switch {
	case report.Revocation == validate.RevocationRevoked:
		return revoked(report, o, unread), nil
	case report.Verdict == validate.Valid:
		// Data that was passed over may have revoked a certificate, and so may
		// a responder whose own status is not known have been.
		doubtful := unread || slices.ContainsFunc(report.Chain, func(c validate.Certificate) bool {
			r := c.Revocation
			return r.Unread != "" || r.LimitReached || r.ResponderUnchecked
		})
		switch {
		case mayNotSign:
			return CertificateUntrusted, nil
		case doubtful:
			return CertificateRevocationUnknown, nil
		}
		return CertificateTrusted, nil
	case mayNotSign:
		return CertificateUntrusted, nil
	}
	anchored := len(report.Chain) > 0 && report.Chain[len(report.Chain)-1].Anchor
	if anchored && report.ChainVerdict == validate.Valid {
		return CertificateRevocationUnknown, nil
	}
	// Whether the dates are all that is wrong: judged again at a time the
	// certificate was valid.
	c, err := cert.X509()
	if err != nil {
		return CertificateUntrusted, nil
	}
	status, inside := CertificateExpired, c.NotAfter
	switch {
	case at.Before(c.NotBefore):
		status, inside = CertificateNotYetValid, c.NotBefore
	case !at.After(c.NotAfter):
		return CertificateUntrusted, nil
	}
	o.Time, o.Revocation = inside, validate.RequireNone
	again, err := validate.Validate(cert, o)
	if again == nil {
		return 0, err
	}
	if again.ChainVerdict == validate.Valid {
		return status, nil
	}
	return CertificateUntrusted, nil
}

// revoked judges a path with a revoked certificate on it. A hold can be lifted
// (RFC 5280, 5.3.1), so it is told apart, but only when nothing shows or may
// hide a revocation that stands.
func revoked(report *validate.Report, o *validate.Options, unread bool) CertificateStatus {
	supplied := slices.Concat(o.CRLs, o.EmbeddedCRLs)
	unsettled := unread || report.LimitReached
	for _, c := range report.Chain {
		r := c.Revocation
		if r.Status != validate.RevocationRevoked {
			unsettled = unsettled || r.Unread != "" || r.LimitReached
			continue
		}
		// The reason is that of the earliest revocation: a later list may
		// have made a hold final.
		if !r.HasReason || r.Reason != pkix.ReasonCertificateHold || forGood(r.CRLs, c.Certificate) {
			return CertificateRevoked
		}
		// A list that was supplied but not relied on may still be right.
		unsettled = unsettled || forGood(supplied, c.Certificate)
	}
	if unsettled {
		return CertificateRevocationUnknown
	}
	return CertificateOnHold
}

// forGood reports whether one of the lists revokes c other than by a hold.
func forGood(lists []*pkix.CRL, c *pkix.Certificate) bool {
	return slices.ContainsFunc(lists, func(l *pkix.CRL) bool {
		entry, listed := l.Lookup(c.Issuer, c.SerialNumber)
		if !listed {
			return false
		}
		reason, has, err := entry.Reason()
		return err != nil || !has || reason != pkix.ReasonCertificateHold && reason != pkix.ReasonRemoveFromCRL
	})
}
