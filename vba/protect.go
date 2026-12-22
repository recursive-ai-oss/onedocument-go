package vba

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"io"
	"strings"
)

// Protection is what the PROJECT stream records about who may see a project
// ([MS-OVBA] 2.3.1.15 to 2.3.1.17). It restricts an editor, not a reader: the
// source is in the file either way. The zero value is an open project.
type Protection struct {
	UserProtected bool
	HostProtected bool
	VBEProtected  bool
	// Hidden keeps the project out of the editor's list.
	Hidden bool
	// Unreadable reports values that could not be decoded, as tools that lock
	// a project by damaging them leave. They are written back unless the
	// protection is replaced.
	Unreadable bool

	password string // the data of DPB; empty or "\x00" for none
}

// HasPassword reports whether a password is stored. It is neither extracted
// nor checked.
func (p Protection) HasPassword() bool { return len(p.password) > 1 }

// Locked reports whether any protection is set.
func (p Protection) Locked() bool {
	return p.UserProtected || p.HostProtected || p.VBEProtected || p.Unreadable || p.HasPassword()
}

// ClearPassword removes the password.
func (p *Protection) ClearPassword() { p.password = "" }

// SetPassword stores the hash of a password given in the project's code page
// ([MS-OVBA] 2.4.4), with a salt from random; nil means crypto/rand. An editor
// asks for the password only if UserProtected is also set.
func (p *Protection) SetPassword(password []byte, random io.Reader) error {
	if random == nil {
		random = rand.Reader
	}
	var key [4]byte
	if _, err := io.ReadFull(random, key[:]); err != nil {
		return err
	}
	sum := sha1.Sum(append(append([]byte(nil), password...), key[:]...))
	// The structure of 2.4.4.1: null bytes of the key and the hash are
	// written as 1, with a bit for each saying which (2.4.4.2).
	var nulls uint32
	plain := append(append([]byte(nil), key[:]...), sum[:]...)
	for i, b := range plain {
		if b == 0 {
			plain[i] = 1
		} else {
			nulls |= 1 << i
		}
	}
	// 0xFF, then four bits for the key and twenty for the hash.
	data := []byte{0xFF, byte(nulls), byte(nulls >> 8), byte(nulls >> 16)}
	data = append(append(data, plain...), 0)
	p.password = string(data)
	return nil
}

// reveal undoes the Data Encryption of 2.4.3.3.
func reveal(text string) ([]byte, bool) {
	b, err := hex.DecodeString(text)
	if err != nil || len(b) < 7 || b[0]^b[1] != 2 {
		return nil, false
	}
	plain1, enc1, enc2 := b[0]^b[2], b[2], b[1]
	ignored := int(b[0]&6) / 2
	out := make([]byte, 0, len(b)-3)
	for _, c := range b[3:] {
		v := c ^ (enc2 + plain1)
		enc2, enc1, plain1 = enc1, c, v
		out = append(out, v)
	}
	if len(out) < ignored+4 {
		return nil, false
	}
	out = out[ignored:]
	if int64(binary.LittleEndian.Uint32(out)) != int64(len(out)-4) {
		return nil, false
	}
	return out[4:], true
}

// obfuscate is the Data Encryption of 2.4.3.2. The seed is fixed, so that the
// same project gives the same bytes; the encryption hides nothing from a
// reader of the specification.
func obfuscate(data []byte, id string) string {
	const seed, version = 0x17, 2
	var key byte
	for i := range len(id) {
		key += id[i]
	}
	plain1, enc1, enc2 := key, byte(seed^key), byte(seed^version)
	out := []byte{seed, enc2, enc1}
	put := func(v byte) {
		c := v ^ (enc2 + plain1)
		out = append(out, c)
		enc2, enc1, plain1 = enc1, c, v
	}
	for range (seed & 6) / 2 {
		put(0x07)
	}
	for _, v := range binary.LittleEndian.AppendUint32(nil, uint32(len(data))) {
		put(v)
	}
	for _, v := range data {
		put(v)
	}
	return strings.ToUpper(hex.EncodeToString(out))
}
