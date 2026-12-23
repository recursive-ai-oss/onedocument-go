package sign

// The structures of a VBA signature ([MS-OSHARED] 2.3.2) and its PKCS #7
// SignedData. What is signed is a SEQUENCE rather than the OCTET STRING of
// CMS, so the message is taken apart here: the signature value and the
// certificates are judged by onecrypto's cms over the same message without its
// content.

import (
	"bytes"
	"crypto"
	"crypto/x509"
	"encoding/asn1"
	"encoding/binary"
	"errors"
	"time"

	"recursiveai.org/go/onecrypto"
	"recursiveai.org/go/onecrypto/cms"
	"recursiveai.org/go/onecrypto/pkix"
	"recursiveai.org/go/onecrypto/policy"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/vba"
)

// maxMacroSignature bounds one signature with its certificates and time
// stamps.
const maxMacroSignature = 1 << 20

var (
	oidSignedData = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 2}
	// SpcIndirectDataContent and its two types of data (2.3.2.4.3).
	oidIndirectData = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 311, 2, 1, 4}
	oidSigData      = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 311, 2, 1, 29}
	oidSigDataV2    = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 311, 2, 1, 31}
)

var digestOIDs = []struct {
	hash crypto.Hash
	oid  asn1.ObjectIdentifier
}{
	{crypto.MD5, asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 5}},
	{crypto.SHA1, asn1.ObjectIdentifier{1, 3, 14, 3, 2, 26}},
	{crypto.SHA256, asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 1}},
	{crypto.SHA384, asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 2}},
	{crypto.SHA512, asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 3}},
}

func digestOf(oid asn1.ObjectIdentifier) crypto.Hash {
	for _, d := range digestOIDs {
		if d.oid.Equal(oid) {
			return d.hash
		}
	}
	return 0
}

type algorithmIdentifier struct {
	Algorithm  asn1.ObjectIdentifier
	Parameters asn1.RawValue `asn1:"optional"`
}

type digestInfo struct {
	Algorithm algorithmIdentifier
	Digest    []byte
}

type spcAttribute struct {
	Type  asn1.ObjectIdentifier
	Value asn1.RawValue `asn1:"optional"`
}

type indirectData struct {
	Data   spcAttribute
	Digest digestInfo
}

// sigFormat is SigFormatDescriptorV1.
type sigFormat struct{ Size, Version, Format int }

// sigData is SigDataV1Serialized.
type sigData struct {
	AlgorithmIDSize, CompiledHashSize, SourceHashSize       int
	AlgorithmIDOffset, CompiledHashOffset, SourceHashOffset int
	AlgorithmID                                             asn1.ObjectIdentifier
	CompiledHash, SourceHash                                []byte
}

var errMacroSignature = errors.New("the signature is damaged")

// digSigBytes finds the PKCS #7 message in a DigSigInfoSerialized, bare or
// within a DigSigBlob or WordSigBlob (2.3.2.1 to 2.3.2.3).
func digSigBytes(b []byte) ([]byte, error) {
	le := binary.LittleEndian
	if len(b) < 16 {
		return nil, errMacroSignature
	}
	// Offsets count from the start of a wrapper, which has eight bytes before
	// the structure; a structure on its own keeps them as if it had one.
	info, base := b, []int{-8, 0}
	switch {
	case le.Uint32(b[4:]) == 8:
		info, base = b[8:], []int{0}
	case le.Uint32(b[6:]) == 8:
		info, base = b[10:], []int{2}
	}
	if len(info) < 8 {
		return nil, errMacroSignature
	}
	n, offset := int64(le.Uint32(info)), int64(le.Uint32(info[4:]))
	if n > maxMacroSignature {
		return nil, limits.Exceeded("MaxPartSize", maxMacroSignature, diag.Location{})
	}
	for _, shift := range base {
		at := offset + int64(shift)
		if n > 0 && at >= 0 && at <= int64(len(b))-n && b[at] == 0x30 {
			return b[at : at+n], nil
		}
	}
	return nil, errMacroSignature
}

