package odf

import (
	"bytes"
	"crypto"
	"encoding/base64"
	"errors"
	"io"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/internal/zipio"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/officecrypt"
)

type encryption struct {
	data  markup.Node // manifest:encryption-data
	size  string      // manifest:size, the length of the plaintext
	plain []byte
}

// Encrypted reports a document that is saved encrypted: one that was read so
// and still has its encryption, or one given a password with
// [Package.SetPassword].
func (p *Package) Encrypted() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.encrypted || p.seal != ""
}

func passwordRequired(part string) error {
	return diag.NewError(diag.ErrPassword, "odf.password-required", diag.Location{Part: part},
		"the file is encrypted and no password was given")
}

// SetPassword makes every later save encrypt the package with the password,
// which must not be empty. An encrypted document has to have been opened with
// its password. A flat document cannot be encrypted.
//
// By default the whole package is encrypted as one entry with AES-256-GCM
// under an Argon2id key, the current form of LibreOffice.
// officecrypt.WithODFCipher among opts chooses one of the older forms, which
// encrypt each file by itself and leave mimetype, the manifest and META-INF
// readable.
//
// Salts come from crypto/rand, so two saves differ; officecrypt.WithRandom
// among opts replaces the source, for tests only.
func (p *Package) SetPassword(password string, opts ...officecrypt.Option) error {
	if p.flat != nil {
		return invalidError("odf.flat-encrypted", "", "a flat document cannot be encrypted")
	}
	if password == "" {
		return invalidError("odf.empty-password", "", "the password is empty")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.encrypted {
		if err := p.unseal(); err != nil {
			return err
		}
	}
	p.seal, p.random, p.changed = password, opts, true
	return nil
}

// writeSealed writes the package encrypted: as the one entry of an outer
// package, or each file by itself in the older forms. p.mu is held.
func (p *Package) writeSealed(w io.Writer) error {
	switch officecrypt.ODFCipherOf(p.random...) {
	case officecrypt.ODFAES256CBC, officecrypt.ODFBlowfishCFB:
		return p.writeEach(w)
	}
	var inner bytes.Buffer
	if err := p.copyZip(&inner, p); err != nil {
		return err
	}
	packed, err := zipio.Compress(inner.Bytes())
	if err != nil {
		return err
	}
	spec, sealed, err := officecrypt.EncryptODF(p.seal, packed, p.random...)
	if err != nil {
		return err
	}
	b64 := base64.StdEncoding.EncodeToString
	uintText := func(v uint32) string { return strconv.FormatUint(uint64(v), 10) }
	manifest := xmlHeader + `<manifest:manifest xmlns:manifest="` + NSManifest +
		`" xmlns:loext="urn:org:documentfoundation:names:experimental:office:xmlns:loext:1.0" manifest:version="1.4">` +
		`<manifest:file-entry manifest:full-path="` + wrappedPart + `" manifest:media-type="` + markup.Escape(p.mediaType) +
		`" manifest:size="` + strconv.Itoa(inner.Len()) + `"><manifest:encryption-data>` +
		`<manifest:algorithm manifest:algorithm-name="http://www.w3.org/2009/xmlenc11#aes256-gcm" manifest:initialisation-vector="` + b64(spec.IV) + `"/>` +
		`<manifest:start-key-generation manifest:start-key-generation-name="http://www.w3.org/2001/04/xmlenc#sha256" manifest:key-size="32"/>` +
		`<manifest:key-derivation manifest:key-derivation-name="urn:org:documentfoundation:names:experimental:office:manifest:argon2id"` +
		` loext:argon2-iterations="` + uintText(spec.Argon2id.Time) + `" loext:argon2-memory="` + uintText(spec.Argon2id.Memory) +
		`" loext:argon2-lanes="` + uintText(uint32(spec.Argon2id.Threads)) + `" manifest:salt="` + b64(spec.Salt) + `" manifest:key-size="32"/>` +
		`</manifest:encryption-data></manifest:file-entry></manifest:manifest>`
	z := zipio.NewWriter(w)
	for _, f := range []struct {
		name   string
		method uint16
		data   []byte
	}{{mimetypePart, zipio.Store, []byte(p.mediaType)}, {wrappedPart, zipio.Store, sealed}, {manifestPart, zipio.Deflate, []byte(manifest)}} {
		if err := z.Add(zipio.Header{Name: f.name, Method: f.method}, f.data); err != nil {
			return err
		}
	}
	return z.Close()
}

// writeEach encrypts every file by itself (Part 2, 3.4): it is deflated,
// encrypted and stored, and its line of the manifest says how. p.mu is held.
func (p *Package) writeEach(w io.Writer) error {
	// The package keeps its own manifest, which describes plain files.
	manifest, err := markup.Parse(p.manifest.Bytes(), markup.WithLimits(p.lim), markup.WithPart(manifestPart))
	if err != nil {
		return err
	}
	lines := map[string]markup.Node{}
	for n := range manifest.Root().Elements() {
		if path, _ := n.Attr(NSManifest, "full-path"); n.Is(NSManifest, "file-entry") {
			lines[path] = n
		}
	}
	type file struct {
		header zipio.Header
		data   []byte
	}
	files := []file{{zipio.Header{Name: mimetypePart, Method: zipio.Store}, []byte(p.mediaType)}}
	manifestAt := 0
	for _, e := range p.entries {
		if e.name == mimetypePart {
			continue
		}
		if e.name == manifestPart {
			manifestAt = len(files)
			files = append(files, file{header: zipio.Header{Name: manifestPart, Method: zipio.Deflate}})
			continue
		}
		var data []byte
		if e.tree != nil && e.tree.Modified() {
			data = e.tree.Bytes()
		} else if data, err = p.content(e); err != nil {
			return err
		}
		// What describes the package itself, such as a signature, stays clear.
		line := lines[e.name]
		if e.isDir() || strings.HasPrefix(e.name, "META-INF/") || line.IsZero() {
			method := zipio.Deflate
			if e.isDir() || len(data) == 0 {
				method = zipio.Store
			}
			files = append(files, file{zipio.Header{Name: e.name, Method: method}, data})
			continue
		}
		packed, err := zipio.Compress(data)
		if err != nil {
			return err
		}
		spec, sealed, err := officecrypt.EncryptODF(p.seal, packed, p.random...)
		if err != nil {
			return err
		}
		if err := describe(line, spec, len(data)); err != nil {
			return err
		}
		files = append(files, file{zipio.Header{Name: e.name, Method: zipio.Store}, sealed})
	}
	files[manifestAt].data = manifest.Bytes()
	z := zipio.NewWriter(w)
	if err := z.SetComment(p.comment); err != nil {
		return err
	}
	for _, f := range files {
		if err := z.Add(f.header, f.data); err != nil {
			return err
		}
	}
	return z.Close()
}

// describe writes how a file is encrypted into its line of the manifest
// (Part 2, 4.4 and 4.8 to 4.13).
func describe(line markup.Node, spec *officecrypt.ODFEntry, size int) error {
	algorithm, start := "Blowfish CFB", ""
	checksum, keySize := "SHA1/1K", ""
	if spec.Cipher == officecrypt.ODFAES256CBC {
		algorithm = "http://www.w3.org/2001/04/xmlenc#aes256-cbc"
		start = `<manifest:start-key-generation manifest:start-key-generation-name="http://www.w3.org/2000/09/xmldsig#sha256" manifest:key-size="32"/>`
		checksum, keySize = NSManifest+"#sha256-1k", ` manifest:key-size="32"`
	}
	b64 := base64.StdEncoding.EncodeToString
	if err := line.SetAttr(NSManifest, "size", strconv.Itoa(size)); err != nil {
		return err
	}
	_, err := line.AppendXML(`<manifest:encryption-data xmlns:manifest="` + NSManifest + `" manifest:checksum-type="` + checksum + `" manifest:checksum="` + b64(spec.Checksum) +
		`"><manifest:algorithm manifest:algorithm-name="` + algorithm + `" manifest:initialisation-vector="` + b64(spec.IV) + `"/>` + start +
		`<manifest:key-derivation manifest:key-derivation-name="PBKDF2" manifest:iteration-count="` + strconv.Itoa(spec.Iterations) +
		`" manifest:salt="` + b64(spec.Salt) + `"` + keySize + `/></manifest:encryption-data>`)
	return err
}

// unlock notes encrypted entries and, given a password, checks it and unwraps a
// package that is encrypted as a whole.
func (p *Package) unlock() error {
	var first *entry
	for _, e := range p.entries {
		if e.enc != nil {
			p.encrypted = true
			if first == nil || e.name == ContentPart {
				first = e
			}
		}
	}
	if first == nil || p.password == "" {
		return nil
	}
	plain, err := p.decrypt(first)
	if err != nil {
		return err
	}
	if first.name != wrappedPart || p.byName[ContentPart] != nil {
		return nil
	}
	inner := newPackage(nil)
	inner.lim, inner.log = p.lim, p.log
	if err := inner.openZip(bytes.NewReader(plain), int64(len(plain))); err != nil {
		return err
	}
	outer := &Package{}
	outer.entries, outer.byName, outer.manifest, outer.comment = p.entries, p.byName, p.manifest, p.comment
	outer.mediaType, outer.lim, outer.log, outer.file = p.mediaType, p.lim, p.log, p.file
	p.entries, p.byName, p.manifest, p.comment = inner.entries, inner.byName, inner.manifest, inner.comment
	p.mediaType, p.outer = inner.mediaType, outer
	return nil
}

// RemoveEncryption makes the document be saved without a password, decrypting
// every file. An encrypted document has to have been opened with its password.
func (p *Package) RemoveEncryption() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.encrypted {
		if err := p.unseal(); err != nil {
			return err
		}
	}
	if p.seal != "" {
		p.seal, p.changed = "", true
	}
	return nil
}

