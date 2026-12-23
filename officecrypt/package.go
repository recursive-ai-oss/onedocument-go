package officecrypt

import (
	"bytes"
	"context"
	"crypto/hmac"
	"errors"
	"hash"
	"io"
	"slices"
	"strconv"
	"sync"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/cfbio"
)

const (
	streamInfo    = "EncryptionInfo"
	streamPackage = "EncryptedPackage"
	maxInfoLen    = 1 << 20
)

// ErrNotEncrypted is returned by [Open] for a file that is not encrypted. It
// also matches [diag.ErrInvalid].
var ErrNotEncrypted error = diag.NewError(diag.ErrInvalid, "encryption.not-encrypted", diag.Location{}, "the file is not encrypted")

// Package is the content of a decrypted Office Open XML file: a zip package.
// Its ReadAt, Read and Seek decrypt as they go, so a large package is never
// held twice in memory. ReadAt and Size may be used by several goroutines.
type Package struct {
	*io.SectionReader
	dec     *segmented
	info    Info
	defects []diag.Defect
}

// Defects returns what had to be repaired to read the compound file around the
// package; it is empty for a sound one.
func (p *Package) Defects() []diag.Defect { return slices.Clone(p.defects) }

// Info says how the file was encrypted.
func (p *Package) Info() Info { return p.info }

// Bytes decrypts the whole package into one new slice.
func (p *Package) Bytes() ([]byte, error) {
	b := make([]byte, p.Size())
	if n, err := p.ReadAt(b, 0); n < len(b) {
		return nil, err
	}
	return b, nil
}

// segmented decrypts a stream that was encrypted in independent segments.
type segmented struct {
	src   *io.SectionReader // the ciphertext
	size  int64             // of the plaintext
	block int64
	open  func(int64, []byte) // decrypts segment i in place

	mu   sync.Mutex
	at   int64 // the segment in last, plus one
	last []byte
}

func (s *segmented) load(i int64, p []byte) error {
	if n, err := s.src.ReadAt(p, i*segmentLen); n < len(p) {
		if err == nil || err == io.EOF {
			err = damagedErr("the encrypted package is truncated")
		}
		return err
	}
	s.open(i, p)
	return nil
}

func (s *segmented) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, invalid("negative offset")
	}
	var done int
	for len(p) > 0 && off < s.size {
		i, within := off/segmentLen, off%segmentLen
		plain := min(segmentLen, s.size-i*segmentLen)
		sealed := roundUp(plain, s.block)
		var n int
		if within == 0 && int64(len(p)) >= sealed {
			// Whole segments are decrypted where the caller wants them.
			if err := s.load(i, p[:sealed]); err != nil {
				return done, err
			}
			n = int(plain)
		} else {
			s.mu.Lock()
			if s.at != i+1 {
				if s.last == nil {
					s.last = make([]byte, segmentLen)
				}
				s.at = 0
				if err := s.load(i, s.last[:sealed]); err != nil {
					s.mu.Unlock()
					return done, err
				}
				s.at = i + 1
			}
			n = copy(p, s.last[within:plain])
			s.mu.Unlock()
		}
		p, off, done = p[n:], off+int64(n), done+n
	}
	if len(p) > 0 {
		return done, io.EOF
	}
	return done, nil
}

// encryption is the parsed EncryptionInfo stream.
type encryption struct {
	agile    *agile
	standard *standard
	other    Info // for the schemes that cannot be opened
}

func (e *encryption) info() Info {
	switch {
	case e.agile != nil:
		return e.agile.info()
	case e.standard != nil:
		return e.standard.info()
	}
	return e.other
}

