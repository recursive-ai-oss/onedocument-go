package sign

// The CryptoAPI signatures of binary files ([MS-OFFCRYPTO] 2.5.1). They are
// only verified. Their digests are MD5, so the standard library computes and
// checks them; the certificate is judged like any other.

import (
	"bytes"
	"cmp"
	"crypto"
	"crypto/md5"
	"crypto/rsa"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"recursiveai.org/go/onecrypto/pkix"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/cfbio"
	"recursiveai.org/go/onedocument/internal/limits"
)

const (
	signatureStream = "_signatures"
	// maxSignatureStream bounds a CryptoAPI signature structure, which holds
	// a few certificates and signature values.
	maxSignatureStream = 1 << 20
)

var errMD5 = errors.New("the signature is made with MD5, which does not show what the signer saw")

func (v *verification) binary(data []byte) (*Report, error) {
	f, err := cfbio.NewReader(bytes.NewReader(data), int64(len(data)), v.lim)
	if err != nil {
		return nil, err
	}
	root := map[string]bool{}
	for _, e := range f.List("") {
		root[strings.ToLower(e.Name)] = true
	}
	if root["encryptedpackage"] {
		return nil, unsupported("sign.encrypted", "the file is encrypted: decrypt it to verify its signatures")
	}
	r := &Report{Defects: f.Defects()}
	// XML signatures of binary files are not judged, and are not ignored.
	for _, e := range f.List("_xmlsignatures") {
		if len(r.Signatures) == maxSignatures {
			return nil, limits.Exceeded("MaxSignatures", maxSignatures, diag.Location{Part: "_xmlsignatures"})
		}
		s := &Signature{Part: "/_xmlsignatures/" + e.Name}
		s.conclude(&state{IntegrityUnchecked, errors.New("XML signatures of binary files are not supported")})
		r.Signatures = append(r.Signatures, s)
	}
	if !root[signatureStream] {
		return r, nil
	}
	if e, ok := f.Stat(signatureStream); ok && e.Size > maxSignatureStream {
		return nil, limits.Exceeded("MaxSignatureStream", maxSignatureStream, diag.Location{Part: signatureStream})
	}
	stream, err := f.ReadFile(signatureStream)
	if err != nil {
		return nil, err
	}
	certificates, intermediates, err := signatureRecords(stream)
	if err != nil {
		return nil, err
	}
	// Workbooks and presentations filter a stream before hashing it, which is
	// not supported.
	var cannot error
	if !root["worddocument"] || root["workbook"] || root["book"] || root["powerpoint document"] {
		cannot = errors.New("only the signatures of binary Word files are supported")
	}
	var hash []byte
	if cannot == nil {
		if hash, err = fileHash(f, v.lim); err != nil {
			return nil, err
		}
	}
	for _, c := range certificates {
		if len(r.Signatures) == maxSignatures {
			return nil, limits.Exceeded("MaxSignatures", maxSignatures, diag.Location{Part: signatureStream})
		}
		s, err := v.cryptoAPI(c, intermediates, hash, cannot)
		if err != nil {
			return nil, err
		}
		r.Signatures = append(r.Signatures, s)
	}
	return r, nil
}

func (v *verification) cryptoAPI(rec signatureRecord, intermediates []*pkix.Certificate, hash []byte, cannot error) (*Signature, error) {
	s := &Signature{Part: "/" + signatureStream, Level: LevelCryptoAPI, SignedAt: rec.signed()}
	cert, err := x509.ParseCertificate(rec.certificate)
	full, err2 := pkix.ParseCertificate(rec.certificate, nil)
	if err != nil || err2 != nil {
		s.conclude(&state{IntegrityUnchecked, errors.New("the certificate cannot be read")})
		return s, nil
	}
	x := &state{integrity: IntegrityOK}
	key, isRSA := cert.PublicKey.(*rsa.PublicKey)
	switch {
	case cannot != nil:
		x.unchecked(cannot)
	// 2.5.1.2: MD5 is the only algorithm.
	case rec.algorithm != 0x8003 || !isRSA || key.N.BitLen() < 1024:
		x.unchecked(errors.New("the algorithm or key is not supported"))
	default:
		digest := md5.Sum(append(slices.Clip(hash), rec.signTime...))
		value := slices.Clone(rec.signature)
		slices.Reverse(value) // stored little-endian
		if rsa.VerifyPKCS1v15(key, crypto.MD5, digest[:], value) != nil {
			x.broken(errChanged)
		} else {
			s.Signer = cert
		}
	}
	if s.Signer != nil || x.integrity == IntegrityUnchecked {
		var err error
		if s.Certificate, err = v.trust(full, intermediates, nil, v.at, false); err != nil {
			return nil, err
		}
	}
	s.conclude(x)
	if s.Status == Valid && !v.md5 {
		s.Status, s.Reason = Unchecked, errMD5
	}
	return s, nil
}

// signatureRecord is a CertificateInfo structure (2.5.1.2).
type signatureRecord struct {
	signTime    []byte
	algorithm   uint32
	signature   []byte
	certificate []byte
}