// unseal decrypts every file of an encrypted package before it is changed, and
// keeps the password to encrypt it again. p.mu is held.
func (p *Package) unseal() error {
	if p.password == "" {
		return passwordRequired("")
	}
	// Decrypt everything first, so that a failure changes nothing.
	for _, e := range p.entries {
		if e.enc != nil {
			if _, err := p.content(e); err != nil {
				return err
			}
		}
	}
	for _, e := range p.entries {
		if e.enc == nil {
			continue
		}
		plain, err := p.content(e)
		if err != nil {
			return err
		}
		e.data, e.read, e.zip = plain, true, nil
		if n := p.line(e.name); !n.IsZero() {
			if d := n.Child(NSManifest, "encryption-data"); !d.IsZero() {
				if err := d.Remove(); err != nil {
					return err
				}
			}
			n.RemoveAttr(NSManifest, "size")
		}
		e.enc = nil
	}
	p.encrypted, p.outer, p.changed, p.seal = false, nil, true, p.password
	return nil
}

// decrypt reads the manifest's description of one entry and undoes it: the
// plaintext is a raw deflate stream (Part 2, 3.4).
func (p *Package) decrypt(e *entry) ([]byte, error) {
	if p.password == "" {
		return nil, passwordRequired(e.name)
	}
	spec, err := odfEntry(e.enc.data, e.name)
	if err != nil {
		return nil, err
	}
	if err := p.charge(spec); err != nil {
		return nil, err
	}
	stored, err := p.load(e)
	if err != nil {
		return nil, err
	}
	packed, err := spec.Decrypt(p.password, stored, officecrypt.WithLimits(p.lim))
	if err != nil {
		return nil, err
	}
	// manifest:size is the length of the plaintext (Part 2, 4.4), so it bounds
	// the inflation and is checked against what comes out.
	most := p.lim.MaxPartSize
	size, serr := strconv.ParseInt(e.enc.size, 10, 64)
	sized := serr == nil && size >= 0
	if sized && size > most {
		return nil, limits.Exceeded("MaxPartSize", most, diag.Location{Part: e.name})
	}
	if sized {
		most = size
	}
	plain, err := zipio.Inflate(packed, most)
	if sized && (errors.Is(err, diag.ErrLimit) || err == nil && int64(len(plain)) != size) {
		return nil, formatError("odf.encrypted-size", e.name, "the file is not of the length the manifest gives")
	}
	if err != nil {
		return nil, err
	}
	e.enc.plain = plain
	return plain, nil
}

