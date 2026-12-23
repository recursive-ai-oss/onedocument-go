package sign

// The signatures of VBA projects ([MS-OSHARED] 2.3.2, [MS-OVBA] 2.4.2). They
// are apart from the signatures of documents: each signs a digest of the
// project alone and is a PKCS #7 SignedData of its own.

import (
	"bytes"
	"context"
	"crypto"
	"crypto/x509"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"recursiveai.org/go/onecrypto/pkix"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/cfbio"
	"recursiveai.org/go/onedocument/ole"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/vba"
)

// MacroSignature is the judgement of one signature of a VBA project.
type MacroSignature struct {
	// Kind is the form of the signature: what of the project it signs.
	Kind vba.SignatureKind
	// Part is the part that holds it, or the stream of a binary file.
	Part      string
	Status    Status
	Integrity Integrity
	// Certificate says what is known of the signer's certificate. One whose
	// extended key usage leaves out code signing is untrusted.
	Certificate CertificateStatus
	// Signer is nil unless the signature value verified under it.
	Signer *x509.Certificate
	// SignedAt is the signer's own claim, zero when it makes none.
	SignedAt time.Time
	// TimestampedAt is the time a trusted countersignature proves, or zero.
	TimestampedAt time.Time
	// Reason says why Status is not Valid.
	Reason error
}

// MacroReport is what was found out about the signatures of a project.
type MacroReport struct {
	// Signatures lists the signatures, oldest form first.
	Signatures []*MacroSignature
}

// Err returns nil when the project is signed, every signature is valid and one
// of them is of the V3 form. Otherwise the error matches [ErrUnsigned],
// [ErrBadSignature], [ErrUnchecked] or [ErrPartial], the first that applies in that
// order: the older forms alone leave parts of a project unsigned, so they are
// partial. A nil MacroReport is ErrUnsigned.
func (r *MacroReport) Err() error {
	if r == nil || len(r.Signatures) == 0 {
		return ErrUnsigned
	}
	for _, want := range []Status{Invalid, Unchecked} {
		base := ErrUnchecked
		if want == Invalid {
			base = ErrBadSignature
		}
		for _, s := range r.Signatures {
			if s.Status == want {
				return fmt.Errorf("%w: %s: %w", base, s.Part, cmpError(s.Reason))
			}
		}
	}
	if !slices.ContainsFunc(r.Signatures, func(s *MacroSignature) bool { return s.Kind == vba.V3Signature }) {
		return fmt.Errorf("%w: only older forms of signature, which leave parts of the project unsigned", ErrPartial)
	}
	return nil
}

func cmpError(err error) error {
	if err == nil {
		return errors.New("no reason is known")
	}
	return err
}

// macroKinds are the forms, with the part, relationship and content type that
// hold each in a package.
var macroKinds = []struct {
	kind                    vba.SignatureKind
	name, relation, content string
}{
	{vba.LegacySignature, "vbaProjectSignature.bin",
		"http://schemas.microsoft.com/office/2006/relationships/vbaProjectSignature",
		"application/vnd.ms-office.vbaProjectSignature"},
	{vba.AgileSignature, "vbaProjectSignatureAgile.bin",
		"http://schemas.microsoft.com/office/2014/relationships/vbaProjectSignatureAgile",
		"application/vnd.ms-office.vbaProjectSignatureAgile"},
	{vba.V3Signature, "vbaProjectSignatureV3.bin",
		"http://schemas.microsoft.com/office/2020/07/relationships/vbaProjectSignatureV3",
		"application/vnd.ms-office.vbaProjectSignatureV3"},
}

const relationVBA = "http://schemas.microsoft.com/office/2006/relationships/vbaProject"

// macroProject returns the part of a package that holds its VBA project, or
// nil.
func macroProject(p *opc.Package) (*opc.Part, error) {
	main := p.MainPart()
	if main == nil {
		return nil, formatError("sign.no-main-part", "", "the package has no main part")
	}
	rels, err := main.Relationships()
	if err != nil {
		return nil, err
	}
	if rel, ok := rels.First(relationVBA); ok {
		return rels.Part(rel), nil
	}
	return nil, nil
}

