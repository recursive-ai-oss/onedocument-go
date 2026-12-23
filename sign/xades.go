package sign

// XAdES properties are read and written by onecrypto's ades. This is the only
// file that uses it.

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"slices"
	"time"

	"recursiveai.org/go/onecrypto"
	"recursiveai.org/go/onecrypto/ades"
	"recursiveai.org/go/onecrypto/xmldsig"
)

type check uint8

const (
	checkNotRun check = iota
	checkPassed
	checkFailed
)

// xadesFinding is what the signed properties of one signature add.
type xadesFinding struct {
	// certificate says whether the signed reference to the signer's
	// certificate names the one that signed.
	certificate check
	signingTime time.Time
	// stamped is the time of the earliest signature time stamp that verified
	// and chains to a root.
	stamped time.Time
	// warnings names the weak algorithms of the time stamps.
	warnings []string
}

// signsProperties reports whether the signature signs XAdES properties of its
// own.
func signsProperties(sig *xmldsig.Signature) bool {
	if sig == nil {
		return false
	}
	for _, r := range sig.References {
		if r.Valid && !r.Element.IsZero() && is(r.Element, nsXAdES, "SignedProperties") && sig.Element.Contains(r.Element) {
			return true
		}
	}
	return false
}

func (v *verification) isRoot(c *x509.Certificate) bool {
	return c == nil || slices.ContainsFunc(v.roots, func(r *x509.Certificate) bool {
		return bytes.Equal(r.RawSubjectPublicKeyInfo, c.RawSubjectPublicKeyInfo)
	})
}

// maxTimestampText bounds the time-stamp tokens of one document, as base64
// text: checking a token takes time that grows much faster than its size, and
// real ones are a few kilobytes.
const maxTimestampText = 512 << 10

var errTimestampSize = errors.New("the time stamps are too large to check")

// affordable counts the time-stamp tokens below e against the bound.
func (v *verification) affordable(e xmldsig.Element) bool {
	descendants(e, func(c xmldsig.Element) {
		if is(c, nsXAdES, "EncapsulatedTimeStamp") {
			v.timestampText += len(c.Text())
		}
	})
	return v.timestampText <= maxTimestampText
}

// xades checks the XAdES properties of every signature of a signature
// document. The findings are in document order.
func (v *verification) xades(data []byte, resolver xmldsig.Resolver, transforms map[string]xmldsig.TransformFunc,
	certificates []*x509.Certificate) ([]xadesFinding, error) {
	limits := xmlLimits(v.lim)
	limits.AllowDuplicateIDs = true
	res, err := ades.VerifyXAdES(data, &ades.VerifyOptions{
		Roots:        v.roots,
		CRLs:         v.revocations,
		Time:         v.at,
		Certificates: certificates,
		Resolver:     resolver,
		Transforms:   transforms,
		Limits:       limits,
	})
	if res == nil {
		if errors.Is(err, onecrypto.ErrLimit) {
			return nil, limitError(err)
		}
		return nil, err
	}
	out := make([]xadesFinding, len(res.Signatures))
	for i, s := range res.Signatures {
		f := &out[i]
		f.certificate = check(s.SigningCertificate)
		if !s.SigningTime.IsZero() {
			f.signingTime = s.SigningTime.UTC().Truncate(time.Second)
		}
		for _, t := range s.Timestamps {
			for _, w := range t.Warnings {
				f.warnings = append(f.warnings, string(w.Algorithm)+": "+w.Reason)
			}
			// As for signers, an authority that is its own anchor proves
			// nothing.
			if t.Kind == ades.SignatureTimestamp && t.Status == ades.Passed && !v.isRoot(t.Certificate) && (f.stamped.IsZero() || t.Time.Before(f.stamped)) {
				f.stamped = t.Time.UTC().Truncate(time.Second)
			}
		}
	}
	return out, nil
}

// signXAdES adds a XAdES signature to data, or makes one on its own when data
// is nil.
func signXAdES(ctx context.Context, data []byte, signer xmldsig.Signer, s *signing, o *xmldsig.SignOptions) ([]byte, error) {
	a := &ades.XAdESOptions{
		// [MS-OFFCRYPTO] 2.5.2.6: an Office signature says that its policy is
		// implied.
		SignaturePolicyImplied: s.office,
		Level:                  ades.LevelB,
		References:             o.References,
		Objects:                o.Objects,
		ID:                     o.ID,
		CanonicalizationMethod: o.CanonicalizationMethod,
		SigningTime:            s.at,
		Resolver:               o.Resolver,
		Transforms:             o.Transforms,
	}
	if s.stamp != nil {
		a.Level, a.Timestamper = ades.LevelT, ades.TimestamperFunc(s.stamp)
	}
	return ades.SignXAdES(ctx, data, signer, a)
}