// The entries of a package share a bound on their key derivations, this many
// times what one of them may ask for.
const kdfShare = 10

// charge counts what deriving the key of one more entry costs. A cost beyond
// the bound of a single one is left to the decryption to refuse.
func (p *Package) charge(spec *officecrypt.ODFEntry) error {
	if a := spec.Argon2id; a != nil {
		p.work += min(int64(a.Time)*int64(a.Memory), p.lim.MaxKDFWork)
		if p.work > kdfShare*p.lim.MaxKDFWork {
			return limits.Exceeded("MaxKDFWork", p.lim.MaxKDFWork, diag.Location{})
		}
		return nil
	}
	p.iterations += int64(max(0, min(spec.Iterations, p.lim.MaxSpinCount)))
	if p.iterations > kdfShare*int64(p.lim.MaxSpinCount) {
		return limits.Exceeded("MaxSpinCount", int64(p.lim.MaxSpinCount), diag.Location{})
	}
	return nil
}

// attribute finds an attribute by its local name: the parameters of Argon2id
// have an extension namespace in some files and the manifest's in others.
func attribute(n markup.Node, local string) string {
	if !n.IsZero() {
		for a := range n.Attrs() {
			if a.Name.Local == local {
				return a.Value
			}
		}
	}
	return ""
}