// VerifyMacros judges the signatures of the VBA project of a document held in
// memory: a macro-enabled Office Open XML or XLSB package, or a binary Word,
// Excel or PowerPoint file. A binary workbook or presentation has a place for
// the legacy form alone, so one whose signature is valid still reports
// [ErrPartial]: [MacroSignature.Status] says how that signature was judged. It takes [WithRoots], [WithCRLs], [WithTime],
// [AllowLegacyMD5] and [WithLimits], judging certificates as [Verify] does.
// A signing certificate with an extended key usage has to allow code signing,
// and a time counts as proven only by a countersignature of a trusted
// time-stamping authority.
//
// The signatures cover the source of a project and what describes it, not the
// compiled code an application may keep and run in its place.
//
// The error is [MacroReport.Err]. The report is nil when the document could not
// be judged at all. An encrypted file is not supported, except a binary
// workbook in which a signature can be seen.
func VerifyMacros(data []byte, opts ...VerifyOption) (*MacroReport, error) {
	return VerifyMacrosContext(context.Background(), data, opts...)
}

// VerifyMacrosContext is [VerifyMacros] that ends with the error of ctx, and
// no report, once ctx is done.
func VerifyMacrosContext(ctx context.Context, data []byte, opts ...VerifyOption) (*MacroReport, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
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
	var r *MacroReport
	var err error
	if bytes.HasPrefix(data, []byte(cfbio.Magic)) {
		r, err = v.binaryMacros(data)
	} else {
		r, err = v.packageMacros(data)
	}
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if err != nil {
		return nil, err
	}
	return r, r.Err()
}

func (v *verification) packageMacros(data []byte) (*MacroReport, error) {
	p, err := opc.OpenBytes(data, opc.WithLimits(v.lim))
	if err != nil {
		return nil, err
	}
	defer p.Close()
	r := &MacroReport{}
	part, err := macroProject(p)
	if err != nil || part == nil {
		return r, err
	}
	project, err := part.Data()
	if err != nil {
		return nil, err
	}
	f, fileErr := ole.OpenBytes(project, ole.WithLimits(v.lim))
	if errors.Is(fileErr, diag.ErrLimit) {
		return nil, fileErr
	}
	rels, err := part.Relationships()
	if err != nil {
		return nil, err
	}
	seen := map[vba.SignatureKind]bool{}
	for rel := range rels.All() {
		if err := v.ctx.Err(); err != nil {
			return nil, err
		}
		target := rels.Part(rel)
		for _, k := range macroKinds {
			if rel.Type != k.relation && (target == nil || target.ContentType() != k.content) {
				continue
			}
			// A package holds at most one signature of each form; a second
			// is never judged in place of the first.
			if seen[k.kind] {
				return nil, errMacroRepeated
			}
			seen[k.kind] = true
			var blob []byte
			s := &MacroSignature{Kind: k.kind}
			if target != nil {
				s.Part = target.Name()
				if blob, err = target.Data(); err != nil {
					return nil, err
				}
			}
			if err := v.macro(s, blob, f, "", fileErr); err != nil {
				return nil, err
			}
			r.Signatures = append(r.Signatures, s)
			break
		}
	}
	slices.SortFunc(r.Signatures, func(a, b *MacroSignature) int { return int(a.Kind) - int(b.Kind) })
	return r, nil
}