// parseInfo reads an EncryptionInfo stream, whose version says which of the
// three layouts follows (2.3.4.5, 2.3.4.6, 2.3.4.10).
func parseInfo(b []byte, c *config) (*encryption, error) {
	if len(b) < 8 {
		return nil, damagedErr("the encryption information is truncated")
	}
	major, minor := le.Uint16(b), le.Uint16(b[2:])
	switch {
	case major == 4 && minor == 4:
		a, err := parseAgile(b[8:], c)
		return &encryption{agile: a}, err
	case (major >= 2 && major <= 4) && minor == 2:
		s, err := parseStandard(b[4:])
		if s != nil {
			s.major, s.minor = major, minor
		}
		return &encryption{standard: s}, err
	case (major == 3 || major == 4) && minor == 3:
		h, err := parseHeader(b[4:], true)
		if err != nil {
			return nil, err
		}
		return &encryption{other: Info{Scheme: Extensible, Major: major, Minor: minor, Provider: providerURL(b), PropertiesEncrypted: true}}, checkExternal(h)
	}
	return nil, unsupported("the version " + strconv.Itoa(int(major)) + "." + strconv.Itoa(int(minor)) + " of the encryption information is not supported")
}

func checkExternal(h *cryptoHeader) error {
	if h.flags&flagExternal == 0 {
		return unsupported("the file names extensible encryption without its external flag")
	}
	return nil
}

// providerURL finds where an extensible file says its module can be had
// (2.3.4.6). It is for information only and is never fetched.
func providerURL(b []byte) string {
	marker := utf16le(`Url="`)
	i := bytes.Index(b, marker)
	if i < 0 {
		return ""
	}
	var url []byte
	for p := b[i+len(marker):]; len(p) >= 2 && le.Uint16(p) != '"' && len(url) < 2048; p = p[2:] {
		url = append(url, p[0])
	}
	return string(url)
}

func isRightsManaged(f *cfbio.Reader) bool {
	for _, e := range f.List("\x06DataSpaces/TransformInfo") {
		if e.Name == "DRMEncryptedTransform" {
			return true
		}
	}
	_, ok := f.Stat("\tDRMContent")
	return ok
}

func readInfo(f *cfbio.Reader, c *config) (*encryption, error) {
	s, err := f.Open(streamInfo)
	if err != nil {
		return nil, err
	}
	if s.Size() > maxInfoLen {
		return nil, &diag.LimitError{Limit: "MaxPartSize", Max: maxInfoLen, Location: diag.Location{Part: streamInfo}}
	}
	b, err := f.ReadFile(streamInfo)
	if err != nil {
		return nil, err
	}
	return parseInfo(b, c)
}

// Open decrypts the encrypted Office Open XML file of the given size in r: a
// compound file that holds a whole package. An empty password tries
// [DefaultPassword], which opens files that are only protected against
// editing, and then the empty password itself. [WithLimits] and [WithDamaged] apply.
//
// The password is checked, and under agile encryption so is the integrity of
// the whole package, before anything is returned. Standard encryption has no
// integrity check: changed ciphertext decrypts to changed content, which only
// the checksums of the zip entries may catch. Neither scheme authenticates the
// encryption information itself, so integrity data can be removed by whoever
// can change the file: it detects damage, not forgery. r must not change while
// the package is in use.
//
// Errors match [diag.ErrPassword] for a missing or wrong password,
// [diag.ErrEncryption] for a package that fails its integrity check,
// [diag.ErrFormat] for a damaged container or malformed encryption data, [diag.ErrUnsupported] for a scheme
// that cannot be opened, [diag.ErrLimit], or [ErrNotEncrypted].
func Open(r io.ReaderAt, size int64, password string, opts ...Option) (*Package, error) {
	return OpenContext(context.Background(), r, size, password, opts...)
}

