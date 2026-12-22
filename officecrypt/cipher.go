package officecrypt

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/des"
)

// cipherName reduces the cipher of an agile descriptor to the families that
// [Info] names.
func cipherName(s string) string {
	if s == "3DES_112" {
		return "3DES"
	}
	return s
}

// newBlock makes the block cipher an agile descriptor names, from a key of
// keyBits/8 bytes. RC2 and DESX are not in the standard library.
func newBlock(name string, key []byte) (cipher.Block, error) {
	switch {
	case name == "AES" && (len(key) == 16 || len(key) == 24 || len(key) == 32):
		return aes.NewCipher(key)
	case name == "DES" && len(key) == 8:
		return des.NewCipher(key)
	case name == "3DES" && len(key) == 24:
		return des.NewTripleDESCipher(key)
	case name == "3DES_112" && len(key) == 16:
		return des.NewTripleDESCipher(append(append([]byte{}, key...), key[:8]...))
	case name == "AES" || name == "DES" || name == "3DES" || name == "3DES_112":
		return nil, damagedErr("the key length does not fit the cipher")
	}
	return nil, unsupported("the file is encrypted with a cipher that is not supported")
}

// crypt encrypts or decrypts data in place under CBC, or under CFB with an
// 8-bit window when cfb is set. Under CBC the length must be a multiple of the
// block size.
func crypt(b cipher.Block, cfb bool, iv, data []byte, decrypt bool) {
	switch {
	case !cfb && decrypt:
		cipher.NewCBCDecrypter(b, iv).CryptBlocks(data, data)
	case !cfb:
		cipher.NewCBCEncrypter(b, iv).CryptBlocks(data, data)
	default:
		reg := append([]byte{}, iv...)
		out := make([]byte, len(reg))
		for i, c := range data {
			b.Encrypt(out, reg)
			data[i] = c ^ out[0]
			if !decrypt {
				c = data[i]
			}
			copy(reg, reg[1:])
			reg[len(reg)-1] = c
		}
	}
}

// ecb runs a block cipher over data block by block, as standard encryption
// does ([MS-OFFCRYPTO] 2.3.4.7).
func ecb(b cipher.Block, data []byte, decrypt bool) {
	n := b.BlockSize()
	for i := 0; i+n <= len(data); i += n {
		if decrypt {
			b.Decrypt(data[i:], data[i:])
		} else {
			b.Encrypt(data[i:], data[i:])
		}
	}
}

func roundUp(n, to int64) int64 { return (n + to - 1) / to * to }