func (v *verification) binaryMacros(data []byte) (*MacroReport, error) {
	f, err := ole.OpenBytes(data, ole.WithLimits(v.lim))
	if err != nil {
		return nil, err
	}
	if _, ok := f.Stat("/EncryptedPackage"); ok {
		return nil, unsupported("sign.encrypted", "the file is encrypted")
	}
	project, err := vba.FindStoredProject(f, vba.WithLimits(v.lim))
	if err != nil {
		return nil, err
	}
	r := &MacroReport{}
	if project == nil {
		return r, nil
	}
	part := "/\x05DocumentSummaryInformation"
	if _, ok := f.Stat("/WordDocument"); ok {
		part = "/WordDocument"
	}
	for i, stored := range project.Signatures {
		if err := v.ctx.Err(); err != nil {
			return nil, err
		}
		// Signatures of one form are next to each other.
		if i > 0 && stored.Kind == project.Signatures[i-1].Kind {
			return nil, errMacroRepeated
		}
		s := &MacroSignature{Kind: stored.Kind, Part: part}
		if err := v.macro(s, stored.Data, project.File, project.Root, nil); err != nil {
			return nil, err
		}
		r.Signatures = append(r.Signatures, s)
	}
	return r, nil
}

var errMacroRepeated = formatError("sign.macro-signature-repeated", "", "there are two signatures of one form")

// macro judges one signature over the project at root in f.
func (v *verification) macro(s *MacroSignature, blob []byte, f *ole.File, root string, fileErr error) error {
	x := &state{integrity: IntegrityOK}
	var (
		signer        *pkix.Certificate
		intermediates []*pkix.Certificate
		at, proven    = v.at, false
	)
	signed, err := parseMacroSignature(blob)
	switch {
	case errors.Is(err, diag.ErrLimit):
		x.unchecked(err)
	case err != nil:
		x.broken(err)
	case signed.second != (s.Kind != vba.LegacySignature):
		x.broken(errors.New("the signature is not built as its form requires"))
	default:
		if err := v.macroDigest(x, s.Kind, signed, f, root, fileErr); err != nil {
			return err
		}
		result, err := v.macroValue(x, signed)
		if err != nil {
			return err
		}
		if result != nil {
			signer, intermediates = result.signer, result.certificates
			s.SignedAt = result.signedAt
			for _, stamp := range result.stamps {
				status, err := v.trust(stamp.certificate, intermediates, nil, stamp.at, false)
				if err != nil {
					return err
				}
				if status == CertificateTrusted && stamps(stamp.certificate) && (!proven || stamp.at.Before(at)) {
					at, proven, s.TimestampedAt = stamp.at, true, stamp.at
				}
			}
		}
	}
	if signer != nil {
		if s.Signer, err = signer.X509(); err != nil {
			s.Signer = nil
			x.unchecked(errors.New("the certificate cannot be read"))
		}
		if s.Certificate, err = v.trust(signer, intermediates, nil, at, proven); err != nil {
			return err
		}
		if s.Signer != nil && s.Certificate == CertificateTrusted && !signsCode(s.Signer) {
			s.Certificate = CertificateUntrusted
		}
	}
	s.Integrity, s.Reason = x.integrity, x.reason
	switch {
	case s.Integrity == IntegrityBroken:
		s.Status = Invalid
	case s.Integrity == IntegrityOK && s.Certificate == CertificateTrusted:
		s.Status = Valid
	default:
		s.Status = Unchecked
		if s.Reason == nil {
			s.Reason = fmt.Errorf("the certificate is %s", s.Certificate)
		}
	}
	return nil
}

// signsCode follows [MS-OSHARED] 2.3.2.4.6.1: either code signing is among the
// extended key usages, or there are none.
func signsCode(c *x509.Certificate) bool {
	return len(c.ExtKeyUsage) == 0 && len(c.UnknownExtKeyUsage) == 0 ||
		slices.Contains(c.ExtKeyUsage, x509.ExtKeyUsageCodeSigning)
}

// stamps follows 2.3.2.4.6.2.
func stamps(c *pkix.Certificate) bool {
	full, err := c.X509()
	return err == nil && slices.Contains(full.ExtKeyUsage, x509.ExtKeyUsageTimeStamping)
}