// digSigInfo builds a DigSigInfoSerialized with the certificate store that
// follows the signature (2.3.2.5.5).
func digSigInfo(pkcs7, certificate []byte) []byte {
	le := binary.LittleEndian
	var store []byte
	for _, v := range []uint32{0, 0x54524543, 0x20, 1, uint32(len(certificate))} {
		store = le.AppendUint32(store, v)
	}
	store = append(store, certificate...)
	store = append(store, make([]byte, 12)...)
	// The header is 36 bytes, and offsets count the 8 of a DigSigBlob.
	const start = 8 + 36
	signature := uint32(len(pkcs7))
	certificates := start + signature
	name := certificates + uint32(len(store))
	var out []byte
	for _, v := range []uint32{signature, start, uint32(len(store)), certificates, 0, name, 0, 0, name + 2} {
		out = le.AppendUint32(out, v)
	}
	out = append(append(out, pkcs7...), store...)
	return append(out, 0, 0, 0, 0)
}

// elements splits the contents of a constructed value.
func elements(b []byte) ([]asn1.RawValue, error) {
	var out []asn1.RawValue
	for len(b) > 0 {
		var v asn1.RawValue
		rest, err := asn1.Unmarshal(b, &v)
		if err != nil || len(out) == 16 {
			return nil, errMacroSignature
		}
		out, b = append(out, v), rest
	}
	return out, nil
}

func wrap(class, tag int, content ...[]byte) ([]byte, error) {
	return asn1.Marshal(asn1.RawValue{Class: class, Tag: tag, IsCompound: true, Bytes: bytes.Join(content, nil)})
}

func sequence(content ...[]byte) ([]byte, error) {
	return wrap(asn1.ClassUniversal, asn1.TagSequence, content...)
}

// signedMessage is a ContentInfo of SignedData, taken apart.
type signedMessage struct {
	// fields are those of SignedData; the third is the encapsulated content.
	fields []asn1.RawValue
}

func parseMessage(b []byte) (*signedMessage, error) {
	// The explicit tag of a RawValue is left on it, so Content is the [0].
	var outer struct {
		Type    asn1.ObjectIdentifier
		Content asn1.RawValue
	}
	// Bytes may follow, as a part may be padded.
	if _, err := asn1.Unmarshal(b, &outer); err != nil || !outer.Type.Equal(oidSignedData) {
		return nil, errMacroSignature
	}
	var data asn1.RawValue
	if _, err := asn1.Unmarshal(outer.Content.Bytes, &data); err != nil {
		return nil, errMacroSignature
	}
	fields, err := elements(data.Bytes)
	if err != nil || len(fields) < 4 {
		return nil, errMacroSignature
	}
	return &signedMessage{fields}, nil
}

// with returns the message with another encapsulated content.
func (m *signedMessage) with(version int, content []byte) ([]byte, error) {
	var parts [][]byte
	for i, f := range m.fields {
		switch {
		case i == 0 && version != 0:
			v, err := asn1.Marshal(version)
			if err != nil {
				return nil, err
			}
			parts = append(parts, v)
		case i == 2:
			parts = append(parts, content)
		default:
			parts = append(parts, f.FullBytes)
		}
	}
	data, err := sequence(parts...)
	if err != nil {
		return nil, err
	}
	explicit, err := wrap(asn1.ClassContextSpecific, 0, data)
	if err != nil {
		return nil, err
	}
	oid, err := asn1.Marshal(oidSignedData)
	if err != nil {
		return nil, err
	}
	return sequence(oid, explicit)
}

// macroSigned is what one signature says.
type macroSigned struct {
	// second marks SpcIndirectDataContentV2.
	second          bool
	digestAlgorithm crypto.Hash
	digest          []byte
	// content are the bytes the signature's message digest is of: the
	// contents of the SEQUENCE (PKCS #7 9.3).
	content []byte
	// detached is the message without its content.
	detached []byte
}

