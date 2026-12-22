package officecrypt

import (
	"context"
	"crypto"
	_ "crypto/md5"  // registers crypto.MD5 for the legacy schemes
	_ "crypto/sha1" // registers crypto.SHA1
	_ "crypto/sha256"
	_ "crypto/sha512"
	"encoding/binary"
	"unicode/utf16"
)

var le = binary.LittleEndian

// hashNames maps the spellings of the formats to the hashes of the standard
// library. MD2, MD4, RIPEMD and Whirlpool are named by the formats and not
// computed.
var hashNames = map[string]crypto.Hash{
	"MD5":  crypto.MD5,
	"SHA1": crypto.SHA1, "SHA-1": crypto.SHA1,
	"SHA256": crypto.SHA256, "SHA-256": crypto.SHA256,
	"SHA384": crypto.SHA384, "SHA-384": crypto.SHA384,
	"SHA512": crypto.SHA512, "SHA-512": crypto.SHA512,
}

// utf16le encodes a password as the formats hash it.
func utf16le(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		le.PutUint16(b[2*i:], c)
	}
	return b
}

func digest(h crypto.Hash, parts ...[]byte) []byte {
	w := h.New()
	for _, p := range parts {
		w.Write(p)
	}
	return w.Sum(nil)
}

func le32(n uint32) []byte { return le.AppendUint32(nil, n) }

// spin iterates a hash count times over sum, which it overwrites. The counter
// goes before the hash in key derivation ([MS-OFFCRYPTO] 2.3.4.11) and after
// it in write protection (2.4.2.4).
func spin(ctx context.Context, h crypto.Hash, sum []byte, count int, counterFirst bool) ([]byte, error) {
	w := h.New()
	var n [4]byte
	for i := range count {
		if i&0xFFFF == 0 {
			if err := done(ctx); err != nil {
				return nil, err
			}
		}
		le.PutUint32(n[:], uint32(i))
		w.Reset()
		if counterFirst {
			w.Write(n[:])
			w.Write(sum)
		} else {
			w.Write(sum)
			w.Write(n[:])
		}
		sum = w.Sum(sum[:0])
	}
	return sum, nil
}

// fit cuts b to n bytes, or lengthens it with 0x36 bytes (2.3.4.11).
func fit(b []byte, n int) []byte {
	for len(b) < n {
		b = append(b, 0x36)
	}
	return b[:n]
}