// signed is the time of signing: a FILETIME with the high half first
// (2.5.1.1).
func (r signatureRecord) signed() time.Time {
	ticks := uint64(binary.LittleEndian.Uint32(r.signTime))<<32 | uint64(binary.LittleEndian.Uint32(r.signTime[4:]))
	// Ticks of 100 ns from 1601; past year 9999 is no date.
	const unixEpoch = 11644473600
	seconds := int64(ticks/10_000_000) - unixEpoch
	if ticks == 0 || seconds > 253402300799 {
		return time.Time{}
	}
	return time.Unix(seconds, 0).UTC()
}

var errSignatureStream = formatError("sign.signature-stream", signatureStream, "the signature stream is damaged")

// cut takes n bytes from the front of b.
func cut(b *[]byte, n uint64) ([]byte, error) {
	if n > uint64(len(*b)) {
		return nil, errSignatureStream
	}
	out := (*b)[:n]
	*b = (*b)[n:]
	return out, nil
}

func word(b *[]byte) (uint32, error) {
	w, err := cut(b, 4)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(w), nil
}

// signatureRecords reads the CryptoAPI digital signature structure (2.5.1.3).
func signatureRecords(b []byte) (records []signatureRecord, intermediates []*pkix.Certificate, err error) {
	n, err := word(&b)
	if err != nil {
		return nil, nil, err
	}
	store, err := cut(&b, uint64(n))
	if err != nil {
		return nil, nil, err
	}
	intermediates = certificateStore(store)
	if _, err = word(&b); err != nil { // reserved
		return nil, nil, err
	}
	for {
		length, err := word(&b)
		if err != nil {
			return nil, nil, err
		}
		if length == 0 {
			return records, intermediates, nil
		}
		body, err := cut(&b, uint64(length))
		if err != nil || len(body) < 52 || len(records) == maxSignatures {
			return nil, nil, errSignatureStream
		}
		at := func(i int) uint64 { return uint64(binary.LittleEndian.Uint32(body[i:])) }
		rest := body[52:]
		// The signer and issuer names, each with a terminator.
		if _, err := cut(&rest, 2*(at(0)+1)+2*(at(4)+1)); err != nil {
			return nil, nil, err
		}
		r := signatureRecord{signTime: body[16:24], algorithm: uint32(at(24))}
		if r.signature, err = cut(&rest, at(28)); err != nil {
			return nil, nil, err
		}
		if r.certificate, err = cut(&rest, at(32)); err != nil {
			return nil, nil, err
		}
		records = append(records, r)
	}
}

// certificateStore reads the certificates of a serialized certificate store
// ([MS-OSHARED] 2.3.9.1). They only help to build a path, so damage ends the
// list and nothing more.
func certificateStore(b []byte) []*pkix.Certificate {
	var out []*pkix.Certificate
	if len(b) < 8 {
		return nil
	}
	b = b[8:]
	for len(b) >= 12 && len(out) < 16 {
		id := binary.LittleEndian.Uint32(b)
		n := binary.LittleEndian.Uint32(b[8:])
		b = b[12:]
		if id == 0 || uint64(n) > uint64(len(b)) {
			break
		}
		if id == 0x20 {
			if c, err := pkix.ParseCertificate(b[:n], nil); err == nil {
				out = append(out, c)
			}
		}
		b = b[n:]
	}
	return out
}

// printable is the order of names when hashing: by code, passing over
// characters that do not print (2.5.1.5).
func printable(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, name)
}

// fileHash is GenerateSignatureHash for a file that needs no filtering.
func fileHash(f *cfbio.Reader, lim diag.Limits) ([]byte, error) {
	nodes, err := f.Tree()
	if err != nil {
		return nil, err
	}
	children := make([][]int, len(nodes))
	for i := 1; i < len(nodes); i++ {
		children[nodes[i].Parent] = append(children[nodes[i].Parent], i)
	}
	h := md5.New()
	var total int64
	name := func(s string) {
		for _, u := range utf16.Encode([]rune(s)) {
			h.Write([]byte{byte(u), byte(u >> 8)})
		}
	}
	var walk func(i, depth int) error
	walk = func(i, depth int) error {
		if depth > lim.MaxStorageDepth {
			return limits.Exceeded("MaxStorageDepth", int64(lim.MaxStorageDepth), diag.Location{})
		}
		h.Write(nodes[i].CLSID[:])
		list := children[i]
		slices.SortStableFunc(list, func(a, b int) int {
			return cmp.Compare(printable(nodes[a].Name), printable(nodes[b].Name))
		})
		for _, c := range list {
			n := nodes[c]
			if n.Storage || n.Name == signatureStream || n.Name == "\x09DRMContent" {
				continue
			}
			if total += n.Size; total > lim.MaxTotalSize {
				return limits.Exceeded("MaxTotalSize", lim.MaxTotalSize, diag.Location{Part: n.Name})
			}
			name(n.Name)
			data := make([]byte, 32<<10)
			for off := int64(0); off < n.Size; {
				part := data[:min(int64(len(data)), n.Size-off)]
				if got, err := n.Content.ReadAt(part, off); got != len(part) {
					return err
				}
				h.Write(part)
				off += int64(len(part))
			}
		}
		for _, c := range list {
			n := nodes[c]
			if !n.Storage || n.Name == "\x06DataSpaces" || n.Name == "\x05Bagaaqy23kudbhchAaq5u2chNd" {
				continue
			}
			name(n.Name)
			if err := walk(c, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(0, 0); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}