// macroDigest compares the digest signed with that of the project.
func (v *verification) macroDigest(x *state, kind vba.SignatureKind, signed *macroSigned, f *ole.File, root string, fileErr error) error {
	// The content hash of the legacy form is MD5 whatever the signature says
	// ([MS-OSHARED] 4.4).
	algorithm := signed.digestAlgorithm
	if kind == vba.LegacySignature {
		algorithm = crypto.MD5
	}
	switch {
	case fileErr != nil:
		x.unchecked(errors.New("the project cannot be read"))
		return nil
	case algorithm == 0 || !algorithm.Available():
		x.unchecked(errors.New("the digest algorithm is not supported"))
		return nil
	}
	sum, err := macroHash(f, root, kind, algorithm, v.lim)
	switch {
	case errors.Is(err, diag.ErrLimit):
		return err
	case err != nil:
		x.unchecked(err)
	case !bytes.Equal(sum, signed.digest):
		x.broken(errors.New("the project is not the one that was signed"))
	}
	return nil
}

func macroHash(f *ole.File, root string, kind vba.SignatureKind, algorithm crypto.Hash, lim diag.Limits) ([]byte, error) {
	h := algorithm.New()
	if err := vba.WriteSignedContent(h, f, root, kind, vba.WithLimits(lim)); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

// SignMacros signs the VBA project of a document held in memory and returns it
// with the signatures; signatures the project had are replaced. In a
// macro-enabled Office Open XML or XLSB package every other part is kept byte
// for byte. In a binary Word, Excel or PowerPoint file every other stream is
// kept, but the compound file around them is laid out anew.
//
// It writes the legacy, agile and V3 forms, as applications that predate the V3
// form read the older ones; [WithMacroKinds] chooses otherwise. A binary
// workbook or presentation has a place for the legacy form alone, which is
// what it gets; asking it for another is [diag.ErrUnsupported]. That form
// leaves parts of a project unsigned, so [VerifyMacros] reports [ErrPartial]
// for it.
//
// It takes [WithSigningTime], [WithDigest], [WithChain], [WithRandom] and
// [WithLimits]. The legacy form digests the project with MD5, as its
// definition requires, under a signature of the digest chosen. No time stamp
// is added. A document without a project is an error matching [diag.ErrInvalid],
// as are the options that only documents take; an encrypted file, and a damaged
// binary file, are [diag.ErrUnsupported].
//
// A signature of the document covers the project's signatures too, so sign the
// macros first.
func SignMacros(data []byte, key crypto.Signer, cert *x509.Certificate, opts ...SignOption) ([]byte, error) {
	return SignMacrosContext(context.Background(), data, key, cert, opts...)
}

// SignMacrosContext is [SignMacros] that ends with the error of ctx, and no
// document, once ctx is done.
func SignMacrosContext(ctx context.Context, data []byte, key crypto.Signer, cert *x509.Certificate, opts ...SignOption) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	signed, err := signMacros(ctx, data, key, cert, opts)
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	return signed, err
}