// OpenContext is [Open] that gives up when ctx is done.
func OpenContext(ctx context.Context, r io.ReaderAt, size int64, password string, opts ...Option) (*Package, error) {
	c := newConfig(opts)
	compound, err := isCompound(r, size)
	if err != nil {
		return nil, err
	}
	if !compound {
		return nil, ErrNotEncrypted
	}
	f, err := cfbio.NewReader(r, size, c.lim)
	if err != nil {
		return nil, err
	}
	_, haveInfo := f.Stat(streamInfo)
	_, havePackage := f.Stat(streamPackage)
	if !haveInfo || !havePackage {
		switch {
		case isRightsManaged(f):
			return nil, unsupported("the file is protected by rights management")
		case haveInfo || havePackage:
			return nil, damagedErr("the file holds only part of an encrypted package")
		}
		if info, err := inspectCompound(f, &c); err != nil || info.Scheme != Unencrypted {
			if err == nil {
				err = invalid("a binary file is decrypted by its reader, not as a package")
			}
			return nil, err
		}
		return nil, ErrNotEncrypted
	}
	enc, err := readInfo(f, &c)
	if err != nil {
		return nil, err
	}
	if enc.agile == nil && enc.standard == nil {
		return nil, unsupported("extensible encryption needs a third-party module")
	}
	stream, err := f.Open(streamPackage)
	if err != nil {
		return nil, err
	}
	if stream.Size() < 8 {
		return nil, damagedErr("the encrypted package is truncated")
	}
	var head [8]byte
	if _, err := stream.ReadAt(head[:], 0); err != nil && err != io.EOF {
		return nil, err
	}
	declared := le.Uint64(head[:])
	if declared > uint64(c.lim.MaxTotalSize) {
		return nil, &diag.LimitError{Limit: "MaxTotalSize", Max: c.lim.MaxTotalSize, Location: diag.Location{Part: streamPackage}}
	}
	// No password given: the one Office uses by itself, then the empty one.
	tries := []string{password}
	if password == "" {
		tries = []string{DefaultPassword, ""}
	}
	dec := &segmented{src: io.NewSectionReader(stream, 8, stream.Size()-8), size: int64(declared), block: 16}
	var key []byte
	for _, try := range tries {
		if a := enc.agile; a != nil {
			if key, err = a.unlock(ctx, try); err == nil {
				b, err2 := newBlock(a.data.cipher, key)
				if err2 != nil {
					return nil, err2
				}
				dec.block, dec.open = int64(a.data.blockSize), a.segments(b, true)
			}
		} else {
			b, err2 := enc.standard.unlock(ctx, try)
			if err = err2; err == nil {
				dec.open = func(_ int64, p []byte) { ecb(b, p, true) }
			}
		}
		if !errors.Is(err, diag.ErrPassword) {
			break
		}
	}
	if err != nil {
		if errors.Is(err, diag.ErrPassword) {
			return nil, wrongPassword(password)
		}
		return nil, err
	}
	if roundUp(dec.size, dec.block) > dec.src.Size() {
		return nil, damagedErr("the encrypted package is shorter than the size it declares")
	}
	if a := enc.agile; a != nil && a.hmacValue != nil {
		if err := a.verify(ctx, key, stream); err != nil {
			if !c.allow || !errors.Is(err, diag.ErrEncryption) {
				return nil, err
			}
			c.damage.Add(diag.Defect{Code: "encryption.integrity-mismatch", Severity: diag.Repaired,
				Message: "the encrypted package fails its integrity check and was read anyway", Location: diag.Location{Part: streamPackage}})
		}
	}
	return &Package{SectionReader: io.NewSectionReader(dec, 0, dec.size), dec: dec, info: enc.info(), defects: f.Defects()}, nil
}

// DecryptBytes is [Open] for a file held in memory, returning the whole package.
func DecryptBytes(file []byte, password string, opts ...Option) ([]byte, error) {
	p, err := Open(bytes.NewReader(file), int64(len(file)), password, opts...)
	if err != nil {
		return nil, err
	}
	return p.Bytes()
}

func isCompound(r io.ReaderAt, size int64) (bool, error) {
	if size < int64(len(cfbio.Magic)) {
		return false, nil
	}
	b := make([]byte, len(cfbio.Magic))
	if n, err := r.ReadAt(b, 0); n < len(b) {
		return false, err
	}
	return string(b) == cfbio.Magic, nil
}