func parseMacroSignature(blob []byte) (*macroSigned, error) {
	b, err := digSigBytes(blob)
	if err != nil {
		return nil, err
	}
	m, err := parseMessage(b)
	if err != nil {
		return nil, err
	}
	var encapsulated struct {
		Type    asn1.ObjectIdentifier
		Content asn1.RawValue
	}
	if _, err := asn1.Unmarshal(m.fields[2].FullBytes, &encapsulated); err != nil || !encapsulated.Type.Equal(oidIndirectData) {
		return nil, errMacroSignature
	}
	var data indirectData
	if rest, err := asn1.Unmarshal(encapsulated.Content.Bytes, &data); err != nil || len(rest) > 0 {
		return nil, errMacroSignature
	}
	var body asn1.RawValue
	if _, err := asn1.Unmarshal(encapsulated.Content.Bytes, &body); err != nil {
		return nil, errMacroSignature
	}
	out := &macroSigned{content: body.Bytes}
	switch {
	case data.Data.Type.Equal(oidSigData):
		out.digestAlgorithm = digestOf(data.Digest.Algorithm.Algorithm)
		out.digest = data.Digest.Digest
	case data.Data.Type.Equal(oidSigDataV2):
		var source sigData
		if _, err := asn1.Unmarshal(data.Digest.Digest, &source); err != nil {
			return nil, errMacroSignature
		}
		out.second = true
		out.digestAlgorithm = digestOf(source.AlgorithmID)
		out.digest = source.SourceHash
	default:
		return nil, errMacroSignature
	}
	only, err := asn1.Marshal(oidIndirectData)
	if err != nil {
		return nil, err
	}
	if only, err = sequence(only); err != nil {
		return nil, err
	}
	if out.detached, err = m.with(0, only); err != nil {
		return nil, err
	}
	return out, nil
}

type countersigned struct {
	certificate *pkix.Certificate
	at          time.Time
}

type macroChecked struct {
	signer       *pkix.Certificate
	certificates []*pkix.Certificate
	signedAt     time.Time
	stamps       []countersigned
}

// macroValue checks the signature value and the signed attributes. The result
// is nil when they do not verify.
func (v *verification) macroValue(x *state, signed *macroSigned) (*macroChecked, error) {
	p := policy.Standard()
	if v.md5 {
		p.AllowExistingMD5()
	}
	result, err := cms.VerifyDetached(bytes.NewReader(signed.detached), bytes.NewReader(signed.content),
		&cms.VerifyOptions{
			SignatureOnly: true, Time: v.at, Policy: p,
			// What a certificate may be used for is judged here ([MS-OSHARED]
			// 2.3.2.4.6), not by the default for signed mail.
			KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
		})
	if result == nil {
		switch {
		case errors.Is(err, onecrypto.ErrLimit):
			return nil, limitError(err)
		case errors.Is(err, onecrypto.ErrUnsupported), errors.Is(err, onecrypto.ErrPolicy):
			x.unchecked(err)
		default:
			x.broken(errMacroSignature)
		}
		return nil, nil
	}
	if len(result.Signers) != 1 {
		x.broken(errors.New("the signature does not have one signer"))
		return nil, nil
	}
	s := result.Signers[0]
	if !s.SignatureValid {
		why := s.SignatureError
		if errors.Is(why, onecrypto.ErrUnsupported) || errors.Is(why, onecrypto.ErrPolicy) {
			x.unchecked(why)
		} else {
			x.broken(errors.New("the signature does not verify"))
		}
		return nil, nil
	}
	out := &macroChecked{signer: s.PKIXCertificate, certificates: result.Certificates, signedAt: s.SigningTime}
	for _, c := range s.Countersignatures {
		if c.PKIXCertificate != nil && !c.SigningTime.IsZero() && countersignatureHolds(c) {
			out.stamps = append(out.stamps, countersigned{c.PKIXCertificate, c.SigningTime})
		}
	}
	return out, nil
}

