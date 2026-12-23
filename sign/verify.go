package sign

import (
	"bytes"
	"context"
	"crypto/x509"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strings"
	"time"

	"recursiveai.org/go/onecrypto/pkix"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/cfbio"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/internal/zipio"
)

// VerifyOption changes how [Verify] judges signatures.
type VerifyOption interface{ verify(*verification) }

// Option is an option of both [Verify] and [Sign].
type Option interface {
	VerifyOption
	SignOption
}

type verifyOption func(*verification)

func (o verifyOption) verify(v *verification) { o(v) }

type verification struct {
	ctx   context.Context
	roots []*x509.Certificate
	crls  [][]byte
	// revocations are crls, parsed.
	revocations []*pkix.CRL
	at          time.Time
	md5         bool
	lim         diag.Limits
	// timestampText is the size of the time-stamp tokens seen so far.
	timestampText int
}

// WithRoots adds the certificates that are trusted to issue, or to be, the
// certificate of a signer or of a time-stamping authority. There are none by
// default. A certificate that itself signed, or itself stamped the time, is
// not accepted on the strength of being listed here: it needs an issuer among
// the roots, which can say whether it has been revoked. Such a certificate is
// left out of the anchors for that reason. A revocation supplied for an anchor
// can be overlooked unless the certificate of its issuer is there to check it
// against, so give the issuer as a root too.
func WithRoots(roots ...*x509.Certificate) VerifyOption {
	return verifyOption(func(v *verification) { v.roots = append(v.roots, roots...) })
}

// WithCRLs adds DER certificate revocation lists. Revocation lists carried in
// a signature are used as well.
func WithCRLs(crls ...[]byte) VerifyOption {
	return verifyOption(func(v *verification) { v.crls = append(v.crls, crls...) })
}

// WithTime sets the time of verification, which is now by default. A signature
// with a trusted time stamp is judged at the time of the stamp.
func WithTime(t time.Time) VerifyOption {
	return verifyOption(func(v *verification) { v.at = t })
}

// AllowLegacyMD5 lets the CryptoAPI signature of a binary file be Valid.
// Those signatures are made with MD5, for which documents that collide can be
// constructed, so by default they are Unchecked: a match does not show that
// the signer saw this content. It changes nothing for XML signatures.
func AllowLegacyMD5() VerifyOption {
	return verifyOption(func(v *verification) { v.md5 = true })
}

type limitsOption diag.Limits

func (o limitsOption) verify(v *verification) { v.lim = diag.Limits(o) }
func (o limitsOption) sign(s *signing)        { s.lim = diag.Limits(o) }

// WithLimits bounds what reading a document may use. The zero value of a field
// means its default.
func WithLimits(l diag.Limits) Option { return limitsOption(l) }

// Verify judges the signatures of a document held in memory: an Office Open
// XML package, an OpenDocument package or a binary Word file.
//
// The error is nil only when the document is signed as a whole; see the
// package documentation. The Report is returned along with [ErrUnsigned],
// [ErrBadSignature], [ErrUnchecked] and [ErrPartial]. It is nil when the document
// could not be judged at all: the error then matches [diag.ErrFormat],
// [diag.ErrLimit] or [diag.ErrUnsupported], or is one of reading the input. A
// revocation list of [WithCRLs] that cannot be read is [diag.ErrInvalid].
func Verify(data []byte, opts ...VerifyOption) (*Report, error) {
	return VerifyContext(context.Background(), data, opts...)
}

// VerifyContext is [Verify], abandoned between signatures when ctx is done.
func VerifyContext(ctx context.Context, data []byte, opts ...VerifyOption) (*Report, error) {
	v := &verification{ctx: ctx}
	for _, o := range opts {
		o.verify(v)
	}
	v.lim = v.lim.WithDefaults()
	if err := v.parseCRLs(); err != nil {
		return nil, err
	}
	if v.at.IsZero() {
		v.at = time.Now()
	}
	kind, err := sniff(data, v.lim)
	if err != nil {
		return nil, err
	}
	var r *Report
	switch kind {
	case kindBinary:
		r, err = v.binary(data)
	case kindPackage:
		r, err = v.ooxml(data)
	default:
		r, err = v.odf(data)
	}
	if err != nil {
		return nil, err
	}
	return r, r.Err()
}

// parseCRLs reads the caller's revocation lists before anything is judged. One
// that cannot be read is an error: it may revoke a certificate.
func (v *verification) parseCRLs() error {
	for i, der := range v.crls {
		l, err := pkix.ParseCRL(der, nil)
		if err != nil {
			e := diag.NewError(diag.ErrInvalid, "sign.revocation-list", diag.Location{},
				fmt.Sprintf("revocation list %d cannot be read", i+1))
			e.Err = err
			return e
		}
		v.revocations = append(v.revocations, l)
	}
	return nil
}

// VerifyFile is [Verify] of the file at path.
func VerifyFile(path string, opts ...VerifyOption) (*Report, error) {
	return VerifyFileContext(context.Background(), path, opts...)
}

// VerifyFileContext is [VerifyFile] under a context, as [VerifyContext].
func VerifyFileContext(ctx context.Context, path string, opts ...VerifyOption) (*Report, error) {
	data, err := readFile(path, opts)
	if err != nil {
		return nil, err
	}
	return VerifyContext(ctx, data, opts...)
}

func readFile[O any](path string, opts []O) ([]byte, error) {
	var lim diag.Limits
	for _, o := range opts {
		if l, ok := any(o).(limitsOption); ok {
			lim = diag.Limits(l)
		}
	}
	lim = lim.WithDefaults()
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, min(lim.MaxTotalSize, math.MaxInt64-1)+1))
	if err == nil && int64(len(data)) > lim.MaxTotalSize {
		err = limits.Exceeded("MaxTotalSize", lim.MaxTotalSize, diag.Location{})
	}
	return data, err
}

type documentKind uint8

const (
	kindPackage documentKind = iota
	kindODF
	kindBinary
)

func formatError(code, part, msg string) error {
	return diag.NewError(diag.ErrFormat, code, diag.Location{Part: part}, msg)
}

func unsupported(code, msg string) error {
	return diag.NewError(diag.ErrUnsupported, code, diag.Location{}, msg)
}

func sniff(data []byte, lim diag.Limits) (documentKind, error) {
	if bytes.HasPrefix(data, []byte(cfbio.Magic)) {
		return kindBinary, nil
	}
	if !bytes.HasPrefix(data, []byte("PK")) {
		head := bytes.TrimLeft(data[:min(len(data), 512)], "\xef\xbb\xbf \t\r\n")
		if bytes.HasPrefix(head, []byte("<")) {
			return 0, unsupported("sign.flat", "signatures of single-file XML documents are not supported")
		}
		return 0, formatError("sign.not-a-document", "", "the input is not a document")
	}
	z, err := zipio.NewReader(bytes.NewReader(data), int64(len(data)), lim)
	if err != nil {
		return 0, err
	}
	entries := z.Entries()
	has := func(name string) bool {
		return slices.ContainsFunc(entries, func(e *zipio.Entry) bool { return strings.EqualFold(e.Name, name) })
	}
	switch {
	case has("[Content_Types].xml"):
		return kindPackage, nil
	case has("mimetype"), has("META-INF/manifest.xml"):
		return kindODF, nil
	}
	return 0, formatError("sign.not-a-document", "", "the ZIP file is not a document")
}