func signMacros(ctx context.Context, data []byte, key crypto.Signer, cert *x509.Certificate, opts []SignOption) ([]byte, error) {
	s := &signing{hash: crypto.SHA256, ctx: ctx}
	for _, o := range opts {
		o.sign(s)
	}
	s.lim = s.lim.WithDefaults()
	if s.at.IsZero() {
		s.at = time.Now()
	}
	s.at = s.at.UTC().Truncate(time.Second)
	if s.xades || s.stamp != nil || len(s.exclude) > 0 || s.comments != "" {
		return nil, invalid("XAdES, time stamps, exclusions and comments are for signatures of documents")
	}
	signer, err := s.signer(key, cert)
	if err != nil {
		return nil, err
	}
	if bytes.HasPrefix(data, []byte(cfbio.Magic)) {
		return s.signBinaryMacros(data, signer.Key, cert)
	}
	p, err := opc.OpenBytes(data, opc.WithLimits(s.lim))
	if err != nil {
		return nil, err
	}
	defer p.Close()
	if p.Flat() {
		return nil, unsupported("sign.flat", "single-file documents cannot be signed")
	}
	part, err := macroProject(p)
	if err != nil {
		return nil, err
	}
	if part == nil {
		return nil, invalid("the document has no VBA project")
	}
	project, err := part.Data()
	if err != nil {
		return nil, err
	}
	f, err := ole.OpenBytes(project, ole.WithLimits(s.lim))
	if err != nil {
		return nil, err
	}
	kinds := s.macroKinds
	if kinds == nil {
		kinds = []vba.SignatureKind{vba.LegacySignature, vba.AgileSignature, vba.V3Signature}
	}
	rels, err := part.Relationships()
	if err != nil {
		return nil, err
	}
	for _, rel := range slices.Collect(rels.All()) {
		target := rels.Part(rel)
		for _, k := range macroKinds {
			if rel.Type == k.relation || target != nil && target.ContentType() == k.content {
				if target != nil {
					p.Remove(target.Name())
				}
				rels.Remove(rel.ID)
				break
			}
		}
	}
	folder := part.Name()[:strings.LastIndexByte(part.Name(), '/')+1]
	for _, k := range macroKinds {
		if err := s.ctx.Err(); err != nil {
			return nil, err
		}
		if !slices.Contains(kinds, k.kind) {
			continue
		}
		info, err := s.macroSignature(signer.Key, cert, f, "", k.kind)
		if err != nil {
			return nil, err
		}
		if p.Part(folder+k.name) != nil {
			return nil, formatError("sign.macro-signature-name", "", "another part has the name of a signature")
		}
		added, err := p.Add(folder+k.name, k.content, info)
		if err != nil {
			return nil, err
		}
		rels.Add(k.relation, added)
	}
	var out bytes.Buffer
	if _, err := p.WriteTo(&out); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// macroSignature makes the DigSigInfoSerialized of one form over the project
// at root in f.
func (s *signing) macroSignature(key crypto.Signer, cert *x509.Certificate, f *ole.File, root string,
	kind vba.SignatureKind) ([]byte, error) {
	algorithm := s.hash
	if kind == vba.LegacySignature {
		algorithm = crypto.MD5
	}
	sum, err := macroHash(f, root, kind, algorithm, s.lim)
	if err != nil {
		return nil, err
	}
	pkcs7, err := s.macroPKCS7(key, cert, kind, sum)
	if err != nil {
		return nil, err
	}
	return digSigInfo(pkcs7, cert.Raw), nil
}

func (s *signing) signBinaryMacros(data []byte, key crypto.Signer, cert *x509.Certificate) ([]byte, error) {
	f, err := ole.OpenBytes(data, ole.WithLimits(s.lim))
	if err != nil {
		return nil, err
	}
	if _, ok := f.Stat("/EncryptedPackage"); ok {
		return nil, unsupported("sign.encrypted", "the file is encrypted")
	}
	project, err := vba.FindStoredProject(f, vba.WithLimits(s.lim))
	if err != nil {
		return nil, err
	}
	if project == nil {
		return nil, invalid("the document has no VBA project")
	}
	kinds := s.macroKinds
	if kinds == nil {
		kinds = []vba.SignatureKind{vba.LegacySignature}
		if _, ok := f.Stat("/WordDocument"); ok {
			kinds = append(kinds, vba.AgileSignature, vba.V3Signature)
		}
	}
	var signatures []vba.StoredSignature
	for _, k := range macroKinds {
		if err := s.ctx.Err(); err != nil {
			return nil, err
		}
		if !slices.Contains(kinds, k.kind) {
			continue
		}
		info, err := s.macroSignature(key, cert, project.File, project.Root, k.kind)
		if err != nil {
			return nil, err
		}
		signatures = append(signatures, vba.StoredSignature{Kind: k.kind, Data: info})
	}
	if err := vba.StoreSignatures(f, signatures, vba.WithLimits(s.lim)); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if _, err := f.WriteTo(&out); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// WithMacroKinds sets the forms of signature [SignMacros] writes; by default
// all that the document has a place for. [Sign] ignores it.
func WithMacroKinds(kinds ...vba.SignatureKind) SignOption {
	return signOption(func(s *signing) { s.macroKinds = append([]vba.SignatureKind{}, kinds...) })
}