// countersignatureHolds reports a countersignature that verifies. 2.3.2.4.5
// gives it a content type attribute, which RFC 5652 11.4 forbids: that one
// finding is passed over when the signature itself was checked and passed.
func countersignatureHolds(c *cms.SignerResult) bool {
	if c.SignatureValid {
		return true
	}
	checked, other := false, false
	for _, check := range c.Checks {
		switch {
		case check.Status == cms.CheckFailed && check.Rule != "content-type":
			other = true
		case check.Status == cms.CheckPassed && check.Rule == "signature":
			checked = true
		}
	}
	return checked && !other
}

// macroPKCS7 signs the digest of a project.
func (s *signing) macroPKCS7(key crypto.Signer, cert *x509.Certificate, kind vba.SignatureKind, digest []byte) ([]byte, error) {
	var oid asn1.ObjectIdentifier
	for _, d := range digestOIDs {
		if d.hash == s.hash {
			oid = d.oid
		}
	}
	algorithm := algorithmIdentifier{Algorithm: oid, Parameters: asn1.NullRawValue}
	data := indirectData{Data: spcAttribute{Type: oidSigData}, Digest: digestInfo{algorithm, digest}}
	value := []byte{}
	if kind != vba.LegacySignature {
		data.Data.Type = oidSigDataV2
		// The size of the descriptor is that of its own encoding.
		format, err := asn1.Marshal(sigFormat{11, 1, 1})
		if err != nil {
			return nil, err
		}
		value = format
		id, err := asn1.Marshal(oid)
		if err != nil {
			return nil, err
		}
		// Every number is under 128, so each takes three bytes: the
		// identifier starts after the header and six of them.
		const idAt = 2 + 6*3
		source := sigData{
			AlgorithmIDSize: len(id) - 2, SourceHashSize: len(digest),
			AlgorithmIDOffset: idAt, SourceHashOffset: idAt + len(id) + 2,
			AlgorithmID: oid, CompiledHash: []byte{}, SourceHash: digest,
		}
		if data.Digest.Digest, err = asn1.Marshal(source); err != nil {
			return nil, err
		}
	}
	octets, err := asn1.Marshal(value)
	if err != nil {
		return nil, err
	}
	wrapped, err := wrap(asn1.ClassContextSpecific, 0, octets)
	if err != nil {
		return nil, err
	}
	data.Data.Value = asn1.RawValue{FullBytes: wrapped}
	content, err := asn1.Marshal(data)
	if err != nil {
		return nil, err
	}
	var body asn1.RawValue
	if _, err := asn1.Unmarshal(content, &body); err != nil {
		return nil, err
	}
	h := s.hash.New()
	h.Write(body.Bytes)
	detached, err := cms.SignDigest(s.hash, h.Sum(nil),
		[]cms.Signer{{Certificate: cert, Key: key, Chain: s.chain, Hash: s.hash}},
		&cms.SignOptions{ContentType: oidIndirectData, SigningTime: s.at})
	if err != nil {
		e := diag.NewError(diag.ErrInvalid, "sign.failed", diag.Location{}, "the signature could not be made")
		e.Err = err
		return nil, e
	}
	m, err := parseMessage(detached)
	if err != nil {
		return nil, err
	}
	explicit, err := wrap(asn1.ClassContextSpecific, 0, content)
	if err != nil {
		return nil, err
	}
	kindOID, err := asn1.Marshal(oidIndirectData)
	if err != nil {
		return nil, err
	}
	encapsulated, err := sequence(kindOID, explicit)
	if err != nil {
		return nil, err
	}
	// PKCS #7 1.5 numbers its SignedData 1.
	return m.with(1, encapsulated)
}