func checkNewPassword(password string) error {
	if n := len(utf16le(password)) / 2; n == 0 || n > maxPassword {
		return invalid("a password has 1 to 255 characters")
	}
	return nil
}

// Encrypt writes the Office Open XML package of the given size in src to w as a
// password-protected file: agile encryption with AES-256 and SHA-512, unless
// the options say otherwise. It reads src once and writes w once, in order, and
// holds neither in memory. It does not look at what src holds.
//
// [WithScheme], [WithKeyBits], [WithHash], [WithSpinCount] and [WithRandom]
// apply. A password has at most 255 UTF-16 code units; a longer one is an
// error matching [diag.ErrInvalid]. An empty password is written as one and
// protects nothing.
func Encrypt(w io.Writer, src io.ReaderAt, size int64, password string, opts ...Option) error {
	return EncryptContext(context.Background(), w, src, size, password, opts...)
}

// EncryptBytes is [Encrypt] for a package held in memory.
func EncryptBytes(pkg []byte, password string, opts ...Option) ([]byte, error) {
	var out bytes.Buffer
	out.Grow(len(pkg) + 8192)
	if err := Encrypt(&out, bytes.NewReader(pkg), int64(len(pkg)), password, opts...); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// EncryptContext is [Encrypt] that gives up when ctx is done.
func EncryptContext(ctx context.Context, w io.Writer, src io.ReaderAt, size int64, password string, opts ...Option) error {
	c := newConfig(opts)
	if len(utf16le(password))/2 > maxPassword {
		return invalid("a password has at most 255 characters")
	}
	if size < 0 {
		return invalid("negative size")
	}
	var (
		seal   func(int64, []byte)
		mac    hash.Hash              // of the package stream, under agile encryption
		finish func() ([]byte, error) // the descriptor, which covers the package
		info   []byte                 // the descriptor, or a stand-in of its length
		name   string                 // of the cipher, in the transform
	)
	switch c.scheme {
	case Unencrypted, Agile:
		a, key, hmacKey, err := newAgile(ctx, &c, password)
		if err != nil {
			return err
		}
		b, err := newBlock(a.data.cipher, key)
		if err != nil {
			return err
		}
		seal = a.segments(b, false)
		mac = hmac.New(a.data.hash.New, hmacKey)
		describe := func(sum []byte) ([]byte, error) {
			if err := a.seal(key, hmacKey, sum); err != nil {
				return nil, err
			}
			return a.encryptionInfo(), nil
		}
		// The descriptor's length does not depend on the integrity value.
		if info, err = describe(make([]byte, a.data.hash.Size())); err != nil {
			return err
		}
		finish = func() ([]byte, error) { return describe(mac.Sum(nil)) }
	case Standard:
		b, header, err := newStandard(ctx, &c, password)
		if err != nil {
			return err
		}
		seal = func(_ int64, p []byte) { ecb(b, p, false) }
		info = header
		name = "AES" + strconv.Itoa(int(le.Uint32(header[28:])))
	default:
		return invalid("a package is encrypted with agile or standard encryption")
	}

	body := &sealedPackage{ctx: ctx, src: src, size: size, seal: seal, segment: -1}
	// The package is added first, so it is written, and its integrity value
	// computed, before the descriptor that holds that value is produced.
	items := append(dataSpaces(name),
		cfbio.Item{Path: streamPackage, Size: body.Size(), Write: func(out io.Writer) error {
			if mac != nil {
				out = io.MultiWriter(out, mac)
			}
			_, err := io.Copy(out, io.NewSectionReader(body, 0, body.Size()))
			return err
		}},
		cfbio.Item{Path: streamInfo, Size: int64(len(info)), Write: func(out io.Writer) error {
			if finish != nil {
				var err error
				if info, err = finish(); err != nil {
					return err
				}
			}
			_, err := out.Write(info)
			return err
		}},
	)
	return cfbio.Write(w, items)
}

// sealedPackage is the EncryptedPackage stream (2.3.4.4): the length of the
// package and its encrypted segments, each encrypted as it is read.
type sealedPackage struct {
	ctx     context.Context
	src     io.ReaderAt
	size    int64
	seal    func(int64, []byte)
	segment int64 // the one held in buf, or -1
	n       int64 // its sealed length
	buf     [segmentLen]byte
}

func (p *sealedPackage) Size() int64 { return 8 + roundUp(p.size, 16) }

func (p *sealedPackage) ReadAt(b []byte, off int64) (int, error) {
	done := 0
	for done < len(b) {
		at := off + int64(done)
		switch {
		case at >= p.Size():
			return done, io.EOF
		case at < 8:
			var head [8]byte
			le.PutUint64(head[:], uint64(p.size))
			done += copy(b[done:], head[at:])
		default:
			if err := p.load((at - 8) / segmentLen); err != nil {
				return done, err
			}
			done += copy(b[done:], p.buf[(at-8)%segmentLen:p.n])
		}
	}
	return done, nil
}

func (p *sealedPackage) load(i int64) error {
	if i == p.segment {
		return nil
	}
	if err := done(p.ctx); err != nil {
		return err
	}
	p.segment = -1
	n := min(segmentLen, p.size-i*segmentLen)
	if got, err := p.src.ReadAt(p.buf[:n], i*segmentLen); int64(got) < n {
		if err == nil || err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return err
	}
	p.n = roundUp(n, 16)
	clear(p.buf[n:p.n])
	p.seal(i, p.buf[:p.n])
	p.segment = i
	return nil
}

// lpp4 is the padded, length-prefixed string of the data spaces structures
// (2.1.2).
func lpp4(b, s []byte) []byte {
	b = le.AppendUint32(b, uint32(len(s)))
	b = append(b, s...)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

func u32s(b []byte, v ...uint32) []byte {
	for _, n := range v {
		b = le.AppendUint32(b, n)
	}
	return b
}

// dataSpaces are the streams that describe the transform of an encrypted
// package (2.3.4.1 to 2.3.4.3). cipherName is empty for agile encryption.
func dataSpaces(cipherName string) []cfbio.Item {
	const (
		root      = "\x06DataSpaces/"
		space     = "StrongEncryptionDataSpace"
		transform = "StrongEncryptionTransform"
	)
	// Reader, updater and writer versions, all 1.0.
	versions := []uint32{1, 1, 1}

	version := u32s(lpp4(nil, utf16le("Microsoft.Container.DataSpaces")), versions...)

	entry := u32s(nil, 1, 0) // one reference component, a stream
	entry = lpp4(entry, utf16le(streamPackage))
	entry = lpp4(entry, utf16le(space))
	spaceMap := u32s(nil, 8, 1, uint32(len(entry)+4))
	spaceMap = append(spaceMap, entry...)

	definition := lpp4(u32s(nil, 8, 1), utf16le(transform))

	primary := lpp4(u32s(nil, 0, 1), utf16le("{FF9A3F03-56EF-4613-BDD5-5A41C1D07246}"))
	le.PutUint32(primary, uint32(len(primary))) // the length before the name
	primary = lpp4(primary, utf16le("Microsoft.Container.EncryptionTransform"))
	primary = u32s(primary, versions...)
	primary = u32s(lpp4(primary, []byte(cipherName)), 16, 0, 4)

	return []cfbio.Item{
		cfbio.Bytes(root+"Version", version),
		cfbio.Bytes(root+"DataSpaceMap", spaceMap),
		cfbio.Bytes(root+"DataSpaceInfo/"+space, definition),
		cfbio.Bytes(root+"TransformInfo/"+transform+"/\x06Primary", primary),
	}
}
