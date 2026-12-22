package odf

import (
	"bytes"
	"crypto"
	"encoding/base64"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/zipio"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/officecrypt"
)

type encryption struct {
	data  markup.Node // manifest:encryption-data
	size  string      // manifest:size, the length of the plaintext
	plain []byte
}

// Encrypted reports a document some of whose files are encrypted. It can be
// saved only unchanged, or after [Package.RemoveEncryption].
func (p *Package) Encrypted() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.encrypted
}

func errEncryptedWrite() error {
	return diag.NewError(diag.ErrUnsupported, "odf.encrypted-write", diag.Location{},
		"writing encrypted OpenDocument is not supported; remove the encryption first")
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

// RemoveEncryption decrypts every file, so that the document can be changed
// and is saved without a password. It needs the password given on opening.
func (p *Package) RemoveEncryption() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.encrypted {
		return nil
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
	p.encrypted, p.outer, p.changed = false, nil, true
	return nil
}

// decrypt reads the manifest's description of one entry and undoes it: the
// plaintext is a raw deflate stream (Part 2, 3.4).
func (p *Package) decrypt(e *entry) ([]byte, error) {
	if p.password == "" {
		return nil, diag.NewError(diag.ErrPassword, "odf.password-required", diag.Location{Part: e.name},
			"the file is encrypted and no password was given")
	}
	spec, err := odfEntry(e.enc.data, e.name)
	if err != nil {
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
	max := p.lim.MaxPartSize
	if n, err := strconv.ParseInt(e.enc.size, 10, 64); err == nil && n >= 0 && n < max {
		max = n
	}
	plain, err := zipio.Inflate(packed, max)
	if err != nil {
		return nil, err
	}
	e.enc.plain = plain
	return plain, nil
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
	if strings.Contains(strings.ToLower(attribute(derive, "key-derivation-name")), "argon2id") {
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