func hashOf(name string) crypto.Hash {
	switch n := strings.ToLower(name); {
	case strings.Contains(n, "sha256"):
		return crypto.SHA256
	case strings.Contains(n, "sha1"):
		return crypto.SHA1
	}
	return 0
}

// odfEntry decodes manifest:encryption-data (Part 2, 4.4 and 4.8 to 4.13).
func odfEntry(data markup.Node, part string) (*officecrypt.ODFEntry, error) {
	bad := func(what string) error {
		return diag.NewError(diag.ErrEncryption, "odf.encryption-data", diag.Location{Part: part}, what)
	}
	alg := data.Child(NSManifest, "algorithm")
	derive := data.Child(NSManifest, "key-derivation")
	start := data.Child(NSManifest, "start-key-generation")
	out := &officecrypt.ODFEntry{}
	switch name := strings.ToLower(attribute(alg, "algorithm-name")); {
	case strings.Contains(name, "blowfish"):
		out.Cipher = officecrypt.ODFBlowfishCFB
	case strings.HasSuffix(name, "#aes256-cbc"):
		out.Cipher = officecrypt.ODFAES256CBC
	case strings.HasSuffix(name, "#aes256-gcm"):
		out.Cipher = officecrypt.ODFAES256GCM
	default:
		return nil, bad("the cipher is not supported")
	}
	var err1, err2 error
	out.IV, err1 = base64.StdEncoding.DecodeString(attribute(alg, "initialisation-vector"))
	out.Salt, err2 = base64.StdEncoding.DecodeString(attribute(derive, "salt"))
	if err1 != nil || err2 != nil {
		return nil, bad("a salt or initialisation vector is not base64")
	}
	out.StartKeyHash = hashOf(attribute(start, "start-key-generation-name"))
	if s := attribute(derive, "key-size"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil {
			return nil, bad("the key size is not a number")
		}
		out.KeySize = n
	}
	if len(out.Salt) == 0 {
		return nil, bad("there is no salt")
	}
	derivation := strings.ToLower(attribute(derive, "key-derivation-name"))
	if !strings.Contains(derivation, "argon2id") && !strings.HasSuffix(derivation, "pbkdf2") {
		return nil, bad("the key derivation is not supported")
	}
	if strings.Contains(derivation, "argon2id") {
		var v [3]uint64
		for i, name := range []string{"argon2-iterations", "argon2-memory", "argon2-lanes"} {
			bits := 32
			if i == 2 {
				bits = 8
			}
			n, err := strconv.ParseUint(attribute(derive, name), 10, bits)
			if err != nil {
				return nil, bad("a parameter of Argon2id is not a number")
			}
			v[i] = n
		}
		out.Argon2id = &officecrypt.Argon2Params{Time: uint32(v[0]), Memory: uint32(v[1]), Threads: uint8(v[2])}
	} else {
		n, err := strconv.Atoi(attribute(derive, "iteration-count"))
		if err != nil {
			return nil, bad("the iteration count is not a number")
		}
		out.Iterations = n
	}
	if sum := attribute(data, "checksum"); sum != "" {
		out.ChecksumHash = hashOf(strings.ReplaceAll(attribute(data, "checksum-type"), "/", ""))
		if out.Checksum, err1 = base64.StdEncoding.DecodeString(sum); err1 != nil {
			return nil, bad("the checksum is not base64")
		}
	}
	return out, nil
}
